package proxy

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/vadimsemenykv/saboteur/internal/metrics"
)

func waitGauge(t *testing.T, met *metrics.Metrics, want float64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if testutil.ToFloat64(met.UpstreamHealthy) == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("upstream_healthy: want %v, got %v", want, testutil.ToFloat64(met.UpstreamHealthy))
}

func TestStartHealthCheck_TracksTCPReachability(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()

	met := metrics.New(prometheus.NewRegistry())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := StartHealthCheck(ctx, "http://"+ln.Addr().String(), 20*time.Millisecond, met); err != nil {
		t.Fatal(err)
	}

	waitGauge(t, met, 1)
	ln.Close()
	waitGauge(t, met, 0)
}

func TestStartHealthCheck_ZeroIntervalDisabled(t *testing.T) {
	met := metrics.New(prometheus.NewRegistry())
	met.SetUpstreamHealth(true)
	if err := StartHealthCheck(context.Background(), "http://127.0.0.1:1", 0, met); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if v := testutil.ToFloat64(met.UpstreamHealthy); v != 1 {
		t.Errorf("disabled checker must not touch the gauge, got %v", v)
	}
}

func TestStartHealthCheck_InvalidURL(t *testing.T) {
	met := metrics.New(prometheus.NewRegistry())
	if err := StartHealthCheck(context.Background(), "http://", time.Second, met); err == nil {
		t.Error("want error for URL without host")
	}
}

func TestUpstreamAddr_DefaultPorts(t *testing.T) {
	cases := map[string]string{
		"http://svc":             "svc:80",
		"https://svc":            "svc:443",
		"http://svc:3000/base":   "svc:3000",
		"http://[::1]:8080":      "[::1]:8080",
		"https://api.example.io": "api.example.io:443",
	}
	for in, want := range cases {
		got, err := upstreamAddr(in)
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("%s: want %s, got %s", in, want, got)
		}
	}
}
