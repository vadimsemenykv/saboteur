package config_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/vadimsemenykv/saboteur/internal/config"
)

func clearEnv(t *testing.T) {
	t.Helper()
	for _, v := range []string{
		"UPSTREAM_URL", "PROXY_PORT", "CONTROL_PORT", "CONTROL_BIND",
		"API_KEY", "TRAFFIC_LOG_SIZE", "LOG_LEVEL", "LOG_FORMAT",
	} {
		os.Unsetenv(v)
	}
}

func TestDefaults(t *testing.T) {
	clearEnv(t)
	t.Setenv("UPSTREAM_URL", "http://localhost:3000")
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Proxy.Port != 8080 {
		t.Errorf("want port 8080, got %d", cfg.Proxy.Port)
	}
	if cfg.Control.Port != 8081 {
		t.Errorf("want control port 8081, got %d", cfg.Control.Port)
	}
	if cfg.TrafficLog.MaxEntries != 1000 {
		t.Errorf("want 1000 entries, got %d", cfg.TrafficLog.MaxEntries)
	}
	if cfg.LogLevel != "info" {
		t.Errorf("want log level info, got %s", cfg.LogLevel)
	}
}

func TestEnvOverride(t *testing.T) {
	clearEnv(t)
	t.Setenv("UPSTREAM_URL", "http://svc:9000")
	t.Setenv("PROXY_PORT", "9090")
	t.Setenv("CONTROL_PORT", "9091")
	t.Setenv("TRAFFIC_LOG_SIZE", "500")
	t.Setenv("API_KEY", "secret")
	t.Setenv("LOG_LEVEL", "debug")

	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Proxy.Port != 9090 {
		t.Errorf("want 9090, got %d", cfg.Proxy.Port)
	}
	if cfg.Control.Port != 9091 {
		t.Errorf("want 9091, got %d", cfg.Control.Port)
	}
	if cfg.Proxy.UpstreamURL != "http://svc:9000" {
		t.Errorf("want http://svc:9000, got %s", cfg.Proxy.UpstreamURL)
	}
	if cfg.TrafficLog.MaxEntries != 500 {
		t.Errorf("want 500, got %d", cfg.TrafficLog.MaxEntries)
	}
	if cfg.Control.APIKey != "secret" {
		t.Errorf("want secret, got %s", cfg.Control.APIKey)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("want debug, got %s", cfg.LogLevel)
	}
}

func TestMissingUpstream(t *testing.T) {
	clearEnv(t)
	_, err := config.Load("")
	if err == nil {
		t.Fatal("expected error for missing UPSTREAM_URL")
	}
}

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	p := t.TempDir() + "/config.yaml"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestHealthCheckInterval_DefaultWhenOmitted(t *testing.T) {
	clearEnv(t)
	// A pre-1.0.3 config without the new key keeps working and gets the default.
	p := writeConfig(t, "proxy:\n  upstream_url: http://svc:3000\n  timeout_ms: 500\n")
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Proxy.HealthCheckIntervalMs != 10000 {
		t.Errorf("want default 10000, got %d", cfg.Proxy.HealthCheckIntervalMs)
	}
	if cfg.Proxy.TimeoutMs != 500 {
		t.Errorf("want timeout_ms 500, got %d", cfg.Proxy.TimeoutMs)
	}
	if cfg.Proxy.MaxIdleConns != 100 {
		t.Errorf("want default max_idle_conns 100, got %d", cfg.Proxy.MaxIdleConns)
	}
}

func TestHealthCheckInterval_ZeroDisables(t *testing.T) {
	clearEnv(t)
	p := writeConfig(t, "proxy:\n  upstream_url: http://svc:3000\n  health_check_interval_ms: 0\n")
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Proxy.HealthCheckIntervalMs != 0 {
		t.Errorf("explicit 0 must be kept, got %d", cfg.Proxy.HealthCheckIntervalMs)
	}
}

func TestExampleConfigLoads(t *testing.T) {
	clearEnv(t)
	cfg, err := config.Load("../../config/example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Rules) == 0 {
		t.Error("example config should define rules")
	}
	if cfg.Proxy.HealthCheckIntervalMs != 10000 {
		t.Errorf("want 10000, got %d", cfg.Proxy.HealthCheckIntervalMs)
	}
}

