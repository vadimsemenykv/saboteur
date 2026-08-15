package control_test

import (
	"testing"
)

func TestAPI_BodyMatch(t *testing.T) {
	srv, _, _ := newTestServer(t, "")
	resp, body := sendJSON(t, "POST", srv.URL+"/api/rules", `{"id":"card","enabled":true,"percentage":100,
		"match":{"path":"/api/payment","body":{"contains":"card","regex":"card_[0-9]+","json":{"path":"$.items[0].id","equals":42}}},
		"fault":{"type":"error","status_code":503}}`)
	if resp.StatusCode != 201 {
		t.Fatalf("want 201, got %d %v", resp.StatusCode, body)
	}
	m := body["match"].(map[string]any)["body"].(map[string]any)
	j := m["json"].(map[string]any)
	if m["contains"] != "card" || m["regex"] != "card_[0-9]+" || j["path"] != "$.items[0].id" || j["equals"] != "42" {
		t.Errorf("body match not stored/echoed: %v", m)
	}
}

func TestAPI_BodyMatch_Invalid400(t *testing.T) {
	srv, store, _ := newTestServer(t, "")
	for _, b := range []string{
		`{"id":"a","fault":{"type":"error"},"match":{"body":{"regex":"card_[0-9"}}}`,
		`{"id":"b","fault":{"type":"error"},"match":{"body":{"json":{"path":"payment.method","equals":"x"}}}}`,
		`{"id":"c","fault":{"type":"error"},"match":{"body":{"json":{"path":"$.items[*]","equals":"x"}}}}`,
		`{"id":"d","fault":{"type":"error"},"match":{"body":{"json":{"equals":"x"}}}}`,
	} {
		if resp, out := sendJSON(t, "POST", srv.URL+"/api/rules", b); resp.StatusCode != 400 {
			t.Errorf("want 400 for %s, got %d %v", b, resp.StatusCode, out)
		}
	}
	if n := len(store.List()); n != 0 {
		t.Errorf("invalid rules stored: %d", n)
	}
	sendJSON(t, "POST", srv.URL+"/api/rules", `{"id":"ok","fault":{"type":"error"}}`)
	if resp, _ := sendJSON(t, "PUT", srv.URL+"/api/rules/ok", `{"fault":{"type":"error"},"match":{"body":{"regex":"("}}}`); resp.StatusCode != 400 {
		t.Errorf("PUT invalid regex: want 400, got %d", resp.StatusCode)
	}
}
