package telemetry_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/telemetry"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestEnabled(t *testing.T) {
	cases := []struct {
		name string
		cfg  config.TelemetryConfig
		env  map[string]string
		want bool
	}{
		{"off by default", config.TelemetryConfig{}, nil, false},
		{"config endpoint", config.TelemetryConfig{OTLPEndpoint: "http://c:4318"}, nil, true},
		{"env endpoint", config.TelemetryConfig{}, map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://c:4318"}, true},
		{"env traces endpoint", config.TelemetryConfig{}, map[string]string{"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": "http://c:4318/v1/traces"}, true},
		{"sdk disabled", config.TelemetryConfig{OTLPEndpoint: "http://c"}, map[string]string{"OTEL_SDK_DISABLED": "true"}, false},
		{"exporter none", config.TelemetryConfig{OTLPEndpoint: "http://c"}, map[string]string{"OTEL_TRACES_EXPORTER": "none"}, false},
		{"protocol alone does not enable", config.TelemetryConfig{}, map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": "grpc"}, false},
	}
	for _, tc := range cases {
		if got := telemetry.Enabled(tc.cfg, envOf(tc.env)); got != tc.want {
			t.Errorf("%s: want %v, got %v", tc.name, tc.want, got)
		}
	}
}

func TestProtocol(t *testing.T) {
	cases := []struct {
		env  map[string]string
		want string
		err  bool
	}{
		{nil, "http/protobuf", false},
		{map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": "grpc"}, "grpc", false},
		{map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf"}, "http/protobuf", false},
		{map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf", "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL": "grpc"}, "grpc", false},
		{map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": "http/json"}, "", true},
	}
	for _, tc := range cases {
		got, err := telemetry.Protocol(envOf(tc.env))
		if (err != nil) != tc.err || got != tc.want {
			t.Errorf("%v: want %q err=%v, got %q %v", tc.env, tc.want, tc.err, got, err)
		}
	}
}

func TestNew_DisabledReturnsNil(t *testing.T) {
	s, err := telemetry.New(context.Background(), config.TelemetryConfig{}, "1.6.0", envOf(nil))
	if err != nil || s != nil {
		t.Errorf("want nil setup, got %v %v", s, err)
	}
	if _, err := telemetry.New(context.Background(), config.TelemetryConfig{OTLPEndpoint: "http://c"}, "1.6.0",
		envOf(map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": "thrift"})); err == nil {
		t.Error("unsupported protocol must be an error")
	}
}

func exportOneSpan(t *testing.T, s *telemetry.Setup) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, span := s.TracerProvider.Tracer("test").Start(ctx, "GET")
	span.End()
	if err := s.TracerProvider.ForceFlush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if err := s.TracerProvider.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
}

// TestNew_ExportsOverHTTP points telemetry.otlp_endpoint at a fake OTLP/HTTP collector.
func TestNew_ExportsOverHTTP(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	var contentType string
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		mu.Lock()
		paths = append(paths, r.URL.Path)
		contentType = r.Header.Get("Content-Type")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
	}))
	defer collector.Close()

	s, err := telemetry.New(context.Background(), config.TelemetryConfig{OTLPEndpoint: collector.URL}, "1.6.0", envOf(nil))
	if err != nil || s == nil {
		t.Fatalf("setup: %v %v", s, err)
	}
	if s.Protocol != "http/protobuf" || s.Endpoint != collector.URL {
		t.Errorf("setup: %+v", s)
	}
	exportOneSpan(t, s)

	mu.Lock()
	defer mu.Unlock()
	if len(paths) == 0 || paths[0] != "/v1/traces" || contentType != "application/x-protobuf" {
		t.Errorf("collector got paths %v content-type %q", paths, contentType)
	}
}

type fakeGRPCCollector struct {
	coltracepb.UnimplementedTraceServiceServer
	mu    sync.Mutex
	spans int
	svc   string
}

func (f *fakeGRPCCollector) Export(_ context.Context, req *coltracepb.ExportTraceServiceRequest) (*coltracepb.ExportTraceServiceResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, rs := range req.GetResourceSpans() {
		for _, kv := range rs.GetResource().GetAttributes() {
			if kv.GetKey() == "service.name" {
				f.svc = kv.GetValue().GetStringValue()
			}
		}
		for _, ss := range rs.GetScopeSpans() {
			f.spans += len(ss.GetSpans())
		}
	}
	return &coltracepb.ExportTraceServiceResponse{}, nil
}

// TestNew_ExportsOverGRPC selects gRPC with OTEL_EXPORTER_OTLP_PROTOCOL.
func TestNew_ExportsOverGRPC(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	col := &fakeGRPCCollector{}
	coltracepb.RegisterTraceServiceServer(srv, col)
	go srv.Serve(ln)
	defer srv.Stop()

	s, err := telemetry.New(context.Background(), config.TelemetryConfig{OTLPEndpoint: "http://" + ln.Addr().String()}, "1.6.0",
		envOf(map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": "grpc"}))
	if err != nil || s == nil || s.Protocol != "grpc" {
		t.Fatalf("setup: %+v %v", s, err)
	}
	exportOneSpan(t, s)

	col.mu.Lock()
	defer col.mu.Unlock()
	if col.spans != 1 || col.svc != "saboteur" {
		t.Errorf("collector got %d spans from service %q", col.spans, col.svc)
	}
}

func TestNew_EnvEndpointWins(t *testing.T) {
	s, err := telemetry.New(context.Background(), config.TelemetryConfig{OTLPEndpoint: "http://from-config:4318"}, "1.6.0",
		envOf(map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://from-env:4318"}))
	if err != nil {
		t.Fatal(err)
	}
	defer s.TracerProvider.Shutdown(context.Background())
	if s.Endpoint != "http://from-env:4318" {
		t.Errorf("env endpoint must win, got %s", s.Endpoint)
	}
}

func TestResource_ServiceNameDefaultAndEnvOverride(t *testing.T) {
	res, err := telemetry.Resource(context.Background(), "1.6.0")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, kv := range res.Attributes() {
		got[string(kv.Key)] = kv.Value.Emit()
	}
	if got["service.name"] != "saboteur" || got["service.version"] != "1.6.0" {
		t.Errorf("default resource: %v", got)
	}

	t.Setenv("OTEL_SERVICE_NAME", "saboteur-ci")
	res, _ = telemetry.Resource(context.Background(), "1.6.0")
	for _, kv := range res.Attributes() {
		if kv.Key == "service.name" && kv.Value.AsString() != "saboteur-ci" {
			t.Errorf("OTEL_SERVICE_NAME must override, got %s", kv.Value.AsString())
		}
	}
}
