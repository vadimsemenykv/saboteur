package proxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/propagation"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/faults"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

// New builds and returns an http.Handler that:
//  1. Evaluates fault rules against the incoming request.
//  2. Applies pre-forward faults (latency/request, error, abort, timeout, header_inject/request).
//  3. Forwards to upstream via httputil.ReverseProxy.
//  4. Applies post-forward faults (latency/response, body_corrupt, header_inject/response, throttle).
//  5. Logs the request to the traffic log and records Prometheus metrics.
func New(
	cfg *config.Config,
	store *rules.Store,
	tlog *traffic.Log,
	broadcaster *traffic.Broadcaster,
	met *metrics.Metrics,
	opts ...Option,
) http.Handler {
	upstreamURL, err := url.Parse(cfg.Proxy.UpstreamURL)
	if err != nil {
		panic(fmt.Sprintf("proxy: invalid upstream URL %q: %v", cfg.Proxy.UpstreamURL, err))
	}
	o := buildOptions(opts)

	// baseTransport is shared across all per-request proxies.
	baseProxy := httputil.NewSingleHostReverseProxy(upstreamURL)
	baseTransport := NewTransport(cfg.Proxy)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		entryID := uuid.New().String()

		// Tracing (only when a tracer is configured): continue the client's trace and
		// end the span with the outcome of the request.
		var rt *requestTrace
		if o.tracer != nil {
			r, rt = o.startSpan(r)
			defer rt.end()
		}

		// Evaluate rules.
		matchedRule, hasRule := rules.Evaluate(store, r)

		var faultType string
		if hasRule {
			faultType = matchedRule.Fault.Type
		}
		var injected time.Duration // latency added by a latency fault
		if rt != nil {
			rt.rule = matchedRule
			defer func() { rt.injected = injected }()
		}

		// --- Pre-forward faults ---
		if hasRule {
			fc := matchedRule.Fault
			switch fc.Type {
			case "latency":
				if fc.ApplyTo == "request" || fc.ApplyTo == "" {
					t0 := time.Now()
					faults.ApplyLatency(fc)
					injected += time.Since(t0)
				}
			case "error":
				rw := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
				faults.ApplyError(rw, fc)
				rt.setStatus(rw.code)
				recordEntry(tlog, broadcaster, met, entryID, r, matchedRule, rw.code, rw.written, start, nil, nil, faultType)
				return
			case "abort":
				faults.ApplyAbort(w, fc)
				recordEntry(tlog, broadcaster, met, entryID, r, matchedRule, 0, 0, start, nil, nil, faultType)
				return
			case "timeout":
				faults.ApplyTimeout(r.Context())
				recordEntry(tlog, broadcaster, met, entryID, r, matchedRule, 0, 0, start, nil, nil, faultType)
				return
			case "header_inject":
				if fc.ApplyTo == "request" {
					faults.ApplyHeaderInject(r.Header, fc)
				}
			}
		}

		// --- Forward to upstream ---
		director := baseProxy.Director
		if rt != nil {
			// Pass this span to the upstream as the parent (W3C traceparent).
			director = func(out *http.Request) {
				baseProxy.Director(out)
				o.propagator.Inject(out.Context(), propagation.HeaderCarrier(out.Header))
			}
		}
		var responseLatency time.Duration
		// Create a per-request ReverseProxy to avoid a data race on ModifyResponse.
		rp := &httputil.ReverseProxy{
			Director:  director,
			Transport: baseTransport,
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				// A client that went away is not an upstream failure.
				if r.Context().Err() == nil {
					met.SetUpstreamHealth(false)
				}
				status := http.StatusBadGateway
				if isTimeout(err) {
					status = http.StatusGatewayTimeout
				}
				w.Header().Set("X-Proxy-Error", err.Error())
				w.WriteHeader(status)
			},
			ModifyResponse: func(resp *http.Response) error {
				// Any HTTP response, whatever its status, means upstream is reachable.
				met.SetUpstreamHealth(true)
				if hasRule {
					fc := matchedRule.Fault
					switch fc.Type {
					case "latency":
						if fc.ApplyTo == "response" {
							t0 := time.Now()
							faults.ApplyLatency(fc)
							responseLatency = time.Since(t0)
						}
					case "body_corrupt":
						faults.ApplyBodyCorrupt(resp, fc)
					case "header_inject":
						if fc.ApplyTo == "response" {
							faults.ApplyHeaderInject(resp.Header, fc)
						}
					case "throttle":
						faults.ApplyThrottle(resp, fc)
					}
				}
				return nil
			},
		}

		rw := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
		upstreamStart := time.Now()
		rp.ServeHTTP(rw, r)
		injected += responseLatency
		// Upstream time only: injected response latency is not the upstream's.
		upstreamMs := (time.Since(upstreamStart) - responseLatency).Milliseconds()
		upstreamStatus := rw.code
		if rt != nil {
			rt.setStatus(rw.code)
			rt.upstreamMs = &upstreamMs
		}

		recordEntry(tlog, broadcaster, met, entryID, r, matchedRule, rw.code, rw.written, start, &upstreamStatus, &upstreamMs, faultType)
	})
}

