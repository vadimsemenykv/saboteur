package faults_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/faults"
)

// --- Latency ---

func TestApplyLatencyFixed(t *testing.T) {
	cfg := config.FaultConfig{Mode: "fixed", FixedMs: 50}
	start := time.Now()
	faults.ApplyLatency(cfg)
	elapsed := time.Since(start)
	if elapsed < 40*time.Millisecond {
		t.Errorf("expected >=40ms sleep, got %v", elapsed)
	}
}

func TestApplyLatencyZero(t *testing.T) {
	cfg := config.FaultConfig{Mode: "fixed", FixedMs: 0}
	start := time.Now()
	faults.ApplyLatency(cfg)
	if time.Since(start) > 5*time.Millisecond {
		t.Error("zero latency should not sleep")
	}
}

func TestApplyLatencyUniform(t *testing.T) {
	cfg := config.FaultConfig{Mode: "uniform", MinMs: 10, MaxMs: 30}
	start := time.Now()
	faults.ApplyLatency(cfg)
	elapsed := time.Since(start)
	if elapsed < 5*time.Millisecond {
		t.Errorf("uniform latency too short: %v", elapsed)
	}
}

func TestApplyLatencyNormal(t *testing.T) {
	cfg := config.FaultConfig{Mode: "normal", MeanMs: 50, StddevMs: 5}
	start := time.Now()
	faults.ApplyLatency(cfg)
	elapsed := time.Since(start)
	// Should sleep at least a little (mean 50ms, very unlikely to be < 5ms)
	if elapsed < 1*time.Millisecond {
		t.Errorf("normal latency too short: %v", elapsed)
	}
}

// --- Error ---

func TestApplyError(t *testing.T) {
	w := httptest.NewRecorder()
	cfg := config.FaultConfig{
		StatusCode: 503,
		Body:       `{"error":"down"}`,
		Headers:    map[string]string{"Retry-After": "30"},
	}
	faults.ApplyError(w, cfg)
	resp := w.Result()
	if resp.StatusCode != 503 {
		t.Errorf("want 503, got %d", resp.StatusCode)
	}
	if resp.Header.Get("Retry-After") != "30" {
		t.Errorf("missing Retry-After header")
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "down") {
		t.Errorf("unexpected body: %s", body)
	}
}

func TestApplyErrorDefaultStatus(t *testing.T) {
	w := httptest.NewRecorder()
	faults.ApplyError(w, config.FaultConfig{})
	if w.Code != 500 {
		t.Errorf("want 500 default, got %d", w.Code)
	}
}

// --- Timeout ---

func TestApplyTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	faults.ApplyTimeout(ctx)
	if time.Since(start) < 40*time.Millisecond {
		t.Error("timeout should block until context expires")
	}
}

// --- Body corruption ---

func makeResp(body string) *http.Response {
	return &http.Response{
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

func TestApplyBodyCorruptEmpty(t *testing.T) {
	resp := makeResp("hello world")
	faults.ApplyBodyCorrupt(resp, config.FaultConfig{Mode: "empty"})
	b, _ := io.ReadAll(resp.Body)
	if len(b) != 0 {
		t.Errorf("expected empty body, got %q", b)
	}
}

func TestApplyBodyCorruptJSONInvalid(t *testing.T) {
	resp := makeResp(`{"ok":true}`)
	faults.ApplyBodyCorrupt(resp, config.FaultConfig{Mode: "json_invalid"})
	b, _ := io.ReadAll(resp.Body)
	if string(b) != `{invalid json` {
		t.Errorf("unexpected body: %s", b)
	}
}

func TestApplyBodyCorruptTruncate(t *testing.T) {
	resp := makeResp("hello world")
	faults.ApplyBodyCorrupt(resp, config.FaultConfig{Mode: "truncate", TruncateBytes: 5})
	b, _ := io.ReadAll(resp.Body)
	if string(b) != "hello" {
		t.Errorf("expected 'hello', got %q", b)
	}
}

func TestApplyBodyCorruptRandomBytes(t *testing.T) {
	resp := makeResp("original")
	faults.ApplyBodyCorrupt(resp, config.FaultConfig{Mode: "random_bytes"})
	b, _ := io.ReadAll(resp.Body)
	if len(b) == 0 {
		t.Error("random_bytes should produce non-empty body")
	}
}

// --- Header injection ---

func TestApplyHeaderInject(t *testing.T) {
	h := make(http.Header)
	h.Set("X-Existing", "keep")
	cfg := config.FaultConfig{Headers: map[string]string{"X-Injected": "yes", "X-Existing": "replaced"}}
	faults.ApplyHeaderInject(h, cfg)
	if h.Get("X-Injected") != "yes" {
		t.Error("X-Injected not set")
	}
	if h.Get("X-Existing") != "replaced" {
		t.Error("X-Existing not overwritten")
	}
}

// --- Throttle ---

func TestApplyThrottle(t *testing.T) {
	data := strings.Repeat("x", 1024)
	resp := &http.Response{Body: io.NopCloser(strings.NewReader(data)), ContentLength: int64(len(data))}
	// 512 bytes/sec → reading 1024 bytes should take ~2s; we just verify body is readable
	faults.ApplyThrottle(resp, config.FaultConfig{BytesPerSecond: 1024 * 1024}) // high limit for test speed
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read error: %v", err)
	}
	if string(b) != data {
		t.Error("throttled body content mismatch")
	}
}

func TestApplyThrottleZeroBPS(t *testing.T) {
	resp := makeResp("data")
	faults.ApplyThrottle(resp, config.FaultConfig{BytesPerSecond: 0})
	b, _ := io.ReadAll(resp.Body)
	if string(b) != "data" {
		t.Error("zero bps should leave body unchanged")
	}
}
