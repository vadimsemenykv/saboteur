package control_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vadimsemenykv/saboteur/internal/rules"
)

func sendJSON(t *testing.T, method, url, body string) (*http.Response, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

const expiringRule = `{"id":"payment-errors","enabled":true,"priority":1,"percentage":100,
 "match":{"path":"/api/payment"},"fault":{"type":"error","status_code":503},
 "expiry":{"after_ms":300000,"after_faults":1,"action":"disable"}}`

func TestAPI_CreateRuleWithExpiry_ReturnsRuntimeFields(t *testing.T) {
	srv, _, _ := newTestServer(t, "")
	before := time.Now()
	resp, body := sendJSON(t, "POST", srv.URL+"/api/rules", expiringRule)
	if resp.StatusCode != 201 {
		t.Fatalf("want 201, got %d: %v", resp.StatusCode, body)
	}
	exp, _ := body["expiry"].(map[string]any)
	if exp["after_ms"] != float64(300000) || exp["after_faults"] != float64(1) || exp["action"] != "disable" {
		t.Errorf("expiry not echoed: %v", body["expiry"])
	}
	if body["faults_applied"] != float64(0) {
		t.Errorf("faults_applied: want 0, got %v", body["faults_applied"])
	}
	ts, _ := body["expires_at"].(string)
	at, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		t.Fatalf("expires_at not RFC 3339: %q", ts)
	}
	if d := at.Sub(before); d < 299*time.Second || d > 301*time.Second {
		t.Errorf("expires_at should be ~5m from now, got %v", d)
	}

	// Same fields on GET /api/rules and GET /api/rules/{id}.
	r, _ := http.Get(srv.URL + "/api/rules")
	var list []map[string]any
	json.NewDecoder(r.Body).Decode(&list)
	if len(list) != 1 || list[0]["expires_at"] == nil || list[0]["faults_applied"] == nil {
		t.Errorf("list missing runtime fields: %v", list)
	}
	_, one := sendJSON(t, "GET", srv.URL+"/api/rules/payment-errors", "")
	if one["expires_at"] != ts {
		t.Errorf("GET by id expires_at %v != %v", one["expires_at"], ts)
	}
}

func TestAPI_ReadOnlyFieldsIgnored(t *testing.T) {
	srv, _, _ := newTestServer(t, "")
	_, body := sendJSON(t, "POST", srv.URL+"/api/rules",
		`{"id":"r","enabled":true,"percentage":100,"fault":{"type":"error"},"faults_applied":42,"expires_at":"2000-01-01T00:00:00Z"}`)
	if body["faults_applied"] != float64(0) {
		t.Errorf("faults_applied must be read-only, got %v", body["faults_applied"])
	}
	if _, ok := body["expires_at"]; ok {
		t.Errorf("rule without expiry must not get expires_at, got %v", body["expires_at"])
	}
}

func TestAPI_InvalidExpiry_400(t *testing.T) {
	srv, store, _ := newTestServer(t, "")
	cases := []string{
		`{"id":"a","fault":{"type":"error"},"expiry":{"action":"explode"}}`,
		`{"id":"b","fault":{"type":"error"},"expiry":{"after_ms":-1}}`,
		`{"id":"c","fault":{"type":"error"},"expiry":{"after_faults":-3}}`,
	}
	for _, c := range cases {
		if resp, _ := sendJSON(t, "POST", srv.URL+"/api/rules", c); resp.StatusCode != 400 {
			t.Errorf("POST %s: want 400, got %d", c, resp.StatusCode)
		}
	}
	if n := len(store.List()); n != 0 {
		t.Errorf("invalid rules must not be stored, got %d", n)
	}

	sendJSON(t, "POST", srv.URL+"/api/rules", `{"id":"ok","fault":{"type":"error"}}`)
	if resp, _ := sendJSON(t, "PUT", srv.URL+"/api/rules/ok", `{"fault":{"type":"error"},"expiry":{"action":"nope"}}`); resp.StatusCode != 400 {
		t.Errorf("PUT invalid expiry: want 400, got %d", resp.StatusCode)
	}
}

func TestAPI_ReEnableResetsCounter(t *testing.T) {
	srv, store, _ := newTestServer(t, "")
	sendJSON(t, "POST", srv.URL+"/api/rules", expiringRule)

	// One applied fault uses up after_faults: 1 and disables the rule.
	if _, ok := rules.Evaluate(store, httptest.NewRequest("GET", "/api/payment", nil)); !ok {
		t.Fatal("rule should apply once")
	}
	_, got := sendJSON(t, "GET", srv.URL+"/api/rules/payment-errors", "")
	if got["enabled"] != false || got["faults_applied"] != float64(1) {
		t.Fatalf("want expired rule with 1 fault, got %v", got)
	}
	if _, ok := got["expires_at"]; ok {
		t.Error("disabled rule must not report expires_at")
	}

	resp, got := sendJSON(t, "PATCH", srv.URL+"/api/rules/payment-errors", `{"enabled":true}`)
	if resp.StatusCode != 200 {
		t.Fatalf("PATCH: %d", resp.StatusCode)
	}
	if got["enabled"] != true || got["faults_applied"] != float64(0) || got["expires_at"] == nil {
		t.Errorf("re-enable must reset counter and timer, got %v", got)
	}
	if _, ok := rules.Evaluate(store, httptest.NewRequest("GET", "/api/payment", nil)); !ok {
		t.Error("re-enabled rule must apply again")
	}
}
