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
	Components map[string]map[string]any `yaml:"components"`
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

// TestOpenAPI_RefsResolve checks every local $ref (#/components/<kind>/<name>) points
// to a defined component and that every key under paths is a path.
func TestOpenAPI_RefsResolve(t *testing.T) {
	doc, raw := loadOpenAPI(t)
	const prefix = "#/components/"
	refs := 0
	for _, line := range strings.Split(raw, "\n") {
		i := strings.Index(line, prefix)
		if i < 0 {
			continue
		}
		ref := strings.Trim(line[i+len(prefix):], `'" `)
		kind, name, ok := strings.Cut(ref, "/")
		if !ok {
			t.Errorf("malformed $ref %q", ref)
			continue
		}
		if _, ok := doc.Components[kind][name]; !ok {
			t.Errorf("unresolved $ref to %s/%s", kind, name)
		}
		refs++
	}
	if refs == 0 {
		t.Error("no $refs found; parser broken?")
	}
	for p := range doc.Paths {
		if !strings.HasPrefix(p, "/") {
			t.Errorf("paths key %q is not a path (mis-indented block?)", p)
		}
	}
	if doc.Info.Version == "" {
		t.Error("info.version is empty")
	}
}
