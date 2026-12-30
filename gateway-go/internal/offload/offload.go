package offload

import (
	"context"
	"encoding/json"

	"go.opentelemetry.io/otel/attribute"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
)

// RefStore is the subset of the session store the offloader needs: store the raw
// bytes under their content id, namespaced by session. Defined where consumed.
type RefStore interface {
	PutRef(ctx context.Context, sessionID, id string, content []byte, ctype string) error
}

// Offloader replaces oversized tool_result content with a ref projection.
type Offloader struct {
	store        RefStore
	threshold    int // FLUX_OFFLOAD_THRESHOLD_BYTES
	previewChars int
	previewKeys  int
}

// New builds an offloader. A threshold <= 0 disables offloading (Apply is a
// no-op), which is how the chat path turns it off.
func New(store RefStore, threshold, previewChars, previewKeys int) *Offloader {
	if previewChars <= 0 {
		previewChars = 200
	}
	if previewKeys <= 0 {
		previewKeys = 12
	}
	return &Offloader{store: store, threshold: threshold, previewChars: previewChars, previewKeys: previewKeys}
}

// Result reports what Apply changed (for the span and X-Flux-Offloaded-Bytes).
type Result struct {
	BytesOffloaded int // total original tool-output bytes replaced by refs
	RefsCreated    int
}

// Enabled reports whether offloading is on (threshold > 0), so the chat path
// knows whether to inject flux_deref.
func (o *Offloader) Enabled() bool { return o != nil && o.threshold > 0 }

// Apply rewrites every tool_result over the threshold in req into a ref
// projection, storing the raw bytes in the session's ref namespace. It mutates
// the given request's tool results in place (the request is the gateway's own
// decoded copy). Idempotent: re-applying to an already-projected result is a
// no-op because a projection is below the threshold.
func (o *Offloader) Apply(ctx context.Context, req *canonical.Request) (Result, error) {
	var res Result
	if !o.Enabled() {
		return res, nil
	}
	ctx, span := telemetry.Tracer().Start(ctx, "offload.apply")
	defer span.End()

	for mi := range req.Messages {
		for pi := range req.Messages[mi].Parts {
			p := &req.Messages[mi].Parts[pi]
			if p.Type != canonical.PartToolResult || p.ToolResult == nil {
				continue
			}
			if p.ToolResult.RefID != "" {
				continue // already a projection — re-applying is a no-op (idempotent)
			}
			content := []byte(p.ToolResult.Content)
			if len(content) <= o.threshold {
				continue
			}
			id, kind, projection := Project(content, o.previewChars, o.previewKeys)
			if err := o.store.PutRef(ctx, req.SessionID, id, content, string(kind)); err != nil {
				span.SetAttributes(attribute.String("flux.offload_error", "putref"))
				return res, err
			}
			p.ToolResult.RefID = id
			p.ToolResult.Content = projection
			res.BytesOffloaded += len(content)
			res.RefsCreated++
		}
	}
	span.SetAttributes(
		attribute.Int("flux.refs_created", res.RefsCreated),
		attribute.Int("flux.bytes_offloaded", res.BytesOffloaded),
	)
	return res, nil
}

// DerefToolName is the gateway tool the model calls to read a ref.
const DerefToolName = "flux_deref"

// DerefTool is the flux_deref schema (docs/05 §5.4). It is a flux tool so the
// toolsel policy always keeps it. Added to the tool set whenever offloading is
// on (docs/03 §3.7).
func DerefTool() canonical.Tool {
	return canonical.Tool{
		Name:        DerefToolName,
		Description: "Read the full content behind a ref:// pointer returned in a tool result. Optionally extract a JSON path (.key, [i], chained) and cap the output length.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"ref":{"type":"string"},"path":{"type":"string"},"max_chars":{"type":"integer"}},"required":["ref"]}`),
		Source:      "flux",
	}
}
