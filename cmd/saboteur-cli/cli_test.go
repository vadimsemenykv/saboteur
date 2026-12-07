package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/control"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/scenarios"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

type testAPI struct {
	url   string
	store *rules.Store
	sc    *scenarios.Store
	bc    *traffic.Broadcaster
}

func newAPI(t *testing.T, apiKey string) *testAPI {
	t.Helper()
	store := rules.New()
	sc := scenarios.New(store)
	bc := traffic.NewBroadcaster()
	cfg := &config.Config{Control: config.ControlConfig{APIKey: apiKey}}
	h := control.NewRouter(cfg, store, traffic.New(100), bc, metrics.New(prometheus.NewRegistry()),
		control.WithScenarios(sc))
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &testAPI{url: srv.URL, store: store, sc: sc, bc: bc}
}

type result struct {
	code           int
	stdout, stderr string
}

func cli(t *testing.T, envVars map[string]string, stdin string, args ...string) result {
	t.Helper()
	var out, errb bytes.Buffer
	getenv := func(k string) string { return envVars[k] }
	code := run(context.Background(), args, getenv, strings.NewReader(stdin), &out, &errb)
	return result{code, out.String(), errb.String()}
}

// cliAt runs the CLI against api using --addr.
func (a *testAPI) cli(t *testing.T, args ...string) result {
	t.Helper()
	return cli(t, nil, "", append([]string{"--addr", a.url}, args...)...)
}

func (a *testAPI) addRule(id string, enabled bool) {
	a.store.Add(rules.Rule{ID: id, Enabled: enabled, Source: rules.SourceRuntime, Percentage: 100, Priority: 10,
		Match: config.MatchConfig{Path: "/api/" + id}, Fault: config.FaultConfig{Type: "error", StatusCode: 503}})
}

func (a *testAPI) enabled(id string) bool {
	r, _ := a.store.Get(id)
	return r.Enabled
}

func wantCode(t *testing.T, r result, code int) {
	t.Helper()
	if r.code != code {
		t.Fatalf("exit code: want %d, got %d\nstdout: %s\nstderr: %s", code, r.code, r.stdout, r.stderr)
	}
}

func TestUsageErrorsExit2(t *testing.T) {
	api := newAPI(t, "")
	for _, args := range [][]string{
		{},
		{"nope"},
		{"rules"},
		{"rules", "frobnicate"},
		{"rules", "get"},
		{"rules", "get", "a", "b"},
		{"rules", "list", "extra"},
		{"rules", "list", "-o", "yaml"},
		{"rules", "list", "--no-such-flag"},
		{"rules", "add"},
		{"rules", "add", "--fault", "explode"},
		{"rules", "add", "--fault", "error", "--path", "/a", "--path-prefix", "/b"},
		{"rules", "add", "--fault", "error", "--pct", "150"},
		{"rules", "add", "--fault", "latency"},
		{"rules", "add", "--fault", "error", "--expire-action", "explode"},
		{"rules", "apply"},
		{"rules", "apply", "-f", "/does/not/exist.yaml"},
		{"scenarios", "activate"},
		{"traffic", "head"},
	} {
		r := api.cli(t, args...)
		if r.code != exitUsage {
			t.Errorf("%v: want exit 2, got %d (stderr %q)", args, r.code, r.stderr)
		}
	}
	if r := cli(t, nil, "", "help"); r.code != 0 || !strings.Contains(r.stdout, "Usage:") {
		t.Errorf("help: %d %q", r.code, r.stdout)
	}
	if r := cli(t, nil, "", "version"); r.code != 0 || !strings.HasPrefix(r.stdout, "saboteur-cli ") {
		t.Errorf("version: %d %q", r.code, r.stdout)
	}
}

func TestAPIAndNetworkErrorsExit1(t *testing.T) {
	api := newAPI(t, "")
	if r := api.cli(t, "rules", "get", "missing"); r.code != exitAPI || !strings.Contains(r.stderr, "404") {
		t.Errorf("missing rule: %+v", r)
	}
	if r := api.cli(t, "rules", "delete", "missing"); r.code != exitAPI {
		t.Errorf("delete missing: %+v", r)
	}
	if r := api.cli(t, "scenarios", "activate", "missing"); r.code != exitAPI {
		t.Errorf("activate missing: %+v", r)
	}
	if r := cli(t, nil, "", "--addr", "http://127.0.0.1:1", "rules", "list"); r.code != exitAPI {
		t.Errorf("network error: want 1, got %+v", r)
	}
}

