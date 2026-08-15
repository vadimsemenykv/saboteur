package rules_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/rules"
)

func bodyRule(id string, prio int, body *config.BodyMatch) rules.Rule {
	return rules.Rule{
		ID: id, Enabled: true, Priority: prio, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{Path: "/api/payment", Methods: []string{"POST"}, Body: body},
		Fault: config.FaultConfig{Type: "error", StatusCode: 503},
	}
}

func post(body, contentType string) *http.Request {
	req := httptest.NewRequest("POST", "/api/payment", strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return req
}

func storeWith(t *testing.T, opts []rules.Option, rs ...rules.Rule) *rules.Store {
	t.Helper()
	s := rules.New(opts...)
	for _, r := range rs {
		if err := s.Add(r); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func matches(s *rules.Store, req *http.Request) string {
	r, ok := rules.Evaluate(s, req)
	if !ok {
		return ""
	}
	return r.ID
}

func jsonEq(path, equals string) *config.BodyMatch {
	return &config.BodyMatch{JSON: &config.JSONMatch{Path: path, Equals: config.ScalarText(equals)}}
}

func TestBody_Conditions(t *testing.T) {
	const cardJSON = `{"payment":{"method":"card","amount":42,"saved":true},"items":[{"id":"sku-1"},{"id":"sku-2"}],"ref":"card_123"}`
	cases := []struct {
		name  string
		match *config.BodyMatch
		body  string
		ct    string
		want  bool
	}{
		{"contains, any content type", &config.BodyMatch{Contains: "card"}, "pay by card please", "text/plain", true},
		{"contains miss", &config.BodyMatch{Contains: "card"}, "pay by cash", "text/plain", false},
		{"regex", &config.BodyMatch{Regex: `card_[0-9]+`}, cardJSON, "application/json", true},
		{"regex miss", &config.BodyMatch{Regex: `card_[0-9]+`}, `{"ref":"card_x"}`, "application/json", false},
		{"json string", jsonEq("$.payment.method", "card"), cardJSON, "application/json", true},
		{"json string miss", jsonEq("$.payment.method", "cash"), cardJSON, "application/json", false},
		{"json number as string", jsonEq("$.payment.amount", "42"), cardJSON, "application/json", true},
		{"json bool as string", jsonEq("$.payment.saved", "true"), cardJSON, "application/json", true},
		{"json array index 0", jsonEq("$.items[0].id", "sku-1"), cardJSON, "application/json", true},
		{"json array index 1", jsonEq("$.items[1].id", "sku-2"), cardJSON, "application/json", true},
		{"json index out of range", jsonEq("$.items[2].id", "sku-3"), cardJSON, "application/json", false},
		{"json object is not a scalar", jsonEq("$.payment", "card"), cardJSON, "application/json", false},
		{"json missing path", jsonEq("$.payment.currency", "EUR"), cardJSON, "application/json", false},
		{"json invalid body", jsonEq("$.payment.method", "card"), `{"payment":{"method":"card"`, "application/json", false},
		{"json trailing garbage", jsonEq("$.a", "1"), `{"a":1} {"a":1}`, "application/json", false},
		{"json +json content type", jsonEq("$.a", "1"), `{"a":1}`, "application/vnd.api+json; charset=utf-8", true},
		{"json without content type", jsonEq("$.a", "1"), `{"a":1}`, "", true},
		{"json only for JSON bodies", jsonEq("$.a", "1"), `{"a":1}`, "text/plain", false},
		{"all conditions must hold", &config.BodyMatch{Contains: "card", JSON: &config.JSONMatch{Path: "$.payment.method", Equals: "cash"}}, cardJSON, "application/json", false},
		{"all conditions hold", &config.BodyMatch{Contains: "card", Regex: `sku-\d`, JSON: &config.JSONMatch{Path: "$.payment.method", Equals: "card"}}, cardJSON, "application/json", true},
		{"empty body vs contains", &config.BodyMatch{Contains: "card"}, "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := storeWith(t, nil, bodyRule("r", 1, tc.match))
			got := matches(s, post(tc.body, tc.ct)) == "r"
			if got != tc.want {
				t.Errorf("want match=%v, got %v", tc.want, got)
			}
		})
	}
}

func TestBody_RestoredForUpstream(t *testing.T) {
	big := strings.Repeat("x", 100) + "card" + strings.Repeat("y", 100)
	for _, tc := range []struct {
		name, body string
		limit      int64
	}{
		{"match", `{"payment":{"method":"card"}}`, 0},
		{"no match", `{"payment":{"method":"cash"}}`, 0},
		{"over limit, chunked", big, 64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := storeWith(t, []rules.Option{rules.WithMaxMatchBodyBytes(tc.limit)},
				bodyRule("r", 1, &config.BodyMatch{Contains: "card"}))
			req := post(tc.body, "application/json")
			req.ContentLength = -1 // force reading even when over the limit
			matches(s, req)
			got, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.body {
				t.Errorf("body changed:\nwant %q\ngot  %q", tc.body, got)
			}
		})
	}
}

func TestBody_Limit(t *testing.T) {
	const limit = 32
	s := storeWith(t, []rules.Option{rules.WithMaxMatchBodyBytes(limit)},
		bodyRule("r", 1, &config.BodyMatch{Contains: "card"}))

	atLimit := "card" + strings.Repeat(".", limit-4)
	if got := matches(s, post(atLimit, "")); got != "r" {
		t.Errorf("body of exactly %d bytes must be matched", limit)
	}
	over := atLimit + "."
	if got := matches(s, post(over, "")); got != "" {
		t.Errorf("body over the limit must not match, got %q", got)
	}
	chunked := post(over, "")
	chunked.ContentLength = -1
	if got := matches(s, chunked); got != "" {
		t.Errorf("chunked body over the limit must not match, got %q", got)
	}
}

// countingReader counts Read calls.
type countingReader struct {
	r     io.Reader
	reads int
}

func (c *countingReader) Read(p []byte) (int, error) { c.reads++; return c.r.Read(p) }
func (c *countingReader) Close() error               { return nil }

func TestBody_KnownLengthOverLimitIsNotRead(t *testing.T) {
	s := storeWith(t, []rules.Option{rules.WithMaxMatchBodyBytes(8)},
		bodyRule("r", 1, &config.BodyMatch{Contains: "card"}))
	cr := &countingReader{r: strings.NewReader("card card card")}
	req := post("", "")
	req.Body, req.ContentLength = cr, 14
	if matches(s, req) != "" || cr.reads != 0 {
		t.Errorf("Content-Length over the limit: want no match and no read, got reads=%d", cr.reads)
	}
}

func TestBody_ReadOnlyAfterCheapChecksAndOnlyForBodyRules(t *testing.T) {
	noBody := bodyRule("plain", 1, nil)
	noBody.Match.Path = "/elsewhere"
	withBody := bodyRule("body", 2, &config.BodyMatch{Contains: "card"})
	withBody.Match.Headers = map[string]string{"X-Region": "EU"}
	s := storeWith(t, nil, noBody, withBody)

	// Header check fails -> body must not be read.
	cr := &countingReader{r: strings.NewReader("card")}
	req := post("", "")
	req.Body = cr
	matches(s, req)
	if cr.reads != 0 {
		t.Errorf("body read %d times although cheap checks failed", cr.reads)
	}

	// No body rules at all -> body never read.
	s2 := storeWith(t, nil, bodyRule("only-plain", 1, nil))
	cr2 := &countingReader{r: strings.NewReader("card")}
	req2 := post("", "")
	req2.Body = cr2
	if matches(s2, req2) != "only-plain" || cr2.reads != 0 {
		t.Errorf("rules without body must not read it, reads=%d", cr2.reads)
	}
}

func TestBody_ReadOncePerRequest(t *testing.T) {
	s := storeWith(t, nil,
		bodyRule("a", 1, &config.BodyMatch{Contains: "nope"}),
		bodyRule("b", 2, &config.BodyMatch{Regex: "nope"}),
		bodyRule("c", 3, &config.BodyMatch{Contains: "card"}),
	)
	cr := &countingReader{r: strings.NewReader("card")}
	req := post("", "")
	req.Body = cr
	if got := matches(s, req); got != "c" {
		t.Fatalf("want c, got %q", got)
	}
	reads := cr.reads
	got, _ := io.ReadAll(req.Body)
	if string(got) != "card" {
		t.Errorf("body not restored: %q", got)
	}
	if reads > 2 { // one read for data, one for EOF
		t.Errorf("body read %d times for three body rules", reads)
	}
}

func gz(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write([]byte(s))
	zw.Close()
	return buf.Bytes()
}

func TestBody_GzipDecodedForMatchingOriginalForUpstream(t *testing.T) {
	plain := `{"payment":{"method":"card"}}`
	compressed := gz(t, plain)
	s := storeWith(t, nil, bodyRule("r", 1, jsonEq("$.payment.method", "card")))

	req := httptest.NewRequest("POST", "/api/payment", bytes.NewReader(compressed))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	if got := matches(s, req); got != "r" {
		t.Fatalf("gzip body must be decoded for matching, got %q", got)
	}
	got, _ := io.ReadAll(req.Body)
	if !bytes.Equal(got, compressed) {
		t.Error("upstream must receive the original compressed bytes")
	}
}

func TestBody_GzipLimitAppliesToDecodedSizeAndBrokenGzip(t *testing.T) {
	s := storeWith(t, []rules.Option{rules.WithMaxMatchBodyBytes(64)},
		bodyRule("r", 1, &config.BodyMatch{Contains: "card"}))

	bomb := gz(t, "card"+strings.Repeat("0", 10000)) // small compressed, large decoded
	req := httptest.NewRequest("POST", "/api/payment", bytes.NewReader(bomb))
	req.Header.Set("Content-Encoding", "gzip")
	if matches(s, req) != "" {
		t.Error("decoded body over the limit must not match")
	}

	broken := httptest.NewRequest("POST", "/api/payment", strings.NewReader("card, not gzip"))
	broken.Header.Set("Content-Encoding", "gzip")
	if matches(s, broken) != "" {
		t.Error("invalid gzip must not match")
	}
	if got, _ := io.ReadAll(broken.Body); string(got) != "card, not gzip" {
		t.Errorf("invalid gzip body must still reach upstream unchanged, got %q", got)
	}
}

func TestBody_FallsThroughToNextRule(t *testing.T) {
	s := storeWith(t, nil,
		bodyRule("card-only", 1, jsonEq("$.payment.method", "card")),
		bodyRule("everything", 2, nil),
	)
	if got := matches(s, post(`{"payment":{"method":"cash"}}`, "application/json")); got != "everything" {
		t.Errorf("want fallthrough to everything, got %q", got)
	}
	if got := matches(s, post(`{"payment":{"method":"card"}}`, "application/json")); got != "card-only" {
		t.Errorf("want card-only, got %q", got)
	}
}

func TestBody_InvalidRegexRejectedByStore(t *testing.T) {
	s := rules.New()
	if err := s.Add(bodyRule("r", 1, &config.BodyMatch{Regex: "card_[0-9"})); err == nil {
		t.Error("Add must reject an invalid body regex")
	}
	s.Add(bodyRule("ok", 1, nil))
	if err := s.Update(bodyRule("ok", 1, jsonEq("payment", "x"))); err == nil {
		t.Error("Update must reject an invalid json path")
	}
}

func TestMatch_ExportedIncludesBody(t *testing.T) {
	r := bodyRule("r", 1, &config.BodyMatch{Contains: "card"})
	req := post("card", "")
	if !rules.Match(r, req) {
		t.Error("Match must check the body")
	}
	if got, _ := io.ReadAll(req.Body); string(got) != "card" {
		t.Errorf("Match must restore the body, got %q", got)
	}
	if rules.Match(r, post("cash", "")) {
		t.Error("Match must fail on body mismatch")
	}
}
