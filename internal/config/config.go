package config

import (
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/vadimsemenykv/saboteur/internal/jsonpath"
)

// Config is the top-level configuration structure.
type Config struct {
	Proxy      ProxyConfig      `yaml:"proxy"       json:"proxy"`
	Control    ControlConfig    `yaml:"control"     json:"control"`
	TrafficLog TrafficLogConfig `yaml:"traffic_log" json:"traffic_log"`
	Rules      []RuleConfig     `yaml:"rules"       json:"rules"`
	Scenarios  []ScenarioConfig `yaml:"scenarios"   json:"scenarios,omitempty"`
	Telemetry  TelemetryConfig  `yaml:"telemetry"   json:"telemetry"`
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
	// MaxMatchBodyBytes caps how much of a request body is read for match.body rules.
	// Larger bodies do not match. <= 0 means the default (64 KiB).
	MaxMatchBodyBytes int64 `yaml:"max_match_body_bytes" json:"max_match_body_bytes"`
}

// DefaultMaxMatchBodyBytes is the default of proxy.max_match_body_bytes.
const DefaultMaxMatchBodyBytes = 64 << 10

// TelemetryConfig holds OpenTelemetry settings. Tracing is off unless an OTLP endpoint
// is set here or through the standard OTEL_EXPORTER_OTLP_* environment variables.
type TelemetryConfig struct {
	// OTLPEndpoint is the OTLP collector URL, e.g. "http://otel-collector:4318" for
	// http/protobuf or "http://otel-collector:4317" for grpc (OTEL_EXPORTER_OTLP_PROTOCOL).
	OTLPEndpoint string `yaml:"otlp_endpoint" json:"otlp_endpoint,omitempty"`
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
	// Expiry optionally disables or deletes the rule after a time or a number of faults.
	Expiry *ExpiryConfig `yaml:"expiry,omitempty" json:"expiry,omitempty"`
	// Activation optionally delays the fault and ramps its percentage up over time.
	Activation *ActivationConfig `yaml:"activation,omitempty" json:"activation,omitempty"`
}

// ActivationConfig makes a fault start late and grow, like a degrading service. The state
// restarts when the rule is enabled and on every PUT or PATCH.
type ActivationConfig struct {
	// AfterMatches lets the first N requests that match the rule pass clean (counted
	// before the percentage check).
	AfterMatches int64 `yaml:"after_matches,omitempty" json:"after_matches,omitempty"`
	// Ramp grows the fault percentage linearly. While set, the rule's percentage is ignored.
	Ramp *RampConfig `yaml:"ramp,omitempty" json:"ramp,omitempty"`
}

// RampConfig grows the percentage from FromPercentage to ToPercentage over OverMs, then
// holds ToPercentage. It starts after AfterMatches, or right away without it.
type RampConfig struct {
	FromPercentage int   `yaml:"from_percentage" json:"from_percentage"`
	ToPercentage   int   `yaml:"to_percentage"   json:"to_percentage"`
	OverMs         int64 `yaml:"over_ms"         json:"over_ms"`
}

// Validate checks the activation settings. A nil ActivationConfig is valid.
func (a *ActivationConfig) Validate() error {
	if a == nil {
		return nil
	}
	if a.AfterMatches < 0 {
		return fmt.Errorf("activation.after_matches must be >= 0, got %d", a.AfterMatches)
	}
	if r := a.Ramp; r != nil {
		if r.FromPercentage < 0 || r.FromPercentage > 100 || r.ToPercentage < 0 || r.ToPercentage > 100 {
			return fmt.Errorf("activation.ramp percentages must be between 0 and 100")
		}
		if r.OverMs < 0 {
			return fmt.Errorf("activation.ramp.over_ms must be >= 0, got %d", r.OverMs)
		}
	}
	return nil
}

// Body corruption of compressed responses.
const (
	CompressedRaw     = "raw"
	CompressedDecoded = "decoded"
)

// ValidateFault checks fault settings that have a fixed set of values.
func ValidateFault(f FaultConfig) error {
	switch f.Compressed {
	case "", CompressedRaw, CompressedDecoded:
	default:
		return fmt.Errorf("fault.compressed must be %q or %q, got %q", CompressedRaw, CompressedDecoded, f.Compressed)
	}
	return nil
}

// ScenarioConfig is a named set of rules that can be activated and deactivated together.
type ScenarioConfig struct {
	ID          string   `yaml:"id"          json:"id"`
	Description string   `yaml:"description" json:"description,omitempty"`
	Rules       []string `yaml:"rules"       json:"rules"`
}

