package proxy_test

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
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

type expiryStack struct {
	h     http.Handler
	store *rules.Store
	tlog  *traffic.Log
	bc    *traffic.Broadcaster
	met   *metrics.Metrics
}

func newExpiryStack(t *testing.T, opts ...rules.Option) *expiryStack {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)
	s := &expiryStack{
		store: rules.New(opts...),
		tlog:  traffic.New(500),
		bc:    traffic.NewBroadcaster(),
		met:   metrics.New(prometheus.NewRegistry()),
	}
	s.store.SetExpiryHook(proxy.ExpiryRecorder(s.store, s.tlog, s.bc, s.met))
	cfg := &config.Config{Proxy: config.ProxyConfig{UpstreamURL: upstream.URL}}
	s.h = proxy.New(cfg, s.store, s.tlog, s.bc, s.met)
	return s
}

func (s *expiryStack) addRule(t *testing.T, id string, exp *config.ExpiryConfig) {
	t.Helper()
	err := s.store.Add(rules.Rule{
		ID: id, Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Match:  config.MatchConfig{Path: "/api/payment"},
		Fault:  config.FaultConfig{Type: "error", StatusCode: 503},
		Expiry: exp,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.met.SetActiveRules(float64(s.store.CountEnabled()))
}

func (s *expiryStack) events() []traffic.Entry {
	var out []traffic.Entry
	for _, e := range s.tlog.List(0, "", false) {
		if e.Event == traffic.EventRuleExpired {
			out = append(out, e)
		}
	}
	return out
}

func TestProxyExpiry_AfterFaults_Disable(t *testing.T) {
	s := newExpiryStack(t)
	sse, cancel := s.bc.Subscribe()
	defer cancel()
	s.addRule(t, "payment-errors", &config.ExpiryConfig{AfterFaults: 2, Action: "disable"})

	codes := []int{}
	for i := 0; i < 3; i++ {
		codes = append(codes, do(s.h, "GET", "/api/payment", nil).StatusCode)
	}
	if codes[0] != 503 || codes[1] != 503 || codes[2] != 200 {
		t.Fatalf("want [503 503 200], got %v", codes)
	}

	evs := s.events()
	if len(evs) != 1 || evs[0].RuleID != "payment-errors" || evs[0].Reason != "faults" {
		t.Fatalf("want one rule_expired(faults) event in traffic log, got %+v", evs)
	}
	gotSSE := false
	for len(sse) > 0 {
		if e := <-sse; e.Event == traffic.EventRuleExpired && e.RuleID == "payment-errors" {
			gotSSE = true
		}
	}
	if !gotSSE {
		t.Error("rule_expired event was not published to SSE")
	}
	if v := testutil.ToFloat64(s.met.RulesExpired.WithLabelValues("faults")); v != 1 {
		t.Errorf("rules_expired_total{faults}: want 1, got %v", v)
	}
	if v := testutil.ToFloat64(s.met.ActiveRules); v != 0 {
		t.Errorf("rules_active after expiry: want 0, got %v", v)
	}
	r, ok := s.store.Get("payment-errors")
	if !ok || r.Enabled || r.FaultsApplied != 2 {
		t.Errorf("want disabled rule with 2 faults, got ok=%v %+v", ok, r)
	}
}

func TestProxyExpiry_AfterMs_Delete_ByTicker(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	s := newExpiryStack(t, rules.WithClock(clock))
	s.addRule(t, "payment-errors", &config.ExpiryConfig{AfterMs: 300000, Action: "delete"})

	if c := do(s.h, "GET", "/api/payment", nil).StatusCode; c != 503 {
		t.Fatalf("want 503 before expiry, got %d", c)
	}
	mu.Lock()
	now = now.Add(5 * time.Minute)
	mu.Unlock()
	if n := s.store.ExpireDue(); n != 1 { // what the 1s ticker does, without traffic
		t.Fatalf("want 1 rule expired by ticker, got %d", n)
	}
	if _, ok := s.store.Get("payment-errors"); ok {
		t.Error("delete action must remove the rule")
	}
	if c := do(s.h, "GET", "/api/payment", nil).StatusCode; c != 200 {
		t.Errorf("want 200 after expiry, got %d", c)
	}
	evs := s.events()
	if len(evs) != 1 || evs[0].Reason != "time" {
		t.Fatalf("want one rule_expired(time) event, got %+v", evs)
	}
	if v := testutil.ToFloat64(s.met.RulesExpired.WithLabelValues("time")); v != 1 {
		t.Errorf("rules_expired_total{time}: want 1, got %v", v)
	}
}

// TestProxyExpiry_AfterFaultsOne_100ParallelRequests sends 100 concurrent HTTP requests
// through a real proxy listener; exactly one may get the fault. Run with -race.
func TestProxyExpiry_AfterFaultsOne_100ParallelRequests(t *testing.T) {
	s := newExpiryStack(t)
	s.addRule(t, "once", &config.ExpiryConfig{AfterFaults: 1})
	srv := httptest.NewServer(s.h)
	defer srv.Close()

	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 100}}
	var faults, ok atomic.Int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			resp, err := client.Get(srv.URL + "/api/payment")
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			switch resp.StatusCode {
			case 503:
				faults.Add(1)
			case 200:
				ok.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if faults.Load() != 1 || ok.Load() != 99 {
		t.Errorf("want 1 fault and 99 passthrough, got %d faults and %d ok", faults.Load(), ok.Load())
	}
	if n := len(s.events()); n != 1 {
		t.Errorf("want 1 rule_expired event, got %d", n)
	}
}
