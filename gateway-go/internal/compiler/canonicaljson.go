// Package compiler builds the stable, cacheable prefix of a request (D1, D15).
//
// Why this exists (VERIFY V9, Anthropic prompt caching,
// https://docs.claude.com/en/docs/build-with-claude/prompt-caching):
// "Cache prefixes are created in the following order: tools, system, then
// messages", and a cache hit "requires 100% identical prompt segments" up to the
// cached block — any byte change in tools or system invalidates the cache (a tool
// definition change invalidates the whole cache). So two semantically-equal
// requests must produce byte-identical tool+system bytes, or the provider's
// prefix cache silently misses. The minimum cacheable prefix is model-dependent
// (e.g. 1,024 tokens for Opus 4.8, other values for other models), so it lives in
// bench config (STEP-15/16), never in this compile logic.
package compiler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
)

// Canonicalize re-serializes a JSON value with object keys sorted and no
// insignificant whitespace, so two schemas that differ only in key order or
// spacing produce identical bytes. Numbers are preserved exactly as written
// (json.Number), because re-formatting 1.0 → 1 or 1e3 → 1000 would itself change
// the bytes and break caching. A nil/empty input is returned unchanged.
func Canonicalize(raw json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return raw, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("canonicalize: %w", err)
	}
	var buf bytes.Buffer
	if err := writeCanonical(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeCanonical(buf *bytes.Buffer, v any) error {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeString(buf, k); err != nil {
				return err
			}
			buf.WriteByte(':')
			if err := writeCanonical(buf, t[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case []any:
		buf.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonical(buf, e); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case json.Number:
		buf.WriteString(t.String()) // exact digits as written
	case string:
		return writeString(buf, t)
	case bool:
		if t {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case nil:
		buf.WriteString("null")
	default:
		return fmt.Errorf("canonicalize: unexpected JSON type %T", v)
	}
	return nil
}

// writeString emits a JSON-escaped string via the standard encoder (correct
// escaping of quotes, control chars and unicode).
func writeString(buf *bytes.Buffer, s string) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	buf.Write(b)
	return nil
}
