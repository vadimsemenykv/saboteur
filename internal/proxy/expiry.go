package proxy

import (
	"log/slog"

	"github.com/google/uuid"

	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

// ExpiryRecorder returns a rules.Store expiry hook that writes a rule_expired event to
// the traffic log and the SSE stream, increments fault_proxy_rules_expired_total and
// refreshes fault_proxy_rules_active.
func ExpiryRecorder(store *rules.Store, tlog *traffic.Log, bc *traffic.Broadcaster, met *metrics.Metrics) func(rules.ExpiryEvent) {
	return func(ev rules.ExpiryEvent) {
		e := traffic.Entry{
			ID:        uuid.New().String(),
			Timestamp: ev.At,
			Event:     traffic.EventRuleExpired,
			RuleID:    ev.RuleID,
			Reason:    ev.Reason,
		}
		tlog.Append(e)
		bc.Publish(e)
		met.RecordRuleExpired(ev.Reason)
		met.SetActiveRules(float64(store.CountEnabled()))
		slog.Info("rule expired", "rule_id", ev.RuleID, "reason", ev.Reason, "action", ev.Action)
	}
}
