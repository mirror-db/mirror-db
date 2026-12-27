package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/mirror-db/mirror-db/tools/relay/activecache"
)

const activeFailBodyLimit = 64 << 10

func withNoStore(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

func activeJSONErrorStatus(err error) int {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

// handleActive serves the JWT-guarded, memory-only assembly snapshot.
func (s *Server) handleActive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.active == nil {
		http.Error(w, "active cache is not enabled", http.StatusServiceUnavailable)
		return
	}
	entries := s.active.Snapshot()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Entries []activecache.EntrySnapshot `json:"entries"`
	}{Entries: entries})
}

// handleActiveFail forcibly aborts one acquireable assembly. The key is accepted
// only in the bounded JSON body and is never copied into a URL or a log line.
func (s *Server) handleActiveFail(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.active == nil {
		http.Error(w, "active cache is not enabled", http.StatusServiceUnavailable)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, activeFailBodyLimit)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var input struct {
		Key string `json:"key"`
	}
	if err := decoder.Decode(&input); err != nil {
		http.Error(w, "invalid JSON body", activeJSONErrorStatus(err))
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		http.Error(w, "invalid JSON body", activeJSONErrorStatus(err))
		return
	}
	if strings.TrimSpace(input.Key) == "" {
		http.Error(w, "key is required", http.StatusBadRequest)
		return
	}
	if !s.active.Fail(input.Key, nil) {
		http.Error(w, "active entry not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		OK bool `json:"ok"`
	}{OK: true})
}
