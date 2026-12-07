package rules_test

import (
	"testing"

	"github.com/vadimsemenykv/saboteur/internal/rules"
)

func makeRule(id string, priority int, source rules.Source) rules.Rule {
	return rules.Rule{
		ID:       id,
		Enabled:  true,
		Priority: priority,
		Source:   source,
	}
}

func TestAdd(t *testing.T) {
	s := rules.New()
	r := makeRule("r1", 10, rules.SourceRuntime)
	if err := s.Add(r); err != nil {
		t.Fatal(err)
	}
	// duplicate should error
	if err := s.Add(r); err == nil {
		t.Fatal("expected error on duplicate Add")
	}
}

func TestGet(t *testing.T) {
	s := rules.New()
	s.Add(makeRule("r1", 10, rules.SourceRuntime))
	got, ok := s.Get("r1")
	if !ok || got.ID != "r1" {
		t.Fatalf("Get r1 failed: ok=%v id=%s", ok, got.ID)
	}
	_, ok = s.Get("missing")
	if ok {
		t.Fatal("expected false for missing id")
	}
}

func TestListPriorityOrder(t *testing.T) {
	s := rules.New()
	s.Add(makeRule("b", 20, rules.SourceRuntime))
	s.Add(makeRule("a", 10, rules.SourceRuntime))
	s.Add(makeRule("c", 30, rules.SourceRuntime))

	list := s.List()
	if len(list) != 3 {
		t.Fatalf("want 3 rules, got %d", len(list))
	}
	if list[0].ID != "a" || list[1].ID != "b" || list[2].ID != "c" {
		t.Errorf("wrong order: %v %v %v", list[0].ID, list[1].ID, list[2].ID)
	}
}

func TestUpdate(t *testing.T) {
	s := rules.New()
	s.Add(makeRule("r1", 10, rules.SourceRuntime))
	r := makeRule("r1", 99, rules.SourceRuntime)
	if err := s.Update(r); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get("r1")
	if got.Priority != 99 {
		t.Errorf("want priority 99, got %d", got.Priority)
	}
	// update non-existent
	if err := s.Update(makeRule("nope", 1, rules.SourceRuntime)); err == nil {
		t.Fatal("expected error updating missing rule")
	}
}

func TestDelete(t *testing.T) {
	s := rules.New()
	s.Add(makeRule("r1", 10, rules.SourceRuntime))
	if err := s.Delete("r1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("r1"); ok {
		t.Fatal("expected rule to be deleted")
	}
	if err := s.Delete("r1"); err == nil {
		t.Fatal("expected error deleting missing rule")
	}
}

func TestReset(t *testing.T) {
	s := rules.New()
	s.Add(makeRule("cfg1", 10, rules.SourceConfig))
	s.Add(makeRule("rt1", 20, rules.SourceRuntime))
	s.Add(makeRule("rt2", 30, rules.SourceRuntime))

	s.Reset()

	list := s.List()
	if len(list) != 1 {
		t.Fatalf("want 1 rule after reset, got %d", len(list))
	}
	if list[0].ID != "cfg1" {
		t.Errorf("expected config rule to survive reset, got %s", list[0].ID)
	}
}

func TestReplaceConfigRules(t *testing.T) {
	s := rules.New()
	s.Add(makeRule("cfg1", 10, rules.SourceConfig))
	s.Add(makeRule("rt1", 20, rules.SourceRuntime))

	newCfg := []rules.Rule{
		makeRule("cfg2", 5, rules.SourceConfig),
		makeRule("cfg3", 15, rules.SourceConfig),
	}
	s.ReplaceConfigRules(newCfg)

	list := s.List()
	if len(list) != 3 {
		t.Fatalf("want 3 rules (2 config + 1 runtime), got %d", len(list))
	}
	// cfg1 should be gone
	if _, ok := s.Get("cfg1"); ok {
		t.Error("cfg1 should have been replaced")
	}
	// rt1 should survive
	if _, ok := s.Get("rt1"); !ok {
		t.Error("runtime rule rt1 should survive ReplaceConfigRules")
	}
}

func TestStore_CountEnabled(t *testing.T) {
	s := rules.New()
	if n := s.CountEnabled(); n != 0 {
		t.Fatalf("empty store: want 0, got %d", n)
	}
	s.Add(rules.Rule{ID: "a", Enabled: true})
	s.Add(rules.Rule{ID: "b", Enabled: false})
	s.ReplaceConfigRules([]rules.Rule{{ID: "c", Enabled: true}})
	if n := s.CountEnabled(); n != 2 {
		t.Errorf("want 2, got %d", n)
	}
}

func TestUpdate_KeepsSource(t *testing.T) {
	s := rules.New()
	s.Add(makeRule("rt", 1, rules.SourceRuntime))
	s.ReplaceConfigRules([]rules.Rule{makeRule("cfg", 2, rules.SourceConfig)})

	// A PUT body normally has no source; Update must not drop it.
	s.Update(rules.Rule{ID: "rt", Enabled: true, Priority: 1})
	s.Update(rules.Rule{ID: "cfg", Enabled: true, Priority: 2, Source: rules.SourceRuntime})

	if r, _ := s.Get("rt"); r.Source != rules.SourceRuntime {
		t.Errorf("rt: want runtime, got %q", r.Source)
	}
	if r, _ := s.Get("cfg"); r.Source != rules.SourceConfig {
		t.Errorf("cfg: want config, got %q", r.Source)
	}
	// Reset still removes the replaced runtime rule.
	s.Reset()
	if _, ok := s.Get("rt"); ok {
		t.Error("reset must delete runtime rule after PUT")
	}
}
