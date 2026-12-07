package rules

import (
	"testing"
	"time"

	"github.com/vadimsemenykv/saboteur/internal/config"
)

// A stale expiry (from an activation that was replaced by re-enabling) must not touch
// the new activation.
func TestExpire_IgnoresStaleState(t *testing.T) {
	s := New()
	fired := 0
	s.SetExpiryHook(func(ExpiryEvent) { fired++ })
	s.Add(Rule{ID: "r", Enabled: true, Expiry: &config.ExpiryConfig{AfterFaults: 1}})
	old := s.snapshot()[0].state

	r, _ := s.Get("r")
	r.Enabled = false
	s.Update(r)
	r.Enabled = true
	s.Update(r) // new activation

	if s.expire("r", old, ReasonFaults) {
		t.Fatal("expire with stale state must be a no-op")
	}
	if got, _ := s.Get("r"); !got.Enabled {
		t.Error("new activation must stay enabled")
	}
	if fired != 0 {
		t.Errorf("hook fired %d times for stale expiry", fired)
	}
}

func TestClaim_Unlimited(t *testing.T) {
	st := newRuleState(time.Now())
	for i := 0; i < 5; i++ {
		if ok, last := st.claim(nil); !ok || last {
			t.Fatalf("unlimited claim %d: ok=%v last=%v", i, ok, last)
		}
	}
	if st.faults.Load() != 5 {
		t.Errorf("want 5, got %d", st.faults.Load())
	}
}
