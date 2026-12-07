// Package scenarios groups rules so they can be switched on and off together.
package scenarios

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/vadimsemenykv/saboteur/internal/rules"
)

// Scenario is a named set of rules.
type Scenario struct {
	ID          string       `json:"id"`
	Description string       `json:"description,omitempty"`
	Rules       []string     `json:"rules"`
	Source      rules.Source `json:"source"`

	// Read-only, filled on read.

	// Active is true when every rule of the scenario exists and is enabled.
	Active bool `json:"active"`
	// MissingRules lists referenced rules that no longer exist (e.g. deleted later).
	MissingRules []string `json:"missing_rules,omitempty"`
}

// Errors returned by Store.
var (
	ErrNotFound = errors.New("scenario not found")
	ErrExists   = errors.New("scenario already exists")
)

// ValidationError is returned for an invalid scenario (bad ID, no rules, unknown rule).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// Store holds scenarios and switches their rules in a rules.Store.
type Store struct {
	mu    sync.RWMutex
	items map[string]Scenario
	rules *rules.Store
}

// New returns an empty Store working on rs.
func New(rs *rules.Store) *Store {
	return &Store{items: make(map[string]Scenario), rules: rs}
}

// validate checks the scenario and that every referenced rule exists.
func (s *Store) validate(sc Scenario) error {
	if strings.TrimSpace(sc.ID) == "" {
		return &ValidationError{"scenario id is required"}
	}
	if len(sc.Rules) == 0 {
		return &ValidationError{fmt.Sprintf("scenario %q: rules must not be empty", sc.ID)}
	}
	seen := map[string]bool{}
	for _, id := range sc.Rules {
		if seen[id] {
			return &ValidationError{fmt.Sprintf("scenario %q: rule %q listed twice", sc.ID, id)}
		}
		seen[id] = true
		if _, ok := s.rules.Get(id); !ok {
			return &ValidationError{fmt.Sprintf("scenario %q: unknown rule %q", sc.ID, id)}
		}
	}
	return nil
}

// clean drops read-only fields and copies the rule list.
func clean(sc Scenario) Scenario {
	sc.Active = false
	sc.MissingRules = nil
	sc.Rules = append([]string(nil), sc.Rules...)
	return sc
}

// view fills the read-only fields.
func (s *Store) view(sc Scenario) Scenario {
	sc.Rules = append([]string(nil), sc.Rules...)
	sc.Active, sc.MissingRules = s.rules.EnabledStatus(sc.Rules)
	return sc
}

// Add creates a runtime scenario.
func (s *Store) Add(sc Scenario) (Scenario, error) {
	if err := s.validate(sc); err != nil {
		return Scenario{}, err
	}
	sc = clean(sc)
	sc.Source = rules.SourceRuntime
	s.mu.Lock()
	if _, ok := s.items[sc.ID]; ok {
		s.mu.Unlock()
		return Scenario{}, fmt.Errorf("%w: %q", ErrExists, sc.ID)
	}
	s.items[sc.ID] = sc
	s.mu.Unlock()
	return s.view(sc), nil
}

// Replace replaces an existing scenario, keeping its source.
func (s *Store) Replace(sc Scenario) (Scenario, error) {
	if err := s.validate(sc); err != nil {
		return Scenario{}, err
	}
	sc = clean(sc)
	s.mu.Lock()
	old, ok := s.items[sc.ID]
	if !ok {
		s.mu.Unlock()
		return Scenario{}, fmt.Errorf("%w: %q", ErrNotFound, sc.ID)
	}
	sc.Source = old.Source
	s.items[sc.ID] = sc
	s.mu.Unlock()
	return s.view(sc), nil
}

// Get returns a scenario with its active flag.
func (s *Store) Get(id string) (Scenario, bool) {
	s.mu.RLock()
	sc, ok := s.items[id]
	s.mu.RUnlock()
	if !ok {
		return Scenario{}, false
	}
	return s.view(sc), true
}

// List returns all scenarios sorted by ID.
func (s *Store) List() []Scenario {
	s.mu.RLock()
	out := make([]Scenario, 0, len(s.items))
	for _, sc := range s.items {
		out = append(out, sc)
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	for i := range out {
		out[i] = s.view(out[i])
	}
	return out
}

// Delete removes a scenario. Its rules are not touched.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[id]; !ok {
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	delete(s.items, id)
	return nil
}

// ReplaceConfig replaces all config scenarios (startup and SIGHUP). Runtime scenarios are
// kept. Config scenarios are validated when the config is loaded.
func (s *Store) ReplaceConfig(list []Scenario) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, sc := range s.items {
		if sc.Source == rules.SourceConfig {
			delete(s.items, id)
		}
	}
	for _, sc := range list {
		sc = clean(sc)
		sc.Source = rules.SourceConfig
		s.items[sc.ID] = sc
	}
}

// Activate enables the scenario's rules. With exclusive, every rule outside the
// scenario is disabled as well. Rules that no longer exist are skipped.
func (s *Store) Activate(id string, exclusive bool) (Scenario, error) {
	sc, ok := s.raw(id)
	if !ok {
		return Scenario{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if exclusive {
		s.rules.EnableOnly(sc.Rules)
	} else {
		s.rules.SetEnabled(sc.Rules, true)
	}
	return s.view(sc), nil
}

// Deactivate disables the scenario's rules. Other rules are not touched.
func (s *Store) Deactivate(id string) (Scenario, error) {
	sc, ok := s.raw(id)
	if !ok {
		return Scenario{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	s.rules.SetEnabled(sc.Rules, false)
	return s.view(sc), nil
}

func (s *Store) raw(id string) (Scenario, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sc, ok := s.items[id]
	return sc, ok
}
