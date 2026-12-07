package control_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/control"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

func newTestServer(t *testing.T, apiKey string) (*httptest.Server, *rules.Store, *traffic.Log) {
	t.Helper()
	cfg := &config.Config{
		Control: config.ControlConfig{APIKey: apiKey},
	}
	store := rules.New()
	tlog := traffic.New(100)
	bc := traffic.NewBroadcaster()
	met := metrics.New(prometheus.NewRegistry())
	srv := httptest.NewServer(control.NewRouter(cfg, store, tlog, bc, met))
	t.Cleanup(srv.Close)
	return srv, store, tlog
}

func jsonBody(v any) *bytes.Buffer {
	b, _ := json.Marshal(v)
	return bytes.NewBuffer(b)
}

func TestHealth(t *testing.T) {
	srv, _, _ := newTestServer(t, "")
	resp, err := http.Get(srv.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		t.Errorf("want 200, got %d", resp.StatusCode)
	}
}

func TestListRulesEmpty(t *testing.T) {
	srv, _, _ := newTestServer(t, "")
	resp, _ := http.Get(srv.URL + "/api/rules")
	if resp.StatusCode != 200 {
		t.Errorf("want 200, got %d", resp.StatusCode)
	}
	var list []any
	json.NewDecoder(resp.Body).Decode(&list)
	if len(list) != 0 {
		t.Errorf("want empty list, got %d items", len(list))
	}
}

func TestCreateAndGetRule(t *testing.T) {
	srv, _, _ := newTestServer(t, "")
	rule := rules.Rule{ID: "r1", Enabled: true, Priority: 10, Percentage: 100,
		Fault: config.FaultConfig{Type: "error", StatusCode: 500}}

	resp, _ := http.Post(srv.URL+"/api/rules", "application/json", jsonBody(rule))
	if resp.StatusCode != 201 {
		t.Errorf("want 201, got %d", resp.StatusCode)
	}

	resp, _ = http.Get(srv.URL + "/api/rules/r1")
	if resp.StatusCode != 200 {
		t.Errorf("want 200, got %d", resp.StatusCode)
	}
	var got rules.Rule
	json.NewDecoder(resp.Body).Decode(&got)
	if got.ID != "r1" {
		t.Errorf("want r1, got %s", got.ID)
	}
}

func TestDeleteRule(t *testing.T) {
	srv, store, _ := newTestServer(t, "")
	store.Add(rules.Rule{ID: "r1", Enabled: true, Priority: 1, Source: rules.SourceRuntime,
		Fault: config.FaultConfig{Type: "error"}})

	req, _ := http.NewRequest("DELETE", srv.URL+"/api/rules/r1", nil)
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != 204 {
		t.Errorf("want 204, got %d", resp.StatusCode)
	}

	resp, _ = http.Get(srv.URL + "/api/rules/r1")
	if resp.StatusCode != 404 {
		t.Errorf("want 404 after delete, got %d", resp.StatusCode)
	}
}

func TestResetRules(t *testing.T) {
	srv, store, _ := newTestServer(t, "")
	store.Add(rules.Rule{ID: "rt1", Enabled: true, Priority: 1, Source: rules.SourceRuntime,
		Fault: config.FaultConfig{Type: "error"}})
	store.Add(rules.Rule{ID: "cfg1", Enabled: true, Priority: 2, Source: rules.SourceConfig,
		Fault: config.FaultConfig{Type: "error"}})

	resp, _ := http.Post(srv.URL+"/api/rules/reset", "application/json", nil)
	if resp.StatusCode != 200 {
		t.Errorf("want 200, got %d", resp.StatusCode)
	}

	resp, _ = http.Get(srv.URL + "/api/rules")
	var list []rules.Rule
	json.NewDecoder(resp.Body).Decode(&list)
	if len(list) != 1 || list[0].ID != "cfg1" {
		t.Errorf("expected only cfg1 after reset, got %v", list)
	}
}

func TestPatchRuleToggle(t *testing.T) {
	srv, store, _ := newTestServer(t, "")
	store.Add(rules.Rule{ID: "r1", Enabled: true, Priority: 1, Source: rules.SourceRuntime,
		Fault: config.FaultConfig{Type: "error"}})

	req, _ := http.NewRequest("PATCH", srv.URL+"/api/rules/r1",
		jsonBody(map[string]any{"enabled": false}))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != 200 {
		t.Errorf("want 200, got %d", resp.StatusCode)
	}
	var got rules.Rule
	json.NewDecoder(resp.Body).Decode(&got)
	if got.Enabled {
		t.Error("expected rule to be disabled after patch")
	}
}

func TestTrafficListAndClear(t *testing.T) {
	srv, _, tlog := newTestServer(t, "")
	tlog.Append(traffic.Entry{ID: "e1", Path: "/x"})

	resp, _ := http.Get(srv.URL + "/api/traffic")
	var entries []traffic.Entry
	json.NewDecoder(resp.Body).Decode(&entries)
	if len(entries) != 1 {
		t.Errorf("want 1 entry, got %d", len(entries))
	}

	req, _ := http.NewRequest("DELETE", srv.URL+"/api/traffic", nil)
	resp, _ = http.DefaultClient.Do(req)
	if resp.StatusCode != 204 {
		t.Errorf("want 204, got %d", resp.StatusCode)
	}

	resp, _ = http.Get(srv.URL + "/api/traffic")
	json.NewDecoder(resp.Body).Decode(&entries)
	if len(entries) != 0 {
		t.Errorf("want 0 entries after clear, got %d", len(entries))
	}
}

func TestAPIKeyAuth(t *testing.T) {
	srv, _, _ := newTestServer(t, "secret")

	// No key → 401.
	resp, _ := http.Get(srv.URL + "/api/rules")
	if resp.StatusCode != 401 {
		t.Errorf("want 401, got %d", resp.StatusCode)
	}

	// Wrong key → 401.
	req, _ := http.NewRequest("GET", srv.URL+"/api/rules", nil)
	req.Header.Set("X-API-Key", "wrong")
	resp, _ = http.DefaultClient.Do(req)
	if resp.StatusCode != 401 {
		t.Errorf("want 401 for wrong key, got %d", resp.StatusCode)
	}

	// Correct key → 200.
	req, _ = http.NewRequest("GET", srv.URL+"/api/rules", nil)
	req.Header.Set("X-API-Key", "secret")
	resp, _ = http.DefaultClient.Do(req)
	if resp.StatusCode != 200 {
		t.Errorf("want 200 with correct key, got %d", resp.StatusCode)
	}
}

func TestHealth_ReportsVersion(t *testing.T) {
	cfg := &config.Config{}
	h := control.NewRouter(cfg, rules.New(), traffic.New(1), traffic.NewBroadcaster(),
		metrics.New(prometheus.NewRegistry()), control.WithVersion("1.0.3"))
	srv := httptest.NewServer(h)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]string
	json.NewDecoder(resp.Body).Decode(&body)
	if body["status"] != "ok" || body["version"] != "1.0.3" {
		t.Errorf("unexpected health body: %v", body)
	}
}

func TestHealth_DefaultVersionDev(t *testing.T) {
	srv, _, _ := newTestServer(t, "")
	resp, err := http.Get(srv.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]string
	json.NewDecoder(resp.Body).Decode(&body)
	if body["version"] != "dev" {
		t.Errorf("want version dev, got %q", body["version"])
	}
}
