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
//
// match.body is checked only after the cheap checks (path, method, headers, query) pass,
// and the body is read at most once per request.
func Evaluate(store *Store, req *http.Request) (*Rule, bool) {
	now := store.now()
	var body *requestBody // created lazily: rules without match.body never touch the body
	for _, e := range store.snapshot() {
		r := &e.rule
		if !r.Enabled {
			continue
		}
		if r.Expiry != nil && e.state.timeExpired(r.Expiry, now) {
			store.expire(r.ID, e.state, ReasonTime)
			continue
		}
		if !matchRequest(r.Match, req) {
			continue
		}
		if e.body != nil {
			if body == nil {
				body = newRequestBody(req, store.maxBodyBytes)
			}
			if !e.body.match(body) {
				continue
			}
		}
		// Percentage check: 100 always fires, 0 never fires. With activation, the first
		// after_matches requests pass clean and a ramp replaces the percentage.
		if r.Activation != nil {
			pct := e.act.percentFor(r.Activation, r.Percentage, now)
			if pct < 100 && (pct <= 0 || rand.Float64()*100 >= pct) {
				continue
			}
		} else if r.Percentage < 100 && rand.Intn(100) >= r.Percentage {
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
		copy := *r
		copy.FaultsApplied = e.state.faults.Load()
		return &copy, true
	}
	return nil, false
}
