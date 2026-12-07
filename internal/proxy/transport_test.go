package proxy_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/proxy"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

// newStackWithMetrics builds a proxy in front of upstreamFn with the given proxy settings
// and returns the handler, the upstream server (so tests can stop it) and the metrics.
func newStackWithMetrics(t *testing.T, pc config.ProxyConfig, upstreamFn http.HandlerFunc) (http.Handler, *httptest.Server, *rules.Store, *metrics.Metrics) {
	t.Helper()
	upstream := httptest.NewServer(upstreamFn)
	t.Cleanup(upstream.Close)
	pc.UpstreamURL = upstream.URL
	cfg := &config.Config{Proxy: pc}
	store := rules.New()
	met := metrics.New(prometheus.NewRegistry())
	h := proxy.New(cfg, store, traffic.New(100), traffic.NewBroadcaster(), met)
	return h, upstream, store, met
}

func TestNewTransport_UsesConfig(t *testing.T) {
	tr := proxy.NewTransport(config.ProxyConfig{TimeoutMs: 1500, MaxIdleConns: 42})
	if tr.MaxIdleConns != 42 {
		t.Errorf("MaxIdleConns: want 42, got %d", tr.MaxIdleConns)
	}
	if tr.MaxIdleConnsPerHost != 42 {
		t.Errorf("MaxIdleConnsPerHost: want 42, got %d", tr.MaxIdleConnsPerHost)
	}
	if tr.ResponseHeaderTimeout != 1500*time.Millisecond {
		t.Errorf("ResponseHeaderTimeout: want 1.5s, got %v", tr.ResponseHeaderTimeout)
	}
}

func TestNewTransport_ZeroKeepsDefaults(t *testing.T) {
	def := http.DefaultTransport.(*http.Transport)
	tr := proxy.NewTransport(config.ProxyConfig{})
	if tr.MaxIdleConns != def.MaxIdleConns {
		t.Errorf("MaxIdleConns: want default %d, got %d", def.MaxIdleConns, tr.MaxIdleConns)
	}
	if tr.ResponseHeaderTimeout != 0 {
		t.Errorf("ResponseHeaderTimeout: want 0 (disabled), got %v", tr.ResponseHeaderTimeout)
	}
	if tr == def {
		t.Error("NewTransport must not return the shared DefaultTransport")
	}
}

func TestUpstreamSlowerThanTimeout_Returns504(t *testing.T) {
	h, _, _, met := newStackWithMetrics(t, config.ProxyConfig{TimeoutMs: 50},
		func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(2 * time.Second):
			case <-r.Context().Done():
			}
		})
	met.SetUpstreamHealth(true)

	start := time.Now()
	resp := do(h, "GET", "/slow", nil)
	if resp.StatusCode != http.StatusGatewayTimeout {
		t.Fatalf("want 504, got %d", resp.StatusCode)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("timeout not enforced: request took %v", elapsed)
	}
	if v := testutil.ToFloat64(met.UpstreamHealthy); v != 0 {
		t.Errorf("upstream_healthy after timeout: want 0, got %v", v)
	}
}

func TestUpstreamUnreachable_Returns502(t *testing.T) {
	h, upstream, _, met := newStackWithMetrics(t, config.ProxyConfig{TimeoutMs: 1000}, func(w http.ResponseWriter, r *http.Request) {})
	upstream.Close()

	resp := do(h, "GET", "/x", nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("want 502, got %d", resp.StatusCode)
	}
	if v := testutil.ToFloat64(met.UpstreamHealthy); v != 0 {
		t.Errorf("upstream_healthy: want 0, got %v", v)
	}
}

func TestTimeoutAppliesToHeadersOnly_ThrottledBodyNotCut(t *testing.T) {
	body := strings.Repeat("x", 1300)
	h, _, store, _ := newStackWithMetrics(t, config.ProxyConfig{TimeoutMs: 100},
		func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(body))
		})
	// 1000 B/s with a 1000-byte burst: the last 300 bytes take ~300ms, well past timeout_ms.
	store.Add(rules.Rule{
		ID: "slow-body", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Fault: config.FaultConfig{Type: "throttle", BytesPerSecond: 1000},
	})

	start := time.Now()
	resp := do(h, "GET", "/download", nil)
	got, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	if string(got) != body {
		t.Fatalf("body cut: got %d bytes, want %d", len(got), len(body))
	}
	if elapsed := time.Since(start); elapsed < 200*time.Millisecond {
		t.Errorf("expected throttled response to outlast timeout_ms, took %v", elapsed)
	}
}

func TestUpstreamHealthy_AnyHTTPResponseSetsOne(t *testing.T) {
	h, _, _, met := newStackWithMetrics(t, config.ProxyConfig{}, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	if v := testutil.ToFloat64(met.UpstreamHealthy); v != 0 {
		t.Fatalf("initial upstream_healthy: want 0, got %v", v)
	}
	resp := do(h, "GET", "/x", nil)
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("want upstream 500 passed through, got %d", resp.StatusCode)
	}
	if v := testutil.ToFloat64(met.UpstreamHealthy); v != 1 {
		t.Errorf("upstream_healthy after 500 response: want 1, got %v", v)
	}
}

func TestUpstreamHealthy_DropsToZeroAfterUpstreamStops(t *testing.T) {
	h, upstream, _, met := newStackWithMetrics(t, config.ProxyConfig{}, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	do(h, "GET", "/x", nil)
	if v := testutil.ToFloat64(met.UpstreamHealthy); v != 1 {
		t.Fatalf("upstream_healthy while up: want 1, got %v", v)
	}

	upstream.Close()
	resp := do(h, "GET", "/x", nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("want 502 after upstream stop, got %d", resp.StatusCode)
	}
	if v := testutil.ToFloat64(met.UpstreamHealthy); v != 0 {
		t.Errorf("upstream_healthy after stop: want 0, got %v", v)
	}
}

func TestErrorFault_DoesNotTouchUpstreamHealth(t *testing.T) {
	h, _, store, met := newStackWithMetrics(t, config.ProxyConfig{}, func(w http.ResponseWriter, r *http.Request) {})
	met.SetUpstreamHealth(true)
	store.Add(rules.Rule{
		ID: "e", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Fault: config.FaultConfig{Type: "error", StatusCode: 503},
	})
	do(h, "GET", "/x", nil)
	if v := testutil.ToFloat64(met.UpstreamHealthy); v != 1 {
		t.Errorf("injected error must not mark upstream unhealthy, got %v", v)
	}
}
