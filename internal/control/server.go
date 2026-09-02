package control

import (
	"fmt"
	"net/http"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/scenarios"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

// Option customises the control server.
type Option func(*options)

type options struct {
	version   string
	scenarios *scenarios.Store
}

// WithVersion sets the version reported by GET /health.
func WithVersion(v string) Option {
	return func(o *options) { o.version = v }
}

// WithScenarios sets the scenario store (needed to reload config scenarios on SIGHUP).
// Without it the router keeps its own empty store.
func WithScenarios(sc *scenarios.Store) Option {
	return func(o *options) { o.scenarios = sc }
}

func buildOptions(opts []Option) options {
	o := options{version: "dev"}
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// New builds and returns an *http.Server for the control API + UI.
func New(
	cfg *config.Config,
	store *rules.Store,
	tlog *traffic.Log,
	broadcaster *traffic.Broadcaster,
	met *metrics.Metrics,
	opts ...Option,
) *http.Server {
	addr := fmt.Sprintf("%s:%d", cfg.Control.Bind, cfg.Control.Port)
	return &http.Server{
		Addr:    addr,
		Handler: NewRouter(cfg, store, tlog, broadcaster, met, opts...),
	}
}
