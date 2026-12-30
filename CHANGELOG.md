# Changelog

All notable changes to FaktriOS are documented in this file.

## [Unreleased] — Real Implementations & Cross-Platform Hardening (K1–K15)

### Fixed & Replaced Stubs with Real Implementations
- **K1 (Sandbox & Egress Enforcement):** Added `internal/egressproxy` forward HTTP/HTTPS `CONNECT` proxy enforcing per-role `allowed_hosts` (returning `403` + `X-Faktri-Egress: blocked`), wired into `plugins/sandbox/os` and `plugins/sandbox/container` with hardened Docker flags (`--cap-drop=ALL`, `--security-opt=no-new-privileges`, `--pids-limit=256`, `--network none` or `host.docker.internal` egress proxy, `FAKTRI_REQUIRE_DOCKER=1`).
- **K2 (Real Agent CLIs & Copilot Harness):** Removed invented success/cost fallbacks from `claude-code`, `codex`, and `openhands` (fail exit `127` when missing, parse real JSON usage/cost); added `plugins/harness/copilot` (`copilot` / `gh copilot -- -p`) and enabled `"copilot"` in schema, ceilings, and profiles.
- **K3 (Real Git Push & GitHub PR Landing):** Upgraded `plugins/harness/gitland` to execute real `git push -u origin` and create real GitHub PRs via REST API (`gh pr create` fallback), using `local-branch://` only when no `origin` remote exists.
- **K4 (Windows PowerShell Default):** Switched `plugins/harness/shell` and `plugins/sandbox/os` to default to PowerShell (`pwsh` → `powershell.exe -NoProfile -NonInteractive -Command`) on Windows and added `internal/testutil` cross-platform command builders so tests run natively on Windows without Git Bash/`sh`.
- **K5 (Real Manager LLM Providers):** Added `plugins/manager/factory/llm.go` supporting Anthropic (`/v1/messages`), OpenAI (`/v1/chat/completions`), GitHub Models, and OpenAI-compatible `FAKTRI_LLM_BASE_URL` while enforcing `AllowedModelProviders` and failing honestly when unconfigured.
- **K6 (Real MCP `2024-11-05` Server):** Upgraded `plugins/mcp/server` with full `initialize` handshake, silent notifications, `ping`, `resources/*`, `prompts/list`, and 22 viewer/operator tools with `inputSchema` and `CallToolResult` (preserving the Sealed `N2` operator cap).
- **K7 (Real Bidirectional ACP v1 Client):** Upgraded `plugins/harness/acp` to an interactive JSON-RPC 2.0 ACP v1 client (`initialize` → `session/new` dynamic `sessionId` → `session/prompt`, handling `session/update`, jailed `fs/read_text_file`, `fs/write_text_file`, `session/request_permission`).
- **K8 (Real Tracker Write-Back):** Implemented real HTTP comment write-back in `plugins/tracker/github` and `plugins/tracker/extra` (Jira ADF and Linear GraphQL `commentCreate`), propagating delivery errors.
- **K9 (Real Chat Notifiers):** Implemented real HTTP webhook/API delivery in `plugins/channel/extra` for Slack, Discord, and Telegram.
- **K10 (Real External Watchers):** Implemented real HTTP watchers in `plugins/watcher/registry` for GitHub Releases, npm, PyPI, crates.io, and Go module proxy.
- **K11 (Real Windows DPAPI Keystore):** Added `plugins/keystore/os/protect_windows.go` calling Win32 DPAPI (`crypt32.dll` `CryptProtectData`/`CryptUnprotectData` + `LocalFree` writing `keystore.dpapi`), Unix Argon2id/file-key fallback (`protect_unix.go`), and honest OS-aware backend reporting.
- **K12 (Fail-Fast Missing Secrets):** Removed placeholder substitution in `plugins/engine/runner`; missing stage secrets now fail fast with exit code `4` (`Auth`) and an audit event. Added `faktri secret set/has/delete` CLI commands in `plugins/cli/cmd-ops`.
- **K13 (Real OTLP/HTTP Telemetry Exporter):** Upgraded `plugins/telemetry/otlp` with real OTLP/HTTP JSON (`POST /v1/traces`) batch span export, periodic flush, and clean `ctx.Effect` drain.
- **K14 (Real Background Scheduler):** Added `internal/seams/scheduler` and `plugins/scheduler/cron` running 5-field cron/`@hourly`/`@daily` bay triggers, `F14` approval reminders, daily digests, and external watcher polling inside `daemon/core` `ServeForeground()`.
- **K15 (12-View Embedded React Web UI):** Expanded `plugins/webui/spa` snapshot and S18 CSRF-protected action routes (`/api/ui/run`, `/api/ui/chat`, `/api/ui/pause`, `/api/ui/changeset/action`, `/api/ui/memory/approve`, `/api/ui/evolve/action`) and implemented all 12 dedicated interactive views with URL routing under `web/src/` (rebuilt into embedded `web/dist/`).

