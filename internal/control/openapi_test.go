package control_test

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus"
	"gopkg.in/yaml.v3"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/control"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

type openAPIDoc struct {
	Info struct {
		Version string `yaml:"version"`
	} `yaml:"info"`
	Paths      map[string]map[string]any `yaml:"paths"`
	Components struct {
		Schemas map[string]any `yaml:"schemas"`
	} `yaml:"components"`
}

func loadOpenAPI(t *testing.T) (openAPIDoc, string) {
	t.Helper()
	raw, err := os.ReadFile("../../openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc openAPIDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("openapi.yaml is not valid YAML: %v", err)
	}
	return doc, string(raw)
}

// TestOpenAPI_DocumentsAllRoutes fails when a control API route is added without
// documenting it in openapi.yaml.
func TestOpenAPI_DocumentsAllRoutes(t *testing.T) {
	doc, _ := loadOpenAPI(t)
	h := control.NewRouter(&config.Config{}, rules.New(), traffic.New(1), traffic.NewBroadcaster(),
		metrics.New(prometheus.NewRegistry()))

	err := chi.Walk(h.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if route == "/*" { // embedded UI
			return nil
		}
		if route == "/metrics" && method != http.MethodGet { // mounted with Handle (all methods)
			return nil
		}
		ops, ok := doc.Paths[route]
		if !ok {
			t.Errorf("route %s %s is not documented in openapi.yaml", method, route)
			return nil
		}
		if _, ok := ops[strings.ToLower(method)]; !ok {
			t.Errorf("method %s of %s is not documented in openapi.yaml", method, route)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestOpenAPI_RefsResolve checks every local schema $ref points to a defined schema.
func TestOpenAPI_RefsResolve(t *testing.T) {
	doc, raw := loadOpenAPI(t)
	const prefix = "#/components/schemas/"
	for _, line := range strings.Split(raw, "\n") {
		i := strings.Index(line, prefix)
		if i < 0 {
			continue
		}
		name := strings.Trim(line[i+len(prefix):], `'" `)
		if _, ok := doc.Components.Schemas[name]; !ok {
			t.Errorf("unresolved $ref to schema %q", name)
		}
	}
	if doc.Info.Version == "" {
		t.Error("info.version is empty")
	}
}
