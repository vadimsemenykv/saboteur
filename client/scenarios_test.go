package client_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/vadimsemenykv/saboteur/client"
	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/control"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

func controlServer(t *testing.T) (*client.Client, *rules.Store, *traffic.Broadcaster) {
	t.Helper()
	store := rules.New()
	bc := traffic.NewBroadcaster()
	h := control.NewRouter(&config.Config{}, store, traffic.New(10), bc, metrics.New(prometheus.NewRegistry()))
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return client.New(srv.URL), store, bc
}

func TestScenarios_EndToEnd(t *testing.T) {
	c, store, _ := controlServer(t)
	ctx := context.Background()
	for _, id := range []string{"payment-errors", "catalog-latency", "other"} {
		store.Add(rules.Rule{ID: id, Percentage: 100, Fault: config.FaultConfig{Type: "error"}})
	}
	store.SetEnabled([]string{"other"}, true)

	sc, err := c.CreateScenario(ctx, client.Scenario{ID: "payment-outage", Description: "down",
		Rules: []string{"payment-errors", "catalog-latency"}})
	if err != nil || sc.Active || sc.Source != "runtime" {
		t.Fatalf("create: %+v %v", sc, err)
	}
	if _, err := c.CreateScenario(ctx, client.Scenario{ID: "bad", Rules: []string{"ghost"}}); err == nil {
		t.Error("unknown rule must fail")
	} else if apiErr := new(client.APIError); !errors.As(err, &apiErr) || apiErr.StatusCode != 400 {
		t.Errorf("want 400, got %v", err)
	}

	if sc, err = c.ActivateScenario(ctx, "payment-outage", false); err != nil || !sc.Active {
		t.Fatalf("activate: %+v %v", sc, err)
	}
	if r, _ := store.Get("other"); !r.Enabled {
		t.Error("non-exclusive activate must keep other rules")
	}
	if sc, err = c.ActivateScenario(ctx, "payment-outage", true); err != nil || !sc.Active {
		t.Fatalf("exclusive activate: %+v %v", sc, err)
	}
	if r, _ := store.Get("other"); r.Enabled {
		t.Error("exclusive activate must disable other rules")
	}
	if sc, err = c.DeactivateScenario(ctx, "payment-outage"); err != nil || sc.Active {
		t.Fatalf("deactivate: %+v %v", sc, err)
	}

	list, err := c.ListScenarios(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v %v", list, err)
	}
	if sc, err = c.ReplaceScenario(ctx, "payment-outage", client.Scenario{Rules: []string{"other"}}); err != nil || len(sc.Rules) != 1 {
		t.Fatalf("replace: %+v %v", sc, err)
	}
	if got, err := c.GetScenario(ctx, "payment-outage"); err != nil || got.Rules[0] != "other" {
		t.Fatalf("get: %+v %v", got, err)
	}
	if err := c.DeleteScenario(ctx, "payment-outage"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetScenario(ctx, "payment-outage"); !client.IsNotFound(err) {
		t.Errorf("want not found, got %v", err)
	}
}

func TestStreamTraffic_ReceivesEntriesUntilCancel(t *testing.T) {
	c, _, bc := controlServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan client.TrafficEntry, 10)
	done := make(chan error, 1)
	go func() {
		done <- c.StreamTraffic(ctx, func(e client.TrafficEntry) error {
			got <- e
			return nil
		})
	}()

	// Publish until the subscriber is registered and receives the first entry.
	deadline := time.After(3 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	var first client.TrafficEntry
wait:
	for {
		select {
		case first = <-got:
			break wait
		case <-tick.C:
			bc.Publish(traffic.Entry{ID: "req-1", Method: "GET", Path: "/x", ResponseStatus: 503,
				FaultApplied: &traffic.FaultDetail{Type: "error", StatusCode: 503}})
		case <-deadline:
			t.Fatal("no entry received from stream")
		}
	}
	if first.ID != "req-1" || first.FaultApplied == nil || first.ResponseStatus != 503 {
		t.Errorf("unexpected entry %+v", first)
	}

	bc.Publish(traffic.Entry{ID: "ev-1", Event: traffic.EventRuleExpired, RuleID: "r", Reason: "time"})
	for {
		e := <-got
		if e.ID == "ev-1" {
			if e.Event != client.EventRuleExpired || e.RuleID != "r" {
				t.Errorf("unexpected event %+v", e)
			}
			break
		}
	}

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("want context.Canceled, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("StreamTraffic did not return after cancel")
	}
}

func TestStreamTraffic_ParsesSSEAndStopsOnCallbackError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		stream := strings.Join([]string{
			": comment",
			"event: message",
			`data: {"id":"a","method":"GET","path":"/a","response_status":200}`,
			"",
			`data: {"id":"b","method":"GET",`,
			`data: "path":"/b","response_status":200}`,
			"",
			`data: {"id":"c","method":"GET","path":"/c","response_status":200}`,
			"",
			`data: {"id":"incomplete"}`, // no blank line before EOF: discarded per SSE
		}, "\n")
		w.Write([]byte(stream + "\n"))
	}))
	defer srv.Close()

	var ids []string
	stop := errors.New("stop")
	err := client.New(srv.URL).StreamTraffic(context.Background(), func(e client.TrafficEntry) error {
		ids = append(ids, e.ID)
		if e.ID == "b" {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || strings.Join(ids, ",") != "a,b" {
		t.Errorf("want ids a,b and stop error, got %v %v", ids, err)
	}

	// Server closing the stream is reported.
	ids = nil
	err = client.New(srv.URL).StreamTraffic(context.Background(), func(e client.TrafficEntry) error {
		ids = append(ids, e.ID)
		return nil
	})
	if err == nil || len(ids) != 3 {
		t.Errorf("want 3 entries and a closed-stream error, got %v %v", ids, err)
	}
}

func TestStreamTraffic_HTTPError(t *testing.T) {
	srv, _ := fakeAPI(t, 503, "too many SSE clients")
	err := client.New(srv.URL).StreamTraffic(context.Background(), func(client.TrafficEntry) error { return nil })
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 503 {
		t.Errorf("want 503 APIError, got %v", err)
	}
}