// Expiry actions.
const (
	ExpiryActionDisable = "disable"
	ExpiryActionDelete  = "delete"
)

// ExpiryConfig makes a rule switch itself off. Both triggers are optional; whichever
// happens first fires. The timer and the counter start when the rule is created and
// restart every time it is enabled.
type ExpiryConfig struct {
	// AfterMs expires the rule this many milliseconds after creation or enabling. 0 = off.
	AfterMs int64 `yaml:"after_ms,omitempty" json:"after_ms,omitempty"`
	// AfterFaults expires the rule after the fault was applied this many times. 0 = off.
	AfterFaults int64 `yaml:"after_faults,omitempty" json:"after_faults,omitempty"`
	// Action is "disable" (default) or "delete".
	Action string `yaml:"action,omitempty" json:"action,omitempty"`
}

// Validate checks the expiry settings. A nil ExpiryConfig is valid.
func (e *ExpiryConfig) Validate() error {
	if e == nil {
		return nil
	}
	if e.AfterMs < 0 {
		return fmt.Errorf("expiry.after_ms must be >= 0, got %d", e.AfterMs)
	}
	if e.AfterFaults < 0 {
		return fmt.Errorf("expiry.after_faults must be >= 0, got %d", e.AfterFaults)
	}
	switch e.Action {
	case "", ExpiryActionDisable, ExpiryActionDelete:
	default:
		return fmt.Errorf("expiry.action must be %q or %q, got %q", ExpiryActionDisable, ExpiryActionDelete, e.Action)
	}
	return nil
}

// ActionOrDefault returns the configured action, defaulting to "disable".
func (e *ExpiryConfig) ActionOrDefault() string {
	if e == nil || e.Action == "" {
		return ExpiryActionDisable
	}
	return e.Action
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
	// Body matches on the request body. It is read only for rules that set it and only
	// after path, method, header and query checks pass.
	Body *BodyMatch `yaml:"body,omitempty" json:"body,omitempty"`
}

// BodyMatch lists request body conditions; all set conditions must hold.
type BodyMatch struct {
	// Contains is a substring of the body (any Content-Type).
	Contains string `yaml:"contains,omitempty" json:"contains,omitempty"`
	// Regex is an RE2 expression matched against the body.
	Regex string `yaml:"regex,omitempty" json:"regex,omitempty"`
	// JSON compares one value of a JSON body.
	JSON *JSONMatch `yaml:"json,omitempty" json:"json,omitempty"`
}

// JSONMatch compares the scalar at Path ("$.a.b", "$.items[0].id") with Equals. Scalars
// are compared as strings, so true and 42 match "true" and "42".
type JSONMatch struct {
	Path   string     `yaml:"path"   json:"path"`
	Equals ScalarText `yaml:"equals" json:"equals"`
}

// ScalarText is a string that also accepts a JSON number, boolean or null and keeps it
// as text, so "equals": 42 and "equals": "42" are the same.
type ScalarText string

// UnmarshalJSON accepts a JSON string or any other scalar.
func (s *ScalarText) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*s = ScalarText(v)
		return nil
	}
	if len(b) > 0 && (b[0] == '{' || b[0] == '[') {
		return fmt.Errorf("json.equals must be a scalar, got %s", b)
	}
	*s = ScalarText(b)
	return nil
}

// Validate checks the match settings that can be wrong at creation time: the body regex
// must compile and the JSON path must be in the supported subset.
func (m *MatchConfig) Validate() error {
	if m == nil || m.Body == nil {
		return nil
	}
	if m.Body.Regex != "" {
		if _, err := regexp.Compile(m.Body.Regex); err != nil {
			return fmt.Errorf("match.body.regex: %w", err)
		}
	}
	if j := m.Body.JSON; j != nil {
		if j.Path == "" {
			return fmt.Errorf("match.body.json.path is required")
		}
		if _, err := jsonpath.Parse(j.Path); err != nil {
			return fmt.Errorf("match.body.json.path: %w", err)
		}
	}
	return nil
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
	// Compressed is "raw" (default: corrupt the bytes as sent, compressed or not) or
	// "decoded" (gunzip a gzip response, corrupt it, gzip it again).
	Compressed string `yaml:"compressed,omitempty" json:"compressed,omitempty"`

	// throttle
	BytesPerSecond int `yaml:"bytes_per_second,omitempty" json:"bytes_per_second,omitempty"`
}