// NewTransport returns the upstream transport configured from the proxy settings.
// MaxIdleConns and MaxIdleConnsPerHost come from max_idle_conns; ResponseHeaderTimeout
// comes from timeout_ms. The timeout covers waiting for response headers only, so slow
// (e.g. throttled) response bodies are not cut off. Zero or negative values keep the
// http.DefaultTransport defaults.
func NewTransport(pc config.ProxyConfig) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	if pc.MaxIdleConns > 0 {
		t.MaxIdleConns = pc.MaxIdleConns
		t.MaxIdleConnsPerHost = pc.MaxIdleConns
	}
	if pc.TimeoutMs > 0 {
		t.ResponseHeaderTimeout = time.Duration(pc.TimeoutMs) * time.Millisecond
	}
	return t
}

// isTimeout reports whether err is an upstream timeout (504) rather than another
// transport failure (502).
func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// recordEntry logs to the traffic log, publishes to SSE, and records metrics.
func recordEntry(
	tlog *traffic.Log,
	broadcaster *traffic.Broadcaster,
	met *metrics.Metrics,
	id string,
	r *http.Request,
	matchedRule *rules.Rule,
	responseStatus int,
	bytesSent int64,
	start time.Time,
	upstreamStatus *int,
	upstreamLatencyMs *int64,
	faultType string,
) {
	totalMs := time.Since(start).Milliseconds()

	e := traffic.Entry{
		ID:                id,
		Timestamp:         start,
		Method:            r.Method,
		Path:              r.URL.Path,
		Query:             r.URL.RawQuery,
		RequestHeaders:    r.Header.Clone(),
		ResponseStatus:    responseStatus,
		TotalLatencyMs:    totalMs,
		BytesSent:         bytesSent,
		UpstreamStatus:    upstreamStatus,
		UpstreamLatencyMs: upstreamLatencyMs,
	}

	if matchedRule != nil {
		e.MatchedRuleID = matchedRule.ID
		e.FaultApplied = &traffic.FaultDetail{
			Type:       matchedRule.Fault.Type,
			StatusCode: matchedRule.Fault.StatusCode,
		}
		met.RecordFault(matchedRule.ID, faultType)
	}

	tlog.Append(e)
	broadcaster.Publish(e)

	pathPattern := r.URL.Path // simplified — no route param normalisation needed
	met.RecordRequest(r.Method, pathPattern, strconv.Itoa(responseStatus), faultType)
	met.RequestDuration.Observe(float64(totalMs))
	if upstreamLatencyMs != nil {
		met.UpstreamDuration.Observe(float64(*upstreamLatencyMs))
	}
}

// statusRecorder wraps ResponseWriter to capture the written status code and byte count.
type statusRecorder struct {
	http.ResponseWriter
	code    int
	written int64
}

func (s *statusRecorder) WriteHeader(code int) {
	s.code = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	n, err := s.ResponseWriter.Write(b)
	s.written += int64(n)
	return n, err
}
