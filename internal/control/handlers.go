package control

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/vadimsemenykv/saboteur/internal/config"
	"github.com/vadimsemenykv/saboteur/internal/metrics"
	"github.com/vadimsemenykv/saboteur/internal/rules"
	"github.com/vadimsemenykv/saboteur/internal/traffic"
)

// NewRouter builds and returns the chi router for the control server.
// Exported so tests can create an httptest.Server directly.
func NewRouter(
	cfg *config.Config,
	store *rules.Store,
	tlog *traffic.Log,
	broadcaster *traffic.Broadcaster,
	met *metrics.Metrics,
	opts ...Option,
) http.Handler {
	return newRouter(cfg, store, tlog, broadcaster, met, buildOptions(opts))
}

func newRouter(
	cfg *config.Config,
	store *rules.Store,
	tlog *traffic.Log,
	broadcaster *traffic.Broadcaster,
	met *metrics.Metrics,
	o options,
) http.Handler {
	r := chi.NewRouter()

	// Public endpoints — no auth.
	r.Get("/health", handleHealth(o.version))
	r.Handle("/metrics", promhttp.Handler())

	// Auth-gated routes.
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, req *http.Request) {
			apiKeyMiddleware(cfg.Control.APIKey, h).ServeHTTP(w, req)
		}
	}

	r.Get("/api/rules", auth(listRules(store)))
	r.Post("/api/rules", auth(createRule(store, met)))
	r.Post("/api/rules/reset", auth(resetRules(store, met)))
	r.Get("/api/rules/{id}", auth(getRule(store)))
	r.Put("/api/rules/{id}", auth(replaceRule(store, met)))
	r.Patch("/api/rules/{id}", auth(patchRule(store, met)))
	r.Delete("/api/rules/{id}", auth(deleteRule(store, met)))

	r.Get("/api/traffic", auth(listTraffic(tlog)))
	r.Delete("/api/traffic", auth(clearTraffic(tlog)))
	r.Get("/api/traffic/stream", sseHandler(broadcaster))

	r.Get("/api/config", auth(getConfig(cfg)))

	// UI (last — lowest priority).
	r.Handle("/*", serveUI())

	return r
}

// --- helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v) //nolint:errcheck
}

func decodeJSON(r *http.Request, v any) error {
	return json.NewDecoder(r.Body).Decode(v)
}

// validateRule checks the parts of a rule that can be invalid at creation: body regex,
// JSON path and expiry settings.
func validateRule(rule rules.Rule) error {
	if err := rule.Match.Validate(); err != nil {
		return err
	}
	return rule.Expiry.Validate()
}

// writeStoredRule responds with the rule as stored, including read-only runtime fields
// (faults_applied, expires_at). Falls back to the given rule if it is already gone.
func writeStoredRule(w http.ResponseWriter, store *rules.Store, rule rules.Rule, status int) {
	if stored, ok := store.Get(rule.ID); ok {
		rule = stored
	}
	writeJSON(w, status, rule)
}

// syncActiveRules recomputes the fault_proxy_rules_active gauge after a rule change.
func syncActiveRules(store *rules.Store, met *metrics.Metrics) {
	if met != nil {
		met.SetActiveRules(float64(store.CountEnabled()))
	}
}

// --- /health ---

func handleHealth(version string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": version})
	}
}

// --- /api/rules ---

func listRules(store *rules.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, store.List())
	}
}

func createRule(store *rules.Store, met *metrics.Metrics) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var rule rules.Rule
		if err := decodeJSON(r, &rule); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := validateRule(rule); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		rule.Source = rules.SourceRuntime
		if err := store.Add(rule); err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		syncActiveRules(store, met)
		writeStoredRule(w, store, rule, http.StatusCreated)
	}
}

func getRule(store *rules.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		rule, ok := store.Get(id)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		writeJSON(w, http.StatusOK, rule)
	}
}

func replaceRule(store *rules.Store, met *metrics.Metrics) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		var rule rules.Rule
		if err := decodeJSON(r, &rule); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := validateRule(rule); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		rule.ID = id
		if err := store.Update(rule); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		syncActiveRules(store, met)
		writeStoredRule(w, store, rule, http.StatusOK)
	}
}

func patchRule(store *rules.Store, met *metrics.Metrics) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		existing, ok := store.Get(id)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		var patch map[string]any
		if err := decodeJSON(r, &patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if v, ok := patch["enabled"]; ok {
			if b, ok := v.(bool); ok {
				existing.Enabled = b
			}
		}
		if v, ok := patch["priority"]; ok {
			if f, ok := v.(float64); ok {
				existing.Priority = int(f)
			}
		}
		if v, ok := patch["percentage"]; ok {
			if f, ok := v.(float64); ok {
				existing.Percentage = int(f)
			}
		}
		if err := store.Update(existing); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		syncActiveRules(store, met)
		writeStoredRule(w, store, existing, http.StatusOK)
	}
}

func deleteRule(store *rules.Store, met *metrics.Metrics) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if err := store.Delete(id); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		syncActiveRules(store, met)
		w.WriteHeader(http.StatusNoContent)
	}
}

func resetRules(store *rules.Store, met *metrics.Metrics) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		store.Reset()
		syncActiveRules(store, met)
		writeJSON(w, http.StatusOK, map[string]string{"status": "reset"})
	}
}

// --- /api/traffic ---

func listTraffic(tlog *traffic.Log) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit := 100
		if v := q.Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				limit = n
			}
		}
		pathFilter := q.Get("path_filter")
		faultOnly := q.Get("fault_only") == "true"
		writeJSON(w, http.StatusOK, tlog.List(limit, pathFilter, faultOnly))
	}
}

func clearTraffic(tlog *traffic.Log) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tlog.Clear()
		w.WriteHeader(http.StatusNoContent)
	}
}

// --- /api/config ---

func getConfig(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, cfg)
	}
}

// --- SSE ---

func sseHandler(broadcaster *traffic.Broadcaster) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming not supported", http.StatusInternalServerError)
			return
		}
		ch, cancel := broadcaster.Subscribe()
		if ch == nil {
			http.Error(w, "too many SSE clients", http.StatusServiceUnavailable)
			return
		}
		defer cancel()

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		flusher.Flush()

		enc := json.NewEncoder(w)
		for {
			select {
			case <-r.Context().Done():
				return
			case entry, ok := <-ch:
				if !ok {
					return
				}
				w.Write([]byte("data: ")) //nolint:errcheck
				enc.Encode(entry)         //nolint:errcheck
				w.Write([]byte("\n"))     //nolint:errcheck
				flusher.Flush()
			}
		}
	}
}
