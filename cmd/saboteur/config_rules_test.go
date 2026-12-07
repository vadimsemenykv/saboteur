package main

import (
	"reflect"
	"testing"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/rules"
)

// TestConfigRules_CopiesEveryField fails when a field is added to config.RuleConfig but
// not copied into rules.Rule for config-file rules.
func TestConfigRules_CopiesEveryField(t *testing.T) {
	rc := config.RuleConfig{
		ID: "r", Enabled: true, Priority: 7, Description: "d", Percentage: 42,
		Match:      config.MatchConfig{Path: "/p", Body: &config.BodyMatch{Contains: "x"}},
		Fault:      config.FaultConfig{Type: "error", StatusCode: 503},
		Expiry:     &config.ExpiryConfig{AfterFaults: 1},
		Activation: &config.ActivationConfig{AfterMatches: 2},
	}
	// Every RuleConfig field must be set above, so a new field forces this test to change.
	v := reflect.ValueOf(rc)
	for i := 0; i < v.NumField(); i++ {
		if v.Field(i).IsZero() {
			t.Fatalf("test must set RuleConfig.%s", v.Type().Field(i).Name)
		}
	}

	got := configRules(&config.Config{Rules: []config.RuleConfig{rc}})[0]
	rv := reflect.ValueOf(got)
	for i := 0; i < v.NumField(); i++ {
		name := v.Type().Field(i).Name
		f := rv.FieldByName(name)
		if !f.IsValid() {
			t.Errorf("rules.Rule has no field %s", name)
			continue
		}
		if !reflect.DeepEqual(f.Interface(), v.Field(i).Interface()) {
			t.Errorf("field %s not copied: want %v, got %v", name, v.Field(i).Interface(), f.Interface())
		}
	}
	if got.Source != rules.SourceConfig {
		t.Errorf("source: want config, got %q", got.Source)
	}
}

func TestConfigScenarios(t *testing.T) {
	got := configScenarios(&config.Config{Scenarios: []config.ScenarioConfig{{ID: "s", Description: "d", Rules: []string{"a"}}}})
	if len(got) != 1 || got[0].ID != "s" || got[0].Description != "d" || got[0].Rules[0] != "a" {
		t.Errorf("unexpected %+v", got)
	}
}
