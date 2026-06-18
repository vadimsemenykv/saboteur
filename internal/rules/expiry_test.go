package rules_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/rules"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// hookRecorder collects expiry events.
type hookRecorder struct {
	mu     sync.Mutex
	events []rules.ExpiryEvent
}

func (h *hookRecorder) fn(ev rules.ExpiryEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, ev)
}

func (h *hookRecorder) all() []rules.ExpiryEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]rules.ExpiryEvent(nil), h.events...)
}

func newExpiryStore(t *testing.T) (*rules.Store, *fakeClock, *hookRecorder) {
	t.Helper()
	clk := newFakeClock()
	s := rules.New(rules.WithClock(clk.Now))
	h := &hookRecorder{}
	s.SetExpiryHook(h.fn)
	return s, clk, h
}

func expRule(id string, exp *config.ExpiryConfig) rules.Rule {
	return rules.Rule{
		ID: id, Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: 100,
		Fault:  config.FaultConfig{Type: "error", StatusCode: 503},
		Expiry: exp,
	}
}

func eval(s *rules.Store) (*rules.Rule, bool) {
	return rules.Evaluate(s, httptest.NewRequest("GET", "/api/payment", nil))
}

func TestExpiry_TimeTrigger_Disable(t *testing.T) {
	s, clk, h := newExpiryStore(t)
	s.Add(expRule("r", &config.ExpiryConfig{AfterMs: 1000, Action: "disable"}))

	if _, ok := eval(s); !ok {
		t.Fatal("rule should apply before after_ms")
	}
	clk.Advance(999 * time.Millisecond)
	if _, ok := eval(s); !ok {
		t.Fatal("rule should still apply at 999ms")
	}
	clk.Advance(time.Millisecond)
	if r, ok := eval(s); ok {
		t.Fatalf("rule should have expired at 1000ms, got %s", r.ID)
	}

	got, ok := s.Get("r")
	if !ok {
		t.Fatal("disable must keep the rule")
	}
	if got.Enabled {
		t.Error("rule must be disabled after expiry")
	}
	if got.ExpiresAt != nil {
		t.Error("disabled rule must not report expires_at")
	}
	evs := h.all()
	if len(evs) != 1 || evs[0].RuleID != "r" || evs[0].Reason != rules.ReasonTime || evs[0].Action != "disable" {
		t.Errorf("unexpected events: %+v", evs)
	}
}

func TestExpiry_TimeTrigger_DeleteWithoutTraffic(t *testing.T) {
	s, clk, h := newExpiryStore(t)
	s.Add(expRule("r", &config.ExpiryConfig{AfterMs: 500, Action: "delete"}))

	if n := s.ExpireDue(); n != 0 {
		t.Fatalf("nothing due yet, expired %d", n)
	}
	clk.Advance(500 * time.Millisecond)
	if n := s.ExpireDue(); n != 1 {
		t.Fatalf("want 1 expired by ticker, got %d", n)
	}
	if _, ok := s.Get("r"); ok {
		t.Error("delete action must remove the rule")
	}
	if evs := h.all(); len(evs) != 1 || evs[0].Reason != rules.ReasonTime || evs[0].Action != "delete" {
		t.Errorf("unexpected events: %+v", evs)
	}
	if n := s.ExpireDue(); n != 0 {
		t.Errorf("second ExpireDue must be a no-op, got %d", n)
	}
}

func TestExpiry_FaultsTrigger_Disable(t *testing.T) {
	s, _, h := newExpiryStore(t)
	s.Add(expRule("r", &config.ExpiryConfig{AfterFaults: 3}))

	for i := 1; i <= 3; i++ {
		r, ok := eval(s)
		if !ok {
			t.Fatalf("fault %d should apply", i)
		}
		if r.FaultsApplied != int64(i) {
			t.Errorf("fault %d: FaultsApplied=%d", i, r.FaultsApplied)
		}
	}
	if _, ok := eval(s); ok {
		t.Fatal("4th request must not get the fault")
	}
	got, _ := s.Get("r")
	if got.Enabled {
		t.Error("rule must be disabled (default action)")
	}
	if got.FaultsApplied != 3 {
		t.Errorf("faults_applied: want 3, got %d", got.FaultsApplied)
	}
	if evs := h.all(); len(evs) != 1 || evs[0].Reason != rules.ReasonFaults || evs[0].Action != "disable" {
		t.Errorf("want exactly one faults/disable event, got %+v", evs)
	}
}

