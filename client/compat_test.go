package client_test

// These tests keep the public client types in sync with the server's internal types:
// a field added to the control API JSON without a client counterpart fails here.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/vadimsemenykv/saboteur/client"
	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/control"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/scenarios"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

// jsonShape returns "path:kind" for every JSON field reachable from t, e.g.
// "match.path:string", "expiry.after_ms:int".
func jsonShape(t reflect.Type, prefix string, out map[string]string) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || t == reflect.TypeOf(time.Time{}) {
		return
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		ft := f.Type
		for ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		out[prefix+name] = kindName(ft)
		jsonShape(ft, prefix+name+".", out)
	}
}

func kindName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "int"
	case reflect.Float32, reflect.Float64:
		return "float"
	case reflect.String:
		return "string"
	case reflect.Slice:
		return "[]" + kindName(t.Elem())
	case reflect.Map:
		return "map[" + kindName(t.Key()) + "]" + kindName(t.Elem())
	case reflect.Struct:
		if t == reflect.TypeOf(time.Time{}) {
			return "time"
		}
		return "object"
	default:
		return t.Kind().String()
	}
}

func assertSameShape(t *testing.T, name string, server, public any) {
	t.Helper()
	want, got := map[string]string{}, map[string]string{}
	jsonShape(reflect.TypeOf(server), "", want)
	jsonShape(reflect.TypeOf(public), "", got)
	var diffs []string
	for k, v := range want {
		if got[k] != v {
			diffs = append(diffs, "server "+k+":"+v+" / client "+got[k])
		}
	}
	for k, v := range got {
		if _, ok := want[k]; !ok {
			diffs = append(diffs, "client-only "+k+":"+v)
		}
	}
	sort.Strings(diffs)
	for _, d := range diffs {
		t.Errorf("%s JSON drift: %s", name, d)
	}
}

func TestJSONShapeMatchesServer(t *testing.T) {
	assertSameShape(t, "Rule", rules.Rule{}, client.Rule{})
	assertSameShape(t, "Match", config.MatchConfig{}, client.Match{})
	assertSameShape(t, "Fault", config.FaultConfig{}, client.Fault{})
	assertSameShape(t, "Expiry", config.ExpiryConfig{}, client.Expiry{})
	assertSameShape(t, "TrafficEntry", traffic.Entry{}, client.TrafficEntry{})
	assertSameShape(t, "Scenario", scenarios.Scenario{}, client.Scenario{})
}

