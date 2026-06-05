package rules

import (
	"fmt"
	"sort"
	"sync"
)

// Store holds all rules in memory, protected by a read/write mutex.
type Store struct {
	mu    sync.RWMutex
	rules map[string]*Rule
}

// New returns an empty Store.
func New() *Store {
	return &Store{rules: make(map[string]*Rule)}
}

// Add inserts a rule. Returns an error if the ID already exists.
func (s *Store) Add(r Rule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.rules[r.ID]; exists {
		return fmt.Errorf("rule %q already exists", r.ID)
	}
	s.rules[r.ID] = &r
	return nil
}

// Get returns a copy of the rule with the given ID.
func (s *Store) Get(id string) (Rule, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.rules[id]
	if !ok {
		return Rule{}, false
	}
	return *r, true
}

// List returns all rules sorted by ascending priority.
func (s *Store) List() []Rule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Rule, 0, len(s.rules))
	for _, r := range s.rules {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Priority < out[j].Priority
	})
	return out
}

// CountEnabled returns the number of enabled rules.
func (s *Store) CountEnabled() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, r := range s.rules {
		if r.Enabled {
			n++
		}
	}
	return n
}

// Update replaces an existing rule. Returns an error if the ID does not exist.
func (s *Store) Update(r Rule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.rules[r.ID]; !exists {
		return fmt.Errorf("rule %q not found", r.ID)
	}
	s.rules[r.ID] = &r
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
	for id, r := range s.rules {
		if r.Source == SourceRuntime {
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
	for id, r := range s.rules {
		if r.Source == SourceConfig {
			delete(s.rules, id)
		}
	}
	// Insert new config rules.
	for i := range rules {
		r := rules[i]
		r.Source = SourceConfig
		s.rules[r.ID] = &r
	}
}
