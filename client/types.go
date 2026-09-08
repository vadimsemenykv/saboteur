package client

import "time"

// Rule is a fault injection rule. The JSON form is the one used by the control API.
type Rule struct {
	ID          string  `json:"id"`
	Enabled     bool    `json:"enabled"`
	Priority    int     `json:"priority"`
	Description string  `json:"description,omitempty"`
	Source      string  `json:"source"` // read-only: "config" or "runtime"
	Match       Match   `json:"match"`
	Percentage  int     `json:"percentage"`
	Fault       Fault   `json:"fault"`
	Expiry      *Expiry `json:"expiry,omitempty"`

	// FaultsApplied is read-only: faults applied since the rule was created or last enabled.
	FaultsApplied int64 `json:"faults_applied"`
	// ExpiresAt is read-only: when the rule expires by Expiry.AfterMs (enabled rules only).
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// Match lists the request conditions of a rule. All set fields must match; unset fields
// match anything. At most one of Path, PathPrefix and PathRegex may be set.
type Match struct {
	Path        string            `json:"path,omitempty"`
	PathPrefix  string            `json:"path_prefix,omitempty"`
	PathRegex   string            `json:"path_regex,omitempty"`
	Methods     []string          `json:"methods,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	QueryParams map[string]string `json:"query_params,omitempty"`
	Body        *BodyMatch        `json:"body,omitempty"`
}

// BodyMatch lists request body conditions; all set conditions must hold. The body is
// read up to proxy.max_match_body_bytes (64 KiB by default); larger bodies do not match.
type BodyMatch struct {
	Contains string     `json:"contains,omitempty"` // substring, any Content-Type
	Regex    string     `json:"regex,omitempty"`    // RE2
	JSON     *JSONMatch `json:"json,omitempty"`     // JSON bodies only
}

// JSONMatch compares the scalar at Path ("$.a.b", "$.items[0].id") with Equals, as
// strings ("true", "42").
type JSONMatch struct {
	Path   string `json:"path"`
	Equals string `json:"equals"`
}

// Fault types.
const (
	FaultLatency      = "latency"
	FaultError        = "error"
	FaultAbort        = "abort"
	FaultTimeout      = "timeout"
	FaultBodyCorrupt  = "body_corrupt"
	FaultHeaderInject = "header_inject"
	FaultThrottle     = "throttle"
)

// Fault describes the fault a rule injects. Which fields apply depends on Type.
type Fault struct {
	Type string `json:"type"`

	// latency
	Mode     string  `json:"mode,omitempty"`
	FixedMs  int     `json:"fixed_ms,omitempty"`
	MinMs    int     `json:"min_ms,omitempty"`
	MaxMs    int     `json:"max_ms,omitempty"`
	MeanMs   float64 `json:"mean_ms,omitempty"`
	StddevMs float64 `json:"stddev_ms,omitempty"`
	ApplyTo  string  `json:"apply_to,omitempty"`

	// error + header_inject
	StatusCode int               `json:"status_code,omitempty"`
	Body       string            `json:"body,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`

	// abort
	AfterBytes int `json:"after_bytes,omitempty"`

	// body_corrupt
	TruncateBytes int `json:"truncate_bytes,omitempty"`

	// throttle
	BytesPerSecond int `json:"bytes_per_second,omitempty"`
}

// Expiry actions.
const (
	ExpiryDisable = "disable"
	ExpiryDelete  = "delete"
)

// Expiry makes a rule turn itself off after a time or a number of applied faults,
// whichever comes first.
type Expiry struct {
	AfterMs     int64  `json:"after_ms,omitempty"`
	AfterFaults int64  `json:"after_faults,omitempty"`
	Action      string `json:"action,omitempty"` // ExpiryDisable (default) or ExpiryDelete
}

// RulePatch is the body of PatchRule. Nil fields are left unchanged.
type RulePatch struct {
	Enabled    *bool `json:"enabled,omitempty"`
	Priority   *int  `json:"priority,omitempty"`
	Percentage *int  `json:"percentage,omitempty"`
}

// Ptr returns a pointer to v, for building a RulePatch.
func Ptr[T any](v T) *T { return &v }

// Traffic event names.
const EventRuleExpired = "rule_expired"

// TrafficEntry is a traffic log record. Proxied requests have an empty Event; event
// entries (EventRuleExpired) carry only ID, Timestamp, Event, RuleID and Reason.
type TrafficEntry struct {
	ID                string              `json:"id"`
	Timestamp         time.Time           `json:"timestamp"`
	Method            string              `json:"method"`
	Path              string              `json:"path"`
	Query             string              `json:"query,omitempty"`
	RequestHeaders    map[string][]string `json:"request_headers,omitempty"`
	MatchedRuleID     string              `json:"matched_rule_id,omitempty"`
	FaultApplied      *FaultDetail        `json:"fault_applied,omitempty"`
	UpstreamStatus    *int                `json:"upstream_status,omitempty"`
	ResponseStatus    int                 `json:"response_status"`
	TotalLatencyMs    int64               `json:"total_latency_ms"`
	UpstreamLatencyMs *int64              `json:"upstream_latency_ms,omitempty"`
	BytesSent         int64               `json:"bytes_sent"`

	Event  string `json:"event,omitempty"`
	RuleID string `json:"rule_id,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// FaultDetail summarises the fault applied to a request.
type FaultDetail struct {
	Type       string `json:"type"`
	StatusCode int    `json:"status_code,omitempty"`
}

// TrafficQuery filters Traffic. Zero values mean no filter (and the server's default
// limit of 100).
type TrafficQuery struct {
	Limit      int
	PathFilter string
	FaultOnly  bool
}

// Health is the response of GET /health.
type Health struct {
	Status  string `json:"status"`
	Version string `json:"version,omitempty"`
}

// Scenario is a named set of rules switched on and off together.
type Scenario struct {
	ID          string   `json:"id"`
	Description string   `json:"description,omitempty"`
	Rules       []string `json:"rules"`
	Source      string   `json:"source"` // read-only: "config" or "runtime"

	// Active is read-only: true when every rule of the scenario exists and is enabled.
	Active bool `json:"active"`
	// MissingRules is read-only: referenced rules that no longer exist.
	MissingRules []string `json:"missing_rules,omitempty"`
}
