package rules

import (
	"math"
	"sync/atomic"
	"time"

	"github.com/vadimsemenykv/saboteur/internal/config"
)

// activationState tracks gradual degradation. A fresh state is created when the rule is
// created, enabled, replaced (PUT) or patched (PATCH).
type activationState struct {
	start     time.Time    // immutable: when this state was created
	matches   atomic.Int64 // requests that matched the rule
	rampStart atomic.Int64 // unix nanos the ramp started after after_matches; 0 = not yet
}

func newActivationState(now time.Time) *activationState {
	return &activationState{start: now}
}

// rampPercent returns the ramp percentage after elapsed time: linear from From to To over
// OverMs, then To.
func rampPercent(r *config.RampConfig, elapsed time.Duration) float64 {
	from, to := float64(r.FromPercentage), float64(r.ToPercentage)
	if r.OverMs <= 0 || elapsed >= time.Duration(r.OverMs)*time.Millisecond {
		return to
	}
	if elapsed <= 0 {
		return from
	}
	frac := float64(elapsed) / float64(time.Duration(r.OverMs)*time.Millisecond)
	return from + (to-from)*frac
}

// rampOrigin returns when the ramp started, and false if it has not started yet.
func (a *activationState) rampOrigin(act *config.ActivationConfig) (time.Time, bool) {
	if act.AfterMatches <= 0 {
		return a.start, true
	}
	ns := a.rampStart.Load()
	if ns == 0 {
		return time.Time{}, false
	}
	return time.Unix(0, ns), true
}

// percentFor counts one matching request at now and returns the percentage to apply to
// it. The first after_matches requests get 0.
func (a *activationState) percentFor(act *config.ActivationConfig, base int, now time.Time) float64 {
	n := a.matches.Add(1)
	if n <= act.AfterMatches {
		return 0
	}
	if act.Ramp == nil {
		return float64(base)
	}
	if act.AfterMatches > 0 {
		a.rampStart.CompareAndSwap(0, now.UnixNano())
	}
	origin, _ := a.rampOrigin(act)
	return rampPercent(act.Ramp, now.Sub(origin))
}

// current returns the percentage that applies now, without counting a request.
func (a *activationState) current(act *config.ActivationConfig, base int, now time.Time) float64 {
	if act == nil {
		return float64(base)
	}
	if a.matches.Load() < act.AfterMatches {
		return 0
	}
	if act.Ramp == nil {
		return float64(base)
	}
	origin, ok := a.rampOrigin(act)
	if !ok {
		return float64(act.Ramp.FromPercentage)
	}
	return math.Round(rampPercent(act.Ramp, now.Sub(origin))*100) / 100
}
