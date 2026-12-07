// Package telemetry sets up OpenTelemetry tracing with an OTLP exporter.
//
// Tracing is off by default. It is turned on by an OTLP endpoint in the config file
// (telemetry.otlp_endpoint) or by the standard environment variables
// OTEL_EXPORTER_OTLP_ENDPOINT / OTEL_EXPORTER_OTLP_TRACES_ENDPOINT. The protocol comes
// from OTEL_EXPORTER_OTLP_TRACES_PROTOCOL or OTEL_EXPORTER_OTLP_PROTOCOL ("grpc" or
// "http/protobuf", the default). Other OTEL_* variables (headers, service name,
// resource attributes, sampler, timeouts) are read by the OpenTelemetry SDK.
package telemetry

import (
	"context"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"

	"github.com/vadimsemenykv/saboteur/internal/config"
)

// OTLP protocols.
const (
	ProtocolGRPC = "grpc"
	ProtocolHTTP = "http/protobuf"
)

// Enabled reports whether tracing should be on: an OTLP endpoint is set in the config or
// the environment, and tracing is not switched off with OTEL_SDK_DISABLED=true or
// OTEL_TRACES_EXPORTER=none.
func Enabled(cfg config.TelemetryConfig, getenv func(string) string) bool {
	if strings.EqualFold(strings.TrimSpace(getenv("OTEL_SDK_DISABLED")), "true") {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(getenv("OTEL_TRACES_EXPORTER")), "none") {
		return false
	}
	return cfg.OTLPEndpoint != "" || envEndpoint(getenv) != ""
}

func envEndpoint(getenv func(string) string) string {
	if v := getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"); v != "" {
		return v
	}
	return getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
}

// Protocol returns the OTLP protocol chosen by the environment.
func Protocol(getenv func(string) string) (string, error) {
	p := strings.TrimSpace(getenv("OTEL_EXPORTER_OTLP_TRACES_PROTOCOL"))
	if p == "" {
		p = strings.TrimSpace(getenv("OTEL_EXPORTER_OTLP_PROTOCOL"))
	}
	switch p {
	case "", ProtocolHTTP:
		return ProtocolHTTP, nil
	case ProtocolGRPC:
		return ProtocolGRPC, nil
	default:
		return "", fmt.Errorf("unsupported OTLP protocol %q (use grpc or http/protobuf)", p)
	}
}

// Setup is the result of New.
type Setup struct {
	TracerProvider *sdktrace.TracerProvider
	Protocol       string
	Endpoint       string // where spans go, for logging
}

// New builds a tracer provider that batches spans to an OTLP exporter. It returns nil
// when tracing is disabled. The caller must Shutdown the provider to flush spans.
//
// The environment endpoint wins over telemetry.otlp_endpoint, like other settings where
// environment variables override the config file.
func New(ctx context.Context, cfg config.TelemetryConfig, version string, getenv func(string) string) (*Setup, error) {
	if !Enabled(cfg, getenv) {
		return nil, nil
	}
	protocol, err := Protocol(getenv)
	if err != nil {
		return nil, err
	}
	endpoint := envEndpoint(getenv)
	useConfig := endpoint == ""
	if useConfig {
		endpoint = cfg.OTLPEndpoint
	}

	var exp *otlptrace.Exporter
	switch protocol {
	case ProtocolGRPC:
		var opts []otlptracegrpc.Option
		if useConfig {
			opts = append(opts, otlptracegrpc.WithEndpointURL(cfg.OTLPEndpoint))
		}
		exp, err = otlptracegrpc.New(ctx, opts...)
	default:
		var opts []otlptracehttp.Option
		if useConfig {
			// Like OTEL_EXPORTER_OTLP_ENDPOINT, the config value is a base URL: add the
			// traces path when none is given.
			u := strings.TrimRight(cfg.OTLPEndpoint, "/")
			if !strings.Contains(strings.SplitN(u, "://", 2)[len(strings.SplitN(u, "://", 2))-1], "/") {
				u += "/v1/traces"
			}
			opts = append(opts, otlptracehttp.WithEndpointURL(u))
		}
		exp, err = otlptracehttp.New(ctx, opts...)
	}
	if err != nil {
		return nil, fmt.Errorf("create OTLP %s exporter: %w", protocol, err)
	}

	res, err := Resource(ctx, version)
	if err != nil {
		return nil, err
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exp), sdktrace.WithResource(res))
	return &Setup{TracerProvider: tp, Protocol: protocol, Endpoint: endpoint}, nil
}

// Resource describes this process: service.name "saboteur" and service.version, which
// OTEL_SERVICE_NAME and OTEL_RESOURCE_ATTRIBUTES can override.
func Resource(ctx context.Context, version string) (*resource.Resource, error) {
	res, err := resource.New(ctx,
		resource.WithTelemetrySDK(),
		resource.WithAttributes(semconv.ServiceName("saboteur"), semconv.ServiceVersion(version)),
		resource.WithFromEnv(), // last: environment wins
	)
	if err != nil {
		return nil, fmt.Errorf("telemetry resource: %w", err)
	}
	return res, nil
}
