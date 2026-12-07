package rules_test

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/rules"
)

// noBodyStore has n enabled rules without match.body, none of which match /api/orders.
func noBodyStore(n int) *rules.Store {
	s := rules.New()
	for i := 0; i < n; i++ {
		s.Add(rules.Rule{
			ID: fmt.Sprintf("r%02d", i), Enabled: true, Priority: i, Percentage: 100,
			Match: config.MatchConfig{PathPrefix: fmt.Sprintf("/api/svc%02d", i), Methods: []string{"POST"},
				Headers: map[string]string{"X-Region": "EU"}},
			Fault: config.FaultConfig{Type: "error", StatusCode: 503},
		})
	}
	return s
}

// BenchmarkEvaluate_NoBodyRules measures rule evaluation when no rule uses match.body,
// the common case that body matching must not slow down.
func BenchmarkEvaluate_NoBodyRules(b *testing.B) {
	s := noBodyStore(20)
	body := strings.Repeat("x", 4096)
	b.ReportAllocs()
	for b.Loop() {
		req := httptest.NewRequest("POST", "/api/orders", strings.NewReader(body))
		req.Header.Set("X-Region", "EU")
		if _, ok := rules.Evaluate(s, req); ok {
			b.Fatal("no rule should match")
		}
	}
}

// BenchmarkEvaluate_NoBodyRules_Match measures the case where the last rule matches.
func BenchmarkEvaluate_NoBodyRules_Match(b *testing.B) {
	s := noBodyStore(20)
	b.ReportAllocs()
	for b.Loop() {
		req := httptest.NewRequest("POST", "/api/svc19/pay", nil)
		req.Header.Set("X-Region", "EU")
		if _, ok := rules.Evaluate(s, req); !ok {
			b.Fatal("last rule should match")
		}
	}
}
