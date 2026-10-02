package rules

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/vadimsemenykv/saboteur/internal/config"
)

// entry pairs a rule definition with the runtime state of its current activation and
// its compiled body matcher (nil when the rule has no match.body).
//
// Entries are immutable once stored: every change stores a new *entry (sharing the
// state when the activation continues). Readers can therefore use the pointers from
// snapshot without holding the lock.
type entry struct {
	rule  Rule
	state *ruleState
	body  *bodyMatcher
	act   *activationState
}

// Store holds all rules in memory, protected by a read/write mutex.
type Store struct {
	mu           sync.RWMutex
	rules        map[string]*entry
	now          func() time.Time
	onExpire     func(ExpiryEvent)
	maxBodyBytes int64
}

// Option configures a Store.
type Option func(*Store)

// WithClock replaces time.Now, for tests.
func WithClock(now func() time.Time) Option {
	return func(s *Store) { s.now = now }
}

// WithMaxMatchBodyBytes sets how much of a request body is read for match.body rules
// (proxy.max_match_body_bytes). <= 0 keeps the default of 64 KiB.
func WithMaxMatchBodyBytes(n int64) Option {
	return func(s *Store) {
		if n > 0 {
			s.maxBodyBytes = n
		}
	}
}

// New returns an empty Store.
func New(opts ...Option) *Store {
	s := &Store{rules: make(map[string]*entry), now: time.Now, maxBodyBytes: config.DefaultMaxMatchBodyBytes}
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
func (e *entry) view(now time.Time) Rule {
	r := e.rule
	r.EffectivePercentage = e.act.current(r.Activation, r.Percentage, now)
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
	r.EffectivePercentage = 0
	return r
}

// Add inserts a rule. Returns an error if the ID already exists or match.body does not
// compile.
func (s *Store) Add(r Rule) error {
	body, err := compileBody(r.Match.Body)
	if err != nil {
		return fmt.Errorf("rule %q: match.body: %w", r.ID, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.rules[r.ID]; exists {
		return fmt.Errorf("rule %q already exists", r.ID)
	}
	now := s.now()
	s.rules[r.ID] = &entry{rule: stripRuntime(r), state: newRuleState(now), body: body, act: newActivationState(now)}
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
	return e.view(s.now()), true
}

// List returns all rules sorted by ascending priority.
func (s *Store) List() []Rule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Rule, 0, len(s.rules))
	now := s.now()
	for _, e := range s.rules {
		out = append(out, e.view(now))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Priority < out[j].Priority
	})
	return out
}

// snapshot returns the entries sorted by ascending priority. Entries are immutable, so
// no rule is copied; states are shared so counters stay consistent across concurrent
// evaluations.
func (s *Store) snapshot() []*entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*entry, 0, len(s.rules))
	for _, e := range s.rules {
		out = append(out, e)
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

// Update replaces an existing rule (PUT and PATCH). Returns an error if the ID does not
// exist. The rule keeps its Source. The activation state (after_matches, ramp) always
// restarts. The expiry timer and fault counter restart when the rule goes from disabled
// to enabled; otherwise they are kept.
func (s *Store) Update(r Rule) error {
	body, err := compileBody(r.Match.Body)
	if err != nil {
		return fmt.Errorf("rule %q: match.body: %w", r.ID, err)
	}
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
	s.rules[r.ID] = &entry{rule: r, state: state, body: body, act: newActivationState(s.now())}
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
		body, err := compileBody(r.Match.Body)
		if err != nil {
			// Config is validated on load; never let a broken body rule match everything.
			body = &bodyMatcher{invalid: true}
		}
		s.rules[r.ID] = &entry{rule: r, state: newRuleState(now), body: body, act: newActivationState(now)}
	}
}

// withEnabled returns a copy of e with Enabled set, restarting the activation state when
// the rule goes from disabled to enabled. Caller holds s.mu.
func (s *Store) withEnabled(e *entry, enabled bool) *entry {
	if e.rule.Enabled == enabled {
		return e
	}
	c := *e
	c.rule.Enabled = enabled
	if enabled {
		now := s.now()
		c.state = newRuleState(now)
		c.act = newActivationState(now)
	}
	return &c
}

// SetEnabled enables or disables the given rules in one step and returns the IDs that
// do not exist. Enabling a disabled rule restarts its expiry timer and counter.
func (s *Store) SetEnabled(ids []string, enabled bool) (missing []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		e, ok := s.rules[id]
		if !ok {
			missing = append(missing, id)
			continue
		}
		s.rules[id] = s.withEnabled(e, enabled)
	}
	return missing
}

// EnableOnly enables the given rules and disables every other rule in one step. It
// returns the IDs that do not exist.
func (s *Store) EnableOnly(ids []string) (missing []string) {
	keep := make(map[string]bool, len(ids))
	for _, id := range ids {
		keep[id] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if _, ok := s.rules[id]; !ok {
			missing = append(missing, id)
		}
	}
	for id, e := range s.rules {
		s.rules[id] = s.withEnabled(e, keep[id])
	}
	return missing
}

// EnabledStatus reports whether every given rule exists and is enabled, and lists the
// IDs that do not exist.
func (s *Store) EnabledStatus(ids []string) (allEnabled bool, missing []string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	allEnabled = len(ids) > 0
	for _, id := range ids {
		e, ok := s.rules[id]
		switch {
		case !ok:
			missing = append(missing, id)
			allEnabled = false
		case !e.rule.Enabled:
			allEnabled = false
		}
	}
	return allEnabled, missing
}
