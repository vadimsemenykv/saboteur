package metrics_test

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
)

func counterValue(t *testing.T, cv *prometheus.CounterVec, labels ...string) float64 {
	t.Helper()
	c, err := cv.GetMetricWithLabelValues(labels...)
	if err != nil {
		t.Fatalf("GetMetricWithLabelValues: %v", err)
	}
	var m dto.Metric
	if err := c.Write(&m); err != nil {
		t.Fatalf("Write metric: %v", err)
	}
	return m.Counter.GetValue()
}

func gaugeValue(t *testing.T, g prometheus.Gauge) float64 {
	t.Helper()
	var m dto.Metric
	if err := g.Write(&m); err != nil {
		t.Fatalf("Write gauge: %v", err)
	}
	return m.Gauge.GetValue()
}

func TestRecordRequest(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := metrics.New(reg)
	m.RecordRequest("GET", "/api", "200", "")
	m.RecordRequest("GET", "/api", "200", "")
	if v := counterValue(t, m.RequestsTotal, "GET", "/api", "200", ""); v != 2 {
		t.Errorf("want 2, got %v", v)
	}
}

func TestRecordFault(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := metrics.New(reg)
	m.RecordFault("rule-1", "error")
	if v := counterValue(t, m.FaultsTotal, "rule-1", "error"); v != 1 {
		t.Errorf("want 1, got %v", v)
	}
}

func TestSetActiveRules(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := metrics.New(reg)
	m.SetActiveRules(5)
	if v := gaugeValue(t, m.ActiveRules); v != 5 {
		t.Errorf("want 5, got %v", v)
	}
}

func TestSetUpstreamHealth(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := metrics.New(reg)
	m.SetUpstreamHealth(true)
	if v := gaugeValue(t, m.UpstreamHealthy); v != 1 {
		t.Errorf("want 1, got %v", v)
	}
	m.SetUpstreamHealth(false)
	if v := gaugeValue(t, m.UpstreamHealthy); v != 0 {
		t.Errorf("want 0, got %v", v)
	}
}

func TestRecordRuleExpired(t *testing.T) {
	m := metrics.New(prometheus.NewRegistry())
	m.RecordRuleExpired("time")
	m.RecordRuleExpired("faults")
	m.RecordRuleExpired("faults")
	if v := counterValue(t, m.RulesExpired, "time"); v != 1 {
		t.Errorf("time: want 1, got %v", v)
	}
	if v := counterValue(t, m.RulesExpired, "faults"); v != 2 {
		t.Errorf("faults: want 2, got %v", v)
	}
}
