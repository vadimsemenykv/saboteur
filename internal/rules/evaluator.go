package rules

import (
	"math/rand"
	"net/http"
)

// Evaluate walks rules in priority order and returns the first matching enabled
// rule whose percentage check passes. Returns nil, false if no rule matches.
func Evaluate(store *Store, req *http.Request) (*Rule, bool) {
	for _, r := range store.List() {
		if !r.Enabled {
			continue
		}
		if !Match(r, req) {
			continue
		}
		// Percentage check: 100 always fires, 0 never fires.
		if r.Percentage < 100 && rand.Intn(100) >= r.Percentage {
			continue
		}
		copy := r
		return &copy, true
	}
	return nil, false
}
