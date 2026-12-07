package faults

import (
	"net/http"

	"github.com/vadimsemenykv/saboteur/internal/config"
)

// ApplyAbort drops the connection after sending cfg.AfterBytes bytes.
// If the ResponseWriter supports http.Hijacker, the underlying TCP connection
// is closed abruptly. Otherwise a 502 with X-Fault-Error header is returned
// (HTTP/2 fallback — no stream reset API in stdlib).
func ApplyAbort(w http.ResponseWriter, cfg config.FaultConfig) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		// H2 or other non-hijackable writer — best-effort fallback.
		w.Header().Set("X-Fault-Error", "connection-abort")
		w.WriteHeader(http.StatusBadGateway)
		return
	}

	conn, buf, err := hj.Hijack()
	if err != nil {
		w.Header().Set("X-Fault-Error", "hijack-failed")
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer conn.Close()

	if cfg.AfterBytes > 0 {
		partial := make([]byte, cfg.AfterBytes)
		buf.Write(partial) //nolint:errcheck
		buf.Flush()        //nolint:errcheck
	}
	// Closing conn abruptly simulates a dropped connection.
}
