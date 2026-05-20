package faults

import (
	"bytes"
	"io"
	"math/rand"
	"net/http"

	"github.com/vadimsemenykv/saboteur/internal/config"
)

// ApplyBodyCorrupt replaces resp.Body according to cfg.Mode.
// mode: empty | random_bytes | json_invalid | truncate
func ApplyBodyCorrupt(resp *http.Response, cfg config.FaultConfig) {
	var newBody []byte
	switch cfg.Mode {
	case "random_bytes":
		// Replace with random bytes of the same length (up to 512 bytes).
		size := 512
		newBody = make([]byte, size)
		rand.Read(newBody) //nolint:errcheck
	case "json_invalid":
		newBody = []byte(`{invalid json`)
	case "truncate":
		if cfg.TruncateBytes > 0 {
			original, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err == nil && len(original) > cfg.TruncateBytes {
				newBody = original[:cfg.TruncateBytes]
			} else {
				newBody = original
			}
		}
	default: // empty
		newBody = []byte{}
	}

	resp.Body = io.NopCloser(bytes.NewReader(newBody))
	resp.ContentLength = int64(len(newBody))
}
