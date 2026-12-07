//go:build integration

// Integration tests need Docker. Run with:
//
//	go test -tags integration ./...
//
// SABOTEUR_IMAGE overrides the image (default DefaultImage), e.g. an image built from
// this repository: docker build -f docker/Dockerfile -t saboteur:dev . && SABOTEUR_IMAGE=saboteur:dev
package testcontainer_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/vadimsemenykv/saboteur/client"
	"github.com/vadimsemenykv/saboteur/testcontainer"
)

func image() string {
	if img := os.Getenv("SABOTEUR_IMAGE"); img != "" {
		return img
	}
	return testcontainer.DefaultImage
}

// hostUpstream is a server on the test host that the container reaches through
// host port access.
func hostUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "upstream:"+r.URL.Path)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestRun_ProxiesToHostUpstreamAndInjectsFaults(t *testing.T) {
	ctx := context.Background()
	upstream := hostUpstream(t)

	ctr, err := testcontainer.Run(ctx,
		testcontainer.WithImage(image()),
		testcontainer.WithUpstream(upstream.URL),
		testcontainer.WithAPIKey("it-secret"),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctr.Terminate(context.Background()) })

	proxyURL, err := ctr.ProxyURL(ctx)
	if err != nil {
		t.Fatal(err)
	}
	controlURL, err := ctr.ControlURL(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if code, body := get(t, proxyURL+"/api/payment"); code != 200 || body != "upstream:/api/payment" {
		t.Fatalf("passthrough: %d %q", code, body)
	}

	c := ctr.Client()
	if h, err := c.Health(ctx); err != nil || h.Status != "ok" {
		t.Fatalf("health: %+v %v", h, err)
	}
	if _, err := client.New(controlURL).ListRules(ctx); err == nil {
		t.Error("control API must require the API key")
	}

	_, err = c.CreateRule(ctx, client.Rule{
		ID: "payment-errors", Enabled: true, Priority: 1, Percentage: 100,
		Match: client.Match{Path: "/api/payment"},
		Fault: client.Fault{Type: client.FaultError, StatusCode: 503},
	})
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := get(t, proxyURL+"/api/payment"); code != 503 {
		t.Errorf("want injected 503, got %d", code)
	}
	if code, _ := get(t, proxyURL+"/api/catalog"); code != 200 {
		t.Errorf("other paths must pass through, got %d", code)
	}

	faults, err := c.Traffic(ctx, client.TrafficQuery{FaultOnly: true})
	if err != nil || len(faults) != 1 || faults[0].MatchedRuleID != "payment-errors" {
		t.Errorf("traffic: %+v %v", faults, err)
	}

	if err := c.DeleteRule(ctx, "payment-errors"); err != nil {
		t.Fatal(err)
	}
	if code, _ := get(t, proxyURL+"/api/payment"); code != 200 {
		t.Errorf("after delete want 200, got %d", code)
	}
}

func TestRun_WithConfigFile(t *testing.T) {
	ctx := context.Background()
	upstream := hostUpstream(t)

	cfg := filepath.Join(t.TempDir(), "saboteur.yaml")
	os.WriteFile(cfg, []byte(`
rules:
  - id: from-config
    enabled: true
    percentage: 100
    match: { path_prefix: "/api/orders" }
    fault: { type: error, status_code: 418 }
`), 0o644)

	ctr, err := testcontainer.Run(ctx,
		testcontainer.WithImage(image()),
		testcontainer.WithConfigFile(cfg),
		testcontainer.WithUpstream(upstream.URL),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctr.Terminate(context.Background()) })

	r, err := ctr.Client().GetRule(ctx, "from-config")
	if err != nil || r.Source != "config" {
		t.Fatalf("config rule: %+v %v", r, err)
	}
	proxyURL, _ := ctr.ProxyURL(ctx)
	if code, _ := get(t, proxyURL+"/api/orders/1"); code != 418 {
		t.Errorf("want 418 from config rule, got %d", code)
	}
}
