package traffic_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

func TestEventEntry_CompactJSON(t *testing.T) {
	e := traffic.Entry{
		ID:        "ev1",
		Timestamp: time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC),
		Event:     traffic.EventRuleExpired,
		RuleID:    "payment-errors",
		Reason:    "faults",
	}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"ev1","timestamp":"2026-12-17T10:00:00Z","event":"rule_expired","rule_id":"payment-errors","reason":"faults"}`
	if string(b) != want {
		t.Errorf("got  %s\nwant %s", b, want)
	}
}

func TestRequestEntry_JSONUnchanged(t *testing.T) {
	e := traffic.Entry{ID: "r1", Method: "GET", Path: "/x", ResponseStatus: 200}
	b, _ := json.Marshal(e)
	var m map[string]any
	json.Unmarshal(b, &m)
	for _, k := range []string{"event", "rule_id", "reason"} {
		if _, ok := m[k]; ok {
			t.Errorf("request entry must not contain %q: %s", k, b)
		}
	}
	for _, k := range []string{"id", "timestamp", "method", "path", "response_status", "total_latency_ms", "bytes_sent"} {
		if _, ok := m[k]; !ok {
			t.Errorf("request entry lost %q: %s", k, b)
		}
	}
}

func TestEventEntry_RoundTrip(t *testing.T) {
	in := traffic.Entry{ID: "ev", Event: traffic.EventRuleExpired, RuleID: "r", Reason: "time"}
	b, _ := json.Marshal(in)
	var out traffic.Entry
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.Event != in.Event || out.RuleID != "r" || out.Reason != "time" {
		t.Errorf("round trip lost fields: %+v", out)
	}
}

func TestEventEntry_ExcludedByRequestFilters(t *testing.T) {
	l := traffic.New(10)
	l.Append(traffic.Entry{ID: "req", Path: "/api/payment", FaultApplied: &traffic.FaultDetail{Type: "error"}})
	l.Append(traffic.Entry{ID: "ev", Event: traffic.EventRuleExpired, RuleID: "r", Reason: "time"})
	if got := l.List(10, "", false); len(got) != 2 {
		t.Errorf("unfiltered list must include events, got %d", len(got))
	}
	if got := l.List(10, "", true); len(got) != 1 || got[0].ID != "req" {
		t.Errorf("fault_only must exclude events, got %+v", got)
	}
	if got := l.List(10, "/api", false); len(got) != 1 || got[0].ID != "req" {
		t.Errorf("path_filter must exclude events, got %+v", got)
	}
}
