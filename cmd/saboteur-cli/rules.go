package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/vadimsemenykv/saboteur/client"
)

func runRules(e *env, cmd string, args []string) error {
	switch cmd {
	case "list":
		return rulesList(e, args)
	case "get":
		return rulesGet(e, args)
	case "add":
		return rulesAdd(e, args)
	case "apply":
		return rulesApply(e, args)
	case "enable", "disable":
		return rulesToggle(e, args, cmd == "enable")
	case "delete":
		return rulesDelete(e, args)
	case "reset":
		return rulesReset(e, args)
	default:
		return usagef("unknown rules command %q", cmd)
	}
}

func rulesList(e *env, args []string) error {
	if _, err := parseCommand(e, newFlagSet("rules list"), args, 0, ""); err != nil {
		return err
	}
	rs, err := e.client().ListRules(e.ctx)
	if err != nil {
		return err
	}
	if e.json() {
		if rs == nil {
			rs = []client.Rule{}
		}
		return printJSON(e.stdout, rs)
	}
	return printRules(e.stdout, rs)
}

func rulesGet(e *env, args []string) error {
	pos, err := parseCommand(e, newFlagSet("rules get"), args, 1, "a rule id")
	if err != nil {
		return err
	}
	r, err := e.client().GetRule(e.ctx, pos[0])
	if err != nil {
		return err
	}
	if e.json() {
		return printJSON(e.stdout, r)
	}
	return printRule(e.stdout, *r)
}

func rulesToggle(e *env, args []string, enabled bool) error {
	name := "rules disable"
	if enabled {
		name = "rules enable"
	}
	pos, err := parseCommand(e, newFlagSet(name), args, 1, "a rule id")
	if err != nil {
		return err
	}
	r, err := e.client().PatchRule(e.ctx, pos[0], client.RulePatch{Enabled: client.Ptr(enabled)})
	if err != nil {
		return err
	}
	if e.json() {
		return printJSON(e.stdout, r)
	}
	state := "disabled"
	if enabled {
		state = "enabled"
	}
	fmt.Fprintf(e.stdout, "rule %s %s\n", r.ID, state)
	return nil
}

func rulesDelete(e *env, args []string) error {
	pos, err := parseCommand(e, newFlagSet("rules delete"), args, 1, "a rule id")
	if err != nil {
		return err
	}
	if err := e.client().DeleteRule(e.ctx, pos[0]); err != nil {
		return err
	}
	if e.json() {
		return printJSON(e.stdout, map[string]string{"deleted": pos[0]})
	}
	fmt.Fprintf(e.stdout, "rule %s deleted\n", pos[0])
	return nil
}

func rulesReset(e *env, args []string) error {
	if _, err := parseCommand(e, newFlagSet("rules reset"), args, 0, ""); err != nil {
		return err
	}
	if err := e.client().ResetRules(e.ctx); err != nil {
		return err
	}
	if e.json() {
		return printJSON(e.stdout, map[string]string{"status": "reset"})
	}
	fmt.Fprintln(e.stdout, "runtime rules deleted")
	return nil
}

// stringList is a repeatable flag that also accepts comma-separated values.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			*s = append(*s, strings.ToUpper(p))
		}
	}
	return nil
}

var faultTypes = []string{
	client.FaultLatency, client.FaultError, client.FaultAbort, client.FaultTimeout,
	client.FaultBodyCorrupt, client.FaultHeaderInject, client.FaultThrottle,
}

