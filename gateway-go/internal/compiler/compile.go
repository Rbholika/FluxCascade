package compiler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"sort"
	"strings"

	"go.opentelemetry.io/otel/attribute"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
)

// Placement says where volatile values pulled out of the system prompt go.
type Placement string

const (
	// PlaceSystemSuffix appends them after the static system (still in system,
	// but after the cacheable prefix). Default.
	PlaceSystemSuffix Placement = "system_suffix"
	// PlaceUserTurn appends them to the latest user message instead, keeping the
	// whole system prompt static.
	PlaceUserTurn Placement = "user_turn"
)

// Compiler produces a byte-stable prefix. Volatile values (timestamps, UUIDs)
// are moved out of the cacheable region so only the tail of the prompt changes
// turn to turn. The patterns are config, not hard-coded claims about formats.
type Compiler struct {
	volatile  *regexp.Regexp
	placement Placement
}

// DefaultVolatile matches ISO-8601 timestamps and UUIDs — the common volatile
// values an agent harness injects into a system prompt.
func DefaultVolatile() *regexp.Regexp {
	return regexp.MustCompile(strings.Join([]string{
		`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})?`,         // ISO-8601
		`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`, // UUID
	}, "|"))
}

// New builds a compiler. A nil pattern uses DefaultVolatile; an empty placement
// uses PlaceSystemSuffix.
func New(volatile *regexp.Regexp, placement Placement) *Compiler {
	if volatile == nil {
		volatile = DefaultVolatile()
	}
	if placement == "" {
		placement = PlaceSystemSuffix
	}
	return &Compiler{volatile: volatile, placement: placement}
}

// PrefixInfo is the compiled prefix fingerprint. Hash is the full hex SHA-256 of
// the canonical tools + static system; Bytes is their length.
type PrefixInfo struct {
	Hash  string
	Bytes int
}

// Short returns the first 12 hex chars for the X-Flux-Prefix-Hash header.
func (p PrefixInfo) Short() string {
	if len(p.Hash) < 12 {
		return p.Hash
	}
	return p.Hash[:12]
}

// Compile returns a copy of req with tools sorted by name and their schemas
// canonicalized, volatile values moved out of the system prompt, and the prefix
// fingerprint. History (messages) is left untouched except for the optional
// dynamic suffix when placement is PlaceUserTurn. The input req is not mutated.
func (c *Compiler) Compile(ctx context.Context, req *canonical.Request) (*canonical.Request, PrefixInfo, error) {
	_, span := telemetry.Tracer().Start(ctx, "compiler.compile")
	defer span.End()

	out := req.Clone()

	// 1. Tools: sort by name, canonicalize each schema so equal schemas → equal
	// bytes regardless of key order.
	sort.Slice(out.Tools, func(i, j int) bool { return out.Tools[i].Name < out.Tools[j].Name })
	for i := range out.Tools {
		cs, err := Canonicalize(out.Tools[i].InputSchema)
		if err != nil {
			span.SetAttributes(attribute.String("flux.compile_error", "schema"))
			return nil, PrefixInfo{}, err
		}
		out.Tools[i].InputSchema = cs
	}

	// 2. System: split static vs volatile. The static part is cacheable; the
	// volatile values are reattached after it (or on the latest user turn), so
	// they still reach the model but never sit inside the cached prefix.
	staticSystem, dynamic := c.splitVolatile(out.System)
	switch c.placement {
	case PlaceUserTurn:
		out.System = staticSystem
		if dynamic != "" {
			out.Messages = appendToLatestUser(out.Messages, dynamic)
		}
	default: // PlaceSystemSuffix
		if dynamic != "" {
			out.System = staticSystem + "\n" + dynamic
		} else {
			out.System = staticSystem
		}
	}

	// 3. Fingerprint over canonical tools + static system (the exact cacheable
	// prefix region, in the provider's tools→system order, V9).
	h := sha256.New()
	for _, t := range out.Tools {
		h.Write([]byte(t.Name))
		h.Write([]byte{0})
		h.Write([]byte(t.Description))
		h.Write([]byte{0})
		h.Write(t.InputSchema)
		h.Write([]byte{0})
	}
	h.Write([]byte(staticSystem))
	sum := h.Sum(nil)

	// Bytes: the size of the prefix region we hashed (tools serialized + static
	// system), for the span and bench (cache-eligibility reasoning).
	nbytes := len(staticSystem)
	for _, t := range out.Tools {
		nbytes += len(t.Name) + len(t.Description) + len(t.InputSchema) + 3
	}
	info := PrefixInfo{Hash: hex.EncodeToString(sum), Bytes: nbytes}
	span.SetAttributes(
		attribute.String("flux.prefix_hash", info.Short()),
		attribute.Int("flux.prefix_bytes", info.Bytes),
		attribute.Int("flux.tools", len(out.Tools)),
	)
	return out, info, nil
}

// splitVolatile returns the system with volatile values removed (static) and the
// removed values joined (dynamic, in order). Removing a value can leave double
// spaces; we collapse runs of spaces and trim so the static part is stable.
func (c *Compiler) splitVolatile(system string) (static, dynamic string) {
	if system == "" {
		return "", ""
	}
	var found []string
	static = c.volatile.ReplaceAllStringFunc(system, func(m string) string {
		found = append(found, m)
		return ""
	})
	// Normalize whitespace left by the removals so the static bytes don't depend
	// on where the volatile value sat.
	static = strings.TrimRight(collapseSpaces(static), " \t")
	return static, strings.Join(found, " ")
}

var multiSpace = regexp.MustCompile(`[ \t]{2,}`)

func collapseSpaces(s string) string { return multiSpace.ReplaceAllString(s, " ") }

// appendToLatestUser appends text to the most recent user message's text (adds
// one if there is none), so a dynamic value placed on the turn still reaches the
// model.
func appendToLatestUser(msgs []canonical.Message, text string) []canonical.Message {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == canonical.RoleUser {
			msgs[i].Parts = append(msgs[i].Parts, canonical.Part{Type: canonical.PartText, Text: "\n" + text})
			return msgs
		}
	}
	return append(msgs, canonical.Message{
		Role:  canonical.RoleUser,
		Parts: []canonical.Part{{Type: canonical.PartText, Text: text}},
	})
}