func TestExpiry_ParsedFromYAML(t *testing.T) {
	clearEnv(t)
	p := writeConfig(t, `
proxy:
  upstream_url: http://svc:3000
rules:
  - id: payment-errors
    percentage: 100
    match: { path: "/api/payment" }
    fault: { type: error, status_code: 503 }
    expiry:
      after_ms: 300000
      after_faults: 200
      action: delete
  - id: no-expiry
    fault: { type: error, status_code: 500 }
`)
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	e := cfg.Rules[0].Expiry
	if e == nil || e.AfterMs != 300000 || e.AfterFaults != 200 || e.Action != "delete" {
		t.Errorf("unexpected expiry: %+v", e)
	}
	if cfg.Rules[1].Expiry != nil {
		t.Errorf("rule without expiry must have nil Expiry, got %+v", cfg.Rules[1].Expiry)
	}
}

func TestExpiry_InvalidIsLoadError(t *testing.T) {
	cases := map[string]string{
		"bad action":     "action: explode",
		"negative ms":    "after_ms: -1",
		"negative count": "after_faults: -5",
	}
	for name, line := range cases {
		t.Run(name, func(t *testing.T) {
			clearEnv(t)
			p := writeConfig(t, "proxy:\n  upstream_url: http://svc\nrules:\n  - id: r\n    fault: { type: error }\n    expiry:\n      "+line+"\n")
			if _, err := config.Load(p); err == nil {
				t.Errorf("want load error for %q", line)
			}
		})
	}
}

func TestExpiry_ActionOrDefault(t *testing.T) {
	var nilExp *config.ExpiryConfig
	if got := nilExp.ActionOrDefault(); got != "disable" {
		t.Errorf("nil: want disable, got %s", got)
	}
	if got := (&config.ExpiryConfig{}).ActionOrDefault(); got != "disable" {
		t.Errorf("empty: want disable, got %s", got)
	}
	if got := (&config.ExpiryConfig{Action: "delete"}).ActionOrDefault(); got != "delete" {
		t.Errorf("want delete, got %s", got)
	}
}

func TestBodyMatch_ParsedFromYAML(t *testing.T) {
	clearEnv(t)
	p := writeConfig(t, `
proxy:
  upstream_url: http://svc
  max_match_body_bytes: 1024
rules:
  - id: card
    match:
      path: "/api/payment"
      methods: [POST]
      body:
        contains: "card"
        regex: "card_[0-9]+"
        json:
          path: "$.payment.method"
          equals: "card"
  - id: numeric
    match:
      body:
        json: { path: "$.amount", equals: 42 }
`)
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Proxy.MaxMatchBodyBytes != 1024 {
		t.Errorf("max_match_body_bytes: %d", cfg.Proxy.MaxMatchBodyBytes)
	}
	b := cfg.Rules[0].Match.Body
	if b == nil || b.Contains != "card" || b.Regex != "card_[0-9]+" || b.JSON.Path != "$.payment.method" || b.JSON.Equals != "card" {
		t.Errorf("unexpected body match: %+v", b)
	}
	if eq := cfg.Rules[1].Match.Body.JSON.Equals; eq != "42" {
		t.Errorf("YAML number in equals must become \"42\", got %q", eq)
	}
}

func TestBodyMatch_DefaultLimit(t *testing.T) {
	clearEnv(t)
	t.Setenv("UPSTREAM_URL", "http://svc")
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Proxy.MaxMatchBodyBytes != 64*1024 {
		t.Errorf("default max_match_body_bytes: want 65536, got %d", cfg.Proxy.MaxMatchBodyBytes)
	}
}

