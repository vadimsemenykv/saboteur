package rules

import "github.com/vadimsemenykv/saboteur/internal/config"

// Source indicates where a rule originated.
type Source string

const (
	SourceConfig  Source = "config"  // loaded from config file
	SourceRuntime Source = "runtime" // created via control API
)

// Rule is the in-memory representation of a fault injection rule.
type Rule struct {
	ID          string             `json:"id"`
	Enabled     bool               `json:"enabled"`
	Priority    int                `json:"priority"`
	Description string             `json:"description,omitempty"`
	Source      Source             `json:"source"`
	Match       config.MatchConfig `json:"match"`
	Percentage  int                `json:"percentage"`
	Fault       config.FaultConfig `json:"fault"`
}
