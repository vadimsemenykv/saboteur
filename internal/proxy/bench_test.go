package proxy_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/proxy"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

// benchProxy builds a proxy with 10 non-matching rules in front of a trivial upstream.
func benchProxy(b *testing.B) http.Handler {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	}))
	b.Cleanup(upstream.Close)
	store := rules.New()
	for i := 0; i < 10; i++ {
		store.Add(rules.Rule{ID: fmt.Sprintf("r%d", i), Enabled: true, Priority: i, Percentage: 100,
			Match: config.MatchConfig{PathPrefix: fmt.Sprintf("/svc%d", i)}, Fault: config.FaultConfig{Type: "error"}})
	}
	cfg := &config.Config{Proxy: config.ProxyConfig{UpstreamURL: upstream.URL}}
	return proxy.New(cfg, store, traffic.New(1000), traffic.NewBroadcaster(), metrics.New(prometheus.NewRegistry()))
}

// BenchmarkProxy_Passthrough measures a proxied request with telemetry disabled (the
// default); enabling OpenTelemetry support must not slow this path down.
func BenchmarkProxy_Passthrough(b *testing.B) {
	h := benchProxy(b)
	b.ReportAllocs()
	for b.Loop() {
		req := httptest.NewRequest("GET", "/api/orders", nil)
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, req)
		if rw.Code != 200 {
			b.Fatalf("status %d", rw.Code)
		}
	}
}
