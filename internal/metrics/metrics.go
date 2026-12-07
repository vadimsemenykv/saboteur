package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Metrics holds all registered Prometheus metrics for the proxy.
type Metrics struct {
	RequestsTotal    *prometheus.CounterVec
	FaultsTotal      *prometheus.CounterVec
	RequestDuration  prometheus.Summary
	UpstreamDuration prometheus.Summary
	ActiveRules      prometheus.Gauge
	UpstreamHealthy  prometheus.Gauge
	RulesExpired     *prometheus.CounterVec
}

// New registers and returns all proxy metrics using the given registerer.
// Pass prometheus.DefaultRegisterer for production use.
func New(reg prometheus.Registerer) *Metrics {
	factory := promauto.With(reg)
	return &Metrics{
		RequestsTotal: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "fault_proxy_requests_total",
			Help: "Total requests proxied.",
		}, []string{"method", "path_pattern", "status_code", "fault_type"}),

		FaultsTotal: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "fault_proxy_faults_total",
			Help: "Requests where a fault was injected.",
		}, []string{"rule_id", "fault_type"}),

		RequestDuration: factory.NewSummary(prometheus.SummaryOpts{
			Name:       "fault_proxy_request_duration_ms",
			Help:       "End-to-end request latency in milliseconds (includes injected latency).",
			Objectives: map[float64]float64{0.5: 0.05, 0.9: 0.01, 0.99: 0.001},
		}),

		UpstreamDuration: factory.NewSummary(prometheus.SummaryOpts{
			Name:       "fault_proxy_upstream_duration_ms",
			Help:       "Upstream-only latency in milliseconds (excludes injected latency).",
			Objectives: map[float64]float64{0.5: 0.05, 0.9: 0.01, 0.99: 0.001},
		}),

		ActiveRules: factory.NewGauge(prometheus.GaugeOpts{
			Name: "fault_proxy_rules_active",
			Help: "Number of currently active (enabled) rules.",
		}),

		UpstreamHealthy: factory.NewGauge(prometheus.GaugeOpts{
			Name: "fault_proxy_upstream_healthy",
			Help: "1 if upstream is reachable, 0 otherwise.",
		}),

		RulesExpired: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "fault_proxy_rules_expired_total",
			Help: "Rules that expired, by reason (time or faults).",
		}, []string{"reason"}),
	}
}

// RecordRuleExpired increments the expired rules counter for the given reason.
func (m *Metrics) RecordRuleExpired(reason string) {
	m.RulesExpired.WithLabelValues(reason).Inc()
}

// RecordRequest increments the requests counter.
func (m *Metrics) RecordRequest(method, pathPattern, statusCode, faultType string) {
	m.RequestsTotal.WithLabelValues(method, pathPattern, statusCode, faultType).Inc()
}

// RecordFault increments the faults counter.
func (m *Metrics) RecordFault(ruleID, faultType string) {
	m.FaultsTotal.WithLabelValues(ruleID, faultType).Inc()
}

// SetActiveRules sets the active rules gauge.
func (m *Metrics) SetActiveRules(n float64) {
	m.ActiveRules.Set(n)
}

// SetUpstreamHealth sets the upstream health gauge (1 = healthy, 0 = unhealthy).
func (m *Metrics) SetUpstreamHealth(healthy bool) {
	if healthy {
		m.UpstreamHealthy.Set(1)
	} else {
		m.UpstreamHealthy.Set(0)
	}
}
