package rules

import (
	"math/rand"
	"net/http"
)

// Evaluate walks rules in priority order and returns the first matching enabled
// rule whose percentage check passes. Returns nil, false if no rule matches.
//
// Expiry is checked on every evaluation: a rule past its after_ms deadline expires and
// is skipped. after_faults counts only requests the fault is applied to (after the
// percentage check); the request that uses the last slot still gets the fault and the
// rule expires right after.
func Evaluate(store *Store, req *http.Request) (*Rule, bool) {
	now := store.now()
	for _, e := range store.snapshot() {
		r := e.rule
		if !r.Enabled {
			continue
		}
		if r.Expiry != nil && e.state.timeExpired(r.Expiry, now) {
			store.expire(r.ID, e.state, ReasonTime)
			continue
		}
		if !Match(r, req) {
			continue
		}
		// Percentage check: 100 always fires, 0 never fires.
		if r.Percentage < 100 && rand.Intn(100) >= r.Percentage {
			continue
		}
		ok, last := e.state.claim(r.Expiry)
		if !ok {
			store.expire(r.ID, e.state, ReasonFaults)
			continue
		}
		if last {
			store.expire(r.ID, e.state, ReasonFaults)
		}
		copy := r
		copy.FaultsApplied = e.state.faults.Load()
		return &copy, true
	}
	return nil, false
}