func TestExpiry_FaultsTrigger_Delete(t *testing.T) {
	s, _, h := newExpiryStore(t)
	s.Add(expRule("r", &config.ExpiryConfig{AfterFaults: 2, Action: "delete"}))
	eval(s)
	eval(s)
	if _, ok := s.Get("r"); ok {
		t.Error("rule must be deleted right after the last fault")
	}
	if _, ok := eval(s); ok {
		t.Error("deleted rule must not apply")
	}
	if evs := h.all(); len(evs) != 1 || evs[0].Action != "delete" {
		t.Errorf("unexpected events: %+v", evs)
	}
}

func TestExpiry_WhicheverFirst(t *testing.T) {
	t.Run("faults first", func(t *testing.T) {
		s, _, h := newExpiryStore(t)
		s.Add(expRule("r", &config.ExpiryConfig{AfterMs: 60000, AfterFaults: 1}))
		eval(s)
		if evs := h.all(); len(evs) != 1 || evs[0].Reason != rules.ReasonFaults {
			t.Errorf("want faults reason, got %+v", evs)
		}
	})
	t.Run("time first", func(t *testing.T) {
		s, clk, h := newExpiryStore(t)
		s.Add(expRule("r", &config.ExpiryConfig{AfterMs: 100, AfterFaults: 1000}))
		eval(s)
		clk.Advance(100 * time.Millisecond)
		eval(s)
		if evs := h.all(); len(evs) != 1 || evs[0].Reason != rules.ReasonTime {
			t.Errorf("want time reason, got %+v", evs)
		}
	})
}

func TestExpiry_CountsOnlyAppliedFaults(t *testing.T) {
	s, _, h := newExpiryStore(t)
	r := expRule("r", &config.ExpiryConfig{AfterFaults: 1})
	r.Percentage = 0 // matches but never applies
	s.Add(r)
	for i := 0; i < 50; i++ {
		if _, ok := eval(s); ok {
			t.Fatal("percentage 0 must never apply")
		}
	}
	got, _ := s.Get("r")
	if got.FaultsApplied != 0 || !got.Enabled || len(h.all()) != 0 {
		t.Errorf("requests skipped by percentage must not count: %+v", got)
	}
}

func TestExpiry_NonMatchingRequestsDoNotCount(t *testing.T) {
	s, _, _ := newExpiryStore(t)
	r := expRule("r", &config.ExpiryConfig{AfterFaults: 1})
	r.Match = config.MatchConfig{Path: "/only"}
	s.Add(r)
	eval(s) // /api/payment does not match
	if got, _ := s.Get("r"); got.FaultsApplied != 0 || !got.Enabled {
		t.Errorf("non-matching request counted: %+v", got)
	}
}

func TestExpiry_ResetOnReEnable(t *testing.T) {
	s, clk, _ := newExpiryStore(t)
	s.Add(expRule("r", &config.ExpiryConfig{AfterMs: 1000, AfterFaults: 2}))
	eval(s)
	eval(s) // expires by faults
	got, _ := s.Get("r")
	if got.Enabled || got.FaultsApplied != 2 {
		t.Fatalf("expected expired rule with 2 faults, got %+v", got)
	}

	clk.Advance(5 * time.Second)
	got.Enabled = true
	if err := s.Update(got); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get("r")
	if got.FaultsApplied != 0 {
		t.Errorf("counter must reset on enable, got %d", got.FaultsApplied)
	}
	wantExp := clk.Now().Add(time.Second)
	if got.ExpiresAt == nil || !got.ExpiresAt.Equal(wantExp) {
		t.Errorf("timer must restart on enable: want %v, got %v", wantExp, got.ExpiresAt)
	}
	if _, ok := eval(s); !ok {
		t.Error("re-enabled rule must apply again")
	}
}

func TestExpiry_UpdateWhileEnabledKeepsState(t *testing.T) {
	s, clk, _ := newExpiryStore(t)
	s.Add(expRule("r", &config.ExpiryConfig{AfterMs: 1000, AfterFaults: 10}))
	eval(s)
	start := clk.Now()
	clk.Advance(400 * time.Millisecond)

	r, _ := s.Get("r")
	r.Priority = 5
	s.Update(r)
	got, _ := s.Get("r")
	if got.FaultsApplied != 1 {
		t.Errorf("counter must survive update of an enabled rule, got %d", got.FaultsApplied)
	}
	if got.ExpiresAt == nil || !got.ExpiresAt.Equal(start.Add(time.Second)) {
		t.Errorf("timer must survive update of an enabled rule, got %v", got.ExpiresAt)
	}
}

