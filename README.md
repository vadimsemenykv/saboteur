# Saboteur — HTTP Fault Injection Proxy

[![License: Apache-2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Docker Pulls](https://img.shields.io/docker/pulls/vadymsemeniuk/saboteur?logo=docker)](https://hub.docker.com/r/vadymsemeniuk/saboteur)
[![Go Version](https://img.shields.io/github/go-mod/go-version/vadimsemenykv/saboteur)](go.mod)
[![Version](https://img.shields.io/github/v/release/vadimsemenykv/saboteur)](https://github.com/vadimsemenykv/saboteur/releases)

A lightweight HTTP-layer fault injection proxy. Intercepts traffic and injects configurable faults based on rules — useful for testing service resilience in development and CI/CD.

**Key differentiator from Toxiproxy:** operates at HTTP layer — understands URLs, methods, headers, and response bodies. Not TCP-level.

---

## Install

### Docker

```bash
docker pull vadymsemeniuk/saboteur:latest
```

Images are multi-arch (`linux/amd64`, `linux/arm64`) and tagged `vX.Y.Z` and `latest`.

### go install

```bash
go install github.com/vadimsemenykv/saboteur/cmd/saboteur@latest
go install github.com/vadimsemenykv/saboteur/cmd/saboteur-cli@latest   # command-line client
```

### Build from source

```bash
git clone https://github.com/vadimsemenykv/saboteur.git
cd saboteur
go build -o saboteur ./cmd/saboteur
UPSTREAM_URL=http://localhost:3000 ./saboteur
```

Requires Go 1.26+.

---

## Quickstart

```bash
docker run -p 8080:8080 -p 8081:8081 \
  -e UPSTREAM_URL=http://my-service:3000 \
  vadymsemeniuk/saboteur
```

- **Port 8080** — proxy (send your real traffic here)
- **Port 8081** — control UI + API (manage rules, view traffic)

Open `http://localhost:8081` in your browser to use the web UI.

---

## With a config file

```bash
docker run -p 8080:8080 -p 8081:8081 \
  -v $(pwd)/config/example.yaml:/etc/saboteur/config.yaml \
  vadymsemeniuk/saboteur --config /etc/saboteur/config.yaml
```

Instead of `--config` you can set `CONFIG_PATH`:

```bash
docker run -p 8080:8080 -p 8081:8081 \
  -v $(pwd)/config/example.yaml:/etc/saboteur/config.yaml \
  -e CONFIG_PATH=/etc/saboteur/config.yaml \
  vadymsemeniuk/saboteur
```

---

## Docker Compose

```bash
docker compose up
```

Uses `docker-compose.yml` in the repo root. Spins up `saboteur` + a mock upstream (`hashicorp/http-echo`).

---

## Use in Go tests

Start Saboteur from a Go test with [Testcontainers](https://golang.testcontainers.org/) and drive it with the Go client. Requires Docker.

```bash
go get github.com/vadimsemenykv/saboteur/testcontainer
```

```go
import (
	"github.com/vadimsemenykv/saboteur/client"
	"github.com/vadimsemenykv/saboteur/testcontainer"
)

func TestPaymentRetries(t *testing.T) {
	ctx := context.Background()
	provider := httptest.NewServer(paymentStub) // upstream on the test host

	sab, err := testcontainer.Run(ctx, testcontainer.WithUpstream(provider.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer sab.Terminate(ctx)

	proxyURL, _ := sab.ProxyURL(ctx) // point the service under test here
	_, err = sab.Client().CreateRule(ctx, client.Rule{
		ID: "payment-errors", Enabled: true, Percentage: 100,
		Match:  client.Match{Path: "/api/payment"},
		Fault:  client.Fault{Type: client.FaultError, StatusCode: 503},
		Expiry: &client.Expiry{AfterFaults: 2}, // fail twice, then recover
	})
	// ... call the service through proxyURL and assert it retried ...
}
```

`testcontainer.Run` options:

| Option | Description |
|--------|-------------|
| `WithImage(image)` | Image to run. Default `vadymsemeniuk/saboteur:latest` |
| `WithUpstream(url)` | `UPSTREAM_URL`. A URL on this machine (`localhost`, `127.0.0.1`, e.g. an `httptest.Server`) is reached through Testcontainers host port access as `host.testcontainers.internal`. Start the server before `Run` |
| `WithConfigFile(path)` | Copies a YAML config into the container and sets `CONFIG_PATH`. Keep the default ports 8080/8081 |
| `WithAPIKey(key)` | Protects the control API; `Client()` sends the key |

`Container` methods: `ProxyURL(ctx)`, `ControlURL(ctx)`, `Client()`, `Terminate(ctx)`. `Run` waits until `GET /health` on port 8081 answers.

The `testcontainer` module has its own `go.mod`, so `testcontainers-go` is not a dependency of the main module. Its container tests run only with the `integration` build tag:

```bash
cd testcontainer && go test -tags integration ./...
```

A complete example — a checkout service whose retry and fallback are tested through Saboteur — is in [`examples/go-testcontainers`](examples/go-testcontainers).

### Go client only

If Saboteur already runs (Docker Compose, CI service), use the client package directly:

```go
c := client.New("http://localhost:8081", client.WithAPIKey("secret"))
rules, err := c.ListRules(ctx)
```

Methods take a `context.Context`: `ListRules`, `GetRule`, `CreateRule`, `ReplaceRule`, `PatchRule`, `DeleteRule`, `ResetRules`, `Traffic`, `ClearTraffic`, `Health`. Non-2xx responses are returned as `*client.APIError` with `StatusCode` and `Message`.

---

## Configuration Reference

All settings can be provided via YAML file or environment variables.

| YAML key | Env var | Default | Description |
|----------|---------|---------|-------------|
| — (`--config` flag) | `CONFIG_PATH` | *(none)* | Path to the YAML config file. The `--config` flag takes precedence |
| `proxy.upstream_url` | `UPSTREAM_URL` | *(required)* | URL to proxy traffic to |
| `proxy.port` | `PROXY_PORT` | `8080` | Proxy listener port |
| `proxy.timeout_ms` | — | `30000` | Max wait for upstream response headers. On timeout the proxy returns `504`. `0` disables |
| `proxy.max_idle_conns` | — | `100` | Max idle keep-alive connections to upstream (total and per host) |
| `proxy.health_check_interval_ms` | — | `10000` | Background TCP check of the upstream for `fault_proxy_upstream_healthy`. `0` disables |
| `proxy.max_match_body_bytes` | — | `65536` | How much of a request body is read for `match.body` rules. Larger bodies don't match. `0` = default |
| `control.port` | `CONTROL_PORT` | `8081` | Control API + UI port |
| `control.bind` | `CONTROL_BIND` | `0.0.0.0` | Control bind address |
| `control.api_key` | `API_KEY` | *(none)* | If set, require `X-API-Key` header on control API |
| `traffic_log.max_entries` | `TRAFFIC_LOG_SIZE` | `1000` | Ring-buffer size |
| `telemetry.otlp_endpoint` | `OTEL_EXPORTER_OTLP_ENDPOINT` | *(none)* | OTLP collector for tracing; tracing is off when unset. See [OpenTelemetry](#opentelemetry) |
| `log_level` | `LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |
| `log_format` | `LOG_FORMAT` | `json` | `json` / `text` |

### Upstream errors and timeouts

- `proxy.timeout_ms` limits the wait for the upstream **response headers**, not the whole request, so long or throttled response bodies are not cut off.
- Upstream timeout → `504 Gateway Timeout`. Any other upstream transport error (connection refused, reset, DNS) → `502 Bad Gateway`. The error text is in the `X-Proxy-Error` response header.

### Version

```bash
saboteur --version            # saboteur 1.0.3
curl localhost:8081/health    # {"status":"ok","version":"1.0.3"}
```

Release builds set the version with `-ldflags "-X main.version=X.Y.Z"`; a plain `go build` reports `dev`.

---

## Fault Types

### Latency

Add delay before forwarding or returning.

```yaml
fault:
  type: latency
  mode: fixed       # fixed | uniform | normal
  fixed_ms: 500
  apply_to: request # request | response
```

### Error Response

Return a specific status without hitting upstream.

```yaml
fault:
  type: error
  status_code: 503
  body: '{"error":"down"}'
  headers:
    Retry-After: "30"
```

### Connection Abort

Drop the connection after N bytes.

```yaml
fault:
  type: abort
  after_bytes: 0    # 0 = drop immediately
```

### Timeout

Accept connection, forward to upstream, never respond.

```yaml
fault:
  type: timeout
```

### Body Corruption

Replace the upstream response body.

```yaml
fault:
  type: body_corrupt
  mode: json_invalid  # empty | random_bytes | json_invalid | truncate
  truncate_bytes: 100 # for truncate mode
  compressed: raw     # raw (default) | decoded
```

`compressed` controls gzip responses (`Content-Encoding: gzip`):

- `raw` (default) corrupts the bytes as sent, so a gzip body becomes broken gzip.
- `decoded` decompresses the body, corrupts the content per `mode` and compresses it again, so the client gets valid gzip with corrupted content.

In every mode `Content-Length` matches the new body.

### Header Injection

Add or override headers on request or response.

```yaml
fault:
  type: header_inject
  apply_to: response   # request | response
  headers:
    X-Injected: "true"
```

### Bandwidth Throttle

Rate-limit response streaming.

```yaml
fault:
  type: throttle
  bytes_per_second: 1024
```

---

## Rule System

Rules are evaluated in priority order (lower number = higher priority). A request matches the **first** rule where all matcher conditions are satisfied.

```yaml
rules:
  - id: "payment-errors"
    enabled: true
    priority: 10
    description: "503 on 20% of EU payment POSTs"
    match:
      path_prefix: "/api/payment"
      methods: [POST]
      headers:
        X-Region: "EU"
    percentage: 20        # 0-100; fraction of matching requests that get the fault
    fault:
      type: error
      status_code: 503
      body: '{"error":"unavailable"}'
```

### Matcher fields (all optional; unset = match anything)

| Field | Description |
|-------|-------------|
| `path` | Exact URL path |
| `path_prefix` | URL path prefix |
| `path_regex` | RE2 regex on URL path |
| `methods` | HTTP methods (empty = all) |
| `headers` | All listed headers must match |
| `query_params` | All listed query params must match |
| `body` | Request body conditions, see below |

### Body matching

A rule can fire only for requests with a particular body, for example only card payments:

```yaml
match:
  path: "/api/payment"
  methods: [POST]
  body:
    contains: "card"         # substring, any Content-Type
    regex: "card_[0-9]+"     # RE2 on the body
    json:                    # JSON bodies only
      path: "$.payment.method"
      equals: "card"
```

- All conditions in `body` must hold, like the other `match` fields.
- The body is read only for rules with `body`, and only after the cheap checks (path, method, headers, query) pass. Rules without `body` never touch it.
- At most `proxy.max_match_body_bytes` (default 64 KiB) are read. If the body is larger, the rule does not match and the request continues to the next rules and the upstream.
- The upstream receives the body byte for byte: the part that was read is put back in front of the rest of the stream.
- A request with `Content-Encoding: gzip` is decompressed for matching; the upstream gets the original compressed body.
- `json.path` supports `$.a.b` and `$.items[0].id` — no filters or wildcards. Scalars are compared as strings, so `true` and `42` match `equals: "true"` and `equals: 42`. `json` applies to bodies with a JSON `Content-Type` (`application/json`, `application/*+json`) or no `Content-Type`.
- Invalid JSON or a missing path: the rule does not match, no error.
- `regex` and `json.path` are checked when the rule is created: an invalid one is a `400` from the API and an error when loading the config.

---

## Rule Expiry

A rule can switch itself off after a time or after a number of applied faults. Use it in CI so that a fault left behind by a test that failed before teardown does not break the next tests.

```yaml
rules:
  - id: "payment-errors"
    enabled: true
    percentage: 100
    match: { path: "/api/payment" }
    fault: { type: error, status_code: 503 }
    expiry:
      after_ms: 300000   # 5 minutes after creation or enabling
      after_faults: 200  # or after 200 applied faults
      action: disable    # disable (default) | delete
```

- Both triggers are optional. Whichever comes first fires.
- `after_faults` counts requests the fault was actually applied to, i.e. after the `percentage` check. The counter is atomic: with `after_faults: 1` and 100 parallel requests exactly one request gets the fault.
- The timer and the counter start when the rule is created and restart every time it is enabled (`enabled` from `false` to `true`, via PATCH, PUT or the UI toggle). Other updates keep them running.
- `disable` keeps the rule but turns it off. `delete` removes it.
- A **config-file** rule removed with `action: delete` (or turned off with `disable`) comes back as written in the file on the next `SIGHUP`.
- Expiry is checked on every evaluation of the rule and by a background ticker once per second, so a time-based rule expires even without traffic.

Observability:

- `GET /api/rules` and `GET /api/rules/{id}` include read-only `faults_applied` and, for enabled rules with `after_ms`, `expires_at` (RFC 3339).
- The traffic log and the SSE stream get a `rule_expired` event: `{"id":"…","timestamp":"…","event":"rule_expired","rule_id":"payment-errors","reason":"faults"}` (`reason` is `time` or `faults`).
- Metric `fault_proxy_rules_expired_total{reason}`.
- The web UI shows the remaining time and the number of applied faults for each rule.

```bash
# A rule that fails the next 3 payment calls, then turns itself off
curl -X POST http://localhost:8081/api/rules \
  -H "Content-Type: application/json" \
  -d '{"id":"pay-3x","enabled":true,"priority":1,"percentage":100,"match":{"path":"/api/payment"},"fault":{"type":"error","status_code":503},"expiry":{"after_faults":3}}'
```

---

## Gradual degradation

A fault can start late and grow, like a real service that degrades:

```yaml
rules:
  - id: payment-degradation
    match: { path: "/api/payment" }
    fault: { type: error, status_code: 503 }
    activation:
      after_matches: 50      # the first 50 matching requests pass clean
      ramp:
        from_percentage: 0
        to_percentage: 50
        over_ms: 60000       # over one minute the percentage grows from 0 to 50
```

- `after_matches` counts requests that match the rule's `match`, before the percentage check.
- `ramp` starts after `after_matches`, or right away without it. The percentage grows linearly and then holds at `to_percentage`.
- **While `ramp` is set, the rule's `percentage` is ignored.**
- The state restarts when the rule is enabled and on every `PUT` or `PATCH` of the rule.
- `GET /api/rules/{id}` shows the current `effective_percentage` (also on `GET /api/rules`, for every rule); the web UI shows it in the `%` column.

---

## Scenarios

A scenario is a named set of rules that you switch on and off with one call. A rule can belong to several scenarios.

```yaml
scenarios:
  - id: payment-outage
    description: "Payment provider down, catalog slow"
    rules: [payment-errors, catalog-latency]
```

- `POST /api/scenarios/{id}/activate` enables the scenario's rules; `/deactivate` disables them. Rules outside the scenario are not touched.
- `activate?exclusive=true` also disables every rule outside the scenario (config rules included).
- A scenario is `active` when all its rules are enabled. The flag is in the API response and in the web UI header.
- CRUD: `GET`/`POST /api/scenarios`, `GET`/`PUT`/`DELETE /api/scenarios/{id}`. Referencing a rule that does not exist is a `400`. If a rule is deleted later, the scenario lists it in `missing_rules` and is not active.
- Scenarios in the config file must reference rules from the same file and are reloaded on SIGHUP, like config rules.
- Activating enables rules that were disabled, which restarts their expiry timer and counter.

```bash
curl -X POST "http://localhost:8081/api/scenarios/payment-outage/activate?exclusive=true"
curl -X POST http://localhost:8081/api/scenarios/payment-outage/deactivate
```

---

## CLI: saboteur-cli

`saboteur-cli` manages a running Saboteur without curl. It is in the Docker image next to the server:

```bash
docker exec <container> saboteur-cli rules list
```

```bash
saboteur-cli rules list | get <id> | apply -f rules.yaml | enable <id> | disable <id> | delete <id> | reset
saboteur-cli rules add --path /api/pay --method POST --fault error --status 503 --pct 20
saboteur-cli scenarios list | activate <id> [--exclusive] | deactivate <id>
saboteur-cli traffic tail [--faults-only]
```

| | |
|---|---|
| Address | `--addr` or `SABOTEUR_ADDR` (default `http://localhost:8081`) |
| API key | `--api-key` or `SABOTEUR_API_KEY`; falls back to `API_KEY`, so it works inside the Saboteur container |
| Output | `-o table` (default) or `-o json`; `traffic tail -o json` prints one JSON object per line |
| Exit codes | `0` success, `1` API or network error, `2` invalid arguments |

- `rules add` also takes `--id`, `--path-prefix`, `--body`, `--latency-ms`, `--priority`, `--description`, `--disabled`, `--expire-after 5m`, `--expire-faults N` and `--expire-action disable|delete`. Without `--id` an ID like `cli-1a2b3c4d` is generated; error faults default to status 503.
- `rules apply -f FILE` creates or replaces every rule (and scenario) in a YAML or JSON file — a list of rules or a mapping with `rules:` and `scenarios:`, so a config file works too. `-f -` reads stdin. Unknown keys are rejected.
- `traffic tail` follows the SSE stream `/api/traffic/stream` until Ctrl-C (exit code 0).

---

## Control API Overview

Base URL: `http://localhost:8081`

| Method | Path | Description |
|--------|------|-------------|
| GET | `/health` | Health check, returns `status` and `version` |
| GET | `/metrics` | Prometheus metrics |
| GET | `/api/rules` | List all rules (with read-only `faults_applied`, `expires_at`, `effective_percentage`) |
| POST | `/api/rules` | Create rule |
| GET | `/api/rules/{id}` | Get rule |
| PUT | `/api/rules/{id}` | Replace rule |
| PATCH | `/api/rules/{id}` | Update fields (enabled, priority, percentage). Enabling restarts the expiry timer and counter |
| DELETE | `/api/rules/{id}` | Delete rule |
| POST | `/api/rules/reset` | Delete all runtime rules (preserves config-file rules) |
| GET | `/api/scenarios` | List scenarios (with read-only `active`) |
| POST | `/api/scenarios` | Create scenario |
| GET | `/api/scenarios/{id}` | Get scenario |
| PUT | `/api/scenarios/{id}` | Replace scenario |
| DELETE | `/api/scenarios/{id}` | Delete scenario (rules are kept) |
| POST | `/api/scenarios/{id}/activate` | Enable the scenario's rules (`?exclusive=true` disables all others) |
| POST | `/api/scenarios/{id}/deactivate` | Disable the scenario's rules |
| GET | `/api/traffic` | Traffic log (`?limit=100&path_filter=&fault_only=true`) |
| DELETE | `/api/traffic` | Clear traffic log |
| GET | `/api/traffic/stream` | SSE stream of live traffic and `rule_expired` events |
| GET | `/api/config` | Current effective configuration |

Full spec: [`openapi.yaml`](openapi.yaml)

### API Key auth

```bash
curl -H "X-API-Key: mysecret" http://localhost:8081/api/rules
```

### Quick examples

```bash
# Add an error rule
curl -X POST http://localhost:8081/api/rules \
  -H "Content-Type: application/json" \
  -d '{"id":"test-error","enabled":true,"priority":1,"percentage":100,"match":{},"fault":{"type":"error","status_code":503}}'

# Toggle a rule off
curl -X PATCH http://localhost:8081/api/rules/test-error \
  -H "Content-Type: application/json" \
  -d '{"enabled":false}'

# View recent traffic (faults only)
curl "http://localhost:8081/api/traffic?limit=10&fault_only=true"

# Delete a rule
curl -X DELETE http://localhost:8081/api/rules/test-error

# Reset all runtime rules
curl -X POST http://localhost:8081/api/rules/reset
```

---

## Hot Reload (SIGHUP)

Send `SIGHUP` to reload the config file without restarting:

```bash
kill -HUP $(pgrep saboteur)
```

Config-file rules and scenarios are replaced atomically, with fresh expiry timers and counters. Config rules that expired (disabled or deleted) come back as written in the file. Runtime rules (created via API) are preserved.

---

## Prometheus Metrics

Available at `http://localhost:8081/metrics`.

| Metric | Labels | Description |
|--------|--------|-------------|
| `fault_proxy_requests_total` | method, path_pattern, status_code, fault_type | Total proxied requests |
| `fault_proxy_faults_total` | rule_id, fault_type | Requests where a fault was injected |
| `fault_proxy_request_duration_ms` | quantile | End-to-end latency (includes injected latency) |
| `fault_proxy_upstream_duration_ms` | quantile | Upstream-only latency (injected latency excluded) |
| `fault_proxy_rules_active` | — | Number of enabled rules. Updated at startup, on SIGHUP and after every rule change via the API |
| `fault_proxy_upstream_healthy` | — | `1` after any upstream HTTP response or a successful TCP check, `0` after a transport error or a failed TCP check |
| `fault_proxy_rules_expired_total` | reason | Rules that expired, by `time` or `faults` |

---

## OpenTelemetry

Every request through Saboteur can show up in your traces together with the fault applied to it. Tracing is **off by default**.

Turn it on with the standard OpenTelemetry environment variables or in the config:

```bash
docker run -p 8080:8080 -p 8081:8081 \
  -e UPSTREAM_URL=http://my-service:3000 \
  -e OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4318 \
  vadymsemeniuk/saboteur
```

```yaml
telemetry:
  otlp_endpoint: "http://otel-collector:4318"   # base URL, like OTEL_EXPORTER_OTLP_ENDPOINT
```

- Export is OTLP over HTTP (`http/protobuf`, default, port 4318) or gRPC (port 4317). Pick it with `OTEL_EXPORTER_OTLP_PROTOCOL=grpc` (or `OTEL_EXPORTER_OTLP_TRACES_PROTOCOL`).
- The environment wins over the config file. `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`, `OTEL_EXPORTER_OTLP_HEADERS`, `OTEL_SERVICE_NAME` (default `saboteur`), `OTEL_RESOURCE_ATTRIBUTES`, `OTEL_TRACES_SAMPLER` and the other standard variables are honoured. `OTEL_SDK_DISABLED=true` or `OTEL_TRACES_EXPORTER=none` keep tracing off.
- One server span per proxied request, named after the HTTP method. A W3C `traceparent` from the client is continued, and the proxy span is passed to the upstream as its parent. With tracing off, the client's trace headers pass through unchanged and the proxy does no tracing work.
- Span attributes: `saboteur.rule_id`, `saboteur.fault_type`, `saboteur.fault_applied`, `saboteur.injected_latency_ms`, `saboteur.upstream_latency_ms`, plus the standard HTTP attributes (`http.request.method`, `url.path`, `url.scheme`, `http.response.status_code`, `server.address`, `server.port`, `client.address`, `user_agent.original`, `network.protocol.version`). 5xx responses and dropped connections (`abort`, `timeout`) mark the span as an error.
- Spans are batched and flushed on shutdown (SIGTERM).

---

## Building from source

```bash
go build -o saboteur ./cmd/saboteur
go build -o saboteur-cli ./cmd/saboteur-cli
UPSTREAM_URL=http://localhost:3000 ./saboteur
```

### Run tests

```bash
go vet ./...
go test -race ./...
```

`testcontainer/` and `examples/go-testcontainers/` are separate modules; run their tests from their directories. Container tests need Docker and `-tags integration`; set `SABOTEUR_IMAGE` to test a local image:

```bash
docker build -f docker/Dockerfile -t saboteur:dev .
cd testcontainer && SABOTEUR_IMAGE=saboteur:dev go test -tags integration ./...
```

### Build Docker image

```bash
docker build -f docker/Dockerfile -t saboteur .
```

Pass a version into the image:

```bash
docker build -f docker/Dockerfile --build-arg VERSION=1.0.3 -t saboteur .
```

Multi-arch build and push (tags `v1.0.3` and `latest`):

```bash
./build-and-push.sh 1.0.3
```

The script requires the version argument. It runs the equivalent of:

```bash
docker buildx build --platform linux/amd64,linux/arm64 \
  -f docker/Dockerfile --build-arg VERSION=1.0.3 \
  -t vadymsemeniuk/saboteur:v1.0.3 -t vadymsemeniuk/saboteur:latest --push .
```

---

## Changelog

See [CHANGELOG.md](CHANGELOG.md).

### Releasing

Releases are made by hand, without CI:

1. On `release/vX.Y.Z` run `go vet ./...` and `go test -race ./...` (also in `testcontainer/` and `examples/go-testcontainers/`).
2. Update `CHANGELOG.md`, `info.version` in `openapi.yaml` and this README.
3. Merge into `main`, then tag and push: `git tag vX.Y.Z && git push origin vX.Y.Z`.
4. Tag the `testcontainer` module with its path prefix after the main tag exists (it requires `github.com/vadimsemenykv/saboteur vX.Y.Z`): `git tag testcontainer/vX.Y.Z && git push origin testcontainer/vX.Y.Z`.
5. Build and push the image: `./build-and-push.sh X.Y.Z`.
6. `gh release create vX.Y.Z --title vX.Y.Z --notes-file notes.md`, where `notes.md` is the version's section of the CHANGELOG.

---

## Out of scope

- TCP-level fault injection (use [Toxiproxy](https://github.com/Shopify/toxiproxy))
- gRPC support
- Persistent rule storage (config file is the persistence layer)
- TLS termination on the proxy port

---

## License

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE).
