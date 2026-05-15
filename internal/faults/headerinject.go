package faults

import (
	"net/http"

	"saboteur/internal/config"
)

// ApplyHeaderInject merges cfg.Headers into target, overwriting existing values.
func ApplyHeaderInject(target http.Header, cfg config.FaultConfig) {
	for k, v := range cfg.Headers {
		target.Set(k, v)
	}
}