func TestExpiry_ReadOnlyFieldsIgnoredOnWrite(t *testing.T) {
	s, clk, _ := newExpiryStore(t)
	r := expRule("r", &config.ExpiryConfig{AfterMs: 2000})
	bogus := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	r.FaultsApplied = 99
	r.ExpiresAt = &bogus
	s.Add(r)
	got, _ := s.Get("r")
	if got.FaultsApplied != 0 {
		t.Errorf("faults_applied must be ignored on write, got %d", got.FaultsApplied)
	}
	if got.ExpiresAt == nil || !got.ExpiresAt.Equal(clk.Now().Add(2*time.Second)) {
		t.Errorf("expires_at must be computed, got %v", got.ExpiresAt)
	}
}

func TestExpiry_JSONFields(t *testing.T) {
	s, _, _ := newExpiryStore(t)
	s.Add(expRule("with", &config.ExpiryConfig{AfterMs: 1000}))
	s.Add(rules.Rule{ID: "without", Enabled: true, Priority: 2})

	b, _ := json.Marshal(s.List())
	var out []map[string]any
	json.Unmarshal(b, &out)
	if len(out) != 2 {
		t.Fatalf("want 2 rules, got %d", len(out))
	}
	ts, ok := out[0]["expires_at"].(string)
	if !ok {
		t.Fatalf("expires_at missing: %s", b)
	}
	if _, err := time.Parse(time.RFC3339, ts); err != nil {
		t.Errorf("expires_at is not RFC 3339: %q", ts)
	}
	if _, ok := out[0]["faults_applied"]; !ok {
		t.Error("faults_applied missing")
	}
	if _, ok := out[1]["expires_at"]; ok {
		t.Error("rule without expiry must not have expires_at")
	}
	if _, ok := out[1]["expiry"]; ok {
		t.Error("rule without expiry must not have expiry")
	}
}

func TestExpiry_FallsThroughToNextRule(t *testing.T) {
	s, _, _ := newExpiryStore(t)
	s.Add(expRule("first", &config.ExpiryConfig{AfterFaults: 1}))
	second := expRule("second", nil)
	second.Priority = 2
	s.Add(second)

	if r, _ := eval(s); r == nil || r.ID != "first" {
		t.Fatalf("want first, got %v", r)
	}
	if r, _ := eval(s); r == nil || r.ID != "second" {
		t.Fatalf("after expiry want second, got %v", r)
	}
}

// TestExpiry_AfterFaultsOne_ParallelRequests: with after_faults 1 and 100 parallel
// requests exactly one gets the fault. Run with -race.
func TestExpiry_AfterFaultsOne_ParallelRequests(t *testing.T) {
	for _, action := range []string{"disable", "delete"} {
		t.Run(action, func(t *testing.T) {
			s, _, h := newExpiryStore(t)
			s.Add(expRule("r", &config.ExpiryConfig{AfterFaults: 1, Action: action}))

			var applied atomic.Int64
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := 0; i < 100; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					if _, ok := eval(s); ok {
						applied.Add(1)
					}
				}()
			}
			close(start)
			wg.Wait()

			if n := applied.Load(); n != 1 {
				t.Errorf("want exactly 1 request with the fault, got %d", n)
			}
			if evs := h.all(); len(evs) != 1 {
				t.Errorf("want exactly 1 expiry event, got %d", len(evs))
			}
		})
	}
}

func TestRunExpiry_ExpiresWithoutTraffic(t *testing.T) {
	s := rules.New()
	fired := make(chan rules.ExpiryEvent, 1)
	s.SetExpiryHook(func(ev rules.ExpiryEvent) { fired <- ev })
	s.Add(expRule("r", &config.ExpiryConfig{AfterMs: 30}))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.RunExpiry(ctx, 10*time.Millisecond)

	select {
	case ev := <-fired:
		if ev.RuleID != "r" || ev.Reason != rules.ReasonTime {
			t.Errorf("unexpected event %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ticker did not expire the rule")
	}
}

func TestExpiry_ConfigReloadRestartsState(t *testing.T) {
	s, clk, _ := newExpiryStore(t)
	cfgRule := expRule("cfg", &config.ExpiryConfig{AfterFaults: 1, Action: "delete"})
	cfgRule.Source = rules.SourceConfig
	s.ReplaceConfigRules([]rules.Rule{cfgRule})
	eval(s)
	if _, ok := s.Get("cfg"); ok {
		t.Fatal("config rule must be deleted after expiry")
	}
	clk.Advance(time.Minute)
	s.ReplaceConfigRules([]rules.Rule{cfgRule}) // SIGHUP
	got, ok := s.Get("cfg")
	if !ok || !got.Enabled || got.FaultsApplied != 0 {
		t.Errorf("config rule must come back fresh on reload, got ok=%v %+v", ok, got)
	}
}
