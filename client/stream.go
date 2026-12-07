package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// StreamTraffic reads the server-sent events stream GET /api/traffic/stream and calls fn
// for every entry (requests and events such as rule_expired) until ctx is cancelled,
// the server closes the stream or fn returns an error. Cancelling ctx returns
// ctx.Err(). Use a client without http.Client.Timeout for long streams.
func (c *Client) StreamTraffic(ctx context.Context, fn func(TrafficEntry) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/traffic/stream", nil)
	if err != nil {
		return fmt.Errorf("saboteur: build request: %w", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	if c.apiKey != "" {
		req.Header.Set("X-API-Key", c.apiKey)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("saboteur: GET /api/traffic/stream: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return parseAPIError(resp)
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var data strings.Builder
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if data.Len() == 0 {
				continue
			}
			var e TrafficEntry
			if err := json.Unmarshal([]byte(data.String()), &e); err != nil {
				return fmt.Errorf("saboteur: decode stream event: %w", err)
			}
			data.Reset()
			if err := fn(e); err != nil {
				return err
			}
		case strings.HasPrefix(line, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
		// Other SSE fields (event:, id:, retry:, comments) are ignored.
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := sc.Err(); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("saboteur: read stream: %w", err)
	}
	return errors.New("saboteur: traffic stream closed by server")
}
