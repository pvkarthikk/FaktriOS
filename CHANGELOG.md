# Changelog

All notable changes to FaktriOS are documented in this file.

## [v0.1.1] — 2026-12-29 (Phase 1 — Cordis Plugin Architecture)

### Changed
- Re-implemented Phase 1 on top of a domain-free **Go Cordis plugin kernel** (`internal/cordis`), modeled on Cordis and DeepSeek Harness (`dsh`): `Context`, `Scope`, `Registry`, declarative `Inject` reactive activation/suspension, `Isolate` realms, 5 typed event dispatch modes (`emit`, `waterfall` with `Prepend`, `bail`, `serial`, `parallel`), reversible LIFO `Effect` unwinding, and `Sealed` plugin protection.
- Extracted 6 pure-Go capability seam packages under `internal/seams/{cli,schema,manifest,graph,contract,impact}`.
- Converted every Phase 1 capability and CLI subcommand into 19 composable plugins under `plugins/` mounted via the `ci` profile (`profiles/profiles.go`).
- Added `faktri plugins list [--graph] [--format text|mermaid|json] [--profile <name>]` to inspect the live Cordis registry, sealed plugins, event channels, and service dependency graph.
- Rewrote all 8 phase plans (`docs/plan/`) around the Cordis plugin architecture.
- Hardened `.github/workflows/release.yml` PE32+ verification (avoiding `/dev/stderr` permission errors) and added `plugins list` smoke checks to CI and release workflows.

## [v0.1.0] — 2026-12-29 (Initial Phase 1 Baseline)

### Added
- Go `1.24` module (`github.com/pvkarthikk/FaktriOS`), Cobra CLI, embedded Draft 2020-12 JSON Schemas (`S15`), YAML `yaml.Node` loader (`P5`), offline OpenAPI 3.0/3.1 diff via `kin-openapi` (`P1`, `P2`), PR impact `--counts-only` (`T5`), multi-repo checkout reminder (`T2`), and `windows-latest` + acceptance PR CI (`P3`).
