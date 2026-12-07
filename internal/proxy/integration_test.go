package proxy_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/proxy"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

// newStack spins up a proxy handler connected to the given upstream handler.
func newStack(t *testing.T, upstreamFn http.HandlerFunc) (http.Handler, *rules.Store, *traffic.Log) {
	t.Helper()
	upstream := httptest.NewServer(upstreamFn)
	t.Cleanup(upstream.Close)
	cfg := &config.Config{Proxy: config.ProxyConfig{UpstreamURL: upstream.URL}}
	store := rules.New()
	tlog := traffic.New(200)
	bc := traffic.NewBroadcaster()
	met := metrics.New(prometheus.NewRegistry())
	h := proxy.New(cfg, store, tlog, bc, met)
	return h, store, tlog
}

func do(h http.Handler, method, path string, headers map[string]string) *http.Response {
	req := httptest.NewRequest(method, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, req)
	return rw.Result()
}

// --- Fault type end-to-end tests ---

func TestIntegration_ErrorFault(t *testing.T) {
	h, store, _ := newStack(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream must not be called for error fault")
	})
	store.Add(rules.Rule{
		ID: "e1", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{Path: "/fail"},
		Fault: config.FaultConfig{Type: "error", StatusCode: 503, Body: "down"},
	})

	resp := do(h, "GET", "/fail", nil)
	if resp.StatusCode != 503 {
		t.Errorf("want 503, got %d", resp.StatusCode)
	}
	b, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(b), "down") {
		t.Errorf("unexpected body: %s", b)
	}
}

func TestIntegration_LatencyResponseFault(t *testing.T) {
	h, store, _ := newStack(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	})
	store.Add(rules.Rule{
		ID: "lat", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{},
		Fault: config.FaultConfig{Type: "latency", Mode: "fixed", FixedMs: 60, ApplyTo: "response"},
	})
	start := time.Now()
	do(h, "GET", "/x", nil)
	if time.Since(start) < 50*time.Millisecond {
		t.Error("expected >= 50ms response latency")
	}
}

func TestIntegration_BodyCorruptFault(t *testing.T) {
	h, store, _ := newStack(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		fmt.Fprint(w, `{"ok":true}`)
	})
	store.Add(rules.Rule{
		ID: "bc", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{},
		Fault: config.FaultConfig{Type: "body_corrupt", Mode: "json_invalid"},
	})
	resp := do(h, "GET", "/x", nil)
	b, _ := io.ReadAll(resp.Body)
	if string(b) != `{invalid json` {
		t.Errorf("unexpected body: %s", b)
	}
}

func TestIntegration_HeaderInjectResponse(t *testing.T) {
	h, store, _ := newStack(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	})
	store.Add(rules.Rule{
		ID: "hi", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{},
		Fault: config.FaultConfig{Type: "header_inject", ApplyTo: "response", Headers: map[string]string{"X-Fault": "injected"}},
	})
	resp := do(h, "GET", "/x", nil)
	if resp.Header.Get("X-Fault") != "injected" {
		t.Errorf("expected X-Fault=injected in response, got %q", resp.Header.Get("X-Fault"))
	}
}

func TestIntegration_HeaderInjectRequest(t *testing.T) {
	var gotHeader string
	h, store, _ := newStack(t, func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("X-Custom")
		w.WriteHeader(200)
	})
	store.Add(rules.Rule{
		ID: "hiq", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{},
		Fault: config.FaultConfig{Type: "header_inject", ApplyTo: "request", Headers: map[string]string{"X-Custom": "upstream-val"}},
	})
	do(h, "GET", "/x", nil)
	if gotHeader != "upstream-val" {
		t.Errorf("expected X-Custom=upstream-val on upstream request, got %q", gotHeader)
	}
}

// --- Rule priority ordering ---

