# Changelog

All notable changes to FaktriOS are documented in this file.

## [v0.2.0] — 2026-12-29 (Phase 2 — Daemon, SQLite Store, Auth/RBAC, Policy, Trust & Audit)

### Added
- 9 Phase 2 capability seams under `internal/seams/{store,redact,keystore,audit,auth,policy,trust,ipc,daemon}` and the `local-daemon` Cordis profile (`Extends: ["ci"]`, 36 plugins).
- `plugins/store/sqlite`: pure-Go `modernc.org/sqlite` WAL state store with lazy initialization, `0700`/`0600` ACLs, and forward migrations `0001–0003` (including append-only audit triggers).
- **Sealed** security interceptors: `plugins/redact/default` (`S11` `audit/append` `Prepend: true` scrubber), `plugins/auth/rbac` (`S1`, `R1` `solo`/`team` profiles, `N6` service identities, `N7` bay/env RBAC scopes, `R13` external ID mapping, `R14` Argon2id offline break-glass recovery with key rotation, `api/request` `Prepend: true` Bearer middleware), and `plugins/policy/ceilings` (`S5`, `N8` Safe Defaults + tombstones, complete `N9` escalation diff, `S11` provider ceiling, `N16` egress ceiling).
- `plugins/keystore/os` (AES-256-GCM encrypted keystore), `plugins/audit/chain` (`S17` SHA-256 hash chain + Ed25519 checkpoints + `Verify()`), `plugins/trust/git` (`S13` `trusted_branch` SHA-256 pinning & drift diff), `plugins/api/http` (`0600` Unix socket + Windows `go-winio` Named Pipe), and `plugins/daemon/core` (PID/lockfile & background lifecycle).
- 8 Phase 2 CLI plugins (`daemon`, `admin`, `login`/`logout`/`whoami`, `users`, `register`, `trust`, `policy`, `audit`) plus global `--profile` flag.
- Comprehensive unit tests (`plugins/auth/rbac/plugin_test.go`) and end-to-end acceptance tests (`tests/acceptance/phase02_test.go`) covering AC-2.1–AC-2.17.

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