// TestEndToEnd_AgainstControlRouter runs every client method against the real control
// API handler.
func TestEndToEnd_AgainstControlRouter(t *testing.T) {
	store := rules.New()
	tlog := traffic.New(100)
	cfg := &config.Config{Control: config.ControlConfig{APIKey: "secret"}}
	h := control.NewRouter(cfg, store, tlog, traffic.NewBroadcaster(), metrics.New(prometheus.NewRegistry()),
		control.WithVersion("1.2.0-test"))
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx := context.Background()

	// Wrong key -> 401 APIError.
	if _, err := client.New(srv.URL, client.WithAPIKey("wrong")).ListRules(ctx); err == nil {
		t.Fatal("want 401 with wrong key")
	} else if apiErr, ok := err.(*client.APIError); !ok || apiErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401 APIError, got %v", err)
	}

	c := client.New(srv.URL, client.WithAPIKey("secret"))
	h1, err := c.Health(ctx)
	if err != nil || h1.Status != "ok" || h1.Version != "1.2.0-test" {
		t.Fatalf("Health: %+v %v", h1, err)
	}

	created, err := c.CreateRule(ctx, client.Rule{
		ID: "payment-errors", Enabled: true, Priority: 10, Percentage: 100,
		Match:  client.Match{Path: "/api/payment", Methods: []string{"POST"}, Headers: map[string]string{"X-Region": "EU"}},
		Fault:  client.Fault{Type: client.FaultError, StatusCode: 503, Body: `{"error":"down"}`, Headers: map[string]string{"Retry-After": "1"}},
		Expiry: &client.Expiry{AfterMs: 60000, AfterFaults: 5, Action: client.ExpiryDelete},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Source != "runtime" || created.ExpiresAt == nil || created.Expiry.Action != "delete" || created.Match.Headers["X-Region"] != "EU" {
		t.Errorf("created rule round trip: %+v", created)
	}
	if _, err := c.CreateRule(ctx, client.Rule{ID: "payment-errors"}); err == nil {
		t.Error("duplicate create must fail")
	}
	if _, err := c.CreateRule(ctx, client.Rule{ID: "bad", Expiry: &client.Expiry{Action: "nope"}}); err == nil {
		t.Error("invalid expiry must fail")
	} else if apiErr, ok := err.(*client.APIError); !ok || apiErr.StatusCode != 400 {
		t.Errorf("want 400, got %v", err)
	}

	// The fault applies once -> visible as faults_applied.
	req := httptest.NewRequest("POST", "/api/payment", nil)
	req.Header.Set("X-Region", "EU")
	if _, ok := rules.Evaluate(store, req); !ok {
		t.Fatal("rule should match")
	}
	got, err := c.GetRule(ctx, "payment-errors")
	if err != nil || got.FaultsApplied != 1 {
		t.Fatalf("GetRule: %+v %v", got, err)
	}

	patched, err := c.PatchRule(ctx, "payment-errors", client.RulePatch{Enabled: client.Ptr(false), Percentage: client.Ptr(50)})
	if err != nil || patched.Enabled || patched.Percentage != 50 {
		t.Fatalf("PatchRule: %+v %v", patched, err)
	}
	created.Priority = 3
	replaced, err := c.ReplaceRule(ctx, "payment-errors", *created)
	if err != nil || replaced.Priority != 3 || !replaced.Enabled || replaced.FaultsApplied != 0 {
		t.Fatalf("ReplaceRule (re-enable resets counter): %+v %v", replaced, err)
	}

	list, err := c.ListRules(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListRules: %v %v", list, err)
	}

	tlog.Append(traffic.Entry{ID: "t1", Method: "GET", Path: "/api/payment", ResponseStatus: 503,
		FaultApplied: &traffic.FaultDetail{Type: "error", StatusCode: 503}, Timestamp: time.Now()})
	tlog.Append(traffic.Entry{ID: "t2", Event: traffic.EventRuleExpired, RuleID: "payment-errors", Reason: "faults"})
	es, err := c.Traffic(ctx, client.TrafficQuery{Limit: 10})
	if err != nil || len(es) != 2 || es[0].Event != client.EventRuleExpired || es[1].FaultApplied == nil {
		t.Fatalf("Traffic: %+v %v", es, err)
	}
	if faults, _ := c.Traffic(ctx, client.TrafficQuery{FaultOnly: true}); len(faults) != 1 {
		t.Errorf("fault_only: want 1, got %d", len(faults))
	}
	if err := c.ClearTraffic(ctx); err != nil {
		t.Fatal(err)
	}
	if es, _ := c.Traffic(ctx, client.TrafficQuery{}); len(es) != 0 {
		t.Errorf("traffic not cleared: %d", len(es))
	}

	if err := c.DeleteRule(ctx, "payment-errors"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetRule(ctx, "payment-errors"); !client.IsNotFound(err) {
		t.Errorf("want not found after delete, got %v", err)
	}
	c.CreateRule(ctx, client.Rule{ID: "tmp", Fault: client.Fault{Type: "error"}})
	if err := c.ResetRules(ctx); err != nil {
		t.Fatal(err)
	}
	if list, _ := c.ListRules(ctx); len(list) != 0 {
		t.Errorf("reset left %d rules", len(list))
	}
}

// TestRuleJSONRoundTrip: a server rule decoded by the client re-encodes to the same JSON.
func TestRuleJSONRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	server := rules.Rule{
		ID: "r", Enabled: true, Priority: 1, Description: "d", Source: rules.SourceConfig,
		Match: config.MatchConfig{Path: "/p", Methods: []string{"GET"}, Headers: map[string]string{"A": "b"},
			QueryParams: map[string]string{"v": "2"}},
		Percentage: 25,
		Fault: config.FaultConfig{Type: "latency", Mode: "normal", MeanMs: 10.5, StddevMs: 2, ApplyTo: "response",
			Headers: map[string]string{"X": "y"}, BytesPerSecond: 7},
		Expiry:        &config.ExpiryConfig{AfterMs: 1, AfterFaults: 2, Action: "delete"},
		FaultsApplied: 9, ExpiresAt: &at,
	}
	want, _ := json.Marshal(server)
	var c client.Rule
	if err := json.Unmarshal(want, &c); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(c)
	var wm, gm map[string]any
	json.Unmarshal(want, &wm)
	json.Unmarshal(got, &gm)
	if !reflect.DeepEqual(wm, gm) {
		t.Errorf("round trip differs:\nserver %s\nclient %s", want, got)
	}
}