func TestRulesAddListGet(t *testing.T) {
	api := newAPI(t, "")
	r := api.cli(t, "rules", "add", "--id", "pay", "--path", "/api/pay", "--method", "POST",
		"--fault", "error", "--status", "503", "--pct", "20", "--expire-after", "5m", "--expire-faults", "200")
	wantCode(t, r, 0)
	got, ok := api.store.Get("pay")
	if !ok || got.Match.Path != "/api/pay" || got.Match.Methods[0] != "POST" || got.Fault.StatusCode != 503 ||
		got.Percentage != 20 || !got.Enabled || got.Expiry == nil || got.Expiry.AfterMs != 300000 || got.Expiry.AfterFaults != 200 {
		t.Fatalf("rule not created as asked: %+v", got)
	}

	// Defaults: generated id, status 503, pct 100.
	wantCode(t, api.cli(t, "rules", "add", "--fault", "error", "--path-prefix", "/x"), 0)
	wantCode(t, api.cli(t, "rules", "add", "--id", "slow", "--fault", "latency", "--latency-ms", "250", "--disabled"), 0)
	if s, _ := api.store.Get("slow"); s.Fault.FixedMs != 250 || s.Fault.Mode != "fixed" || s.Enabled {
		t.Errorf("latency rule: %+v", s)
	}

	r = api.cli(t, "rules", "list")
	wantCode(t, r, 0)
	for _, want := range []string{"ID", "ENABLED", "pay", "path=/api/pay POST", "error 503", "20%", "0/200", "slow", "latency 250ms", "cli-"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("table output missing %q:\n%s", want, r.stdout)
		}
	}

	r = api.cli(t, "rules", "list", "-o", "json")
	wantCode(t, r, 0)
	var list []map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &list); err != nil || len(list) != 3 {
		t.Fatalf("json list: %v %s", err, r.stdout)
	}

	// Flags after positional arguments work too.
	r = api.cli(t, "rules", "get", "pay", "-o", "json")
	wantCode(t, r, 0)
	var one map[string]any
	json.Unmarshal([]byte(r.stdout), &one)
	if one["id"] != "pay" || one["expires_at"] == nil {
		t.Errorf("json get: %s", r.stdout)
	}
	r = api.cli(t, "rules", "get", "pay")
	if !strings.Contains(r.stdout, "Expires at:") || !strings.Contains(r.stdout, "20%") || !strings.Contains(r.stdout, "0/200") {
		t.Errorf("table get:\n%s", r.stdout)
	}
}

func TestRulesEnableDisableDeleteReset(t *testing.T) {
	api := newAPI(t, "")
	api.addRule("a", false)
	api.addRule("b", true)
	api.store.ReplaceConfigRules([]rules.Rule{{ID: "cfg", Enabled: true}})

	wantCode(t, api.cli(t, "rules", "enable", "a"), 0)
	if !api.enabled("a") {
		t.Error("enable failed")
	}
	r := api.cli(t, "rules", "disable", "a")
	wantCode(t, r, 0)
	if api.enabled("a") || !strings.Contains(r.stdout, "rule a disabled") {
		t.Errorf("disable failed: %q", r.stdout)
	}
	wantCode(t, api.cli(t, "rules", "delete", "a"), 0)
	if _, ok := api.store.Get("a"); ok {
		t.Error("delete failed")
	}
	wantCode(t, api.cli(t, "rules", "reset"), 0)
	if _, ok := api.store.Get("b"); ok {
		t.Error("reset must delete runtime rules")
	}
	if _, ok := api.store.Get("cfg"); !ok {
		t.Error("reset must keep config rules")
	}
}

