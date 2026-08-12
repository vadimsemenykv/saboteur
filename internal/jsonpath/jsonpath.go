// Package jsonpath implements the small JSONPath subset used by body matching:
// "$", "$.a.b" and "$.items[0].id". Filters, wildcards, slices and quoted keys are not
// supported.
package jsonpath

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type segment struct {
	key     string
	index   int
	isIndex bool
}

// Path is a parsed JSONPath.
type Path struct {
	raw  string
	segs []segment
}

// String returns the path as written.
func (p Path) String() string { return p.raw }

// Parse parses a path such as "$.payment.method" or "$.items[0].id".
func Parse(s string) (Path, error) {
	if !strings.HasPrefix(s, "$") {
		return Path{}, fmt.Errorf("json path %q must start with $", s)
	}
	p := Path{raw: s}
	rest := s[1:]
	for len(rest) > 0 {
		switch rest[0] {
		case '.':
			rest = rest[1:]
			end := strings.IndexAny(rest, ".[")
			if end < 0 {
				end = len(rest)
			}
			key := rest[:end]
			if key == "" {
				return Path{}, fmt.Errorf("json path %q: empty key", s)
			}
			if strings.ContainsAny(key, "]*'\"?()@ ") {
				return Path{}, fmt.Errorf("json path %q: unsupported key %q", s, key)
			}
			p.segs = append(p.segs, segment{key: key})
			rest = rest[end:]
		case '[':
			end := strings.IndexByte(rest, ']')
			if end < 0 {
				return Path{}, fmt.Errorf("json path %q: missing ]", s)
			}
			n, err := strconv.Atoi(rest[1:end])
			if err != nil || n < 0 || strings.HasPrefix(rest[1:end], "+") {
				return Path{}, fmt.Errorf("json path %q: index %q must be a non-negative integer", s, rest[1:end])
			}
			p.segs = append(p.segs, segment{index: n, isIndex: true})
			rest = rest[end+1:]
		default:
			return Path{}, fmt.Errorf("json path %q: unexpected %q", s, rest[0])
		}
	}
	return p, nil
}

// Lookup returns the value at p in doc, a value decoded by encoding/json (use
// json.Decoder.UseNumber so numbers keep their text).
func (p Path) Lookup(doc any) (any, bool) {
	cur := doc
	for _, s := range p.segs {
		if s.isIndex {
			arr, ok := cur.([]any)
			if !ok || s.index >= len(arr) {
				return nil, false
			}
			cur = arr[s.index]
			continue
		}
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = obj[s.key]; !ok {
			return nil, false
		}
	}
	return cur, true
}

// ScalarString returns a JSON scalar as a string: strings as is, numbers as written,
// true/false and null. Objects and arrays are not scalars.
func ScalarString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case json.Number:
		return x.String(), true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(x), true
	case nil:
		return "null", true
	default:
		return "", false
	}
}