func rulesAdd(e *env, args []string) error {
	fs := newFlagSet("rules add")
	var (
		id, path, prefix, fault, body, desc, expireAction string
		status, latencyMs, pct, priority                  int
		expireFaults                                      int64
		expireAfter                                       time.Duration
		disabled                                          bool
		methods                                           stringList
	)
	fs.StringVar(&id, "id", "", "rule id (default: generated)")
	fs.StringVar(&path, "path", "", "exact path")
	fs.StringVar(&prefix, "path-prefix", "", "path prefix")
	fs.Var(&methods, "method", "HTTP method (repeatable or comma-separated)")
	fs.StringVar(&fault, "fault", "", "fault type")
	fs.IntVar(&status, "status", 0, "status code for error faults (default 503)")
	fs.StringVar(&body, "body", "", "response body for error faults")
	fs.IntVar(&latencyMs, "latency-ms", 0, "fixed latency in ms for latency faults")
	fs.IntVar(&pct, "pct", 100, "percentage of matching requests (0-100)")
	fs.IntVar(&priority, "priority", 10, "priority (lower first)")
	fs.DurationVar(&expireAfter, "expire-after", 0, "expire after this duration, e.g. 5m")
	fs.Int64Var(&expireFaults, "expire-faults", 0, "expire after this many applied faults")
	fs.StringVar(&expireAction, "expire-action", "", "disable (default) or delete")
	fs.StringVar(&desc, "description", "", "description")
	fs.BoolVar(&disabled, "disabled", false, "create the rule disabled")
	if _, err := parseCommand(e, fs, args, 0, ""); err != nil {
		return err
	}

	switch {
	case fault == "":
		return usagef("rules add needs --fault (%s)", strings.Join(faultTypes, ", "))
	case !contains(faultTypes, fault):
		return usagef("unknown --fault %q (want one of %s)", fault, strings.Join(faultTypes, ", "))
	case path != "" && prefix != "":
		return usagef("use either --path or --path-prefix, not both")
	case pct < 0 || pct > 100:
		return usagef("--pct must be between 0 and 100")
	case expireAfter < 0 || expireFaults < 0:
		return usagef("--expire-after and --expire-faults must not be negative")
	case expireAction != "" && expireAction != client.ExpiryDisable && expireAction != client.ExpiryDelete:
		return usagef("--expire-action must be disable or delete")
	case fault == client.FaultLatency && latencyMs <= 0:
		return usagef("latency faults need --latency-ms")
	}
	if id == "" {
		b := make([]byte, 4)
		rand.Read(b)
		id = "cli-" + hex.EncodeToString(b)
	}
	r := client.Rule{
		ID: id, Enabled: !disabled, Priority: priority, Percentage: pct, Description: desc,
		Match: client.Match{Path: path, PathPrefix: prefix, Methods: methods},
		Fault: client.Fault{Type: fault},
	}
	switch fault {
	case client.FaultError:
		if status == 0 {
			status = http.StatusServiceUnavailable
		}
		r.Fault.StatusCode, r.Fault.Body = status, body
	case client.FaultLatency:
		r.Fault.Mode, r.Fault.FixedMs = "fixed", latencyMs
	}
	if expireAfter > 0 || expireFaults > 0 {
		r.Expiry = &client.Expiry{AfterMs: expireAfter.Milliseconds(), AfterFaults: expireFaults, Action: expireAction}
	}

	created, err := e.client().CreateRule(e.ctx, r)
	if err != nil {
		return err
	}
	if e.json() {
		return printJSON(e.stdout, created)
	}
	fmt.Fprintf(e.stdout, "rule %s created\n", created.ID)
	return printRules(e.stdout, []client.Rule{*created})
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// applyFile is the accepted shape of `rules apply -f`: a list of rules, or a mapping
// with rules and optional scenarios (a full Saboteur config file works too).
type applyFile struct {
	Rules     []client.Rule     `json:"rules"`
	Scenarios []client.Scenario `json:"scenarios"`
}

func readApplyFile(e *env, path string) (applyFile, error) {
	var raw []byte
	var err error
	if path == "-" {
		raw, err = io.ReadAll(e.stdin)
	} else {
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return applyFile{}, usagef("read %s: %v", path, err)
	}
	var doc any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return applyFile{}, usagef("parse %s: %v", path, err)
	}
	var out applyFile
	switch d := doc.(type) {
	case []any:
		if err := strictJSON(d, &out.Rules); err != nil {
			return applyFile{}, usagef("%s: %v", path, err)
		}
	case map[string]any:
		if r, ok := d["rules"]; ok {
			if err := strictJSON(r, &out.Rules); err != nil {
				return applyFile{}, usagef("%s: rules: %v", path, err)
			}
		}
		if s, ok := d["scenarios"]; ok {
			if err := strictJSON(s, &out.Scenarios); err != nil {
				return applyFile{}, usagef("%s: scenarios: %v", path, err)
			}
		}
	default:
		return applyFile{}, usagef("%s: want a list of rules or a mapping with rules:", path)
	}
	if len(out.Rules) == 0 && len(out.Scenarios) == 0 {
		return applyFile{}, usagef("%s: no rules or scenarios found", path)
	}
	for i, r := range out.Rules {
		if r.ID == "" {
			return applyFile{}, usagef("%s: rule #%d has no id", path, i+1)
		}
	}
	return out, nil
}

// strictJSON converts a decoded YAML value into v through JSON, rejecting unknown keys.
func strictJSON(in any, v any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func rulesApply(e *env, args []string) error {
	fs := newFlagSet("rules apply")
	var file string
	fs.StringVar(&file, "f", "", "YAML or JSON file with rules (- for stdin)")
	fs.StringVar(&file, "file", "", "YAML or JSON file with rules (- for stdin)")
	if _, err := parseCommand(e, fs, args, 0, ""); err != nil {
		return err
	}
	if file == "" {
		return usagef("rules apply needs -f FILE")
	}
	in, err := readApplyFile(e, file)
	if err != nil {
		return err
	}

	c := e.client()
	type result struct {
		Kind   string `json:"kind"`
		ID     string `json:"id"`
		Action string `json:"action"`
	}
	var results []result
	for _, r := range in.Rules {
		action := "created"
		if _, err := c.CreateRule(e.ctx, r); err != nil {
			var apiErr *client.APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusConflict {
				return fmt.Errorf("rule %s: %w", r.ID, err)
			}
			if _, err := c.ReplaceRule(e.ctx, r.ID, r); err != nil {
				return fmt.Errorf("rule %s: %w", r.ID, err)
			}
			action = "updated"
		}
		results = append(results, result{"rule", r.ID, action})
	}
	for _, s := range in.Scenarios {
		action := "created"
		if _, err := c.CreateScenario(e.ctx, s); err != nil {
			var apiErr *client.APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusConflict {
				return fmt.Errorf("scenario %s: %w", s.ID, err)
			}
			if _, err := c.ReplaceScenario(e.ctx, s.ID, s); err != nil {
				return fmt.Errorf("scenario %s: %w", s.ID, err)
			}
			action = "updated"
		}
		results = append(results, result{"scenario", s.ID, action})
	}
	if e.json() {
		return printJSON(e.stdout, results)
	}
	for _, r := range results {
		fmt.Fprintf(e.stdout, "%s %s %s\n", r.Kind, r.ID, r.Action)
	}
	return nil
}
