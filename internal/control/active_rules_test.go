package control_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/control"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

func newMetricsTestServer(t *testing.T) (*httptest.Server, *rules.Store, *metrics.Metrics) {
	t.Helper()
	store := rules.New()
	met := metrics.New(prometheus.NewRegistry())
	srv := httptest.NewServer(control.NewRouter(&config.Config{}, store, traffic.New(10), traffic.NewBroadcaster(), met))
	t.Cleanup(srv.Close)
	return srv, store, met
}

func send(t *testing.T, method, url string, body any) *http.Response {
	t.Helper()
	var req *http.Request
	var err error
	if body != nil {
		req, err = http.NewRequest(method, url, jsonBody(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req, err = http.NewRequest(method, url, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func activeRules(met *metrics.Metrics) float64 { return testutil.ToFloat64(met.ActiveRules) }

func TestRulesActive_UpdatedByAPI(t *testing.T) {
	srv, store, met := newMetricsTestServer(t)
	// A config rule that is enabled counts too, and survives reset.
	store.ReplaceConfigRules([]rules.Rule{{ID: "cfg", Enabled: true, Priority: 1}})

	mk := func(id string, enabled bool) rules.Rule {
		return rules.Rule{ID: id, Enabled: enabled, Priority: 10, Percentage: 100,
			Fault: config.FaultConfig{Type: "error", StatusCode: 503}}
	}

	steps := []struct {
		name   string
		method string
		path   string
		body   any
		status int
		want   float64
	}{
		{"POST enabled", "POST", "/api/rules", mk("a", true), 201, 2},
		{"POST disabled", "POST", "/api/rules", mk("b", false), 201, 2},
		{"PATCH enable b", "PATCH", "/api/rules/b", map[string]any{"enabled": true}, 200, 3},
		{"PUT disable a", "PUT", "/api/rules/a", mk("a", false), 200, 2},
		{"DELETE b", "DELETE", "/api/rules/b", nil, 204, 1},
		{"POST c", "POST", "/api/rules", mk("c", true), 201, 2},
		{"reset", "POST", "/api/rules/reset", nil, 200, 1},
	}
	for _, s := range steps {
		resp := send(t, s.method, srv.URL+s.path, s.body)
		if resp.StatusCode != s.status {
			t.Fatalf("%s: want status %d, got %d", s.name, s.status, resp.StatusCode)
		}
		if got := activeRules(met); got != s.want {
			t.Fatalf("%s: rules_active want %v, got %v", s.name, s.want, got)
		}
	}
}

func TestRulesActive_UnchangedOnFailedRequest(t *testing.T) {
	srv, _, met := newMetricsTestServer(t)
	met.SetActiveRules(7) // sentinel: failed calls must not recompute
	if resp := send(t, "DELETE", srv.URL+"/api/rules/missing", nil); resp.StatusCode != 404 {
		t.Fatalf("want 404, got %d", resp.StatusCode)
	}
	if got := activeRules(met); got != 7 {
		t.Errorf("rules_active changed on failed DELETE: %v", got)
	}
}
