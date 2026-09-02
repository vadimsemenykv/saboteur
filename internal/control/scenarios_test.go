package control_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/rules"
)

func seedRules(store *rules.Store, ids ...string) {
	for _, id := range ids {
		store.Add(rules.Rule{ID: id, Source: rules.SourceRuntime, Percentage: 100, Fault: config.FaultConfig{Type: "error", StatusCode: 503}})
	}
}

func ruleEnabled(store *rules.Store, id string) bool {
	r, _ := store.Get(id)
	return r.Enabled
}

func TestAPI_ScenariosCRUD(t *testing.T) {
	srv, store, _ := newTestServer(t, "")
	seedRules(store, "payment-errors", "catalog-latency")
	url := srv.URL + "/api/scenarios"

	resp, body := sendJSON(t, "POST", url, `{"id":"payment-outage","description":"down","rules":["payment-errors","catalog-latency"]}`)
	if resp.StatusCode != 201 || body["active"] != false || body["source"] != "runtime" {
		t.Fatalf("create: %d %v", resp.StatusCode, body)
	}
	if resp, _ := sendJSON(t, "POST", url, `{"id":"payment-outage","rules":["payment-errors"]}`); resp.StatusCode != 409 {
		t.Errorf("duplicate: want 409, got %d", resp.StatusCode)
	}
	if resp, body := sendJSON(t, "POST", url, `{"id":"bad","rules":["payment-errors","does-not-exist"]}`); resp.StatusCode != 400 {
		t.Errorf("unknown rule: want 400, got %d %v", resp.StatusCode, body)
	}
	if resp, _ := sendJSON(t, "POST", url, `{"id":"empty","rules":[]}`); resp.StatusCode != 400 {
		t.Errorf("empty rules: want 400, got %d", resp.StatusCode)
	}

	r, _ := http.Get(url)
	if r.StatusCode != 200 {
		t.Fatalf("list: %d", r.StatusCode)
	}
	if resp, body := sendJSON(t, "GET", url+"/payment-outage", ""); resp.StatusCode != 200 || body["description"] != "down" {
		t.Errorf("get: %d %v", resp.StatusCode, body)
	}
	if resp, _ := sendJSON(t, "GET", url+"/nope", ""); resp.StatusCode != 404 {
		t.Errorf("get missing: %d", resp.StatusCode)
	}

	if resp, body := sendJSON(t, "PUT", url+"/payment-outage", `{"rules":["payment-errors"]}`); resp.StatusCode != 200 || len(body["rules"].([]any)) != 1 {
		t.Errorf("put: %d %v", resp.StatusCode, body)
	}
	if resp, _ := sendJSON(t, "PUT", url+"/payment-outage", `{"rules":["ghost"]}`); resp.StatusCode != 400 {
		t.Errorf("put unknown rule: want 400, got %d", resp.StatusCode)
	}
	if resp, _ := sendJSON(t, "PUT", url+"/nope", `{"rules":["payment-errors"]}`); resp.StatusCode != 404 {
		t.Errorf("put missing: want 404, got %d", resp.StatusCode)
	}

	if resp, _ := sendJSON(t, "DELETE", url+"/payment-outage", ""); resp.StatusCode != 204 {
		t.Errorf("delete: %d", resp.StatusCode)
	}
	if resp, _ := sendJSON(t, "DELETE", url+"/payment-outage", ""); resp.StatusCode != 404 {
		t.Errorf("delete again: %d", resp.StatusCode)
	}
	if _, ok := store.Get("payment-errors"); !ok {
		t.Error("deleting a scenario must not delete its rules")
	}
}

