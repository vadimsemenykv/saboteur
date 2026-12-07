package proxy

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"time"

	"github.com/vadimsemenykv/saboteur/internal/metrics"
)

// maxProbeTimeout caps how long a single TCP probe may take.
const maxProbeTimeout = 5 * time.Second

// StartHealthCheck probes the upstream with a TCP dial right away and then every
// interval, setting fault_proxy_upstream_healthy to 1 when the dial succeeds and 0
// when it fails. It runs in a background goroutine until ctx is cancelled.
// An interval <= 0 disables the check and StartHealthCheck returns immediately.
func StartHealthCheck(ctx context.Context, upstreamURL string, interval time.Duration, met *metrics.Metrics) error {
	if interval <= 0 {
		return nil
	}
	addr, err := upstreamAddr(upstreamURL)
	if err != nil {
		return err
	}
	timeout := min(interval, maxProbeTimeout)

	probe := func() {
		d := net.Dialer{Timeout: timeout}
		conn, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			if ctx.Err() == nil {
				met.SetUpstreamHealth(false)
			}
			return
		}
		conn.Close()
		met.SetUpstreamHealth(true)
	}

	go func() {
		probe()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				probe()
			}
		}
	}()
	return nil
}

// upstreamAddr returns host:port for the upstream URL, filling in the default port
// for the scheme when the URL has none.
func upstreamAddr(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("health check: invalid upstream URL %q: %w", raw, err)
	}
	host := u.Hostname()
	if host == "" {
		return "", fmt.Errorf("health check: upstream URL %q has no host", raw)
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(host, port), nil
}