func TestIntegration_PriorityOrdering(t *testing.T) {
	h, store, _ := newStack(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	})
	// Lower priority number (1) should win over (10).
	store.Add(rules.Rule{
		ID: "low-prio", Enabled: true, Priority: 10, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{PathPrefix: "/"},
		Fault: config.FaultConfig{Type: "error", StatusCode: 502},
	})
	store.Add(rules.Rule{
		ID: "high-prio", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{PathPrefix: "/"},
		Fault: config.FaultConfig{Type: "error", StatusCode: 418},
	})
	resp := do(h, "GET", "/x", nil)
	if resp.StatusCode != 418 {
		t.Errorf("expected rule with priority 1 (418), got %d", resp.StatusCode)
	}
}

// --- Percentage sampling (statistical) ---

func TestIntegration_PercentageSampling(t *testing.T) {
	h, store, _ := newStack(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	})
	store.Add(rules.Rule{
		ID: "half", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 50,
		Match: config.MatchConfig{},
		Fault: config.FaultConfig{Type: "error", StatusCode: 503},
	})

	n := 200
	faulted := 0
	for i := 0; i < n; i++ {
		resp := do(h, "GET", "/x", nil)
		if resp.StatusCode == 503 {
			faulted++
		}
	}
	// Expect between 30% and 70% faults (50% ± 20% at n=200 — p<0.0001 outside this range).
	pct := float64(faulted) / float64(n) * 100
	if pct < 30 || pct > 70 {
		t.Errorf("50%% rule produced %.1f%% faults (%d/%d) — outside expected 30–70%% range", pct, faulted, n)
	}
}

// --- Passthrough when no rule matches ---

func TestIntegration_PassthroughNoMatch(t *testing.T) {
	h, store, tlog := newStack(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(204)
	})
	store.Add(rules.Rule{
		ID: "specific", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{Path: "/specific"},
		Fault: config.FaultConfig{Type: "error", StatusCode: 500},
	})
	resp := do(h, "GET", "/other", nil)
	if resp.StatusCode != 204 {
		t.Errorf("want 204 passthrough, got %d", resp.StatusCode)
	}
	entries := tlog.List(1, "", false)
	if len(entries) == 0 || entries[0].MatchedRuleID != "" {
		t.Error("no rule should have matched /other")
	}
}

// --- Traffic log populated correctly ---

func TestIntegration_TrafficLogEntry(t *testing.T) {
	h, store, tlog := newStack(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		fmt.Fprint(w, "body")
	})
	store.Add(rules.Rule{
		ID: "err", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{Path: "/log-test"},
		Fault: config.FaultConfig{Type: "error", StatusCode: 503},
	})
	do(h, "POST", "/log-test", nil)

	entries := tlog.List(1, "", false)
	if len(entries) == 0 {
		t.Fatal("expected 1 traffic log entry")
	}
	e := entries[0]
	if e.Method != "POST" {
		t.Errorf("want POST, got %s", e.Method)
	}
	if e.Path != "/log-test" {
		t.Errorf("want /log-test, got %s", e.Path)
	}
	if e.MatchedRuleID != "err" {
		t.Errorf("want matched rule err, got %s", e.MatchedRuleID)
	}
	if e.FaultApplied == nil || e.FaultApplied.Type != "error" {
		t.Error("expected fault_applied to be set")
	}
	if e.ResponseStatus != 503 {
		t.Errorf("want response_status 503, got %d", e.ResponseStatus)
	}
}

// --- SIGHUP-style rule reload simulation ---

func TestIntegration_ConfigRuleReload(t *testing.T) {
	h, store, _ := newStack(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	})
	// Load initial config rule.
	store.ReplaceConfigRules([]rules.Rule{{
		ID: "cfg1", Enabled: true, Priority: 1, Source: rules.SourceConfig, Percentage: 100,
		Match: config.MatchConfig{},
		Fault: config.FaultConfig{Type: "error", StatusCode: 503},
	}})

	resp := do(h, "GET", "/x", nil)
	if resp.StatusCode != 503 {
		t.Errorf("want 503 from config rule, got %d", resp.StatusCode)
	}

	// Simulate SIGHUP: replace config rules with empty set.
	store.ReplaceConfigRules(nil)

	resp = do(h, "GET", "/x", nil)
	if resp.StatusCode != 200 {
		t.Errorf("after reload (no rules), want 200 passthrough, got %d", resp.StatusCode)
	}
}
