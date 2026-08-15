package rules

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/vadimsemenykv/saboteur/internal/config"
)

// Expiry reasons.
const (
	ReasonTime   = "time"
	ReasonFaults = "faults"
)

// ExpiryEvent describes a rule that expired.
type ExpiryEvent struct {
	RuleID string
	Reason string // ReasonTime or ReasonFaults
	Action string // config.ExpiryActionDisable or config.ExpiryActionDelete
	At     time.Time
}

// ruleState is the runtime state of one activation of a rule. A fresh state is created
// when the rule is created and each time it goes from disabled to enabled.
type ruleState struct {
	activatedAt time.Time // immutable
	faults      atomic.Int64
}

func newRuleState(now time.Time) *ruleState {
	return &ruleState{activatedAt: now}
}

// expiresAt returns when the activation expires by after_ms.
func (st *ruleState) expiresAt(exp *config.ExpiryConfig) (time.Time, bool) {
	if exp == nil || exp.AfterMs <= 0 {
		return time.Time{}, false
	}
	return st.activatedAt.Add(time.Duration(exp.AfterMs) * time.Millisecond), true
}

// timeExpired reports whether the activation has passed its after_ms deadline.
func (st *ruleState) timeExpired(exp *config.ExpiryConfig, now time.Time) bool {
	t, ok := st.expiresAt(exp)
	return ok && !now.Before(t)
}

// claim records one applied fault. It returns ok=false when the after_faults limit was
// already reached, so the fault must not be applied. last is true when this call took
// the final slot. The compare-and-swap loop guarantees that, across goroutines, exactly
// after_faults calls succeed.
func (st *ruleState) claim(exp *config.ExpiryConfig) (ok, last bool) {
	if exp == nil || exp.AfterFaults <= 0 {
		st.faults.Add(1)
		return true, false
	}
	for {
		n := st.faults.Load()
		if n >= exp.AfterFaults {
			return false, false
		}
		if st.faults.CompareAndSwap(n, n+1) {
			return true, n+1 == exp.AfterFaults
		}
	}
}

// limitReached reports whether the after_faults limit is used up.
func (st *ruleState) limitReached(exp *config.ExpiryConfig) bool {
	return exp != nil && exp.AfterFaults > 0 && st.faults.Load() >= exp.AfterFaults
}

// expire applies the rule's expiry action if the rule still holds the given activation
// state and is enabled. It reports whether the rule expired.
func (s *Store) expire(id string, st *ruleState, reason string) bool {
	s.mu.Lock()
	e, ok := s.rules[id]
	if !ok || e.state != st || !e.rule.Enabled {
		s.mu.Unlock()
		return false
	}
	action := e.rule.Expiry.ActionOrDefault()
	if action == config.ExpiryActionDelete {
		delete(s.rules, id)
	} else {
		disabled := *e // entries are immutable: store a disabled copy
		disabled.rule.Enabled = false
		s.rules[id] = &disabled
	}
	hook := s.onExpire
	ev := ExpiryEvent{RuleID: id, Reason: reason, Action: action, At: s.now()}
	s.mu.Unlock()

	if hook != nil {
		hook(ev)
	}
	return true
}

// ExpireDue expires every enabled rule whose time or fault limit has been reached and
// returns how many expired. It is called by RunExpiry once per second so that rules
// expire even without traffic.
func (s *Store) ExpireDue() int {
	now := s.now()
	n := 0
	for _, e := range s.snapshot() {
		if !e.rule.Enabled || e.rule.Expiry == nil {
			continue
		}
		switch {
		case e.state.timeExpired(e.rule.Expiry, now):
			if s.expire(e.rule.ID, e.state, ReasonTime) {
				n++
			}
		case e.state.limitReached(e.rule.Expiry):
			if s.expire(e.rule.ID, e.state, ReasonFaults) {
				n++
			}
		}
	}
	return n
}

// RunExpiry calls ExpireDue every interval until ctx is cancelled.
func (s *Store) RunExpiry(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.ExpireDue()
		}
	}
}
