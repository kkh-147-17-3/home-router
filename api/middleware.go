package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type session struct {
	expires, idle time.Time
	done          chan struct{}
}
type attempt struct {
	count int
	until time.Time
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
		if strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/api/sse/") {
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
			close(v.done)
			delete(s.sessions, k)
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
		close(v.done)
		delete(s.sessions, c.Value)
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
	limited := a.count >= 5 || len(s.attempts) >= 4096 || len(s.sessions) >= 32
	s.sessMu.Unlock()
	if limited {
		http.Error(w, "try later", 429)
		return
	}
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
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
		log.Printf("[auth] failure peer=%s", ip)
		http.Error(w, `{"error":"invalid password"}`, http.StatusUnauthorized)
		return
	}

	// 세션 토큰 생성
	token := generateToken()
	s.sessMu.Lock()
	delete(s.attempts, ip)
	s.sessions[token] = session{now.Add(24 * time.Hour), now.Add(30 * time.Minute), make(chan struct{})}
	log.Printf("[auth] success peer=%s", ip)
	s.sessMu.Unlock()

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
	writeJSON(w, map[string]bool{"authenticated": ok})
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