## [v1.3.0] — 2026-12-29 (Phase 8 — M4 Exit: Embedded Web UI, Linked Change Sets, Templates, Memory & Governed Evolution)

### Added
- 5 Phase 8 capability seams under `internal/seams/{webui,changeset,template,memory,evolve}`, SQLite migration `0009_templates_memory_evolve_changeset.sql`, and the `full` Cordis profile (`Extends: ["federated"]`, now default).
- Embedded React 18 + TypeScript + Vite Web UI under `web/` (`go:embed all:dist` via `web/embed.go`) serving all 12 views directly from the single static Go binary (including `faktri-windows-amd64.exe`) with zero Node.js runtime (`B6`).
- **Sealed** `plugins/webui/spa` enforcing all `S18` controls: mandatory login (`401`), per-session CSRF verification (`403`), `Host`/`Origin` allow-listing (`403`), strict CSP (`default-src 'self'; object-src 'none'`), HTML/XSS sanitization, HMAC-signed daemon-only Action Cards, and refusal of non-loopback binds without TLS 1.3.
- `plugins/changeset/linked` (`G6`): linked PRs across 2+ bays, single bundle approval gate, strict topological dependency-order merge, and atomic abort emitting zero releases on partial failure.
- `plugins/template/catalog` (`F19`, `N15`, `N16`, `N18`, `N19`): 8 curated v1 combos validated offline against `template.v1.schema.json`, admin-only Git pack pinning with commit + pre-extract SHA-256 verification, strict non-union `allowed_hosts` merging (`protected_paths` union only), and 3-way template diff/upgrade.
- `plugins/memory/store` (`F20`, `R6`, `R7`): bay-isolated 3-tier memory (`episodic → semantic → procedural`, sharing off by default), taint propagation through facts and playbooks (tainted playbooks stay `active = 0` until human approval), `365d` max pin cap, and `data purge --scope memory`.
- `plugins/evolve/engine` (`F20`, `R3`, `R4`, `R8`): off by default with factory-wide open proposal cap, daemon-computed confidence/verdict/`requires_admin` overriding AI-supplied flags, local trial overlays without touching `trusted_branch`, adoption gated on `git-land` PR + `faktri trust`, and automatic revert on regression.
- `plugins/cli/cmd-full` (`ui`, `changeset`, `template`, `memory`, `evolve`), unit tests (`plugins/webui/spa/plugin_test.go`), and the official **M4 Exit Test** (`tests/acceptance/phase08_m4_exit_test.go`).

## [v1.2.0] — 2026-12-29 (Phase 7 — M3 Exit: Multi-Factory Federation, S6–S9/S19, Attestations & Audit Anchor)

### Added
- 3 Phase 7 capability seams under `internal/seams/{federation,ratelimit,attest}` and SQLite migration `0008_federation.sql`.
- `plugins/keys/ed25519`: `active → retiring → revoked` Ed25519 key lifecycle accepting retiring keys during rotation grace windows and immediately rejecting revoked keys (`S6`).
- **Sealed** `plugins/ratelimit/guard` (`Prepend: true` on both `api/request` and `federation/inbound`): enforces per-bucket rate limits (`429`), max body size (`413`), and `max_cascade_depth` (`S19`).
- `plugins/federation/transport`: TLS 1.3 federation listener & client with pairing/approval, `F16` version handshake (`faktri.fed/1`, HTTP `426` on incompatible major), store-and-forward outbox draining in order with receipts (`B12`), lexicographical `(epoch, sequence)` ordering (`S7`, `R16`), scoped `remote_untrusted` chat relay triggering taint lock (`S8`), disable-only remote trigger overlays (`S9`, `R12` returning `403` on `enabled=true`), and remote zero-secret pre-flight (`G3`).
- `plugins/attest/intoto` (`in-toto-slsa-v1` DSSE) and independently unloadable `plugins/attest/cloudevents` (`cloudevents-1.0`) with Ed25519 verification (`G9`, `AC-7.13`).
- `plugins/audit/anchor`: external Ed25519-signed audit checkpoint export & verification detecting rewritten local audit chains (`R15`).
- `plugins/cli/cmd-federation` (`keys`, `remote`, `attest`, `audit-anchor`), unit tests, and the official two-daemon **M3 Exit Test** (`tests/acceptance/phase07_m3_exit_test.go`).

