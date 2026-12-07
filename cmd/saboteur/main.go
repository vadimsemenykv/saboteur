package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/control"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/proxy"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/scenarios"
	"github.com/vadimsemenykv/saboteur/internal/telemetry"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

// version is set at build time: go build -ldflags "-X main.version=1.0.3".
var version = "dev"

func main() {
	configPath := flag.String("config", os.Getenv("CONFIG_PATH"), "path to YAML config file")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("saboteur", version)
		return
	}

	// Load config.
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "saboteur: config error: %v\n", err)
		os.Exit(1)
	}

	// Set up structured logger.
	var logLevel slog.Level
	switch cfg.LogLevel {
	case "debug":
		logLevel = slog.LevelDebug
	case "warn":
		logLevel = slog.LevelWarn
	case "error":
		logLevel = slog.LevelError
	default:
		logLevel = slog.LevelInfo
	}
	var handler slog.Handler
	opts := &slog.HandlerOptions{Level: logLevel}
	if cfg.LogFormat == "text" {
		handler = slog.NewTextHandler(os.Stdout, opts)
	} else {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	}
	logger := slog.New(handler)
	slog.SetDefault(logger)

	// Wire dependencies.
	store := rules.New(rules.WithMaxMatchBodyBytes(cfg.Proxy.MaxMatchBodyBytes))
	tlog := traffic.New(cfg.TrafficLog.MaxEntries)
	broadcaster := traffic.NewBroadcaster()
	met := metrics.New(prometheus.DefaultRegisterer)

	// Load config-file rules and scenarios.
	if err := loadConfigRules(cfg, store); err != nil {
		slog.Error("failed to load config rules", "err", err)
		os.Exit(1)
	}
	scenarioStore := scenarios.New(store)
	scenarioStore.ReplaceConfig(configScenarios(cfg))
	met.SetActiveRules(float64(store.CountEnabled()))

	// OpenTelemetry tracing: off unless an OTLP endpoint is configured.
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) { slog.Warn("opentelemetry", "err", err) }))
	tel, err := telemetry.New(context.Background(), cfg.Telemetry, version, os.Getenv)
	if err != nil {
		slog.Error("failed to set up tracing", "err", err)
		os.Exit(1)
	}
	var proxyOpts []proxy.Option
	if tel != nil {
		proxyOpts = append(proxyOpts, proxy.WithTracerProvider(tel.TracerProvider))
		slog.Info("tracing enabled", "protocol", tel.Protocol, "endpoint", tel.Endpoint)
	}

	// Build servers.
	proxyHandler := panicRecovery(proxy.New(cfg, store, tlog, broadcaster, met, proxyOpts...))
	proxySrv := &http.Server{
		Addr:    fmt.Sprintf(":%d", cfg.Proxy.Port),
		Handler: proxyHandler,
	}

	controlSrv := control.New(cfg, store, tlog, broadcaster, met,
		control.WithVersion(version), control.WithScenarios(scenarioStore))

	// Background tasks: upstream TCP health check and rule expiry ticker.
	bgCtx, stopBackground := context.WithCancel(context.Background())
	defer stopBackground()
	interval := time.Duration(cfg.Proxy.HealthCheckIntervalMs) * time.Millisecond
	if err := proxy.StartHealthCheck(bgCtx, cfg.Proxy.UpstreamURL, interval, met); err != nil {
		slog.Error("failed to start upstream health check", "err", err)
		os.Exit(1)
	}
	store.SetExpiryHook(proxy.ExpiryRecorder(store, tlog, broadcaster, met))
	go store.RunExpiry(bgCtx, time.Second)

	// Signal handling.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)

	// Start proxy server.
	go func() {
		slog.Info("proxy listening", "addr", proxySrv.Addr, "upstream", cfg.Proxy.UpstreamURL, "version", version)
		if err := proxySrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("proxy server error", "err", err)
			os.Exit(1)
		}
	}()

	// Start control server.
	go func() {
		slog.Info("control listening", "addr", controlSrv.Addr)
		if err := controlSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("control server error", "err", err)
		}
	}()

	// Wait for signals.
	for sig := range sigCh {
		switch sig {
		case syscall.SIGHUP:
			slog.Info("SIGHUP received — reloading config", "path", *configPath)
			if *configPath == "" {
				slog.Warn("no config file path; SIGHUP ignored")
				continue
			}
			newCfg, err := config.Load(*configPath)
			if err != nil {
				slog.Error("config reload failed", "err", err)
				continue
			}
			newRules := configRules(newCfg)
			store.ReplaceConfigRules(newRules)
			scenarioStore.ReplaceConfig(configScenarios(newCfg))
			met.SetActiveRules(float64(store.CountEnabled()))
			slog.Info("config reloaded", "rules", len(newRules), "scenarios", len(newCfg.Scenarios))

		default: // SIGTERM or SIGINT
			slog.Info("shutdown signal received", "signal", sig)
			stopBackground()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			proxySrv.Shutdown(ctx)   //nolint:errcheck
			controlSrv.Shutdown(ctx) //nolint:errcheck
			if tel != nil {
				if err := tel.TracerProvider.Shutdown(ctx); err != nil { // flush spans
					slog.Warn("tracing shutdown", "err", err)
				}
			}
			slog.Info("shutdown complete")
			return
		}
	}
}

// loadConfigRules converts config.RuleConfig slice to rules.Rule and loads them.
func loadConfigRules(cfg *config.Config, store *rules.Store) error {
	store.ReplaceConfigRules(configRules(cfg))
	return nil
}

// configScenarios converts the scenarios of a loaded config.
func configScenarios(cfg *config.Config) []scenarios.Scenario {
	out := make([]scenarios.Scenario, 0, len(cfg.Scenarios))
	for _, sc := range cfg.Scenarios {
		out = append(out, scenarios.Scenario{ID: sc.ID, Description: sc.Description, Rules: sc.Rules})
	}
	return out
}

// configRules converts the rules of a loaded config into store rules.
func configRules(cfg *config.Config) []rules.Rule {
	rs := make([]rules.Rule, 0, len(cfg.Rules))
	for _, rc := range cfg.Rules {
		rs = append(rs, rules.Rule{
			ID: rc.ID, Enabled: rc.Enabled, Priority: rc.Priority,
			Description: rc.Description, Source: rules.SourceConfig,
			Match: rc.Match, Percentage: rc.Percentage, Fault: rc.Fault,
			Expiry: rc.Expiry, Activation: rc.Activation,
		})
	}
	return rs
}

// panicRecovery wraps h to recover from panics, return 502, and log the error.
func panicRecovery(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("panic in proxy handler", "panic", rec, "path", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadGateway)
				w.Write([]byte(`{"error":"internal proxy error"}`)) //nolint:errcheck
			}
		}()
		h.ServeHTTP(w, r)
	})
}
