package faults

import (
	"context"
	"io"
	"net/http"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"golang.org/x/time/rate"
)

// throttledReader wraps an io.Reader and rate-limits reads.
type throttledReader struct {
	r       io.Reader
	limiter *rate.Limiter
}

func (t *throttledReader) Read(p []byte) (int, error) {
	n := len(p)
	if n == 0 {
		return t.r.Read(p)
	}
	// WaitN requires n <= burst; cap to burst size to avoid error.
	if n > t.limiter.Burst() {
		n = t.limiter.Burst()
		p = p[:n]
	}
	t.limiter.WaitN(context.Background(), n) //nolint:errcheck
	return t.r.Read(p)
}

// ApplyThrottle wraps resp.Body with a rate-limited reader.
// cfg.BytesPerSecond sets the token bucket rate.
func ApplyThrottle(resp *http.Response, cfg config.FaultConfig) {
	bps := cfg.BytesPerSecond
	if bps <= 0 {
		return
	}
	limiter := rate.NewLimiter(rate.Limit(bps), bps)
	resp.Body = io.NopCloser(&throttledReader{r: resp.Body, limiter: limiter})
}
