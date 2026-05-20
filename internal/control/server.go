package control

import (
	"fmt"
	"net/http"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

// New builds and returns an *http.Server for the control API + UI.
func New(
	cfg *config.Config,
	store *rules.Store,
	tlog *traffic.Log,
	broadcaster *traffic.Broadcaster,
	met *metrics.Metrics,
) *http.Server {
	addr := fmt.Sprintf("%s:%d", cfg.Control.Bind, cfg.Control.Port)
	return &http.Server{
		Addr:    addr,
		Handler: NewRouter(cfg, store, tlog, broadcaster, met),
	}
}
