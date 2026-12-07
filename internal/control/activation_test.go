package control_test

import "testing"

func TestAPI_ActivationAndEffectivePercentage(t *testing.T) {
	srv, _, _ := newTestServer(t, "")
	resp, body := sendJSON(t, "POST", srv.URL+"/api/rules", `{"id":"r","enabled":true,"percentage":100,
		"fault":{"type":"error","status_code":503},
		"activation":{"after_matches":50,"ramp":{"from_percentage":0,"to_percentage":50,"over_ms":60000}}}`)
	if resp.StatusCode != 201 {
		t.Fatalf("create: %d %v", resp.StatusCode, body)
	}
	act := body["activation"].(map[string]any)
	ramp := act["ramp"].(map[string]any)
	if act["after_matches"] != float64(50) || ramp["to_percentage"] != float64(50) || ramp["over_ms"] != float64(60000) {
		t.Errorf("activation not echoed: %v", act)
	}
	if body["effective_percentage"] != float64(0) {
		t.Errorf("effective_percentage during clean phase: want 0, got %v", body["effective_percentage"])
	}
	_, got := sendJSON(t, "GET", srv.URL+"/api/rules/r", "")
	if _, ok := got["effective_percentage"]; !ok {
		t.Error("GET must include effective_percentage")
	}

	_, plain := sendJSON(t, "POST", srv.URL+"/api/rules", `{"id":"plain","enabled":true,"percentage":30,"fault":{"type":"error"}}`)
	if plain["effective_percentage"] != float64(30) {
		t.Errorf("rule without activation: want 30, got %v", plain["effective_percentage"])
	}
}

func TestAPI_InvalidActivationOrCompressed400(t *testing.T) {
	srv, _, _ := newTestServer(t, "")
	for _, b := range []string{
		`{"id":"a","fault":{"type":"error"},"activation":{"after_matches":-1}}`,
		`{"id":"b","fault":{"type":"error"},"activation":{"ramp":{"from_percentage":0,"to_percentage":150,"over_ms":10}}}`,
		`{"id":"c","fault":{"type":"body_corrupt","mode":"truncate","compressed":"zip"}}`,
	} {
		if resp, out := sendJSON(t, "POST", srv.URL+"/api/rules", b); resp.StatusCode != 400 {
			t.Errorf("want 400 for %s, got %d %v", b, resp.StatusCode, out)
		}
	}
}
