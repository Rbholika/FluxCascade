package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/toolsel"
)

// taskRequest is the POST /v1/tasks body (docs/05 §5.1). intent is the text the
// gateway retrieves on; strategy is an optional bench override (guarded).
type taskRequest struct {
	SessionID string `json:"session_id"`
	Intent    string `json:"intent"`
	Strategy  string `json:"strategy"`
	K         int    `json:"k"` // accepted; v1 uses the configured k (reserved)
}

type taskTool struct {
	Name string `json:"name"`
}

type taskResponse struct {
	SessionID string             `json:"session_id"`
	TaskID    string             `json:"task_id"`
	Strategy  string             `json:"strategy"`
	Tools     []taskTool         `json:"tools"`
	Timings   map[string]float64 `json:"timings_ms"`
}

// handleTasks starts a task: it runs tool selection once for the intent, freezes
// the chosen set in Redis under a fresh task_id (per_task / core_plus_search),
// and returns the task_id the client then sends as X-Flux-Task-Id so later turns
// reuse the same set (docs/03 §3.14, D1). Registered only when a selector is
// wired.
func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		s.writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body too large")
		return
	}
	var in taskRequest
	if err := json.Unmarshal(body, &in); err != nil {
		s.writeError(w, http.StatusBadRequest, "unsupported_field", "could not decode request: "+err.Error())
		return
	}
	if in.Intent == "" {
		s.writeError(w, http.StatusBadRequest, "unsupported_field", "intent is required")
		return
	}

	sid := in.SessionID
	if sid == "" {
		if sid = r.Header.Get(telemetry.HdrSessionID); sid == "" {
			sid = "s_" + randHex(8)
		}
	}
	taskID := "t_" + randHex(8)

	// Build a minimal canonical request: the intent is the (only) user message
	// the strategy retrieves on, and the fresh task id makes this the task start.
	req := &canonical.Request{
		SessionID: sid,
		TaskID:    taskID,
		Messages:  []canonical.Message{{Role: canonical.RoleUser, Parts: []canonical.Part{{Type: canonical.PartText, Text: in.Intent}}}},
	}

	mask, _ := RoleMaskFrom(r.Context())
	sel, err := s.sel.Select(r.Context(), req, toolsel.Caller{Mask: mask}, in.Strategy)
	if err != nil {
		s.log.Warn("task selection failed", "request_id", RequestIDFrom(r.Context()), "err", err.Error())
		s.writeError(w, http.StatusServiceUnavailable, "retrieval_unavailable", "tool selection failed: "+err.Error())
		return
	}

	tools := make([]taskTool, len(sel.Tools))
	for i, t := range sel.Tools {
		tools[i] = taskTool{Name: t.Name}
	}
	w.Header().Set(telemetry.HdrSessionID, sid)
	w.Header().Set(telemetry.HdrStrategy, sel.Strategy)
	if tid := telemetry.TraceIDFromContext(r.Context()); tid != "" {
		w.Header().Set(telemetry.HdrTraceID, tid)
	}
	writeJSON(w, http.StatusOK, taskResponse{
		SessionID: sid, TaskID: taskID, Strategy: sel.Strategy, Tools: tools,
		Timings: map[string]float64{
			"embed":           sel.Timings.EmbedMS,
			"sql":             sel.Timings.SQLMS,
			"retrieval_total": sel.Timings.TotalMS,
			"gateway_total":   float64(time.Since(start).Microseconds()) / 1000.0,
		},
	})
}
