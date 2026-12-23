package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"home-router/internal/history"
	"home-router/internal/security"
	"log"
	"math"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type session struct {
	ref, peer       string
	created, active time.Time
	expires, idle   time.Time
	done            chan struct{}
}
type attempt struct {
	count int
	until time.Time
}

const loginFailureLimit = 5

func (a attempt) retryAfterSeconds(now time.Time) int {
	if a.count < loginFailureLimit || !now.Before(a.until) {
		return 0
	}
	return int(math.Ceil(a.until.Sub(now).Seconds()))
}

func (s *Server) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == "POST" {
			r.Body = http.MaxBytesReader(w, r.Body, 32768)
			if r.ContentLength != 0 {
				t, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if t != "application/json" {
					http.Error(w, "JSON required", 415)
					return
				}
			}
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/api/sse/") && !strings.HasPrefix(r.URL.Path, "/api/security/") {
			if r.Method == "POST" || r.Method == "DELETE" {
				s.cfgMu.Lock()
				defer s.cfgMu.Unlock()
			} else {
				s.cfgMu.RLock()
				defer s.cfgMu.RUnlock()
			}
		}
		next.ServeHTTP(w, r)
	})
}
func (s *Server) prune(now time.Time) {
	for k, v := range s.sessions {
		if !now.Before(v.expires) || !now.Before(v.idle) {
			why := "idle"
			if !now.Before(v.expires) {
				why = "absolute"
			}
			s.endSession(k, v, "auth.expired", why, v.ref)
		}
	}
	for k, v := range s.attempts {
		if !now.Before(v.until) {
			delete(s.attempts, k)
		}
	}
}
func (s *Server) lookup(r *http.Request, touch bool) (session, bool) {
	cookie, err := r.Cookie("session")
	if err != nil {
		return session{}, false
	}
	s.sessMu.Lock()
	defer s.sessMu.Unlock()
	now := time.Now()
	s.prune(now)
	v, ok := s.sessions[cookie.Value]
	if ok && touch {
		v.active = now
		v.idle = now.Add(30 * time.Minute)
		s.sessions[cookie.Value] = v
	}
	return v, ok
}
func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, ok := s.lookup(r, r.Method != http.MethodGet || r.Header.Get("X-User-Activity") == "1")
		if !ok {
			http.Error(w, `{"error":"unauthorized"}`, 401)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/sse/") {
			ctx, cancel := context.WithDeadline(r.Context(), v.expires)
			defer cancel()
			r = r.WithContext(ctx)
			go func() {
				ticker := time.NewTicker(15 * time.Second)
				defer ticker.Stop()
				for {
					select {
					case <-v.done:
						cancel()
						return
					case <-ctx.Done():
						return
					case <-ticker.C:
						if _, ok := s.lookup(r, false); !ok {
							cancel()
							return
						}
					}
				}
			}()

		}
		next(w, r)
	}
}
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	c, _ := r.Cookie("session")
	s.sessMu.Lock()
	if v, ok := s.sessions[c.Value]; ok {
		s.endSession(c.Value, v, "auth.logout", "success", v.ref)
	}
	s.sessMu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "session", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(204)
}

type loginRequest struct {
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	now := time.Now()
	s.sessMu.Lock()
	s.prune(now)
	a := s.attempts[ip]
	limit := ""
	switch {
	case a.count >= loginFailureLimit:
		limit = "ip_limit"
		w.Header().Set("Retry-After", strconv.Itoa(a.retryAfterSeconds(now)))
	case len(s.sessions) >= 32:
		limit = "session_limit"
	case len(s.attempts) >= 4096:
		limit = "attempt_limit"
	}
	s.sessMu.Unlock()
	if limit != "" {
		s.journal.TryRecord(security.Event{Kind: "auth.limited", Peer: ip, Outcome: limit})
		http.Error(w, "try later", 429)
		return
	}
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Password == "" {
		s.journal.TryRecord(security.Event{Kind: "auth.invalid", Peer: ip, Outcome: "invalid_request"})
		http.Error(w, `{"error":"invalid request"}`, http.StatusBadRequest)
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(s.cfg.Web.PasswordHash), []byte(req.Password)); err != nil {
		s.sessMu.Lock()
		if a.count == 0 {
			a.until = now.Add(5 * time.Minute)
		}
		a.count++
		s.attempts[ip] = a
		s.sessMu.Unlock()
		s.journal.TryRecord(security.Event{Kind: "auth.failure", Peer: ip, Outcome: "invalid_password"})
		log.Printf("[auth] failure peer=%s", ip)
		if retryAfter := a.retryAfterSeconds(time.Now()); retryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		}
		http.Error(w, `{"error":"invalid password"}`, http.StatusUnauthorized)
		return
	}

	// 세션 토큰 생성
	token := generateToken()
	s.sessMu.Lock()
	delete(s.attempts, ip)
	ref := history.NewEvent().ID
	s.sessions[token] = session{ref: ref, peer: ip, created: now, active: now, expires: now.Add(24 * time.Hour), idle: now.Add(30 * time.Minute), done: make(chan struct{})}
	s.sessMu.Unlock()
	s.journal.TryRecord(security.Event{Kind: "auth.success", Peer: ip, Session: ref, Outcome: "success"})
	log.Printf("[auth] success peer=%s", ip)

	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    token,
		Path:     "/",
		HttpOnly: true, Secure: true,
		MaxAge:   86400,
		SameSite: http.SameSiteStrictMode,
	})

	writeJSON(w, map[string]string{"status": "ok"})
}

func (s *Server) handleAuthCheck(w http.ResponseWriter, r *http.Request) {
	_, ok := s.lookup(r, false)
	status := map[string]any{"authenticated": ok}
	if !ok {
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		s.sessMu.Lock()
		retryAfter := s.attempts[ip].retryAfterSeconds(time.Now())
		s.sessMu.Unlock()
		if retryAfter > 0 {
			status["retryAfterSeconds"] = retryAfter
		}
	}
	writeJSON(w, status)
}

func generateToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

// Call with sessMu held. The journal only enqueues, it never waits for SQLite.
func (s *Server) endSession(key string, v session, kind, outcome, actor string) {
	s.removeSession(key, v)
	s.journal.TryRecord(security.Event{Kind: kind, Session: actor, Target: v.ref, Peer: v.peer, Outcome: outcome})
}

// removeSession must be called once under sessMu for an existing session.
func (s *Server) removeSession(key string, v session) {
	delete(s.sessions, key)
	close(v.done)
}

func (s *Server) audit(r *http.Request, e security.Event) {
	if s.journal == nil {
		return
	}
	v, _ := s.lookup(r, false)
	e.Session = v.ref
	e.Peer, _, _ = net.SplitHostPort(r.RemoteAddr)
	s.journal.TryRecord(e)
}
