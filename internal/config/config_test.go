package config_test

import (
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
