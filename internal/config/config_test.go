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
