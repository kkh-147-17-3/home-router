package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"home-router/internal/history"
	"net/http"
	"os/exec"
	"time"
)

func (s *Server) handleSSEDNSQueryLog(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, `{"error":"SSE not supported"}`, http.StatusInternalServerError)
		return
	}

	if s.queryLog == nil {
		http.Error(w, `{"error":"dns not enabled"}`, http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	ch := s.queryLog.Subscribe()
	defer s.queryLog.Unsubscribe(ch)

	stream(w, r, flusher, ch, s.history, true)
}

func (s *Server) handleSSESystemLogs(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, `{"error":"SSE not supported"}`, http.StatusInternalServerError)
		return
	}

	unit := r.URL.Query().Get("unit")
	if unit == "" {
		unit = "home-router"
	}
	if !allowedUnits[unit] {
		http.Error(w, `{"error":"unit not allowed"}`, http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	cmd := exec.CommandContext(r.Context(), "journalctl",
		"-u", unit, "-f", "-o", "json", "--no-pager")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		http.Error(w, `{"error":"failed to start journalctl"}`, http.StatusInternalServerError)
		return
	}

	if err := cmd.Start(); err != nil {
		http.Error(w, `{"error":"failed to start journalctl"}`, http.StatusInternalServerError)
		return
	}

	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-r.Context().Done():
				return
			}
		}
	}()
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
		case line, ok := <-lines:
			if !ok {
				return
			}
			entries := parseJournalOutput(line, unit)
			if len(entries) == 0 {
				continue
			}
			data, _ := json.Marshal(entries[0])
			if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
				return
			}
		}
		flusher.Flush()
	}

}

func (s *Server) handleSSEAccessLog(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, `{"error":"SSE not supported"}`, http.StatusInternalServerError)
		return
	}

	if s.accessLog == nil {
		http.Error(w, `{"error":"monitor not enabled"}`, http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	ch := s.accessLog.Subscribe()
	defer s.accessLog.Unsubscribe(ch)

	stream(w, r, flusher, ch, s.history, false)
}

func stream[T any](w http.ResponseWriter, r *http.Request, flusher http.Flusher, ch <-chan T, store *history.Store, dns bool) {
	send := func(data []byte) error {
		var e history.Event
		if err := json.Unmarshal(data, &e); err != nil {
			return err
		}
		_, err := fmt.Fprintf(w, "id: %s\ndata: %s\n\n", e.ID, data)
		return err
	}
	if last := r.Header.Get("Last-Event-ID"); last != "" {
		rows, ok := store.Replay(last, dns)
		if !ok {
			fmt.Fprint(w, "event: resync\ndata: {}\n\n")
		}
		for _, row := range rows {
			if send(row) != nil {
				return
			}
		}
		flusher.Flush()
	}
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
		case entry, ok := <-ch:
			if !ok {
				return
			}
			b, err := json.Marshal(entry)
			if err != nil {
				continue
			}
			if send(b) != nil {
				return
			}
		}
		flusher.Flush()
	}
}