## [v1.1.0] — 2026-12-29 (Phase 6 — Operations, Withdraw, Rollouts, Environments, Windows Parity & MCP)

### Added
- 7 Phase 6 capability seams under `internal/seams/{withdraw,rollout,env,doctor,backup,mcp,platform}`, SQLite migration `0007_ops_rollout_env.sql`, and the `federated` Cordis profile (`Extends: ["local-daemon"]`).
- `plugins/withdraw/core`: `N11` origin-bay verification, `Q3` queued/in-flight run cancellation, and rollback cascade emission (`F7`, `N13`).
- `plugins/rollout/staged`: multi-wave canary → general progression on green receipts with automatic withdrawal past failure threshold (`G7`).
- `plugins/env/promote` (`F12` `promotes_from` + env-scoped approver RBAC), `plugins/monorepo/scanner` (`F11` nested `faktri.yml` & path filters), and `plugins/reminder/digest` (`F14`).
- `plugins/doctor/core` (`F15` parallel Cordis `doctor/check` fan-out across plugins + `--fix` orphaned worktree cleanup) and `plugins/platform/os` (`F17` Unix & Windows Named Pipe/DPAPI/AppContainer parity).
- `plugins/backup/aesgcm`: admin-only Argon2id + AES-256-GCM encrypted backup & audited restore with `--dry-run` role/baseline diffs, `--confirm-state-rollback`, `R16` `epoch` increment, and `S12` `PRAGMA secure_delete = ON` + `VACUUM` purge (`N20`).
- **Sealed** `plugins/mcp/server`: JSON-RPC 2.0 MCP server hard-capped at `operator` privilege with zero approval/policy/admin tools (`F18`, `N2`).
- `plugins/telemetry/otlp` (`G10`), `plugins/harness/extra` (`custom` with `S14` `plugin_sha256` verification before spawn + `openhands`), `plugins/channel/extra` (Slack/Discord/Telegram + signed inbound webhooks), `plugins/tracker/extra` (Jira/Linear), and `plugins/cli/cmd-ops`.

## [v1.0.0] — 2026-12-29 (Phase 5 — M2 Exit / `v1-core` General Availability)

### Added
- 4 Phase 5 capability seams under `internal/seams/{manager,interview,tracker,discover}` and SQLite migration `0006_managers_tracker.sql`.
- **Sealed** `plugins/manager/taint` (`Prepend: true` on `manager/tool-call`): wraps untrusted payload/log/PR/issue reads in `role: "tool_data"`, sets persistent `chat_threads.tainted = 1` blocking autonomous mutations across turns until `--new` or `--clear-taint` (`N10`, `R9`), and denies `svc_manager:*` approvals, policy edits, shell, and FS access (`N6`).
- `plugins/manager/{factory,bay}`: Factory Manager and Bay Manager plugins enforcing `User ↔ FM ↔ BM` hierarchy with audited `faktri.msg/v1` transcripts (`B4`, `B5`).
- `plugins/interview/starters`: daemon-only `/api/v1/repo/detect` (`N17`) and 3 `v1-core` starter templates (`node-api`, `go-service`, `rust-cli`, `B13`).
- `plugins/harness/acp`: Agent Client Protocol v1 (`type: acp`) JSON-RPC 2.0 harness plugging directly into Phase 3's `harness.registry` with zero edits to `engine/*` (`G13`).
- `plugins/tracker/github`: HMAC-SHA256 verified GitHub Issues webhook intake isolating issue text in `inputs.json` (`S21`) with PR & receipt comment write-back (`G11`).
- `plugins/discover/parsers`: `package.json`, `go.mod`, and `Cargo.toml` dependency discovery proposing `deps[]` without modifying `faktri.yml` (`G12`).
- 3 Phase 5 CLI plugins (`chat`, `bay create --guided`, `discover`), unit tests, and the official **M2 Exit Test** (`tests/acceptance/phase05_m2_exit_test.go`) on `examples/core-only/`.

