//go:build integration

package checkout_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vadimsemenykv/saboteur/client"
	"github.com/vadimsemenykv/saboteur/testcontainer"

	checkout "github.com/vadimsemenykv/saboteur/examples/go-testcontainers"
)

// TestCheckoutResilience runs the checkout service against a fake payment provider
// with Saboteur in between: service -> Saboteur (container) -> provider (this process).
func TestCheckoutResilience(t *testing.T) {
	ctx := context.Background()

	// Fake payment provider on the test host.
	var providerCalls atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls.Add(1)
		w.Write([]byte(`{"ok":true}`))
	}))
	defer provider.Close()

	opts := []testcontainer.Option{testcontainer.WithUpstream(provider.URL)}
	if img := os.Getenv("SABOTEUR_IMAGE"); img != "" {
		opts = append(opts, testcontainer.WithImage(img))
	}
	sab, err := testcontainer.Run(ctx, opts...)
	if err != nil {
		t.Fatal(err)
	}
	defer sab.Terminate(ctx)

	proxyURL, err := sab.ProxyURL(ctx)
	if err != nil {
		t.Fatal(err)
	}
	svc := &checkout.Service{PaymentURL: proxyURL, Retries: 2, Backoff: 50 * time.Millisecond}
	faults := sab.Client()

	// Every scenario starts from a clean slate.
	reset := func(t *testing.T) {
		t.Helper()
		if err := faults.ResetRules(ctx); err != nil {
			t.Fatal(err)
		}
		if err := faults.ClearTraffic(ctx); err != nil {
			t.Fatal(err)
		}
		providerCalls.Store(0)
	}
	paymentDown := func(expiry *client.Expiry) client.Rule {
		return client.Rule{
			ID: "payment-errors", Enabled: true, Priority: 1, Percentage: 100,
			Match:  client.Match{Path: "/api/payment", Methods: []string{"POST"}},
			Fault:  client.Fault{Type: client.FaultError, StatusCode: 503},
			Expiry: expiry,
		}
	}

	t.Run("happy path", func(t *testing.T) {
		reset(t)
		res, err := svc.Checkout(ctx, "order-1", 4200)
		if err != nil || res.Status != checkout.StatusPaid || res.Attempts != 1 {
			t.Fatalf("got %+v, %v", res, err)
		}
	})

	t.Run("retries transient 503", func(t *testing.T) {
		reset(t)
		// Two 503s, then the rule expires and traffic flows again.
		if _, err := faults.CreateRule(ctx, paymentDown(&client.Expiry{AfterFaults: 2})); err != nil {
			t.Fatal(err)
		}
		res, err := svc.Checkout(ctx, "order-2", 4200)
		if err != nil || res.Status != checkout.StatusPaid || res.Attempts != 3 {
			t.Fatalf("want paid after 3 attempts, got %+v, %v", res, err)
		}
		if n := providerCalls.Load(); n != 1 {
			t.Errorf("provider should see only the successful attempt, got %d calls", n)
		}
	})

	t.Run("falls back when payment provider is down", func(t *testing.T) {
		reset(t)
		if _, err := faults.CreateRule(ctx, paymentDown(nil)); err != nil {
			t.Fatal(err)
		}
		res, err := svc.Checkout(ctx, "order-3", 4200)
		if err != nil || res.Status != checkout.StatusQueued || res.Attempts != 3 {
			t.Fatalf("want queued after 3 attempts, got %+v, %v", res, err)
		}
		if n := providerCalls.Load(); n != 0 {
			t.Errorf("provider must not be reached, got %d calls", n)
		}
		applied, _ := faults.Traffic(ctx, client.TrafficQuery{FaultOnly: true})
		if len(applied) != 3 {
			t.Errorf("want 3 injected faults in the traffic log, got %d", len(applied))
		}
	})
}
