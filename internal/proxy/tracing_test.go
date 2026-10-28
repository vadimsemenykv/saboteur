package proxy_test

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/proxy"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

type tracedStack struct {
	h        http.Handler
	store    *rules.Store
	tlog     *traffic.Log
	exp      *tracetest.InMemoryExporter
	mu       sync.Mutex
	upstream http.Header // headers the upstream received
}

// newTracedStack builds a proxy with an SDK tracer provider and an in-memory exporter.
// traced=false builds it without tracing.
func newTracedStack(t *testing.T, traced bool) *tracedStack {
	t.Helper()
	s := &tracedStack{store: rules.New(), tlog: traffic.New(50), exp: tracetest.NewInMemoryExporter()}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.upstream = r.Header.Clone()
		s.mu.Unlock()
		w.Write([]byte("ok"))
	}))
	t.Cleanup(upstream.Close)
	var opts []proxy.Option
	if traced {
		tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(s.exp))
		t.Cleanup(func() { tp.Shutdown(t.Context()) })
		opts = append(opts, proxy.WithTracerProvider(tp))
	}
	cfg := &config.Config{Proxy: config.ProxyConfig{UpstreamURL: upstream.URL}}
	s.h = proxy.New(cfg, s.store, s.tlog, traffic.NewBroadcaster(), metrics.New(prometheus.NewRegistry()), opts...)
	return s
}

func (s *tracedStack) rule(t *testing.T, fault config.FaultConfig) {
	t.Helper()
	if err := s.store.Add(rules.Rule{ID: "r1", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{Path: "/api/payment"}, Fault: fault}); err != nil {
		t.Fatal(err)
	}
}

func (s *tracedStack) span(t *testing.T) tracetest.SpanStub {
	t.Helper()
	spans := s.exp.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("want 1 span, got %d", len(spans))
	}
	return spans[0]
}

func attrs(sp tracetest.SpanStub) map[attribute.Key]attribute.Value {
	m := map[attribute.Key]attribute.Value{}
	for _, kv := range sp.Attributes {
		m[kv.Key] = kv.Value
	}
	return m
}

func TestTracing_PassthroughSpan(t *testing.T) {
	s := newTracedStack(t, true)
	do(s.h, "GET", "/api/catalog?page=2", map[string]string{"User-Agent": "test-agent"})

	sp := s.span(t)
	if sp.Name != "GET" || sp.SpanKind != trace.SpanKindServer {
		t.Errorf("span name/kind: %q %v", sp.Name, sp.SpanKind)
	}
	a := attrs(sp)
	for k, want := range map[attribute.Key]any{
		"http.request.method":          "GET",
		"url.path":                     "/api/catalog",
		"url.scheme":                   "http",
		"http.response.status_code":    int64(200),
		"user_agent.original":          "test-agent",
		"server.address":               "example.com",
		"saboteur.fault_applied":       false,
		"saboteur.injected_latency_ms": int64(0),
	} {
		if got := a[k].AsInterface(); got != want {
			t.Errorf("%s: want %v, got %v", k, want, got)
		}
	}
	if _, ok := a["saboteur.upstream_latency_ms"]; !ok {
		t.Error("saboteur.upstream_latency_ms missing")
	}
	if _, ok := a["saboteur.rule_id"]; ok {
		t.Error("saboteur.rule_id must be absent without a matching rule")
	}
	if sp.Status.Code != codes.Unset {
		t.Errorf("status: %v", sp.Status)
	}
}

func TestTracing_ErrorFaultAttributes(t *testing.T) {
	s := newTracedStack(t, true)
	s.rule(t, config.FaultConfig{Type: "error", StatusCode: 503})
	do(s.h, "POST", "/api/payment", nil)

	sp := s.span(t)
	a := attrs(sp)
	if a["saboteur.rule_id"].AsString() != "r1" || a["saboteur.fault_type"].AsString() != "error" ||
		!a["saboteur.fault_applied"].AsBool() || a["http.response.status_code"].AsInt64() != 503 {
		t.Errorf("unexpected attributes: %v", sp.Attributes)
	}
	if _, ok := a["saboteur.upstream_latency_ms"]; ok {
		t.Error("error fault never reaches the upstream")
	}
	if sp.Status.Code != codes.Error {
		t.Errorf("5xx must set span status Error, got %v", sp.Status)
	}
}

