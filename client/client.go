// Package client is a Go client for the Saboteur control API.
//
//	c := client.New("http://localhost:8081", client.WithAPIKey("secret"))
//	_, err := c.CreateRule(ctx, client.Rule{
//		ID: "payment-errors", Enabled: true, Percentage: 100,
//		Match: client.Match{Path: "/api/payment"},
//		Fault: client.Fault{Type: client.FaultError, StatusCode: 503},
//	})
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Client talks to the Saboteur control API (port 8081 by default).
type Client struct {
	baseURL string
	apiKey  string
	hc      *http.Client
}

// Option configures a Client.
type Option func(*Client)

// WithAPIKey sends key in the X-API-Key header on every request.
func WithAPIKey(key string) Option {
	return func(c *Client) { c.apiKey = key }
}

// WithHTTPClient replaces http.DefaultClient.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.hc = hc
		}
	}
}

// New returns a client for the control API at baseURL, e.g. "http://localhost:8081".
func New(baseURL string, opts ...Option) *Client {
	c := &Client{baseURL: strings.TrimRight(baseURL, "/"), hc: http.DefaultClient}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// BaseURL returns the control API address the client talks to.
func (c *Client) BaseURL() string { return c.baseURL }

// APIError is returned for any non-2xx response of the control API.
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("saboteur: %d %s: %s", e.StatusCode, http.StatusText(e.StatusCode), e.Message)
}

// IsNotFound reports whether err is an APIError with status 404.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound
}

// ListRules returns all rules sorted by priority.
func (c *Client) ListRules(ctx context.Context) ([]Rule, error) {
	var out []Rule
	if err := c.do(ctx, http.MethodGet, "/api/rules", nil, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetRule returns the rule with the given ID.
func (c *Client) GetRule(ctx context.Context, id string) (*Rule, error) {
	var out Rule
	if err := c.do(ctx, http.MethodGet, rulePath(id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateRule creates a runtime rule and returns it as stored.
func (c *Client) CreateRule(ctx context.Context, r Rule) (*Rule, error) {
	var out Rule
	if err := c.do(ctx, http.MethodPost, "/api/rules", nil, r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ReplaceRule replaces the rule with the given ID.
func (c *Client) ReplaceRule(ctx context.Context, id string, r Rule) (*Rule, error) {
	var out Rule
	if err := c.do(ctx, http.MethodPut, rulePath(id), nil, r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PatchRule updates the non-nil fields of p.
func (c *Client) PatchRule(ctx context.Context, id string, p RulePatch) (*Rule, error) {
	var out Rule
	if err := c.do(ctx, http.MethodPatch, rulePath(id), nil, p, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteRule deletes the rule with the given ID.
func (c *Client) DeleteRule(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, rulePath(id), nil, nil, nil)
}

// ResetRules deletes all runtime rules. Config-file rules are kept.
func (c *Client) ResetRules(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/api/rules/reset", nil, nil, nil)
}

// Traffic returns traffic log entries, newest first.
func (c *Client) Traffic(ctx context.Context, q TrafficQuery) ([]TrafficEntry, error) {
	v := url.Values{}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.PathFilter != "" {
		v.Set("path_filter", q.PathFilter)
	}
	if q.FaultOnly {
		v.Set("fault_only", "true")
	}
	var out []TrafficEntry
	if err := c.do(ctx, http.MethodGet, "/api/traffic", v, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ClearTraffic empties the traffic log.
func (c *Client) ClearTraffic(ctx context.Context) error {
	return c.do(ctx, http.MethodDelete, "/api/traffic", nil, nil, nil)
}

// Health calls GET /health.
func (c *Client) Health(ctx context.Context) (*Health, error) {
	var out Health
	if err := c.do(ctx, http.MethodGet, "/health", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func rulePath(id string) string { return "/api/rules/" + url.PathEscape(id) }

// do sends a request with an optional JSON body and decodes a JSON response into out.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, in, out any) error {
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("saboteur: encode request: %w", err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return fmt.Errorf("saboteur: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.apiKey != "" {
		req.Header.Set("X-API-Key", c.apiKey)
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("saboteur: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return parseAPIError(resp)
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		io.Copy(io.Discard, resp.Body) //nolint:errcheck
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("saboteur: decode %s %s response: %w", method, path, err)
	}
	return nil
}

func parseAPIError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	msg := strings.TrimSpace(string(raw))
	var body struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &body) == nil && body.Error != "" {
		msg = body.Error
	}
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	return &APIError{StatusCode: resp.StatusCode, Message: msg}
}
