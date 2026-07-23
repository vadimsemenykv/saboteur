package testcontainer

import (
	"context"
	"strings"
	"testing"
)

func TestContainerUpstream(t *testing.T) {
	cases := []struct {
		in       string
		want     string
		wantPort int
	}{
		{"http://127.0.0.1:43210", "http://host.testcontainers.internal:43210", 43210},
		{"http://localhost:8000/base?x=1", "http://host.testcontainers.internal:8000/base?x=1", 8000},
		{"http://[::1]:9000", "http://host.testcontainers.internal:9000", 9000},
		{"http://0.0.0.0:7000", "http://host.testcontainers.internal:7000", 7000},
		{"http://localhost", "http://host.testcontainers.internal:80", 80},
		{"https://localhost", "https://host.testcontainers.internal:443", 443},
		{"http://payments:3000", "http://payments:3000", 0},
		{"https://api.example.com", "https://api.example.com", 0},
	}
	for _, tc := range cases {
		got, port, err := containerUpstream(tc.in)
		if err != nil {
			t.Errorf("%s: %v", tc.in, err)
			continue
		}
		if got != tc.want || port != tc.wantPort {
			t.Errorf("%s: want (%s, %d), got (%s, %d)", tc.in, tc.want, tc.wantPort, got, port)
		}
	}
}

func TestContainerUpstream_Invalid(t *testing.T) {
	for _, in := range []string{"localhost:8080", "://x", "http://localhost:99999", ""} {
		if _, _, err := containerUpstream(in); err == nil {
			t.Errorf("%q: want error", in)
		}
	}
}

func TestRun_RequiresUpstreamOrConfig(t *testing.T) {
	// Fails before touching Docker.
	_, err := Run(context.Background(), WithImage("unused"))
	if err == nil || !strings.Contains(err.Error(), "WithUpstream or WithConfigFile") {
		t.Errorf("want missing upstream error, got %v", err)
	}
}

func TestOptions(t *testing.T) {
	o := options{image: DefaultImage}
	for _, opt := range []Option{
		WithImage("img:1"), WithUpstream("http://u"), WithConfigFile("/c.yaml"), WithAPIKey("k"),
	} {
		opt(&o)
	}
	if o.image != "img:1" || o.upstream != "http://u" || o.configFile != "/c.yaml" || o.apiKey != "k" {
		t.Errorf("options not applied: %+v", o)
	}
	if DefaultImage != "vadymsemeniuk/saboteur:latest" {
		t.Errorf("unexpected default image %s", DefaultImage)
	}
}
