package client

import (
	"context"
	"net/http"
	"net/url"
)

func scenarioPath(id string) string { return "/api/scenarios/" + url.PathEscape(id) }

// ListScenarios returns all scenarios sorted by ID.
func (c *Client) ListScenarios(ctx context.Context) ([]Scenario, error) {
	var out []Scenario
	if err := c.do(ctx, http.MethodGet, "/api/scenarios", nil, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetScenario returns the scenario with the given ID.
func (c *Client) GetScenario(ctx context.Context, id string) (*Scenario, error) {
	var out Scenario
	if err := c.do(ctx, http.MethodGet, scenarioPath(id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateScenario creates a scenario. Every rule it lists must exist.
func (c *Client) CreateScenario(ctx context.Context, s Scenario) (*Scenario, error) {
	var out Scenario
	if err := c.do(ctx, http.MethodPost, "/api/scenarios", nil, s, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ReplaceScenario replaces the scenario with the given ID.
func (c *Client) ReplaceScenario(ctx context.Context, id string, s Scenario) (*Scenario, error) {
	var out Scenario
	if err := c.do(ctx, http.MethodPut, scenarioPath(id), nil, s, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteScenario deletes a scenario; its rules are kept.
func (c *Client) DeleteScenario(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, scenarioPath(id), nil, nil, nil)
}

// ActivateScenario enables the scenario's rules. With exclusive, every other rule is
// disabled as well.
func (c *Client) ActivateScenario(ctx context.Context, id string, exclusive bool) (*Scenario, error) {
	var q url.Values
	if exclusive {
		q = url.Values{"exclusive": {"true"}}
	}
	var out Scenario
	if err := c.do(ctx, http.MethodPost, scenarioPath(id)+"/activate", q, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeactivateScenario disables the scenario's rules; other rules are not touched.
func (c *Client) DeactivateScenario(ctx context.Context, id string) (*Scenario, error) {
	var out Scenario
	if err := c.do(ctx, http.MethodPost, scenarioPath(id)+"/deactivate", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
