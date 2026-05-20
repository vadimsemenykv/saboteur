package proxy_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/proxy"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

func setup(t *testing.T, upstreamHandler http.HandlerFunc) (http.Handler, *rules.Store, *traffic.Log) {
	t.Helper()
	upstream := httptest.NewServer(upstreamHandler)
	t.Cleanup(upstream.Close)

	cfg := &config.Config{
		Proxy: config.ProxyConfig{UpstreamURL: upstream.URL},
	}
	store := rules.New()
	tlog := traffic.New(100)
	bc := traffic.NewBroadcaster()
	met := metrics.New(prometheus.NewRegistry())

	h := proxy.New(cfg, store, tlog, bc, met)
	return h, store, tlog
}

func TestPassthrough(t *testing.T) {
	h, _, tlog := setup(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.Write([]byte("ok"))
	})

	req := httptest.NewRequest("GET", "/ping", nil)
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, req)

	if rw.Code != 200 {
		t.Errorf("want 200, got %d", rw.Code)
	}
	if tlog.Len() != 1 {
		t.Errorf("expected 1 log entry, got %d", tlog.Len())
	}
}

func TestErrorFault(t *testing.T) {
	h, store, _ := setup(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream should NOT be called for error fault")
	})
	store.Add(rules.Rule{
		ID: "err", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{},
		Fault: config.FaultConfig{Type: "error", StatusCode: 503, Body: "down"},
	})

	req := httptest.NewRequest("GET", "/any", nil)
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, req)

	if rw.Code != 503 {
		t.Errorf("want 503, got %d", rw.Code)
	}
}

func TestLatencyRequestFault(t *testing.T) {
	h, store, _ := setup(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	})
	store.Add(rules.Rule{
		ID: "lat", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{},
		Fault: config.FaultConfig{Type: "latency", Mode: "fixed", FixedMs: 60, ApplyTo: "request"},
	})

	req := httptest.NewRequest("GET", "/x", nil)
	rw := httptest.NewRecorder()
	start := time.Now()
	h.ServeHTTP(rw, req)
	if time.Since(start) < 50*time.Millisecond {
		t.Error("expected at least 50ms latency")
	}
}

func TestBodyCorruptFault(t *testing.T) {
	h, store, _ := setup(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.Write([]byte(`{"ok":true}`))
	})
	store.Add(rules.Rule{
		ID: "bc", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{},
		Fault: config.FaultConfig{Type: "body_corrupt", Mode: "json_invalid"},
	})

	req := httptest.NewRequest("GET", "/x", nil)
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, req)

	body, _ := io.ReadAll(rw.Body)
	if string(body) != `{invalid json` {
		t.Errorf("unexpected body: %s", body)
	}
}

func TestHeaderInjectRequestFault(t *testing.T) {
	var got string
	h, store, _ := setup(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Injected")
		w.WriteHeader(200)
	})
	store.Add(rules.Rule{
		ID: "hi", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{},
		Fault: config.FaultConfig{Type: "header_inject", ApplyTo: "request", Headers: map[string]string{"X-Injected": "yes"}},
	})

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/x", nil))
	if got != "yes" {
		t.Errorf("expected X-Injected=yes on upstream request, got %q", got)
	}
}

func TestNoRulePassthrough(t *testing.T) {
	h, _, tlog := setup(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(204)
	})

	req := httptest.NewRequest("POST", "/health", nil)
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, req)

	if rw.Code != 204 {
		t.Errorf("want 204, got %d", rw.Code)
	}
	entries := tlog.List(1, "", false)
	if len(entries) == 0 || entries[0].MatchedRuleID != "" {
		t.Error("no rule should have matched")
	}
}
