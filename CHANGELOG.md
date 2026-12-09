# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.6.1] - 2026-12-09

### Fixed

- Web UI: the dashboard no longer throws `TypeError: ... .filter is not a function` when the API key has not been entered yet; failed API calls return `null` instead of the error body.
- Web UI: the active rules count and upstream health now load as soon as the dashboard feed starts, not only after a rule expires.

## [1.6.0] - 2026-11-05

### Added

- OpenTelemetry tracing, off by default. Enabled by `OTEL_EXPORTER_OTLP_ENDPOINT` (and the other standard `OTEL_*` variables) or `telemetry.otlp_endpoint` in the config. OTLP over HTTP or gRPC, chosen with `OTEL_EXPORTER_OTLP_PROTOCOL`.
- A server span per proxied request. The client's W3C `traceparent` is continued and passed on to the upstream. Attributes `saboteur.rule_id`, `saboteur.fault_type`, `saboteur.fault_applied`, `saboteur.injected_latency_ms`, `saboteur.upstream_latency_ms` and the standard HTTP semantic-convention attributes.

### Fixed

- `upstream_latency_ms` in the traffic log and `fault_proxy_upstream_duration_ms` included latency injected by a `latency` fault with `apply_to: response`. They now cover the upstream only, as documented.

## [1.5.0] - 2026-10-15

### Added

- Gradual degradation: `activation.after_matches` lets the first N matching requests pass clean, `activation.ramp` (`from_percentage`, `to_percentage`, `over_ms`) grows the percentage linearly and then holds it. While a ramp is set, the rule's `percentage` is ignored. The state restarts on enable and on every `PUT`/`PATCH`.
- Read-only `effective_percentage` on rules in the API; the web UI shows it with the ramp settings.
- `body_corrupt.compressed: raw | decoded`. `decoded` gunzips a gzip response, corrupts it and gzips it again; `raw` (default) keeps the previous behaviour.
- `Activation`, `Ramp`, `EffectivePercentage` and `Fault.Compressed` in the Go client.

### Fixed

- `body_corrupt` kept the upstream's `Content-Length` header, so clients received fewer bytes than announced (`unexpected EOF`). `Content-Length` now matches the new body in every mode.

## [1.4.0] - 2026-09-24

### Added

- Scenarios: named sets of rules (`scenarios:` in the config, reloaded on SIGHUP). API `GET`/`POST /api/scenarios`, `GET`/`PUT`/`DELETE /api/scenarios/{id}`, `POST /api/scenarios/{id}/activate[?exclusive=true]` and `/deactivate`. A scenario is `active` when all its rules are enabled; unknown rules are a `400`.
- `saboteur-cli` (`cmd/saboteur-cli`): `rules list|get|add|apply|enable|disable|delete|reset`, `scenarios list|activate|deactivate`, `traffic tail`. `--addr`/`--api-key` or `SABOTEUR_ADDR`/`SABOTEUR_API_KEY`, `-o table|json`, exit codes 0/1/2. Shipped in the Docker image for `docker exec`.
- Go client: scenario methods and `StreamTraffic` for the SSE stream.
- Web UI: active scenarios in the header, scenario list with Activate / Exclusive / Deactivate on the Rules page.

## [1.3.0] - 2026-08-20

### Added

