package config

// Config is the top-level configuration structure.
type Config struct {
	Proxy      ProxyConfig      `yaml:"proxy"       json:"proxy"`
	Control    ControlConfig    `yaml:"control"     json:"control"`
	TrafficLog TrafficLogConfig `yaml:"traffic_log" json:"traffic_log"`
	Rules      []RuleConfig     `yaml:"rules"       json:"rules"`
	LogLevel   string           `yaml:"log_level"   json:"log_level"`
	LogFormat  string           `yaml:"log_format"  json:"log_format"`
}

// ProxyConfig holds settings for the proxy listener and upstream.
type ProxyConfig struct {
	Port         int    `yaml:"port"           json:"port"`
	UpstreamURL  string `yaml:"upstream_url"   json:"upstream_url"`
	TimeoutMs    int    `yaml:"timeout_ms"     json:"timeout_ms"`
	MaxIdleConns int    `yaml:"max_idle_conns" json:"max_idle_conns"`
	// HealthCheckIntervalMs is the period of the background TCP check of the upstream.
	// 0 disables the check.
	HealthCheckIntervalMs int `yaml:"health_check_interval_ms" json:"health_check_interval_ms"`
}

// ControlConfig holds settings for the control API server.
type ControlConfig struct {
	Port   int    `yaml:"port"    json:"port"`
	Bind   string `yaml:"bind"    json:"bind"`
	APIKey string `yaml:"api_key" json:"api_key"`
}

// TrafficLogConfig holds settings for the traffic log ring buffer.
type TrafficLogConfig struct {
	MaxEntries int `yaml:"max_entries" json:"max_entries"`
}

// RuleConfig is the serialisable form of a fault injection rule.
type RuleConfig struct {
	ID          string      `yaml:"id"          json:"id"`
	Enabled     bool        `yaml:"enabled"     json:"enabled"`
	Priority    int         `yaml:"priority"    json:"priority"`
	Description string      `yaml:"description" json:"description,omitempty"`
	Match       MatchConfig `yaml:"match"       json:"match"`
	Percentage  int         `yaml:"percentage"  json:"percentage"`
	Fault       FaultConfig `yaml:"fault"       json:"fault"`
}

// MatchConfig specifies request conditions that must all be true for a rule to match.
// At most one of Path, PathPrefix, PathRegex may be set.
type MatchConfig struct {
	Path        string            `yaml:"path"         json:"path,omitempty"`
	PathPrefix  string            `yaml:"path_prefix"  json:"path_prefix,omitempty"`
	PathRegex   string            `yaml:"path_regex"   json:"path_regex,omitempty"`
	Methods     []string          `yaml:"methods"      json:"methods,omitempty"`
	Headers     map[string]string `yaml:"headers"      json:"headers,omitempty"`
	QueryParams map[string]string `yaml:"query_params" json:"query_params,omitempty"`
}

// FaultConfig describes a fault to inject. Fields used depend on Type.
type FaultConfig struct {
	Type string `yaml:"type" json:"type"`

	// latency
	Mode     string  `yaml:"mode,omitempty"      json:"mode,omitempty"`
	FixedMs  int     `yaml:"fixed_ms,omitempty"  json:"fixed_ms,omitempty"`
	MinMs    int     `yaml:"min_ms,omitempty"    json:"min_ms,omitempty"`
	MaxMs    int     `yaml:"max_ms,omitempty"    json:"max_ms,omitempty"`
	MeanMs   float64 `yaml:"mean_ms,omitempty"   json:"mean_ms,omitempty"`
	StddevMs float64 `yaml:"stddev_ms,omitempty" json:"stddev_ms,omitempty"`
	ApplyTo  string  `yaml:"apply_to,omitempty"  json:"apply_to,omitempty"`

	// error + header_inject
	StatusCode int               `yaml:"status_code,omitempty" json:"status_code,omitempty"`
	Body       string            `yaml:"body,omitempty"        json:"body,omitempty"`
	Headers    map[string]string `yaml:"headers,omitempty"     json:"headers,omitempty"`

	// abort
	AfterBytes int `yaml:"after_bytes,omitempty" json:"after_bytes,omitempty"`

	// body_corrupt
	TruncateBytes int `yaml:"truncate_bytes,omitempty" json:"truncate_bytes,omitempty"`

	// throttle
	BytesPerSecond int `yaml:"bytes_per_second,omitempty" json:"bytes_per_second,omitempty"`
}
