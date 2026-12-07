package rules_test

import (
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/rules"
)

func actRule(pct int, act *config.ActivationConfig) rules.Rule {
	return rules.Rule{
		ID: "r", Enabled: true, Priority: 1, Source: rules.SourceRuntime, Percentage: pct,
		Match:      config.MatchConfig{Path: "/api/payment"},
		Fault:      config.FaultConfig{Type: "error", StatusCode: 503},
		Activation: act,
	}
}

func newActStore(t *testing.T, r rules.Rule) (*rules.Store, *fakeClock) {
	t.Helper()
	clk := newFakeClock()
	s := rules.New(rules.WithClock(clk.Now))
	if err := s.Add(r); err != nil {
		t.Fatal(err)
	}
	return s, clk
}

func effective(t *testing.T, s *rules.Store) float64 {
	t.Helper()
	r, ok := s.Get("r")
	if !ok {
		t.Fatal("rule missing")
	}
	return r.EffectivePercentage
}

func applied(s *rules.Store, n int) int {
	got := 0
	for i := 0; i < n; i++ {
		if _, ok := eval(s); ok {
			got++
		}
	}
	return got
}

func TestActivation_AfterMatches(t *testing.T) {
	s, _ := newActStore(t, actRule(100, &config.ActivationConfig{AfterMatches: 3}))
	if p := effective(t, s); p != 0 {
		t.Errorf("before any match: want 0, got %v", p)
	}
	for i := 1; i <= 3; i++ {
		if _, ok := eval(s); ok {
			t.Fatalf("matching request %d must pass clean", i)
		}
	}
	if p := effective(t, s); p != 100 {
		t.Errorf("after 3 matches: want 100, got %v", p)
	}
	if got := applied(s, 5); got != 5 {
		t.Errorf("after the clean phase every request gets the fault, got %d/5", got)
	}
}

func TestActivation_AfterMatchesCountsBeforePercentage(t *testing.T) {
	// Percentage 50 would skip some requests, but all 4 matches are counted.
	s, _ := newActStore(t, actRule(50, &config.ActivationConfig{AfterMatches: 4}))
	if got := applied(s, 4); got != 0 {
		t.Fatalf("clean phase applied %d faults", got)
	}
	if p := effective(t, s); p != 50 {
		t.Errorf("after 4 matches the rule percentage applies, got %v", p)
	}
}

func TestActivation_NonMatchingRequestsNotCounted(t *testing.T) {
	s, _ := newActStore(t, actRule(100, &config.ActivationConfig{AfterMatches: 1}))
	for i := 0; i < 5; i++ {
		rules.Evaluate(s, httptest.NewRequest("GET", "/other", nil))
	}
	if _, ok := eval(s); ok {
		t.Error("first matching request must still pass clean")
	}
	if _, ok := eval(s); !ok {
		t.Error("second matching request must get the fault")
	}
}

func TestActivation_RampShape(t *testing.T) {
	s, clk := newActStore(t, actRule(0, &config.ActivationConfig{
		Ramp: &config.RampConfig{FromPercentage: 0, ToPercentage: 50, OverMs: 60000},
	}))
	steps := []struct {
		after time.Duration
		want  float64
	}{
		{0, 0},
		{15 * time.Second, 12.5},
		{15 * time.Second, 25},
		{15 * time.Second, 37.5},
		{15 * time.Second, 50},
		{time.Hour, 50}, // holds at to_percentage
	}
	for _, st := range steps {
		clk.Advance(st.after)
		if p := effective(t, s); p != st.want {
			t.Errorf("t=%v: want %v%%, got %v%%", clk.Now().Sub(newFakeClock().Now()), st.want, p)
		}
	}
}

func TestActivation_RampDescending(t *testing.T) {
	s, clk := newActStore(t, actRule(0, &config.ActivationConfig{
		Ramp: &config.RampConfig{FromPercentage: 80, ToPercentage: 20, OverMs: 1000},
	}))
	clk.Advance(500 * time.Millisecond)
	if p := effective(t, s); p != 50 {
		t.Errorf("mid-ramp: want 50, got %v", p)
	}
}

