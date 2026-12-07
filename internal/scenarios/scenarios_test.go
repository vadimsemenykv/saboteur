package scenarios_test

import (
	"errors"
	"testing"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/scenarios"
)

func setup(t *testing.T) (*rules.Store, *scenarios.Store) {
	t.Helper()
	rs := rules.New()
	for _, id := range []string{"payment-errors", "catalog-latency", "unrelated"} {
		rs.Add(rules.Rule{ID: id, Enabled: false, Source: rules.SourceRuntime, Percentage: 100,
			Fault: config.FaultConfig{Type: "error"}})
	}
	return rs, scenarios.New(rs)
}

func enabled(rs *rules.Store, id string) bool {
	r, _ := rs.Get(id)
	return r.Enabled
}

func outage() scenarios.Scenario {
	return scenarios.Scenario{ID: "payment-outage", Description: "Payment down, catalog slow",
		Rules: []string{"payment-errors", "catalog-latency"}}
}

func TestAdd_Validation(t *testing.T) {
	_, s := setup(t)
	var ve *scenarios.ValidationError
	for name, sc := range map[string]scenarios.Scenario{
		"unknown rule": {ID: "x", Rules: []string{"payment-errors", "nope"}},
		"no rules":     {ID: "x"},
		"no id":        {Rules: []string{"payment-errors"}},
		"duplicate":    {ID: "x", Rules: []string{"unrelated", "unrelated"}},
	} {
		if _, err := s.Add(sc); !errors.As(err, &ve) {
			t.Errorf("%s: want ValidationError, got %v", name, err)
		}
	}
	if _, err := s.Add(outage()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(outage()); !errors.Is(err, scenarios.ErrExists) {
		t.Errorf("duplicate id: want ErrExists, got %v", err)
	}
}

func TestActivateDeactivate_TouchesOnlyScenarioRules(t *testing.T) {
	rs, s := setup(t)
	rs.SetEnabled([]string{"unrelated"}, true)
	s.Add(outage())

	sc, err := s.Activate("payment-outage", false)
	if err != nil {
		t.Fatal(err)
	}
	if !sc.Active || !enabled(rs, "payment-errors") || !enabled(rs, "catalog-latency") {
		t.Errorf("activate must enable scenario rules: %+v", sc)
	}
	if !enabled(rs, "unrelated") {
		t.Error("activate must not touch rules outside the scenario")
	}

	sc, _ = s.Deactivate("payment-outage")
	if sc.Active || enabled(rs, "payment-errors") || enabled(rs, "catalog-latency") {
		t.Errorf("deactivate must disable scenario rules: %+v", sc)
	}
	if !enabled(rs, "unrelated") {
		t.Error("deactivate must not touch rules outside the scenario")
	}
}

func TestActivate_Exclusive(t *testing.T) {
	rs, s := setup(t)
	rs.ReplaceConfigRules([]rules.Rule{{ID: "cfg-rule", Enabled: true, Fault: config.FaultConfig{Type: "error"}}})
	rs.SetEnabled([]string{"unrelated"}, true)
	s.Add(outage())

	sc, err := s.Activate("payment-outage", true)
	if err != nil {
		t.Fatal(err)
	}
	if !sc.Active || !enabled(rs, "payment-errors") || !enabled(rs, "catalog-latency") {
		t.Errorf("exclusive activate must enable scenario rules: %+v", sc)
	}
	if enabled(rs, "unrelated") || enabled(rs, "cfg-rule") {
		t.Error("exclusive activate must disable every rule outside the scenario")
	}
	if n := rs.CountEnabled(); n != 2 {
		t.Errorf("want exactly 2 enabled rules, got %d", n)
	}
}

func TestActive_RequiresAllRulesEnabled(t *testing.T) {
	rs, s := setup(t)
	s.Add(outage())
	rs.SetEnabled([]string{"payment-errors"}, true)
	if sc, _ := s.Get("payment-outage"); sc.Active {
		t.Error("scenario with one disabled rule must not be active")
	}
	rs.SetEnabled([]string{"catalog-latency"}, true)
	if sc, _ := s.Get("payment-outage"); !sc.Active {
		t.Error("scenario with all rules enabled must be active")
	}
}

func TestRuleInSeveralScenarios(t *testing.T) {
	rs, s := setup(t)
	s.Add(outage())
	s.Add(scenarios.Scenario{ID: "payments-only", Rules: []string{"payment-errors"}})
	s.Activate("payments-only", false)
	if sc, _ := s.Get("payments-only"); !sc.Active {
		t.Error("payments-only should be active")
	}
	if sc, _ := s.Get("payment-outage"); sc.Active {
		t.Error("payment-outage needs catalog-latency too")
	}
	s.Deactivate("payment-outage")
	if enabled(rs, "payment-errors") {
		t.Error("shared rule is disabled by deactivating any scenario that contains it")
	}
}

func TestDeletedRuleShowsAsMissing(t *testing.T) {
	rs, s := setup(t)
	s.Add(outage())
	rs.Delete("catalog-latency")
	sc, err := s.Activate("payment-outage", false)
	if err != nil {
		t.Fatal(err)
	}
	if sc.Active || len(sc.MissingRules) != 1 || sc.MissingRules[0] != "catalog-latency" {
		t.Errorf("want inactive scenario with missing catalog-latency, got %+v", sc)
	}
	if !enabled(rs, "payment-errors") {
		t.Error("existing rules are still enabled")
	}
}

func TestReplaceDeleteAndNotFound(t *testing.T) {
	_, s := setup(t)
	s.Add(outage())
	sc, err := s.Replace(scenarios.Scenario{ID: "payment-outage", Rules: []string{"unrelated"}})
	if err != nil || len(sc.Rules) != 1 || sc.Source != rules.SourceRuntime {
		t.Fatalf("replace: %+v %v", sc, err)
	}
	if _, err := s.Replace(scenarios.Scenario{ID: "nope", Rules: []string{"unrelated"}}); !errors.Is(err, scenarios.ErrNotFound) {
		t.Errorf("replace missing: %v", err)
	}
	if err := s.Delete("payment-outage"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("payment-outage"); !errors.Is(err, scenarios.ErrNotFound) {
		t.Errorf("delete missing: %v", err)
	}
	if _, err := s.Activate("payment-outage", false); !errors.Is(err, scenarios.ErrNotFound) {
		t.Errorf("activate missing: %v", err)
	}
	if _, err := s.Deactivate("payment-outage"); !errors.Is(err, scenarios.ErrNotFound) {
		t.Errorf("deactivate missing: %v", err)
	}
}

func TestReplaceConfig_KeepsRuntimeScenarios(t *testing.T) {
	_, s := setup(t)
	s.Add(scenarios.Scenario{ID: "runtime", Rules: []string{"unrelated"}})
	s.ReplaceConfig([]scenarios.Scenario{outage()})
	s.ReplaceConfig([]scenarios.Scenario{{ID: "cfg2", Rules: []string{"payment-errors"}}}) // SIGHUP
	list := s.List()
	if len(list) != 2 || list[0].ID != "cfg2" || list[1].ID != "runtime" {
		t.Fatalf("want [cfg2 runtime], got %+v", list)
	}
	if list[0].Source != rules.SourceConfig || list[1].Source != rules.SourceRuntime {
		t.Errorf("sources: %+v", list)
	}
}

func TestReadOnlyFieldsIgnored(t *testing.T) {
	_, s := setup(t)
	sc := outage()
	sc.Active, sc.Source, sc.MissingRules = true, rules.SourceConfig, []string{"x"}
	got, _ := s.Add(sc)
	if got.Active || got.Source != rules.SourceRuntime || got.MissingRules != nil {
		t.Errorf("read-only fields must be ignored: %+v", got)
	}
}