const applyYAML = `
rules:
  - id: payment-errors
    enabled: false
    priority: 10
    percentage: 100
    match:
      path: /api/payment
      body:
        json: { path: "$.payment.method", equals: card }
    fault: { type: error, status_code: 503 }
  - id: catalog-latency
    percentage: 100
    match: { path_prefix: /api/catalog }
    fault: { type: latency, mode: fixed, fixed_ms: 300 }
scenarios:
  - id: payment-outage
    description: Payment provider down, catalog slow
    rules: [payment-errors, catalog-latency]
`

func TestRulesApply(t *testing.T) {
	api := newAPI(t, "")
	file := filepath.Join(t.TempDir(), "rules.yaml")
	os.WriteFile(file, []byte(applyYAML), 0o600)

	r := api.cli(t, "rules", "apply", "-f", file)
	wantCode(t, r, 0)
	for _, want := range []string{"rule payment-errors created", "rule catalog-latency created", "scenario payment-outage created"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("missing %q in %q", want, r.stdout)
		}
	}
	got, _ := api.store.Get("payment-errors")
	if got.Match.Body == nil || got.Match.Body.JSON.Equals != "card" {
		t.Errorf("body match not applied: %+v", got.Match)
	}

	// Second apply updates; stdin works; JSON output.
	r = cli(t, nil, strings.Replace(applyYAML, "fixed_ms: 300", "fixed_ms: 900", 1),
		"--addr", api.url, "rules", "apply", "-f", "-", "-o", "json")
	wantCode(t, r, 0)
	var res []map[string]string
	json.Unmarshal([]byte(r.stdout), &res)
	if len(res) != 3 || res[0]["action"] != "updated" || res[2]["kind"] != "scenario" {
		t.Errorf("json apply result: %s", r.stdout)
	}
	if c, _ := api.store.Get("catalog-latency"); c.Fault.FixedMs != 900 {
		t.Errorf("rule not updated: %+v", c.Fault)
	}

	// A bare list of rules is accepted.
	r = cli(t, nil, "- id: bare\n  percentage: 100\n  fault: { type: abort }\n", "--addr", api.url, "rules", "apply", "-f", "-")
	wantCode(t, r, 0)

	// Typos are rejected before calling the API.
	r = cli(t, nil, "rules:\n  - id: x\n    percent: 50\n", "--addr", api.url, "rules", "apply", "-f", "-")
	if r.code != exitUsage || !strings.Contains(r.stderr, "percent") {
		t.Errorf("unknown field: want exit 2, got %+v", r)
	}
	// Server-side validation errors are API errors.
	r = cli(t, nil, "rules:\n  - id: bad\n    match: { body: { regex: \"[\" } }\n    fault: { type: error }\n", "--addr", api.url, "rules", "apply", "-f", "-")
	if r.code != exitAPI || !strings.Contains(r.stderr, "400") {
		t.Errorf("invalid regex: want exit 1, got %+v", r)
	}
}

func TestScenariosCommands(t *testing.T) {
	api := newAPI(t, "")
	api.addRule("payment-errors", false)
	api.addRule("catalog-latency", false)
	api.addRule("unrelated", true)
	api.sc.Add(scenarios.Scenario{ID: "payment-outage", Description: "down", Rules: []string{"payment-errors", "catalog-latency"}})

	r := api.cli(t, "scenarios", "list")
	wantCode(t, r, 0)
	if !strings.Contains(r.stdout, "payment-outage") || !strings.Contains(r.stdout, "no") {
		t.Errorf("list: %s", r.stdout)
	}

	r = api.cli(t, "scenarios", "activate", "payment-outage")
	wantCode(t, r, 0)
	if !api.enabled("payment-errors") || !api.enabled("catalog-latency") || !api.enabled("unrelated") {
		t.Error("activate must enable scenario rules and keep others")
	}
	if !strings.Contains(r.stdout, "active=yes") {
		t.Errorf("activate output: %q", r.stdout)
	}

	r = api.cli(t, "scenarios", "list", "-o", "json")
	var list []map[string]any
	json.Unmarshal([]byte(r.stdout), &list)
	if len(list) != 1 || list[0]["active"] != true {
		t.Errorf("json list: %s", r.stdout)
	}

	wantCode(t, api.cli(t, "scenarios", "deactivate", "payment-outage"), 0)
	if api.enabled("payment-errors") || api.enabled("catalog-latency") || !api.enabled("unrelated") {
		t.Error("deactivate must disable only scenario rules")
	}
}

