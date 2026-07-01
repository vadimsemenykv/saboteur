package rules

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// entry pairs a rule definition with the runtime state of its current activation.
type entry struct {
	rule  Rule
	state *ruleState
}

// Store holds all rules in memory, protected by a read/write mutex.
type Store struct {
	mu       sync.RWMutex
	rules    map[string]*entry
	now      func() time.Time
	onExpire func(ExpiryEvent)
}

// Option configures a Store.
type Option func(*Store)

// WithClock replaces time.Now, for tests.
func WithClock(now func() time.Time) Option {
	return func(s *Store) { s.now = now }
}

// New returns an empty Store.
func New(opts ...Option) *Store {
	s := &Store{rules: make(map[string]*entry), now: time.Now}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// SetExpiryHook registers fn to be called (outside the store lock) every time a rule
// expires.
func (s *Store) SetExpiryHook(fn func(ExpiryEvent)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onExpire = fn
}

// view returns a copy of the rule with its read-only runtime fields filled in.
func (e *entry) view() Rule {
	r := e.rule
	r.FaultsApplied = e.state.faults.Load()
	r.ExpiresAt = nil
	if r.Enabled {
		if t, ok := e.state.expiresAt(r.Expiry); ok {
			r.ExpiresAt = &t
		}
	}
	return r
}

// stripRuntime clears read-only fields a client may have sent.
func stripRuntime(r Rule) Rule {
	r.FaultsApplied = 0
	r.ExpiresAt = nil
	return r
}

// Add inserts a rule. Returns an error if the ID already exists.
func (s *Store) Add(r Rule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.rules[r.ID]; exists {
		return fmt.Errorf("rule %q already exists", r.ID)
	}
	s.rules[r.ID] = &entry{rule: stripRuntime(r), state: newRuleState(s.now())}
	return nil
}

// Get returns a copy of the rule with the given ID.
func (s *Store) Get(id string) (Rule, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.rules[id]
	if !ok {
		return Rule{}, false
	}
	return e.view(), true
}

// List returns all rules sorted by ascending priority.
func (s *Store) List() []Rule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Rule, 0, len(s.rules))
	for _, e := range s.rules {
		out = append(out, e.view())
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Priority < out[j].Priority
	})
	return out
}

// snapshot returns the entries sorted by ascending priority. Rules are copies; states
// are shared so that counters stay consistent across concurrent evaluations.
func (s *Store) snapshot() []entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]entry, 0, len(s.rules))
	for _, e := range s.rules {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].rule.Priority < out[j].rule.Priority
	})
	return out
}

// CountEnabled returns the number of enabled rules.
func (s *Store) CountEnabled() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, e := range s.rules {
		if e.rule.Enabled {
			n++
		}
	}
	return n
}

// Update replaces an existing rule. Returns an error if the ID does not exist.
// The rule keeps its Source. The expiry timer and fault counter restart when the rule
// goes from disabled to enabled; otherwise they are kept.
func (s *Store) Update(r Rule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, exists := s.rules[r.ID]
	if !exists {
		return fmt.Errorf("rule %q not found", r.ID)
	}
	state := e.state
	if !e.rule.Enabled && r.Enabled {
		state = newRuleState(s.now())
	}
	r = stripRuntime(r)
	r.Source = e.rule.Source
	s.rules[r.ID] = &entry{rule: r, state: state}
	return nil
}

// Delete removes a rule by ID. Returns an error if the ID does not exist.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.rules[id]; !exists {
		return fmt.Errorf("rule %q not found", id)
	}
	delete(s.rules, id)
	return nil
}

// Reset deletes all runtime-sourced rules, preserving config-sourced rules.
func (s *Store) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, e := range s.rules {
		if e.rule.Source == SourceRuntime {
			delete(s.rules, id)
		}
	}
}

// ReplaceConfigRules atomically replaces all config-sourced rules with the
// provided set. Runtime rules are not affected.
func (s *Store) ReplaceConfigRules(rules []Rule) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Remove existing config rules.
	for id, e := range s.rules {
		if e.rule.Source == SourceConfig {
			delete(s.rules, id)
		}
	}
	// Insert new config rules.
	now := s.now()
	for i := range rules {
		r := stripRuntime(rules[i])
		r.Source = SourceConfig
		s.rules[r.ID] = &entry{rule: r, state: newRuleState(now)}
	}
}
