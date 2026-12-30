// Package deref resolves ref:// pointers the model asks to read, in a bounded
// loop run by the gateway (D12, docs/03 §3.10). The client never sees refs; the
// gateway resolves flux_deref calls itself, within the caller's session only,
// with a hard hop cap so an infra layer never loops on someone else's budget.
package deref

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Extract applies a small JSONPath subset to content and returns the selected
// value as a string, capped at maxChars (<=0 means no cap). The supported syntax
// is `.key` and `[i]`, chained (e.g. `.items[0].name`); a leading dot is
// optional. An empty path returns the whole content. For non-JSON content any
// non-empty path is an error (there is nothing to index).
func Extract(content []byte, ctype, path string, maxChars int) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return cap(string(content), maxChars), nil
	}
	if ctype != "json" {
		return "", fmt.Errorf("path %q given but content is not json", path)
	}
	var v any
	if err := json.Unmarshal(content, &v); err != nil {
		return "", fmt.Errorf("deref: content is not valid json: %w", err)
	}
	steps, err := parsePath(path)
	if err != nil {
		return "", err
	}
	for _, s := range steps {
		v, err = s.apply(v)
		if err != nil {
			return "", err
		}
	}
	// A string result is returned raw; anything else is re-serialized compactly.
	if s, ok := v.(string); ok {
		return cap(s, maxChars), nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return cap(string(b), maxChars), nil
}

type step struct {
	key   string // for .key
	index int    // for [i]
	isKey bool
}

func (s step) apply(v any) (any, error) {
	if s.isKey {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("deref: .%s on non-object", s.key)
		}
		got, ok := m[s.key]
		if !ok {
			return nil, fmt.Errorf("deref: key %q not found", s.key)
		}
		return got, nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("deref: [%d] on non-array", s.index)
	}
	if s.index < 0 || s.index >= len(arr) {
		return nil, fmt.Errorf("deref: index %d out of range (len %d)", s.index, len(arr))
	}
	return arr[s.index], nil
}

// parsePath tokenizes a path of chained `.key` and `[i]` steps.
func parsePath(path string) ([]step, error) {
	var steps []step
	i := 0
	for i < len(path) {
		switch path[i] {
		case '.':
			i++
			start := i
			for i < len(path) && path[i] != '.' && path[i] != '[' {
				i++
			}
			if start == i {
				return nil, fmt.Errorf("deref: empty key in path")
			}
			steps = append(steps, step{key: path[start:i], isKey: true})
		case '[':
			j := strings.IndexByte(path[i:], ']')
			if j < 0 {
				return nil, fmt.Errorf("deref: unclosed '[' in path")
			}
			idx, err := strconv.Atoi(path[i+1 : i+j])
			if err != nil {
				return nil, fmt.Errorf("deref: non-integer index in path: %w", err)
			}
			steps = append(steps, step{index: idx})
			i += j + 1
		default:
			// Allow a bare leading key (no dot), e.g. "items[0]".
			start := i
			for i < len(path) && path[i] != '.' && path[i] != '[' {
				i++
			}
			steps = append(steps, step{key: path[start:i], isKey: true})
		}
	}
	return steps, nil
}

func cap(s string, maxChars int) string {
	if maxChars <= 0 || len(s) <= maxChars {
		return s
	}
	return s[:maxChars]
}
