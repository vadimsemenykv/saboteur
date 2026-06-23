package traffic

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
)

// EventRuleExpired is the Event of a log entry that records a rule expiry.
const EventRuleExpired = "rule_expired"

// FaultDetail holds a summary of the fault that was applied, if any.
type FaultDetail struct {
	Type       string `json:"type"`
	StatusCode int    `json:"status_code,omitempty"`
}

// Entry is a single traffic log record.
type Entry struct {
	ID                string       `json:"id"`
	Timestamp         time.Time    `json:"timestamp"`
	Method            string       `json:"method"`
	Path              string       `json:"path"`
	Query             string       `json:"query,omitempty"`
	RequestHeaders    http.Header  `json:"request_headers,omitempty"`
	MatchedRuleID     string       `json:"matched_rule_id,omitempty"`
	FaultApplied      *FaultDetail `json:"fault_applied,omitempty"`
	UpstreamStatus    *int         `json:"upstream_status,omitempty"`
	ResponseStatus    int          `json:"response_status"`
	TotalLatencyMs    int64        `json:"total_latency_ms"`
	UpstreamLatencyMs *int64       `json:"upstream_latency_ms,omitempty"`
	BytesSent         int64        `json:"bytes_sent"`

	// Event is empty for proxied requests and names the event for other entries
	// (EventRuleExpired). RuleID and Reason describe the event.
	Event  string `json:"event,omitempty"`
	RuleID string `json:"rule_id,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// MarshalJSON writes event entries in a compact form (id, timestamp, event, rule_id,
// reason). Request entries keep their usual shape.
func (e Entry) MarshalJSON() ([]byte, error) {
	if e.Event != "" {
		return json.Marshal(struct {
			ID        string    `json:"id"`
			Timestamp time.Time `json:"timestamp"`
			Event     string    `json:"event"`
			RuleID    string    `json:"rule_id,omitempty"`
			Reason    string    `json:"reason,omitempty"`
		}{e.ID, e.Timestamp, e.Event, e.RuleID, e.Reason})
	}
	type plain Entry // drops the MarshalJSON method
	return json.Marshal(plain(e))
}

// Log is a fixed-capacity ring-buffer of traffic entries.
type Log struct {
	mu      sync.Mutex
	entries []Entry
	cap     int
	start   int // index of oldest entry
	count   int
}

// New returns a Log with the given capacity.
func New(capacity int) *Log {
	if capacity <= 0 {
		capacity = 1000
	}
	return &Log{
		entries: make([]Entry, capacity),
		cap:     capacity,
	}
}

// Append adds an entry to the ring buffer, evicting the oldest if full.
func (l *Log) Append(e Entry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.count < l.cap {
		l.entries[(l.start+l.count)%l.cap] = e
		l.count++
	} else {
		// Overwrite oldest.
		l.entries[l.start] = e
		l.start = (l.start + 1) % l.cap
	}
}

// List returns up to limit entries (newest first) optionally filtered by path
// substring and fault-only flag.
func (l *Log) List(limit int, pathFilter string, faultOnly bool) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()

	// Collect in reverse order (newest first).
	out := make([]Entry, 0, l.count)
	for i := l.count - 1; i >= 0; i-- {
		e := l.entries[(l.start+i)%l.cap]
		if pathFilter != "" && !strings.Contains(e.Path, pathFilter) {
			continue
		}
		if faultOnly && e.FaultApplied == nil {
			continue
		}
		out = append(out, e)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// Clear removes all entries.
func (l *Log) Clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = make([]Entry, l.cap)
	l.start = 0
	l.count = 0
}

// Len returns the current number of entries.
func (l *Log) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.count
}