func TestActivation_RampStartsAfterAfterMatches(t *testing.T) {
	s, clk := newActStore(t, actRule(0, &config.ActivationConfig{
		AfterMatches: 2,
		Ramp:         &config.RampConfig{FromPercentage: 10, ToPercentage: 90, OverMs: 1000},
	}))
	clk.Advance(10 * time.Second) // time before the clean phase ends does not count
	eval(s)
	eval(s)
	if p := effective(t, s); p != 10 {
		t.Errorf("ramp not started yet: want from_percentage 10, got %v", p)
	}
	eval(s) // 3rd match starts the ramp
	clk.Advance(500 * time.Millisecond)
	if p := effective(t, s); p != 50 {
		t.Errorf("500ms into the ramp: want 50, got %v", p)
	}
	clk.Advance(500 * time.Millisecond)
	if p := effective(t, s); p != 90 {
		t.Errorf("end of ramp: want 90, got %v", p)
	}
}

func TestActivation_RampEndsAreDeterministicAndPercentageIgnored(t *testing.T) {
	// percentage 100 is ignored while a ramp is set.
	s, clk := newActStore(t, actRule(100, &config.ActivationConfig{
		Ramp: &config.RampConfig{FromPercentage: 0, ToPercentage: 100, OverMs: 1000},
	}))
	if got := applied(s, 200); got != 0 {
		t.Errorf("at 0%% no request may get the fault, got %d", got)
	}
	clk.Advance(time.Second)
	if got := applied(s, 200); got != 200 {
		t.Errorf("at 100%% every request gets the fault, got %d", got)
	}
}

func TestActivation_RampMidpointIsProbabilistic(t *testing.T) {
	s, clk := newActStore(t, actRule(0, &config.ActivationConfig{
		Ramp: &config.RampConfig{FromPercentage: 0, ToPercentage: 100, OverMs: 1000},
	}))
	clk.Advance(500 * time.Millisecond)
	if got := applied(s, 2000); got < 800 || got > 1200 {
		t.Errorf("at 50%% expected about 1000/2000 faults, got %d", got)
	}
}

func TestActivation_ResetOnEnableAndUpdate(t *testing.T) {
	s, clk := newActStore(t, actRule(100, &config.ActivationConfig{
		AfterMatches: 2,
		Ramp:         &config.RampConfig{FromPercentage: 0, ToPercentage: 100, OverMs: 1000},
	}))
	progress := func() {
		eval(s)
		eval(s)
		eval(s) // ramp starts
		clk.Advance(time.Second)
		if p := effective(t, s); p != 100 {
			t.Fatalf("setup: want 100, got %v", p)
		}
	}

	progress()
	s.SetEnabled([]string{"r"}, false)
	s.SetEnabled([]string{"r"}, true)
	if p := effective(t, s); p != 0 {
		t.Errorf("enable must reset activation, effective=%v", p)
	}

	progress()
	r, _ := s.Get("r")
	if err := s.Update(r); err != nil { // PUT or PATCH while enabled
		t.Fatal(err)
	}
	if p := effective(t, s); p != 0 {
		t.Errorf("PUT/PATCH must reset activation, effective=%v", p)
	}
	if _, ok := eval(s); ok {
		t.Error("after reset the clean phase starts again")
	}
}

func TestActivation_NoActivationReportsPercentage(t *testing.T) {
	s, _ := newActStore(t, actRule(35, nil))
	if p := effective(t, s); p != 35 {
		t.Errorf("want 35, got %v", p)
	}
}

// TestActivation_AfterMatchesParallel: the clean-phase counter is atomic.
func TestActivation_AfterMatchesParallel(t *testing.T) {
	s, _ := newActStore(t, actRule(100, &config.ActivationConfig{AfterMatches: 50}))
	var faults atomic.Int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, ok := eval(s); ok {
				faults.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if n := faults.Load(); n != 50 {
		t.Errorf("want exactly 50 faults after 50 clean requests, got %d", n)
	}
}

func TestActivation_Validate(t *testing.T) {
	bad := []*config.ActivationConfig{
		{AfterMatches: -1},
		{Ramp: &config.RampConfig{FromPercentage: -1, ToPercentage: 50}},
		{Ramp: &config.RampConfig{FromPercentage: 0, ToPercentage: 101}},
		{Ramp: &config.RampConfig{ToPercentage: 50, OverMs: -5}},
	}
	for _, a := range bad {
		if err := a.Validate(); err == nil {
			t.Errorf("want error for %+v (ramp %+v)", a, a.Ramp)
		}
	}
	var nilAct *config.ActivationConfig
	if err := nilAct.Validate(); err != nil {
		t.Error(err)
	}
}
