package jsonpath_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/vadimsemenykv/saboteur/internal/jsonpath"
)

func decode(t *testing.T, s string) any {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader([]byte(s)))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

const doc = `{"payment":{"method":"card","amount":42,"exact":42.50,"captured":true,"note":null},
 "items":[{"id":"a1","tags":["x","y"]},{"id":"b2"}],"matrix":[[1,2],[3,4]]}`

func TestLookup(t *testing.T) {
	v := decode(t, doc)
	cases := map[string]string{
		"$.payment.method":   "card",
		"$.payment.amount":   "42",
		"$.payment.exact":    "42.50",
		"$.payment.captured": "true",
		"$.payment.note":     "null",
		"$.items[0].id":      "a1",
		"$.items[1].id":      "b2",
		"$.items[0].tags[1]": "y",
		"$.matrix[1][0]":     "3",
	}
	for path, want := range cases {
		p, err := jsonpath.Parse(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		got, ok := p.Lookup(v)
		if !ok {
			t.Errorf("%s: not found", path)
			continue
		}
		s, ok := jsonpath.ScalarString(got)
		if !ok || s != want {
			t.Errorf("%s: want %q, got %q (scalar=%v)", path, want, s, ok)
		}
	}
}

func TestLookup_Missing(t *testing.T) {
	v := decode(t, doc)
	for _, path := range []string{
		"$.payment.currency", "$.items[2].id", "$.items.id", "$.payment[0]", "$.payment.method.x", "$.nope",
	} {
		p, err := jsonpath.Parse(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if got, ok := p.Lookup(v); ok {
			t.Errorf("%s: want missing, got %v", path, got)
		}
	}
}

func TestRootAndNonScalars(t *testing.T) {
	p, _ := jsonpath.Parse("$")
	got, ok := p.Lookup(decode(t, `"card"`))
	if s, _ := jsonpath.ScalarString(got); !ok || s != "card" {
		t.Errorf("$ on scalar doc: %v %v", got, ok)
	}
	obj, _ := p.Lookup(decode(t, `{"a":1}`))
	if _, ok := jsonpath.ScalarString(obj); ok {
		t.Error("object must not be a scalar")
	}
	arr, _ := p.Lookup(decode(t, `[1]`))
	if _, ok := jsonpath.ScalarString(arr); ok {
		t.Error("array must not be a scalar")
	}
}

func TestParse_Invalid(t *testing.T) {
	for _, path := range []string{
		"", "payment.method", "$.", "$..a", "$.a[", "$.a[-1]", "$.a[x]", "$.a[*]", "$[?(@.a)]",
		"$.a.*", "$['a']", "$ .a", "$a",
	} {
		if _, err := jsonpath.Parse(path); err == nil {
			t.Errorf("%q: want parse error", path)
		}
	}
}

func TestString(t *testing.T) {
	p, _ := jsonpath.Parse("$.items[0].id")
	if p.String() != "$.items[0].id" {
		t.Errorf("String: %s", p)
	}
}
