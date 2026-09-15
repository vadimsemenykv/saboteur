package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/vadimsemenykv/saboteur/client"
)

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func newTable(w io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
}

func matchSummary(m client.Match) string {
	var parts []string
	switch {
	case m.Path != "":
		parts = append(parts, "path="+m.Path)
	case m.PathPrefix != "":
		parts = append(parts, "prefix="+m.PathPrefix)
	case m.PathRegex != "":
		parts = append(parts, "regex="+m.PathRegex)
	}
	if len(m.Methods) > 0 {
		parts = append(parts, strings.Join(m.Methods, "|"))
	}
	if len(m.Headers) > 0 {
		parts = append(parts, fmt.Sprintf("headers(%d)", len(m.Headers)))
	}
	if len(m.QueryParams) > 0 {
		parts = append(parts, fmt.Sprintf("query(%d)", len(m.QueryParams)))
	}
	if b := m.Body; b != nil {
		var bs []string
		if b.Contains != "" {
			bs = append(bs, "contains:"+b.Contains)
		}
		if b.Regex != "" {
			bs = append(bs, "regex:"+b.Regex)
		}
		if b.JSON != nil {
			bs = append(bs, b.JSON.Path+"="+b.JSON.Equals)
		}
		parts = append(parts, "body["+strings.Join(bs, ",")+"]")
	}
	if len(parts) == 0 {
		return "(all)"
	}
	return strings.Join(parts, " ")
}

func faultSummary(f client.Fault) string {
	switch f.Type {
	case client.FaultError:
		if f.StatusCode != 0 {
			return "error " + strconv.Itoa(f.StatusCode)
		}
	case client.FaultLatency:
		if f.FixedMs != 0 {
			return fmt.Sprintf("latency %dms", f.FixedMs)
		}
		if f.Mode != "" {
			return "latency " + f.Mode
		}
	case client.FaultThrottle:
		return fmt.Sprintf("throttle %dB/s", f.BytesPerSecond)
	case client.FaultBodyCorrupt:
		if f.Mode != "" {
			return "body_corrupt " + f.Mode
		}
	}
	return f.Type
}

func faultsCell(r client.Rule) string {
	if r.Expiry != nil && r.Expiry.AfterFaults > 0 {
		return fmt.Sprintf("%d/%d", r.FaultsApplied, r.Expiry.AfterFaults)
	}
	return strconv.FormatInt(r.FaultsApplied, 10)
}

func expiresCell(r client.Rule, now time.Time) string {
	if r.ExpiresAt == nil {
		if r.Expiry != nil && (r.Expiry.AfterMs > 0 || r.Expiry.AfterFaults > 0) {
			return "on " + expiryAction(r.Expiry)
		}
		return "-"
	}
	left := r.ExpiresAt.Sub(now).Round(time.Second)
	if left < 0 {
		left = 0
	}
	return left.String()
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func printRules(w io.Writer, rs []client.Rule) error {
	tw := newTable(w)
	fmt.Fprintln(tw, "ID\tENABLED\tPRIORITY\tPCT\tMATCH\tFAULT\tFAULTS\tEXPIRES")
	now := time.Now()
	for _, r := range rs {
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d%%\t%s\t%s\t%s\t%s\n", r.ID, yesNo(r.Enabled), r.Priority, r.Percentage,
			matchSummary(r.Match), faultSummary(r.Fault), faultsCell(r), expiresCell(r, now))
	}
	return tw.Flush()
}

func printRule(w io.Writer, r client.Rule) error {
	tw := newTable(w)
	fmt.Fprintf(tw, "ID:\t%s\n", r.ID)
	fmt.Fprintf(tw, "Enabled:\t%s\n", yesNo(r.Enabled))
	fmt.Fprintf(tw, "Priority:\t%d\n", r.Priority)
	fmt.Fprintf(tw, "Percentage:\t%d%%\n", r.Percentage)
	fmt.Fprintf(tw, "Source:\t%s\n", r.Source)
	if r.Description != "" {
		fmt.Fprintf(tw, "Description:\t%s\n", r.Description)
	}
	fmt.Fprintf(tw, "Match:\t%s\n", matchSummary(r.Match))
	fmt.Fprintf(tw, "Fault:\t%s\n", faultSummary(r.Fault))
	fmt.Fprintf(tw, "Faults applied:\t%s\n", faultsCell(r))
	if r.Expiry != nil {
		fmt.Fprintf(tw, "Expiry:\tafter_ms=%d after_faults=%d action=%s\n", r.Expiry.AfterMs, r.Expiry.AfterFaults, expiryAction(r.Expiry))
	}
	if r.ExpiresAt != nil {
		fmt.Fprintf(tw, "Expires at:\t%s (%s)\n", r.ExpiresAt.Format(time.RFC3339), expiresCell(r, time.Now()))
	}
	return tw.Flush()
}

func printScenarios(w io.Writer, list []client.Scenario) error {
	tw := newTable(w)
	fmt.Fprintln(tw, "ID\tACTIVE\tRULES\tDESCRIPTION")
	for _, s := range list {
		rules := strings.Join(s.Rules, ",")
		if len(s.MissingRules) > 0 {
			rules += " (missing: " + strings.Join(s.MissingRules, ",") + ")"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.ID, yesNo(s.Active), rules, s.Description)
	}
	return tw.Flush()
}

func trafficLine(e client.TrafficEntry) string {
	ts := e.Timestamp.Local().Format("15:04:05.000")
	if e.Event != "" {
		return fmt.Sprintf("%s  %-7s %s rule=%s reason=%s", ts, "EVENT", e.Event, e.RuleID, e.Reason)
	}
	fault := "-"
	if e.FaultApplied != nil {
		fault = e.FaultApplied.Type
		if e.MatchedRuleID != "" {
			fault += "(" + e.MatchedRuleID + ")"
		}
	}
	path := e.Path
	if e.Query != "" {
		path += "?" + e.Query
	}
	return fmt.Sprintf("%s  %-7s %-40s %3d  %-28s %dms", ts, e.Method, path, e.ResponseStatus, fault, e.TotalLatencyMs)
}

func expiryAction(e *client.Expiry) string {
	if e == nil || e.Action == "" {
		return client.ExpiryDisable
	}
	return e.Action
}