// TestScenariosActivateExclusive covers the exclusive mode separately.
func TestScenariosActivateExclusive(t *testing.T) {
	api := newAPI(t, "")
	api.addRule("payment-errors", false)
	api.addRule("unrelated", true)
	api.sc.Add(scenarios.Scenario{ID: "s", Rules: []string{"payment-errors"}})

	r := api.cli(t, "scenarios", "activate", "s", "--exclusive")
	wantCode(t, r, 0)
	if !api.enabled("payment-errors") || api.enabled("unrelated") {
		t.Error("--exclusive must enable the scenario and disable every other rule")
	}
	if !strings.Contains(r.stdout, "(exclusive)") {
		t.Errorf("output: %q", r.stdout)
	}
}

func TestAddrAndAPIKeyFromEnv(t *testing.T) {
	api := newAPI(t, "s3cret")
	api.addRule("r", true)

	if r := cli(t, map[string]string{"SABOTEUR_ADDR": api.url, "SABOTEUR_API_KEY": "s3cret"}, "", "rules", "list"); r.code != 0 {
		t.Errorf("env addr+key: %+v", r)
	}
	if r := cli(t, map[string]string{"SABOTEUR_ADDR": api.url, "API_KEY": "s3cret"}, "", "rules", "list"); r.code != 0 {
		t.Errorf("API_KEY fallback: %+v", r)
	}
	if r := cli(t, map[string]string{"SABOTEUR_ADDR": api.url}, "", "rules", "list"); r.code != exitAPI || !strings.Contains(r.stderr, "401") {
		t.Errorf("missing key: want 401 exit 1, got %+v", r)
	}
	// Flags override env; address without scheme is accepted.
	addr := strings.TrimPrefix(api.url, "http://")
	if r := cli(t, map[string]string{"SABOTEUR_ADDR": "http://127.0.0.1:1", "SABOTEUR_API_KEY": "wrong"}, "",
		"rules", "list", "--addr", addr, "--api-key", "s3cret"); r.code != 0 {
		t.Errorf("flags must override env: %+v", r)
	}
}

// syncBuffer is a goroutine-safe bytes.Buffer.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func tail(t *testing.T, api *testAPI, wantInOutput string, extraArgs ...string) (string, int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var out, errb syncBuffer
	done := make(chan int, 1)
	args := append([]string{"--addr", api.url, "traffic", "tail"}, extraArgs...)
	go func() {
		done <- run(ctx, args, func(string) string { return "" }, strings.NewReader(""), &out, &errb)
	}()

	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(out.String(), wantInOutput) {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("tail output never contained %q; got %q, stderr %q", wantInOutput, out.String(), errb.String())
		}
		api.bc.Publish(traffic.Entry{ID: "ok", Method: "GET", Path: "/ok", ResponseStatus: 200, Timestamp: time.Now()})
		api.bc.Publish(traffic.Entry{ID: "bad", Method: "POST", Path: "/api/payment", ResponseStatus: 503, Timestamp: time.Now(),
			MatchedRuleID: "payment-errors", FaultApplied: &traffic.FaultDetail{Type: "error", StatusCode: 503}})
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case code := <-done:
		return out.String(), code
	case <-time.After(3 * time.Second):
		t.Fatal("tail did not stop after cancel")
	}
	return "", -1
}

func TestTrafficTail(t *testing.T) {
	api := newAPI(t, "")
	out, code := tail(t, api, "error(payment-errors)")
	if code != 0 {
		t.Errorf("tail exit code after Ctrl-C: want 0, got %d", code)
	}
	if !strings.Contains(out, "/ok") {
		t.Errorf("tail without filter must show passthrough requests:\n%s", out)
	}

	out, _ = tail(t, api, "error(payment-errors)", "--faults-only")
	if strings.Contains(out, "/ok") {
		t.Errorf("--faults-only must hide requests without faults:\n%s", out)
	}

	out, _ = tail(t, api, `"id":"bad"`, "-o", "json")
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Errorf("json tail line is not JSON: %q", line)
		}
	}
}
