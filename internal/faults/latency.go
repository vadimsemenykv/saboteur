package faults

import (
	"math"
	"math/rand"
	"time"

	"github.com/vadimsemenykv/saboteur/internal/config"
)

// ApplyLatency sleeps for the duration specified by cfg.
// mode: fixed | uniform | normal
func ApplyLatency(cfg config.FaultConfig) {
	var ms float64
	switch cfg.Mode {
	case "uniform":
		span := cfg.MaxMs - cfg.MinMs
		if span <= 0 {
			ms = float64(cfg.MinMs)
		} else {
			ms = float64(cfg.MinMs) + rand.Float64()*float64(span)
		}
	case "normal":
		ms = rand.NormFloat64()*cfg.StddevMs + cfg.MeanMs
		if ms < 0 {
			ms = 0
		}
	default: // fixed
		ms = float64(cfg.FixedMs)
	}
	if ms <= 0 {
		return
	}
	time.Sleep(time.Duration(math.Round(ms)) * time.Millisecond)
}