func TestTracing_InjectedVsUpstreamLatency(t *testing.T) {
	for _, applyTo := range []string{"request", "response"} {
		t.Run(applyTo, func(t *testing.T) {
			s := newTracedStack(t, true)
			s.rule(t, config.FaultConfig{Type: "latency", Mode: "fixed", FixedMs: 60, ApplyTo: applyTo})
			do(s.h, "GET", "/api/payment", nil)
			a := attrs(s.span(t))
			if inj := a["saboteur.injected_latency_ms"].AsInt64(); inj < 60 {
				t.Errorf("injected latency: want >= 60ms, got %d", inj)
			}
			if up := a["saboteur.upstream_latency_ms"].AsInt64(); up >= 60 {
				t.Errorf("upstream latency must exclude injected latency, got %dms", up)
			}
			// The traffic log uses the same upstream-only value.
			if e := s.tlog.List(1, "", false)[0]; e.UpstreamLatencyMs == nil || *e.UpstreamLatencyMs >= 60 {
				t.Errorf("traffic log upstream_latency_ms includes injected latency: %v", e.UpstreamLatencyMs)
			}
		})
	}
}

func TestTracing_AbortIsError(t *testing.T) {
	s := newTracedStack(t, true)
	s.rule(t, config.FaultConfig{Type: "abort"})
	srv := httptest.NewServer(s.h)
	defer srv.Close()
	http.Get(srv.URL + "/api/payment") //nolint:errcheck // connection is dropped
	deadline := time.Now().Add(2 * time.Second)
	for len(s.exp.GetSpans()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	sp := s.span(t)
	if sp.Status.Code != codes.Error || attrs(sp)["saboteur.fault_type"].AsString() != "abort" {
		t.Errorf("abort span: status %v attrs %v", sp.Status, sp.Attributes)
	}
}

const (
	clientTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	clientSpanID  = "00f067aa0ba902b7"
)

func TestTracing_TraceparentContinuedAndPropagated(t *testing.T) {
	s := newTracedStack(t, true)
	do(s.h, "GET", "/api/catalog", map[string]string{
		"traceparent": "00-" + clientTraceID + "-" + clientSpanID + "-01",
	})
	sp := s.span(t)
	if got := sp.SpanContext.TraceID().String(); got != clientTraceID {
		t.Errorf("span must continue the client trace: trace id %s", got)
	}
	if got := sp.Parent.SpanID().String(); got != clientSpanID || !sp.Parent.IsRemote() {
		t.Errorf("span parent must be the client span: %s remote=%v", got, sp.Parent.IsRemote())
	}
	want := "00-" + clientTraceID + "-" + sp.SpanContext.SpanID().String() + "-01"
	s.mu.Lock()
	got := s.upstream.Get("traceparent")
	s.mu.Unlock()
	if got != want {
		t.Errorf("upstream traceparent: want %s, got %s", want, got)
	}
}

func TestTracing_NewTraceWithoutTraceparent(t *testing.T) {
	s := newTracedStack(t, true)
	do(s.h, "GET", "/api/catalog", nil)
	sp := s.span(t)
	if sp.Parent.IsValid() {
		t.Error("without traceparent the span is a root span")
	}
	want := "00-" + sp.SpanContext.TraceID().String() + "-" + sp.SpanContext.SpanID().String() + "-01"
	s.mu.Lock()
	defer s.mu.Unlock()
	if got := s.upstream.Get("traceparent"); got != want {
		t.Errorf("upstream traceparent: want %s, got %s", want, got)
	}
}

func TestTracing_DisabledForwardsHeadersUnchanged(t *testing.T) {
	s := newTracedStack(t, false)
	tp := "00-" + clientTraceID + "-" + clientSpanID + "-01"
	do(s.h, "GET", "/api/catalog", map[string]string{"traceparent": tp})
	if n := len(s.exp.GetSpans()); n != 0 {
		t.Errorf("no spans when tracing is off, got %d", n)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if got := s.upstream.Get("traceparent"); got != tp {
		t.Errorf("traceparent must pass through unchanged, got %s", got)
	}
}
