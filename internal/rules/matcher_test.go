package rules_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/rules"
)

func newReq(method, rawURL string, headers map[string]string) *http.Request {
	u, _ := url.Parse(rawURL)
	req := &http.Request{
		Method: method,
		URL:    u,
		Header: make(http.Header),
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return req
}

func ruleWith(m config.MatchConfig) rules.Rule {
	return rules.Rule{
		ID:         "test",
		Enabled:    true,
		Priority:   1,
		Source:     rules.SourceRuntime,
		Percentage: 100,
		Match:      m,
	}
}

func TestMatchExactPath(t *testing.T) {
	r := ruleWith(config.MatchConfig{Path: "/api/pay"})
	if !rules.Match(r, newReq("GET", "http://h/api/pay", nil)) {
		t.Error("should match exact path")
	}
	if rules.Match(r, newReq("GET", "http://h/api/payment", nil)) {
		t.Error("should not match different path")
	}
}

func TestMatchPathPrefix(t *testing.T) {
	r := ruleWith(config.MatchConfig{PathPrefix: "/api/"})
	if !rules.Match(r, newReq("GET", "http://h/api/anything", nil)) {
		t.Error("should match prefix")
	}
	if rules.Match(r, newReq("GET", "http://h/other", nil)) {
		t.Error("should not match non-prefix")
	}
}

func TestMatchPathRegex(t *testing.T) {
	r := ruleWith(config.MatchConfig{PathRegex: `^/api/v[0-9]/`})
	if !rules.Match(r, newReq("GET", "http://h/api/v1/users", nil)) {
		t.Error("should match regex")
	}
	if rules.Match(r, newReq("GET", "http://h/api/vX/users", nil)) {
		t.Error("should not match regex")
	}
}

func TestMatchInvalidRegex(t *testing.T) {
	r := ruleWith(config.MatchConfig{PathRegex: `[invalid`})
	if rules.Match(r, newReq("GET", "http://h/any", nil)) {
		t.Error("invalid regex should not match")
	}
}

func TestMatchMethods(t *testing.T) {
	r := ruleWith(config.MatchConfig{Methods: []string{"POST", "PUT"}})
	if !rules.Match(r, newReq("POST", "http://h/x", nil)) {
		t.Error("POST should match")
	}
	if rules.Match(r, newReq("GET", "http://h/x", nil)) {
		t.Error("GET should not match")
	}
}

func TestMatchHeaders(t *testing.T) {
	r := ruleWith(config.MatchConfig{Headers: map[string]string{"X-Region": "EU"}})
	if !rules.Match(r, newReq("GET", "http://h/x", map[string]string{"X-Region": "EU"})) {
		t.Error("matching header should match")
	}
	if rules.Match(r, newReq("GET", "http://h/x", map[string]string{"X-Region": "US"})) {
		t.Error("wrong header value should not match")
	}
	if rules.Match(r, newReq("GET", "http://h/x", nil)) {
		t.Error("missing header should not match")
	}
}

func TestMatchQueryParams(t *testing.T) {
	r := ruleWith(config.MatchConfig{QueryParams: map[string]string{"version": "2"}})
	if !rules.Match(r, newReq("GET", "http://h/x?version=2", nil)) {
		t.Error("matching query param should match")
	}
	if rules.Match(r, newReq("GET", "http://h/x?version=1", nil)) {
		t.Error("wrong query param value should not match")
	}
	if rules.Match(r, newReq("GET", "http://h/x", nil)) {
		t.Error("missing query param should not match")
	}
}

func TestMatchEmptyMatchAll(t *testing.T) {
	r := ruleWith(config.MatchConfig{})
	if !rules.Match(r, newReq("DELETE", "http://h/anything?foo=bar", nil)) {
		t.Error("empty match config should match all requests")
	}
}

func TestEvaluatePriority(t *testing.T) {
	s := rules.New()
	// Lower priority number wins.
	r1 := rules.Rule{ID: "high", Enabled: true, Priority: 10, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{PathPrefix: "/api"}, Fault: config.FaultConfig{Type: "error"}}
	r2 := rules.Rule{ID: "low", Enabled: true, Priority: 20, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{PathPrefix: "/api"}, Fault: config.FaultConfig{Type: "latency"}}
	s.Add(r2)
	s.Add(r1)

	req := newReq("GET", "http://h/api/test", nil)
	matched, ok := rules.Evaluate(s, req)
	if !ok {
		t.Fatal("expected a match")
	}
	if matched.ID != "high" {
		t.Errorf("expected high-priority rule, got %s", matched.ID)
	}
}

func TestEvaluateDisabled(t *testing.T) {
	s := rules.New()
	r := rules.Rule{ID: "r1", Enabled: false, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{}, Fault: config.FaultConfig{Type: "error"}}
	s.Add(r)

	_, ok := rules.Evaluate(s, newReq("GET", "http://h/x", nil))
	if ok {
		t.Error("disabled rule should not match")
	}
}

func TestEvaluateZeroPercentage(t *testing.T) {
	s := rules.New()
	r := rules.Rule{ID: "r1", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 0,
		Match: config.MatchConfig{}, Fault: config.FaultConfig{Type: "error"}}
	s.Add(r)

	for i := 0; i < 20; i++ {
		if _, ok := rules.Evaluate(s, newReq("GET", "http://h/x", nil)); ok {
			t.Error("0% rule should never fire")
		}
	}
}

func TestEvaluate100Percentage(t *testing.T) {
	s := rules.New()
	r := rules.Rule{ID: "r1", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{}, Fault: config.FaultConfig{Type: "error"}}
	s.Add(r)

	for i := 0; i < 10; i++ {
		if _, ok := rules.Evaluate(s, newReq("GET", "http://h/x", nil)); !ok {
			t.Error("100% rule should always fire")
		}
	}
}