## [v0.4.0] — 2026-12-29 (Phase 4 — Typed Handoffs, Multi-Bay Pre-Flight, Receipts & Adapters)

### Added
- 8 Phase 4 capability seams under `internal/seams/{handoff,receipt,preflight,watcher,metrics,trace,channel,pause}` and SQLite migration `0005_handoffs_ops.sql`.
- 3 zero-edit contract adapter plugins (`plugins/contract/{protobuf,graphql,tstypes}`) plugging directly into Phase 1's `contract.registry` (`G2`, `AC-4.16`).
- `plugins/handoff/local`: RFC 8785 JCS canonicalization, Ed25519 envelope signing, `S11` pre-emit secret scanning, embedded `handoff-envelope.v1.schema.json` validation, `deps_sync: all` (`F3`), `when` filtering (`F4`), `G5` `migration_brief` delivery to `.faktri/run-context/migration-brief.json`, `N3` `latest_handoffs` guard, `F5` pause queuing + FIFO drain, and `Q3` `handoff_withdrawn` pre-stage cancellation.
- `plugins/receipt/rollup` (`faktri.receipt/v1` schema validation + `G14` release badges), `plugins/preflight/local` (`G3` zero-secret downstream pre-flight, `N12`), `plugins/watcher/registry` (`git`, `github`, `registry` external watchers emitting `tainted: true` envelopes, `G4`), **Sealed** `plugins/pause/scopes` (`N14` admin pause lock), `plugins/metrics/sqlite` (`F13` daily spend & auto-pause), `plugins/trace/local` (`G10` `root_run_id` cascade tree), and `plugins/channel/core` (`cron`, `git` polling obeying `ignore_faktri_commits`, `cli:stdout`, `webhook`).
- 7 Phase 4 CLI plugins (`preflight`, `simulate-handoff`, `pause`/`resume`, `replay`/`handoffs`, `metrics`, `trace`, `badge`), unit tests, and acceptance tests (`tests/acceptance/phase04_test.go`).

## [v0.3.0] — 2026-12-29 (Phase 3 — M1 Exit: Single-Bay Engine, Sandbox, Assembly Lines & Landing)

### Added
- 5 Phase 3 capability seams under `internal/seams/{worktree,sandbox,harness,approval,engine}` plus `run/pre-stage`, `run/post-stage`, and `run/event` Cordis event channels.
- SQLite migration `0004_runs_queue.sql` (`runs`, `run_stages`, `artifacts`, `approvals`).
- `plugins/worktree/git`: real `git worktree` assembly line pool (`line-1..line-N`), branch stacking (`Q1`), base rebase with conflict detection (`Q2`), and provenance trailers (`F1`, `N4`).
- `plugins/sandbox/{container,os}`: universal stage sandbox enforcing digest-pinned images (`R2`, `S14`), per-role `network_by_role` (`R2`), loopback daemon port blocks `7421`/`7422` (`N1`), and zero secrets in `build` stages (`S10`).
- `plugins/harness/{registry,shell,docker,gitland,humangate,claudecode,codex}`: all 6 `v1-core` stage harnesses plus reversible `harness.registry`.
- **Sealed** `plugins/approval/combined`: digest-bound combined `run_review` (`R1`, `S16` 409 Conflict), TTL expiry (`Q3`), and `team` no-self-approval with Git author mapping (`R13`).
- `plugins/engine/{artifacts,repair,runner,queue}`: `F10` SHA-256 artifact integrity, `F2` repair loop (`repair-feedback.json`), `N5` two-tier `immutable_paths`/`protected_paths`, `F21`/`Q1`–`Q4` Assembly Line queue & parallel scheduling, `R10` human PR merge check, exit code `5` budget/timeout cap, and Phase 3 REST endpoints on `ipc.server`.
- 5 Phase 3 CLI plugins (`run`/`release`/`deploy`, `queue`, `status`, `logs`, `approve`/`reject`/`merge-pr`), unit tests, and M1 Exit acceptance test (`tests/acceptance/phase03_test.go`).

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
