// Package offload replaces large tool outputs with small content-addressed
// pointers (D12, docs/03 §3.9). The model reads exactly what it needs via
// flux_deref. Content addressing is the key idea: the same bytes always hash to
// the same ref and the same projection bytes, so an agent that resends a big
// output every turn produces an identical prefix (caching stays intact) and
// storage dedupes.
package offload

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Kind is the detected content type recorded in the projection and the ref.
type Kind string

const (
	KindJSON Kind = "json"
	KindText Kind = "text"
)

// RefID is the ref's content hash: the first 16 hex chars of SHA-256(content).
// 16 hex = 64 bits, enough to avoid collision at this scale and with no
// enumeration value (T2).
func RefID(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])[:16]
}

// detect classifies content as json (valid JSON whose first non-space byte is {
// or [) or text.
func detect(content []byte) Kind {
	t := bytes.TrimSpace(content)
	if len(t) > 0 && (t[0] == '{' || t[0] == '[') && json.Valid(t) {
		return KindJSON
	}
	return KindText
}

// Project builds the (id, kind, projection) for a tool output. The projection is
// deterministic for a given content (sorted JSON keys, fixed layout), so equal
// content yields byte-identical projections — the property content-addressing
// depends on. previewChars caps the text preview; previewKeys caps JSON keys.
func Project(content []byte, previewChars, previewKeys int) (id string, kind Kind, projection string) {
	id = RefID(content)
	kind = detect(content)
	preview := buildPreview(content, kind, previewChars, previewKeys)
	var b strings.Builder
	fmt.Fprintf(&b, "ref://%s\n", id)
	fmt.Fprintf(&b, "%d bytes, %s\n", len(content), kind)
	fmt.Fprintf(&b, "preview: %s\n", preview)
	b.WriteString("call flux_deref(ref, path?, max_chars?) to read more")
	return id, kind, b.String()
}

func buildPreview(content []byte, kind Kind, previewChars, previewKeys int) string {
	if kind == KindText {
		return truncate(strings.TrimSpace(string(content)), previewChars)
	}
	// JSON: describe shape, not values (values can be huge or injected — T3).
	var v any
	if err := json.Unmarshal(content, &v); err != nil {
		return truncate(string(content), previewChars)
	}
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys) // deterministic preview
		parts := make([]string, 0, len(keys))
		for i, k := range keys {
			if i >= previewKeys {
				parts = append(parts, fmt.Sprintf("…(+%d more keys)", len(keys)-previewKeys))
				break
			}
			parts = append(parts, k+": "+describe(t[k]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case []any:
		return "array[" + strconv.Itoa(len(t)) + "]"
	default:
		return describe(v)
	}
}

// describe names a JSON value's type (and length for arrays), never its content.
func describe(v any) string {
	switch t := v.(type) {
	case map[string]any:
		return "object"
	case []any:
		return "array[" + strconv.Itoa(len(t)) + "]"
	case string:
		return "string"
	case float64, json.Number:
		return "number"
	case bool:
		return "bool"
	case nil:
		return "null"
	default:
		return "value"
	}
}

func truncate(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
