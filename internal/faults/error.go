package faults

import (
	"net/http"

	"github.com/vadimsemenykv/saboteur/internal/config"
)

// ApplyError writes the configured status code, headers, and body to w.
// The upstream is NOT called — this terminates the request.
func ApplyError(w http.ResponseWriter, cfg config.FaultConfig) {
	for k, v := range cfg.Headers {
		w.Header().Set(k, v)
	}
	status := cfg.StatusCode
	if status == 0 {
		status = http.StatusInternalServerError
	}
	w.WriteHeader(status)
	if cfg.Body != "" {
		w.Write([]byte(cfg.Body)) //nolint:errcheck
	}
}
