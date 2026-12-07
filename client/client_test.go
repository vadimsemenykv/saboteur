package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vadimsemenykv/saboteur/client"
)

// recorded is what the fake server saw.
type recorded struct {
	method, path, query, apiKey, contentType string
	body                                     map[string]any
}

// fakeAPI answers every request with status and body and records the request.
func fakeAPI(t *testing.T, status int, body string) (*httptest.Server, *recorded) {
	t.Helper()
	rec := &recorded{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.method, rec.path, rec.query = r.Method, r.URL.EscapedPath(), r.URL.RawQuery
		rec.apiKey, rec.contentType = r.Header.Get("X-API-Key"), r.Header.Get("Content-Type")
		rec.body = nil
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			if err := json.Unmarshal(b, &rec.body); err != nil {
				t.Errorf("request body is not JSON: %s", b)
			}
		}
		if body != "" {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

func TestNew_TrimsTrailingSlash(t *testing.T) {
	srv, rec := fakeAPI(t, 200, `[]`)
	c := client.New(srv.URL + "/")
	if _, err := c.ListRules(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rec.path != "/api/rules" {
		t.Errorf("want /api/rules, got %s", rec.path)
	}
}

func TestRequests(t *testing.T) {
	ctx := context.Background()
	rule := client.Rule{
		ID: "payment-errors", Enabled: true, Priority: 10, Percentage: 100,
		Match:  client.Match{Path: "/api/payment", Methods: []string{"POST"}},
		Fault:  client.Fault{Type: client.FaultError, StatusCode: 503},
		Expiry: &client.Expiry{AfterFaults: 2, Action: client.ExpiryDelete},
	}
	ruleJSON := `{"id":"payment-errors","enabled":true,"priority":10,"source":"runtime","match":{"path":"/api/payment"},"percentage":100,"fault":{"type":"error","status_code":503},"faults_applied":3,"expires_at":"2026-12-17T10:05:00Z"}`

	cases := []struct {
		name      string
		status    int
		resp      string
		call      func(c *client.Client) error
		method    string
		path      string
		query     string
		checkBody func(t *testing.T, b map[string]any)
	}{
		{name: "ListRules", status: 200, resp: "[" + ruleJSON + "]", method: "GET", path: "/api/rules",
			call: func(c *client.Client) error {
				rs, err := c.ListRules(ctx)
				if err == nil && (len(rs) != 1 || rs[0].FaultsApplied != 3 || rs[0].ExpiresAt == nil) {
					t.Errorf("ListRules decoded %+v", rs)
				}
				return err
			}},
		{name: "GetRule escapes id", status: 200, resp: ruleJSON, method: "GET", path: "/api/rules/a%2Fb",
			call: func(c *client.Client) error {
				r, err := c.GetRule(ctx, "a/b")
				if err == nil && (r.ID != "payment-errors" || r.Source != "runtime") {
					t.Errorf("GetRule decoded %+v", r)
				}
				return err
			}},
		{name: "CreateRule", status: 201, resp: ruleJSON, method: "POST", path: "/api/rules",
			call: func(c *client.Client) error { _, err := c.CreateRule(ctx, rule); return err },
			checkBody: func(t *testing.T, b map[string]any) {
				exp, _ := b["expiry"].(map[string]any)
				if b["id"] != "payment-errors" || exp["after_faults"] != float64(2) || exp["action"] != "delete" {
					t.Errorf("CreateRule body %v", b)
				}
			}},
		{name: "ReplaceRule", status: 200, resp: ruleJSON, method: "PUT", path: "/api/rules/payment-errors",
			call: func(c *client.Client) error { _, err := c.ReplaceRule(ctx, "payment-errors", rule); return err },
			checkBody: func(t *testing.T, b map[string]any) {
				if b["percentage"] != float64(100) {
					t.Errorf("ReplaceRule body %v", b)
				}
			}},
		{name: "PatchRule sends only set fields", status: 200, resp: ruleJSON, method: "PATCH", path: "/api/rules/payment-errors",
			call: func(c *client.Client) error {
				_, err := c.PatchRule(ctx, "payment-errors", client.RulePatch{Enabled: client.Ptr(false)})
				return err
			},
			checkBody: func(t *testing.T, b map[string]any) {
				if len(b) != 1 || b["enabled"] != false {
					t.Errorf("PatchRule body %v", b)
				}
			}},
		{name: "DeleteRule", status: 204, method: "DELETE", path: "/api/rules/payment-errors",
			call: func(c *client.Client) error { return c.DeleteRule(ctx, "payment-errors") }},
		{name: "ResetRules", status: 200, resp: `{"status":"reset"}`, method: "POST", path: "/api/rules/reset",
			call: func(c *client.Client) error { return c.ResetRules(ctx) }},
		{name: "Traffic with query", status: 200, resp: `[{"id":"1","method":"GET","path":"/x","response_status":503,"fault_applied":{"type":"error","status_code":503}},{"id":"2","event":"rule_expired","rule_id":"r","reason":"faults"}]`,
			method: "GET", path: "/api/traffic", query: "fault_only=true&limit=5&path_filter=%2Fapi",
			call: func(c *client.Client) error {
				es, err := c.Traffic(ctx, client.TrafficQuery{Limit: 5, PathFilter: "/api", FaultOnly: true})
				if err == nil && (len(es) != 2 || es[0].FaultApplied.StatusCode != 503 || es[1].Event != client.EventRuleExpired || es[1].Reason != "faults") {
					t.Errorf("Traffic decoded %+v", es)
				}
				return err
			}},
		{name: "Traffic without query", status: 200, resp: `[]`, method: "GET", path: "/api/traffic",
			call: func(c *client.Client) error { _, err := c.Traffic(ctx, client.TrafficQuery{}); return err }},
		{name: "ClearTraffic", status: 204, method: "DELETE", path: "/api/traffic",
			call: func(c *client.Client) error { return c.ClearTraffic(ctx) }},
		{name: "Health", status: 200, resp: `{"status":"ok","version":"1.2.0"}`, method: "GET", path: "/health",
			call: func(c *client.Client) error {
				h, err := c.Health(ctx)
				if err == nil && (h.Status != "ok" || h.Version != "1.2.0") {
					t.Errorf("Health decoded %+v", h)
				}
				return err
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, rec := fakeAPI(t, tc.status, tc.resp)
			c := client.New(srv.URL, client.WithAPIKey("k3y"))
			if err := tc.call(c); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if rec.method != tc.method || rec.path != tc.path || rec.query != tc.query {
				t.Errorf("want %s %s?%s, got %s %s?%s", tc.method, tc.path, tc.query, rec.method, rec.path, rec.query)
			}
			if rec.apiKey != "k3y" {
				t.Errorf("X-API-Key not sent, got %q", rec.apiKey)
			}
			if tc.checkBody != nil {
				if rec.contentType != "application/json" {
					t.Errorf("Content-Type: %q", rec.contentType)
				}
				tc.checkBody(t, rec.body)
			} else if rec.body != nil {
				t.Errorf("unexpected request body %v", rec.body)
			}
		})
	}
}

func TestNoAPIKeyHeaderByDefault(t *testing.T) {
	srv, rec := fakeAPI(t, 200, `{"status":"ok"}`)
	client.New(srv.URL).Health(context.Background())
	if rec.apiKey != "" {
		t.Errorf("X-API-Key must not be sent without WithAPIKey, got %q", rec.apiKey)
	}
}

func TestAPIError_JSONBody(t *testing.T) {
	srv, _ := fakeAPI(t, 409, `{"error":"rule \"r\" already exists"}`)
	_, err := client.New(srv.URL).CreateRule(context.Background(), client.Rule{ID: "r"})
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("want *APIError, got %T %v", err, err)
	}
	if apiErr.StatusCode != 409 || apiErr.Message != `rule "r" already exists` {
		t.Errorf("unexpected APIError %+v", apiErr)
	}
	if !strings.Contains(err.Error(), "409") || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("error text: %s", err)
	}
}

func TestAPIError_PlainTextBody(t *testing.T) {
	srv, _ := fakeAPI(t, 503, "too many SSE clients\n")
	_, err := client.New(srv.URL).ListRules(context.Background())
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 503 || apiErr.Message != "too many SSE clients" {
		t.Errorf("unexpected error %#v", err)
	}
}

func TestAPIError_EmptyBody(t *testing.T) {
	srv, _ := fakeAPI(t, 401, "")
	err := client.New(srv.URL).ResetRules(context.Background())
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.Message != "Unauthorized" {
		t.Errorf("unexpected error %#v", err)
	}
}

func TestIsNotFound(t *testing.T) {
	srv, _ := fakeAPI(t, 404, `{"error":"not found"}`)
	_, err := client.New(srv.URL).GetRule(context.Background(), "nope")
	if !client.IsNotFound(err) {
		t.Errorf("IsNotFound(%v) = false", err)
	}
	if client.IsNotFound(errors.New("other")) {
		t.Error("IsNotFound must be false for other errors")
	}
}

func TestNetworkErrorIsNotAPIError(t *testing.T) {
	srv, _ := fakeAPI(t, 200, `{}`)
	srv.Close()
	_, err := client.New(srv.URL).Health(context.Background())
	var apiErr *client.APIError
	if err == nil || errors.As(err, &apiErr) {
		t.Errorf("want transport error, got %v", err)
	}
}

func TestContextCancel(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(block)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := client.New(srv.URL).ListRules(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("want context.DeadlineExceeded, got %v", err)
	}
}

func TestWithHTTPClient(t *testing.T) {
	srv, _ := fakeAPI(t, 200, `{"status":"ok"}`)
	var used atomic.Bool
	hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		used.Store(true)
		return http.DefaultTransport.RoundTrip(r)
	})}
	if _, err := client.New(srv.URL, client.WithHTTPClient(hc)).Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !used.Load() {
		t.Error("custom http.Client was not used")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBadJSONResponse(t *testing.T) {
	srv, _ := fakeAPI(t, 200, `{not json`)
	if _, err := client.New(srv.URL).Health(context.Background()); err == nil {
		t.Error("want decode error")
	}
}
