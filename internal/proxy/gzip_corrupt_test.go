package proxy_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/proxy"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

const catalog = `{"items":[{"id":"sku-1","price":10},{"id":"sku-2","price":20}]}`

func gzipUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write([]byte(catalog))
	zw.Close()
	body := buf.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func corruptProxy(t *testing.T, fault config.FaultConfig) *httptest.Server {
	t.Helper()
	upstream := gzipUpstream(t)
	store := rules.New()
	store.Add(rules.Rule{ID: "corrupt", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100, Fault: fault})
	cfg := &config.Config{Proxy: config.ProxyConfig{UpstreamURL: upstream.URL}}
	srv := httptest.NewServer(proxy.New(cfg, store, traffic.New(10), traffic.NewBroadcaster(), metrics.New(prometheus.NewRegistry())))
	t.Cleanup(srv.Close)
	return srv
}

// getGzip requests with an explicit Accept-Encoding so neither Go transport decodes.
func getGzip(t *testing.T, url string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest("GET", url+"/api/catalog", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading body failed (Content-Length mismatch?): %v", err)
	}
	if cl := resp.Header.Get("Content-Length"); cl != strconv.Itoa(len(b)) {
		t.Errorf("Content-Length %q does not match body of %d bytes", cl, len(b))
	}
	return resp, b
}

func TestProxyCorrupt_DecodedGzipRoundTrip(t *testing.T) {
	srv := corruptProxy(t, config.FaultConfig{Type: "body_corrupt", Mode: "truncate", TruncateBytes: 12, Compressed: "decoded"})
	resp, b := getGzip(t, srv.URL)
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatal("response must stay gzip-encoded")
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("client must receive valid gzip: %v", err)
	}
	got, err := io.ReadAll(zr)
	if err != nil || string(got) != catalog[:12] {
		t.Errorf("decoded content: want %q, got %q (%v)", catalog[:12], got, err)
	}
}

func TestProxyCorrupt_RawGzipAndContentLength(t *testing.T) {
	for _, mode := range []string{"empty", "random_bytes", "json_invalid", "truncate"} {
		t.Run(mode, func(t *testing.T) {
			srv := corruptProxy(t, config.FaultConfig{Type: "body_corrupt", Mode: mode, TruncateBytes: 5})
			getGzip(t, srv.URL) // asserts Content-Length matches and the body reads without error
		})
	}
}
