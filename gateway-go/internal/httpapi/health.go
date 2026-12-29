package httpapi

import (
	"context"
	"net/http"
)

// ReadyCheck is one named dependency probe for /readyz. Later steps register
// checks for Redis and retrieval-py via AddReadyCheck; with none registered the
// gateway is considered ready.
type ReadyCheck struct {
	Name  string
	Check func(context.Context) error
}

// AddReadyCheck registers a readiness probe. Call before Start.
func (s *Server) AddReadyCheck(c ReadyCheck) { s.ready = append(s.ready, c) }

// handleHealthz is liveness: the process is up. No auth, no dependencies.
func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type readyResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks,omitempty"`
}

// handleReadyz is readiness: the gateway can serve traffic, i.e. every
// registered dependency check passes. 503 if any fails (docs/05 §Ops).
func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	checks := make(map[string]string, len(s.ready))
	ready := true
	for _, c := range s.ready {
		if err := c.Check(r.Context()); err != nil {
			ready = false
			checks[c.Name] = "error"
		} else {
			checks[c.Name] = "ok"
		}
	}
	if !ready {
		writeJSON(w, http.StatusServiceUnavailable, readyResponse{Status: "unavailable", Checks: checks})
		return
	}
	writeJSON(w, http.StatusOK, readyResponse{Status: "ok", Checks: checks})
}
