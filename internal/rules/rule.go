package rules

import (
	"time"

	"github.com/vadimsemenykv/saboteur/internal/config"
)

// Source indicates where a rule originated.
type Source string

const (
	SourceConfig  Source = "config"  // loaded from config file
	SourceRuntime Source = "runtime" // created via control API
)

// Rule is the in-memory representation of a fault injection rule.
type Rule struct {
	ID          string                   `json:"id"`
	Enabled     bool                     `json:"enabled"`
	Priority    int                      `json:"priority"`
	Description string                   `json:"description,omitempty"`
	Source      Source                   `json:"source"`
	Match       config.MatchConfig       `json:"match"`
	Percentage  int                      `json:"percentage"`
	Fault       config.FaultConfig       `json:"fault"`
	Expiry      *config.ExpiryConfig     `json:"expiry,omitempty"`
	Activation  *config.ActivationConfig `json:"activation,omitempty"`

	// Read-only runtime state, filled by Store.Get and Store.List and ignored on write.

	// FaultsApplied is the number of requests the fault was applied to since the rule was
	// created or last enabled.
	FaultsApplied int64 `json:"faults_applied"`
	// ExpiresAt is when the rule expires by expiry.after_ms (enabled rules only).
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// EffectivePercentage is the percentage applied right now: 0 while activation
	// after_matches lets requests pass clean, the ramp value while a ramp is set, else
	// Percentage.
	EffectivePercentage float64 `json:"effective_percentage"`
}