- Body matching (closes #1): `match.body` with `contains` (substring), `regex` (RE2) and `json` (`path` + `equals`). All conditions must hold. The body is read only for rules with `body`, after the path, method, header and query checks, at most once per request.
- `proxy.max_match_body_bytes` (default 64 KiB): larger bodies do not match and the request continues.
- gzip request bodies (`Content-Encoding: gzip`) are decoded for matching; the upstream still receives the original bytes.
- JSON path subset without dependencies: `$.a.b`, `$.items[0].id`. Scalars are compared as strings (`true`, `42`).
- `BodyMatch` and `JSONMatch` in the Go client.
- Web UI shows body conditions in the rule's match summary.

### Changed

- Invalid body `regex` or `json.path` is rejected with `400` by the API and is a config load error.
- Rule evaluation no longer copies every rule per request; rules without `match.body` evaluate about twice as fast.

## [1.2.0] - 2026-08-05

### Added

- Go client package `github.com/vadimsemenykv/saboteur/client`: public `Rule`, `Match`, `Fault`, `Expiry` and `TrafficEntry` types with the control API's JSON, `New(baseURL, ...Option)` with `WithAPIKey` and `WithHTTPClient`, context-aware `ListRules`, `GetRule`, `CreateRule`, `ReplaceRule`, `PatchRule`, `DeleteRule`, `ResetRules`, `Traffic`, `ClearTraffic` and `Health`, and `*APIError` for non-2xx responses.
- Module `github.com/vadimsemenykv/saboteur/testcontainer` (own `go.mod`, testcontainers-go v0.45.0): `Run(ctx, ...Option)` starts Saboteur in Docker and waits for `/health`; options `WithImage`, `WithUpstream`, `WithConfigFile`, `WithAPIKey`; `Container` with `ProxyURL`, `ControlURL`, `Client` and `Terminate`. Upstreams on the test host are reached through Testcontainers host port access. Tagged as `testcontainer/vX.Y.Z`.
- Example `examples/go-testcontainers`: a checkout service whose retry and fallback are tested through Saboteur.
- README: "Use in Go tests" section and release steps.

## [1.1.0] - 2026-07-10

### Added

- Rule expiry: an optional `expiry` block (`after_ms`, `after_faults`, `action: disable | delete`) makes a rule turn itself off or remove itself after a time or after N applied faults, whichever comes first. The timer and counter start at creation and restart on every enable. Expiry is checked on every evaluation and by a once-per-second ticker.
- Read-only `faults_applied` and `expires_at` (RFC 3339) fields in `GET /api/rules` and `GET /api/rules/{id}`.
- `rule_expired` event (`rule_id`, `reason`: `time` or `faults`) in the traffic log and the SSE stream.
- Metric `fault_proxy_rules_expired_total{reason}`.
- Web UI: Expiry column with the remaining time and applied faults; expiry fields in the rule editor; `rule_expired` events in the live feed and traffic page.

### Changed

- `POST`, `PUT` and `PATCH /api/rules` respond with the rule as stored, including the read-only fields.
- `POST` and `PUT /api/rules` reject invalid `expiry` settings with `400`; invalid `expiry` in the config file is a load error.

### Fixed

- `PUT /api/rules/{id}` dropped the rule's `source`, so a replaced runtime rule survived `POST /api/rules/reset`.
- Editing a rule in the web UI dropped fields the form does not show (for example `match.path`, headers, regex).
- `openapi.yaml`: shared `responses` (`Unauthorized`, `BadRequest`, `NotFound`) were nested under `paths`, so their `$ref`s did not resolve.

## [1.0.3] - 2026-06-12

### Added

- `LICENSE` with the Apache-2.0 text.
- `--version` flag. The version is set at build time with `-ldflags "-X main.version=X.Y.Z"` and defaults to `dev`.
- `version` field in the `GET /health` response.
- `ARG VERSION` in `docker/Dockerfile`.
- `proxy.health_check_interval_ms` (default `10000`, `0` disables): background TCP check of the upstream that updates `fault_proxy_upstream_healthy`.
- README: Install section (Docker, `go install`, build from source), badges, `CONFIG_PATH` in the configuration table, License section.
- `Config` schema for `GET /api/config` in `openapi.yaml`.

### Changed

- Go module path is now `github.com/vadimsemenykv/saboteur`, so `go install github.com/vadimsemenykv/saboteur/cmd/saboteur@latest` works. Direct dependencies are no longer marked `// indirect`.
- `build-and-push.sh` takes the version as its argument (`./build-and-push.sh 1.0.3` pushes `v1.0.3` and `latest`) and fails without it. The version is no longer hardcoded.
- README uses the published image `vadymsemeniuk/saboteur` instead of `yourname/saboteur`.

### Fixed

- `proxy.timeout_ms` and `proxy.max_idle_conns` were documented but ignored. The proxy now uses its own `http.Transport`: `MaxIdleConns` and `MaxIdleConnsPerHost` come from `max_idle_conns`, `ResponseHeaderTimeout` from `timeout_ms`. An upstream timeout returns `504`, other upstream errors return `502`.
- `fault_proxy_upstream_healthy` was always `0`. It is now `1` after any upstream HTTP response and `0` after a transport error.
- `fault_proxy_rules_active` was only updated at startup and on SIGHUP. It is now recomputed after every create, replace, patch, delete and reset through the API.

[Unreleased]: https://github.com/vadimsemenykv/saboteur/compare/v1.6.1...HEAD
[1.6.1]: https://github.com/vadimsemenykv/saboteur/compare/v1.6.0...v1.6.1
[1.6.0]: https://github.com/vadimsemenykv/saboteur/compare/v1.5.0...v1.6.0
[1.5.0]: https://github.com/vadimsemenykv/saboteur/compare/v1.4.0...v1.5.0
[1.4.0]: https://github.com/vadimsemenykv/saboteur/compare/v1.3.0...v1.4.0
[1.3.0]: https://github.com/vadimsemenykv/saboteur/compare/v1.2.0...v1.3.0
[1.2.0]: https://github.com/vadimsemenykv/saboteur/compare/v1.1.0...v1.2.0
[1.1.0]: https://github.com/vadimsemenykv/saboteur/compare/v1.0.3...v1.1.0
[1.0.3]: https://github.com/vadimsemenykv/saboteur/releases/tag/v1.0.3
