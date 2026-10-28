package proxy

import (
	"net"
	"net/http"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/vadimsemenykv/saboteur/internal/rules"
)

// TracerName is the instrumentation scope of Saboteur's spans.
const TracerName = "github.com/vadimsemenykv/saboteur/internal/proxy"

// Span attributes added by Saboteur.
const (
	AttrRuleID            = attribute.Key("saboteur.rule_id")
	AttrFaultType         = attribute.Key("saboteur.fault_type")
	AttrFaultApplied      = attribute.Key("saboteur.fault_applied")
	AttrInjectedLatencyMs = attribute.Key("saboteur.injected_latency_ms")
	AttrUpstreamLatencyMs = attribute.Key("saboteur.upstream_latency_ms")
)

// Option customises the proxy handler.
type Option func(*options)

type options struct {
	tracer     trace.Tracer
	propagator propagation.TextMapPropagator
}

// WithTracerProvider turns on a span per proxied request. Without it the proxy does no
// tracing work and forwards the client's trace headers unchanged.
func WithTracerProvider(tp trace.TracerProvider) Option {
	return func(o *options) {
		if tp != nil {
			o.tracer = tp.Tracer(TracerName)
		}
	}
}

// WithPropagator replaces the default W3C trace context + baggage propagator.
func WithPropagator(p propagation.TextMapPropagator) Option {
	return func(o *options) {
		if p != nil {
			o.propagator = p
		}
	}
}

func buildOptions(opts []Option) options {
	o := options{propagator: propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{})}
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// requestTrace collects what the span needs when it ends. A nil *requestTrace is a no-op.
type requestTrace struct {
	span       trace.Span
	status     int
	rule       *rules.Rule
	injected   time.Duration
	upstreamMs *int64
}

// startSpan continues the trace from the incoming headers and starts a server span named
// after the HTTP method, with HTTP semantic-convention attributes.
func (o options) startSpan(r *http.Request) (*http.Request, *requestTrace) {
	ctx := o.propagator.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
	ctx, span := o.tracer.Start(ctx, r.Method,
		trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(requestAttributes(r)...),
	)
	return r.WithContext(ctx), &requestTrace{span: span}
}

func requestAttributes(r *http.Request) []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		semconv.HTTPRequestMethodKey.String(r.Method),
		semconv.URLPath(r.URL.Path),
		semconv.URLScheme("http"),
		semconv.NetworkProtocolVersion(protocolVersion(r)),
	}
	if host, port, err := net.SplitHostPort(r.Host); err == nil {
		attrs = append(attrs, semconv.ServerAddress(host))
		if p, err := strconv.Atoi(port); err == nil {
			attrs = append(attrs, semconv.ServerPort(p))
		}
	} else if r.Host != "" {
		attrs = append(attrs, semconv.ServerAddress(r.Host))
	}
	if ua := r.UserAgent(); ua != "" {
		attrs = append(attrs, semconv.UserAgentOriginal(ua))
	}
	if ip, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		attrs = append(attrs, semconv.ClientAddress(ip))
	}
	return attrs
}

func protocolVersion(r *http.Request) string {
	if r.ProtoMajor >= 2 {
		return strconv.Itoa(r.ProtoMajor)
	}
	return strconv.Itoa(r.ProtoMajor) + "." + strconv.Itoa(r.ProtoMinor)
}

func (rt *requestTrace) setStatus(code int) {
	if rt != nil {
		rt.status = code
	}
}

// end records the outcome and ends the span.
func (rt *requestTrace) end() {
	span := rt.span
	attrs := []attribute.KeyValue{AttrFaultApplied.Bool(rt.rule != nil)}
	if rt.rule != nil {
		attrs = append(attrs, AttrRuleID.String(rt.rule.ID), AttrFaultType.String(rt.rule.Fault.Type))
	}
	attrs = append(attrs, AttrInjectedLatencyMs.Int64(rt.injected.Milliseconds()))
	if rt.upstreamMs != nil {
		attrs = append(attrs, AttrUpstreamLatencyMs.Int64(*rt.upstreamMs))
	}
	if rt.status > 0 {
		attrs = append(attrs, semconv.HTTPResponseStatusCode(rt.status))
	}
	span.SetAttributes(attrs...)

	switch {
	case rt.status == 0:
		// abort and timeout faults never send a status line.
		span.SetStatus(codes.Error, "no response sent")
	case rt.status >= 500:
		span.SetStatus(codes.Error, "")
	}
	span.End()
}
