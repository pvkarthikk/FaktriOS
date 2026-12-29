# Changelog

All notable changes to FaktriOS are documented in this file.

## [v0.1.0] — Unreleased (Phase 1: Foundation, Validator & Stateless CI Mode)

### Added
- Go `1.24` module (`github.com/pvkarthikk/FaktriOS`) and Cobra CLI (`faktri`).
- Embedded offline Draft 2020-12 JSON Schemas (`schemas/embed.go`, `S15`).
- Manifest loader and validator (`internal/manifest`): YAML `yaml.Node` parsing preserving unquoted `on:` keys (`P5`), Draft 2020-12 schema validation, `S2` interpolation ban, `S4` trusted verify checks, `S14` digest-pinned image checks, `S15` path/symlink/offline-`$ref` containment, `Q4` rejection of `policy.max_concurrent_runs`, and `Q5` `--tier v1-core` validation.
- `faktri init` scaffolding for valid `v1-core` bays.
- `faktri graph` cross-bay DAG builder, Kahn cycle detector, and ASCII/DOT/Mermaid/JSON renderers.
- Offline OpenAPI 3.0/3.1 contract adapter powered by `github.com/getkin/kin-openapi` (`IsExternalRefsAllowed: false`, `P2`) and provider-to-consumer `input_schema`/`map` checks (`faktri check-contracts --ci`).
- `faktri plan --ci` and `faktri impact` deterministic formatters (`text`, `github-pr-comment`, `gitlab-mr`, `json`, `sarif`) with `--counts-only` / `bay.impact_comment.visibility: counts-only` (`T5`) and zero-dependents checkout reminder (`T2`).
- OpenAPI spec files and contract fixtures (`P1`).
- CI workflow updated to run acceptance tests and native `windows-latest` checks on every PR/push (`P3`).