func TestBodyMatch_InvalidIsLoadError(t *testing.T) {
	cases := map[string]string{
		"bad regex":       `regex: "card_[0-9"`,
		"bad json path":   `json: { path: "payment.method", equals: "x" }`,
		"wildcard path":   `json: { path: "$.items[*].id", equals: "x" }`,
		"empty json path": `json: { equals: "x" }`,
	}
	for name, line := range cases {
		t.Run(name, func(t *testing.T) {
			clearEnv(t)
			p := writeConfig(t, "proxy:\n  upstream_url: http://svc\nrules:\n  - id: r\n    match:\n      body:\n        "+line+"\n")
			if _, err := config.Load(p); err == nil {
				t.Errorf("want load error for %s", line)
			}
		})
	}
}

func TestScalarText_JSON(t *testing.T) {
	cases := map[string]string{
		`{"path":"$.a","equals":"card"}`: "card",
		`{"path":"$.a","equals":42}`:     "42",
		`{"path":"$.a","equals":4.50}`:   "4.50",
		`{"path":"$.a","equals":true}`:   "true",
		`{"path":"$.a","equals":null}`:   "null",
	}
	for in, want := range cases {
		var m config.JSONMatch
		if err := json.Unmarshal([]byte(in), &m); err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if string(m.Equals) != want {
			t.Errorf("%s: want %q, got %q", in, want, m.Equals)
		}
	}
	var m config.JSONMatch
	if err := json.Unmarshal([]byte(`{"path":"$.a","equals":{"x":1}}`), &m); err == nil {
		t.Error("object in equals must be rejected")
	}
}

func TestScenarios_ParsedAndValidated(t *testing.T) {
	clearEnv(t)
	base := "proxy:\n  upstream_url: http://svc\nrules:\n  - id: payment-errors\n    fault: { type: error }\n  - id: catalog-latency\n    fault: { type: latency }\n"
	p := writeConfig(t, base+`scenarios:
  - id: payment-outage
    description: "Payment provider down, catalog slow"
    rules: [payment-errors, catalog-latency]
`)
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Scenarios) != 1 || cfg.Scenarios[0].ID != "payment-outage" || len(cfg.Scenarios[0].Rules) != 2 {
		t.Errorf("unexpected scenarios: %+v", cfg.Scenarios)
	}

	for name, sc := range map[string]string{
		"unknown rule": "scenarios:\n  - id: s\n    rules: [nope]\n",
		"no rules":     "scenarios:\n  - id: s\n    rules: []\n",
		"no id":        "scenarios:\n  - rules: [payment-errors]\n",
		"duplicate id": "scenarios:\n  - id: s\n    rules: [payment-errors]\n  - id: s\n    rules: [catalog-latency]\n",
	} {
		if _, err := config.Load(writeConfig(t, base+sc)); err == nil {
			t.Errorf("%s: want load error", name)
		}
	}
}

func TestActivationAndCompressed_ParsedAndValidated(t *testing.T) {
	clearEnv(t)
	p := writeConfig(t, `
proxy: { upstream_url: http://svc }
rules:
  - id: degrade
    percentage: 100
    fault: { type: body_corrupt, mode: truncate, truncate_bytes: 10, compressed: decoded }
    activation:
      after_matches: 50
      ramp:
        from_percentage: 0
        to_percentage: 50
        over_ms: 60000
`)
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	a := cfg.Rules[0].Activation
	if a == nil || a.AfterMatches != 50 || a.Ramp == nil || a.Ramp.ToPercentage != 50 || a.Ramp.OverMs != 60000 {
		t.Errorf("unexpected activation %+v", a)
	}
	if cfg.Rules[0].Fault.Compressed != "decoded" {
		t.Errorf("compressed: %q", cfg.Rules[0].Fault.Compressed)
	}
	for _, bad := range []string{
		"    activation: { after_matches: -1 }\n",
		"    activation: { ramp: { from_percentage: 0, to_percentage: 120, over_ms: 1 } }\n",
	} {
		if _, err := config.Load(writeConfig(t, "proxy: { upstream_url: http://svc }\nrules:\n  - id: r\n    fault: { type: error }\n"+bad)); err == nil {
			t.Errorf("want load error for %q", bad)
		}
	}
	if _, err := config.Load(writeConfig(t, "proxy: { upstream_url: http://svc }\nrules:\n  - id: r\n    fault: { type: body_corrupt, compressed: zip }\n")); err == nil {
		t.Error("want load error for compressed: zip")
	}
}
