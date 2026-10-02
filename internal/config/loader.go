package config

import (
	"fmt"
	"os"
	"strconv"

	"gopkg.in/yaml.v3"
)

// Defaults returns a Config with all default values applied.
func Defaults() *Config {
	return &Config{
		Proxy: ProxyConfig{
			Port:                  8080,
			TimeoutMs:             30000,
			MaxIdleConns:          100,
			HealthCheckIntervalMs: 10000,
			MaxMatchBodyBytes:     DefaultMaxMatchBodyBytes,
		},
		Control: ControlConfig{
			Port: 8081,
			Bind: "0.0.0.0",
		},
		TrafficLog: TrafficLogConfig{
			MaxEntries: 1000,
		},
		LogLevel:  "info",
		LogFormat: "json",
	}
}

// Load reads the config from path (if non-empty), then overlays environment variables.
// Returns an error if UPSTREAM_URL is not set by either source.
func Load(path string) (*Config, error) {
	cfg := Defaults()

	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read config file: %w", err)
		}
		if err := yaml.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("parse config file: %w", err)
		}
	}

	applyEnv(cfg)

	if cfg.Proxy.UpstreamURL == "" {
		return nil, fmt.Errorf("upstream URL is required (set UPSTREAM_URL or proxy.upstream_url in config)")
	}

	if err := validateScenarios(cfg); err != nil {
		return nil, err
	}
	for _, r := range cfg.Rules {
		if err := r.Match.Validate(); err != nil {
			return nil, fmt.Errorf("rule %q: %w", r.ID, err)
		}
		if err := r.Expiry.Validate(); err != nil {
			return nil, fmt.Errorf("rule %q: %w", r.ID, err)
		}
		if err := r.Activation.Validate(); err != nil {
			return nil, fmt.Errorf("rule %q: %w", r.ID, err)
		}
		if err := ValidateFault(r.Fault); err != nil {
			return nil, fmt.Errorf("rule %q: %w", r.ID, err)
		}
	}

	return cfg, nil
}

func applyEnv(cfg *Config) {
	if v := os.Getenv("UPSTREAM_URL"); v != "" {
		cfg.Proxy.UpstreamURL = v
	}
	if v := os.Getenv("PROXY_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Proxy.Port = n
		}
	}
	if v := os.Getenv("CONTROL_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Control.Port = n
		}
	}
	if v := os.Getenv("CONTROL_BIND"); v != "" {
		cfg.Control.Bind = v
	}
	if v := os.Getenv("API_KEY"); v != "" {
		cfg.Control.APIKey = v
	}
	if v := os.Getenv("TRAFFIC_LOG_SIZE"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.TrafficLog.MaxEntries = n
		}
	}
	if v := os.Getenv("LOG_LEVEL"); v != "" {
		cfg.LogLevel = v
	}
	if v := os.Getenv("LOG_FORMAT"); v != "" {
		cfg.LogFormat = v
	}
}

// validateScenarios checks that config scenarios have unique IDs and reference rules
// defined in the same config file.
func validateScenarios(cfg *Config) error {
	ruleIDs := make(map[string]bool, len(cfg.Rules))
	for _, r := range cfg.Rules {
		ruleIDs[r.ID] = true
	}
	seen := map[string]bool{}
	for _, sc := range cfg.Scenarios {
		if sc.ID == "" {
			return fmt.Errorf("scenario without id")
		}
		if seen[sc.ID] {
			return fmt.Errorf("scenario %q defined twice", sc.ID)
		}
		seen[sc.ID] = true
		if len(sc.Rules) == 0 {
			return fmt.Errorf("scenario %q: rules must not be empty", sc.ID)
		}
		for _, id := range sc.Rules {
			if !ruleIDs[id] {
				return fmt.Errorf("scenario %q: unknown rule %q (config scenarios must reference rules from the config file)", sc.ID, id)
			}
		}
	}
	return nil
}
