// Package checkout is a small example service for the Saboteur Testcontainers example.
//
// Checkout charges an order through a payment provider. It retries transient 5xx
// errors and, when the provider stays down, falls back to accepting the order and
// queueing the payment for later.
package checkout

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Result statuses.
const (
	StatusPaid   = "paid"
	StatusQueued = "queued" // fallback: payment provider unavailable
)

// Service charges orders through the payment provider at PaymentURL.
type Service struct {
	PaymentURL string // base URL of the payment provider; in tests, the Saboteur proxy
	HTTP       *http.Client
	Retries    int           // extra attempts after the first one
	Backoff    time.Duration // pause between attempts
}

// Result is the outcome of Checkout.
type Result struct {
	Status   string
	Attempts int
}

// Checkout charges amount for orderID.
func (s *Service) Checkout(ctx context.Context, orderID string, amount int) (Result, error) {
	attempts := 0
	for i := 0; i <= s.Retries; i++ {
		attempts++
		code, err := s.charge(ctx, orderID, amount)
		switch {
		case err == nil && code < 300:
			return Result{Status: StatusPaid, Attempts: attempts}, nil
		case err == nil && code < 500:
			return Result{Attempts: attempts}, fmt.Errorf("payment rejected with status %d", code)
		}
		// 5xx or network error: retry after a pause.
		select {
		case <-ctx.Done():
			return Result{Attempts: attempts}, ctx.Err()
		case <-time.After(s.Backoff):
		}
	}
	return Result{Status: StatusQueued, Attempts: attempts}, nil
}

func (s *Service) charge(ctx context.Context, orderID string, amount int) (int, error) {
	body, _ := json.Marshal(map[string]any{"order_id": orderID, "amount": amount, "method": "card"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.PaymentURL+"/api/payment", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	hc := s.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}
