package proxy_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/proxy"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

// upstreamRecorder stores what the upstream received.
type upstreamRecorder struct {
	mu       sync.Mutex
	body     []byte
	length   int64
	encoding string
	calls    int
}

func (u *upstreamRecorder) handler(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	u.body, u.length, u.encoding = b, r.ContentLength, r.Header.Get("Content-Encoding")
	u.calls++
	u.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}

func newBodyStack(t *testing.T, limit int64) (*httptest.Server, *rules.Store, *upstreamRecorder) {
	t.Helper()
	up := &upstreamRecorder{}
	upstream := httptest.NewServer(http.HandlerFunc(up.handler))
	t.Cleanup(upstream.Close)
	store := rules.New(rules.WithMaxMatchBodyBytes(limit))
	cfg := &config.Config{Proxy: config.ProxyConfig{UpstreamURL: upstream.URL}}
	h := proxy.New(cfg, store, traffic.New(100), traffic.NewBroadcaster(), metrics.New(prometheus.NewRegistry()))
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv, store, up
}

func addBodyRule(t *testing.T, s *rules.Store, fault config.FaultConfig, body *config.BodyMatch) {
	t.Helper()
	err := s.Add(rules.Rule{ID: "body", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match: config.MatchConfig{Path: "/api/payment", Methods: []string{"POST"}, Body: body}, Fault: fault})
	if err != nil {
		t.Fatal(err)
	}
}

func postTo(t *testing.T, url string, body []byte, headers map[string]string, chunked bool) *http.Response {
	t.Helper()
	var rd io.Reader = bytes.NewReader(body)
	if chunked {
		rd = io.MultiReader(bytes.NewReader(body)) // unknown length -> chunked
	}
	req, _ := http.NewRequest("POST", url+"/api/payment", rd)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// TestProxyBody_UpstreamGetsBodyUnchanged: whatever the body rule decides, the upstream
// receives the exact bytes the client sent.
func TestProxyBody_UpstreamGetsBodyUnchanged(t *testing.T) {
	// header_inject lets a matching request still reach the upstream.
	inject := config.FaultConfig{Type: "header_inject", ApplyTo: "request", Headers: map[string]string{"X-Matched": "1"}}
	card := []byte(`{"payment":{"method":"card","number":"card_4242"},"pad":"` + strings.Repeat("é", 50) + `"}`)
	cash := []byte(`{"payment":{"method":"cash"}}`)
	large := []byte(`{"payment":{"method":"card"},"blob":"` + strings.Repeat("z", 5000) + `"}`)

	cases := []struct {
		name    string
		body    []byte
		chunked bool
	}{
		{"matching body", card, false},
		{"non-matching body", cash, false},
		{"over limit (Content-Length)", large, false},
		{"over limit (chunked)", large, true},
		{"empty body", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, store, up := newBodyStack(t, 1024)
			addBodyRule(t, store, inject, &config.BodyMatch{JSON: &config.JSONMatch{Path: "$.payment.method", Equals: "card"}})
			resp := postTo(t, srv.URL, tc.body, map[string]string{"Content-Type": "application/json"}, tc.chunked)
			if resp.StatusCode != 200 {
				t.Fatalf("status %d", resp.StatusCode)
			}
			if !bytes.Equal(up.body, tc.body) {
				t.Errorf("upstream body differs: sent %d bytes, got %d", len(tc.body), len(up.body))
			}
			if !tc.chunked && up.length != int64(len(tc.body)) {
				t.Errorf("Content-Length changed: want %d, got %d", len(tc.body), up.length)
			}
		})
	}
}

func TestProxyBody_FaultOnlyForMatchingBody(t *testing.T) {
	srv, store, up := newBodyStack(t, 0)
	addBodyRule(t, store, config.FaultConfig{Type: "error", StatusCode: 503},
		&config.BodyMatch{JSON: &config.JSONMatch{Path: "$.payment.method", Equals: "card"}})

	if c := postTo(t, srv.URL, []byte(`{"payment":{"method":"card"}}`), map[string]string{"Content-Type": "application/json"}, false).StatusCode; c != 503 {
		t.Errorf("card payment: want 503, got %d", c)
	}
	if c := postTo(t, srv.URL, []byte(`{"payment":{"method":"paypal"}}`), map[string]string{"Content-Type": "application/json"}, false).StatusCode; c != 200 {
		t.Errorf("paypal payment: want 200, got %d", c)
	}
	if c := postTo(t, srv.URL, []byte(`{"payment":`), map[string]string{"Content-Type": "application/json"}, false).StatusCode; c != 200 {
		t.Errorf("invalid JSON: want passthrough 200, got %d", c)
	}
	if up.calls != 2 {
		t.Errorf("upstream calls: want 2, got %d", up.calls)
	}
}

func TestProxyBody_GzipRequest(t *testing.T) {
	srv, store, up := newBodyStack(t, 0)
	addBodyRule(t, store, config.FaultConfig{Type: "header_inject", ApplyTo: "request", Headers: map[string]string{"X-M": "1"}},
		&config.BodyMatch{Contains: "card"})
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write([]byte(`{"payment":{"method":"card"}}`))
	zw.Close()
	compressed := buf.Bytes()

	postTo(t, srv.URL, compressed, map[string]string{"Content-Type": "application/json", "Content-Encoding": "gzip"}, false)
	if !bytes.Equal(up.body, compressed) || up.encoding != "gzip" {
		t.Errorf("upstream must receive the original gzip body (enc=%q, %d vs %d bytes)", up.encoding, len(up.body), len(compressed))
	}
	if up.length != int64(len(compressed)) {
		t.Errorf("Content-Length: want %s, got %d", strconv.Itoa(len(compressed)), up.length)
	}
}