func TestAPI_ScenarioActivateDeactivate(t *testing.T) {
	srv, store, met := newMetricsTestServer(t)
	seedRules(store, "payment-errors", "catalog-latency", "unrelated")
	store.SetEnabled([]string{"unrelated"}, true)
	sendJSON(t, "POST", srv.URL+"/api/scenarios", `{"id":"payment-outage","rules":["payment-errors","catalog-latency"]}`)

	resp, body := sendJSON(t, "POST", srv.URL+"/api/scenarios/payment-outage/activate", "")
	if resp.StatusCode != 200 || body["active"] != true {
		t.Fatalf("activate: %d %v", resp.StatusCode, body)
	}
	if !ruleEnabled(store, "payment-errors") || !ruleEnabled(store, "catalog-latency") || !ruleEnabled(store, "unrelated") {
		t.Error("activate must enable scenario rules and leave others alone")
	}
	if v := testutil.ToFloat64(met.ActiveRules); v != 3 {
		t.Errorf("rules_active after activate: want 3, got %v", v)
	}

	resp, body = sendJSON(t, "POST", srv.URL+"/api/scenarios/payment-outage/deactivate", "")
	if resp.StatusCode != 200 || body["active"] != false {
		t.Fatalf("deactivate: %d %v", resp.StatusCode, body)
	}
	if ruleEnabled(store, "payment-errors") || ruleEnabled(store, "catalog-latency") || !ruleEnabled(store, "unrelated") {
		t.Error("deactivate must disable scenario rules only")
	}
	if v := testutil.ToFloat64(met.ActiveRules); v != 1 {
		t.Errorf("rules_active after deactivate: want 1, got %v", v)
	}
	if resp, _ := sendJSON(t, "POST", srv.URL+"/api/scenarios/nope/activate", ""); resp.StatusCode != 404 {
		t.Errorf("activate missing: want 404, got %d", resp.StatusCode)
	}
	if resp, _ := sendJSON(t, "POST", srv.URL+"/api/scenarios/payment-outage/activate?exclusive=maybe", ""); resp.StatusCode != 400 {
		t.Errorf("bad exclusive: want 400, got %d", resp.StatusCode)
	}
}

// TestAPI_ScenarioActivateExclusive: activate?exclusive=true also disables every rule
// outside the scenario, including config rules.
func TestAPI_ScenarioActivateExclusive(t *testing.T) {
	srv, store, met := newMetricsTestServer(t)
	seedRules(store, "payment-errors", "catalog-latency", "unrelated")
	store.ReplaceConfigRules([]rules.Rule{{ID: "from-config", Enabled: true, Fault: config.FaultConfig{Type: "error"}}})
	store.SetEnabled([]string{"unrelated"}, true)
	sendJSON(t, "POST", srv.URL+"/api/scenarios", `{"id":"payment-outage","rules":["payment-errors","catalog-latency"]}`)

	resp, body := sendJSON(t, "POST", srv.URL+"/api/scenarios/payment-outage/activate?exclusive=true", "")
	if resp.StatusCode != 200 || body["active"] != true {
		t.Fatalf("exclusive activate: %d %v", resp.StatusCode, body)
	}
	for id, want := range map[string]bool{"payment-errors": true, "catalog-latency": true, "unrelated": false, "from-config": false} {
		if got := ruleEnabled(store, id); got != want {
			t.Errorf("%s: want enabled=%v, got %v", id, want, got)
		}
	}
	if v := testutil.ToFloat64(met.ActiveRules); v != 2 {
		t.Errorf("rules_active: want 2, got %v", v)
	}
}

func TestAPI_ScenarioProxyEffect(t *testing.T) {
	// Activated scenario rules really fire.
	srv, store, _ := newTestServer(t, "")
	store.Add(rules.Rule{ID: "payment-errors", Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{Path: "/api/payment"}, Fault: config.FaultConfig{Type: "error", StatusCode: 503}})
	sendJSON(t, "POST", srv.URL+"/api/scenarios", `{"id":"s","rules":["payment-errors"]}`)
	if _, ok := rules.Evaluate(store, httptest.NewRequest("GET", "/api/payment", nil)); ok {
		t.Fatal("rule should be disabled before activation")
	}
	sendJSON(t, "POST", srv.URL+"/api/scenarios/s/activate", "")
	if _, ok := rules.Evaluate(store, httptest.NewRequest("GET", "/api/payment", nil)); !ok {
		t.Error("rule should fire after activation")
	}
}
