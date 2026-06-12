# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.0.3] - 2026-12-09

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

[Unreleased]: https://github.com/vadimsemenykv/saboteur/compare/v1.0.3...HEAD
[1.0.3]: https://github.com/vadimsemenykv/saboteur/releases/tag/v1.0.3
