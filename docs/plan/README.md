# FaktriOS — Phased Go Implementation Plan

**Language:** Go `1.24` (single static binary, `CGO_ENABLED=0`)  
**Module:** `github.com/pvkarthikk/FaktriOS`  
**Spec Baseline:** [`docs/spec/`](../spec/README.md) (`0.1.0-draft`, commit `3a8346b`)  
**Release Strategy:** Every phase finishes with **testable software**, a passing **acceptance test suite**, a **Git tag (`vX.Y.Z`)**, and automated **cross-platform `dist/` artifacts including Windows `.exe`** published by GitHub Actions.

---

## 1. Goals & Delivery Principles

1. **Testable binary at every phase boundary.** No phase ends with design notes or half-wired stubs. Each tag (`v0.1.0` through `v1.3.0`) produces a working `faktri` CLI (and `faktri-windows-amd64.exe` / `faktri-windows-arm64.exe`, Linux, and macOS binaries) that passes its automated acceptance criteria end-to-end.
2. **Pure-Go cross-compilation.** Prefer pure-Go dependencies (`CGO_ENABLED=0`) so Linux CI and developer machines reliably emit static Windows `.exe` binaries without cross-C toolchains.
3. **`v1-core` before `later`.** Phases 1–5 deliver the entire `v1-core` product (Milestones M1–M2) and reach `v1.0.0`. Phases 6–8 add `later` capabilities (Milestones M3–M4) without destabilizing the core contract.
4. **Offline-first security by construction.** Every security control enters alongside the code it protects — never deferred to a "hardening pass". Negative tests (rejected configs, blocked paths, denied roles, stale digests, tampered audit rows) are mandatory acceptance criteria in every phase.
5. **Automated CI & release discipline.** Every push/PR to `main` runs [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml) on **both** `ubuntu-latest` (unit, `-race`, acceptance tests, cross-builds) and `windows-latest` (unit, acceptance tests, native `.exe` smoke tests) so regressions are caught before tagging. Pushing a `v*` tag triggers [`.github/workflows/release.yml`](../../.github/workflows/release.yml), which builds all 6 binaries in `dist/`, smoke-tests Linux and Windows `.exe`, generates SHA-256 checksums, and publishes the GitHub Release.

---

## 2. Go Architecture & Repository Layout

```text
FaktriOS/
├── go.mod                          # module github.com/pvkarthikk/FaktriOS (go 1.24)
├── go.sum
├── cmd/
│   └── faktri/                     # CLI entrypoint (cobra) & daemon bootstrap
│       └── main.go
├── internal/
│   ├── version/                    # Build-time Version, Commit, BuildDate via -ldflags
│   ├── manifest/                   # faktri.yml loader, Draft 2020-12 validator, S2/S4/S14/S15/Q4/Q5 checks
│   ├── graph/                      # Cross-bay DAG builder, Kahn cycle detection, ASCII/DOT/Mermaid/JSON
│   ├── contract/                   # Contract adapters: openapi (P1), protobuf/graphql/ts-types (P4)
│   ├── impact/                     # PR impact formatter (GitHub PR comment, GitLab MR, JSON, SARIF)
│   ├── store/                      # Pure-Go SQLite (WAL), embedded migrations, retention purge
│   ├── audit/                      # Append-only SHA-256 hash-chained audit_events + Ed25519 checkpoints
│   ├── auth/                       # Principals, bay/env RBAC, solo/team profiles, break-glass recovery
│   ├── keystore/                   # OS keystore wrapper + Windows DPAPI + headless CI fallback
│   ├── policy/                     # [security.ceilings], Safe Defaults, escalation baseline diffing
│   ├── redact/                     # Universal pre-send/pre-log secret redaction
│   ├── api/                        # Local Unix socket (0600) / Windows Named Pipe & HTTP/WS server
│   ├── daemon/                     # Daemon lifecycle, PID/lockfile, graceful shutdown, schedulers
│   ├── engine/                     # Run scheduler, flow DAG, repair loop, artifacts, queue_gate, on_conflict
│   ├── worktree/                   # git-worktree Assembly Lines manager + per-repo Git mutex
│   ├── sandbox/                    # Universal container/os-sandbox runner + network_by_role egress
│   ├── approval/                   # Combined run_review, bound_digest, expires_at, 409 Conflict logic
│   ├── harness/                    # shell, docker, git-land, human-gate, claude-code, codex, acp, custom
│   ├── handoff/                    # JCS (RFC 8785) hash, Ed25519 sign, secret scan, ledger, replay
│   ├── receipt/                    # faktri.receipt/v1 emission & "X of Y green" rollups
│   ├── preflight/                  # Zero-secret downstream pre-flight execution
│   ├── watcher/                    # One-sided adoption watchers (tags, releases, npm/PyPI/crates/Go)
│   ├── metrics/                    # Cost/delivery telemetry & daily budget enforcement
│   ├── trace/                      # Cascade trace tree (P4) & OpenTelemetry OTLP export (P6)
│   ├── channel/                    # cron, gitpoll, stdout, webhook, webhookin, slack, discord, telegram
│   ├── manager/                    # Factory Manager, Bay Manager, faktri.msg/v1 bus, taint lock
│   ├── interview/                  # Guided bay setup interview, starter templates, daemon repo detect
│   ├── tracker/                    # GitHub Issues (P5), Jira & Linear (P6)
│   ├── discover/                   # faktri discover for package.json, go.mod, Cargo.toml
│   ├── rollout/                    # Staged rollout waves & auto-withdraw (P6)
│   ├── env/                        # Environments & promotion gates (P6)
│   ├── reminder/                   # Approval reminders, escalations & daily digest (P6)
│   ├── doctor/                     # Health diagnostics & --fix repairs (P6)
│   ├── backup/                     # AES-256-GCM encrypted backup/restore + epoch bump (P6)
│   ├── mcp/                        # Authenticated operator-capped MCP server (P6)
│   ├── telemetry/                  # OpenTelemetry OTLP exporter (P6)
│   ├── platform/                   # OS-specific socket/Named Pipe, ACL/SID, DPAPI, sandbox helpers
│   ├── federation/                 # Pairing, TLS 1.3/mTLS, version handshake, outbox/inbox, S6–S9
│   ├── attest/                     # in-toto/SLSA DSSE attestation & CloudEvents 1.0 export (P7)
│   ├── ratelimit/                  # API/federation/webhook 429, payload 413, cascade cap (P7)
│   ├── webui/                      # Embedded SPA handler + S18 CSP/CSRF/Origin/TLS middleware (P8)
│   ├── changeset/                  # Linked multi-bay PR change sets (P8)
│   ├── template/                   # 3-axis composable templates, pinned Git packs, 3-way upgrade (P8)
│   ├── memory/                     # 3-tier scoped memory + taint propagation + retention (P8)
│   └── evolve/                     # Daemon-graded evolution proposals, trial overlay, revert (P8)
├── web/                            # Phase 8 React + TypeScript + Vite SPA (go:embed)
├── tests/
│   └── acceptance/                 # End-to-end tests behind //go:build acceptance
├── schemas/                        # Authoritative Draft 2020-12 JSON Schemas + embed.go (P1)
├── examples/                       # core-only (M1/M2 exit), showcase bays, sample envelopes/templates
├── docs/
│   ├── spec/                       # Authoritative specification suite (01–12)
│   └── plan/                       # This phased Go implementation plan
├── .github/workflows/
│   ├── ci.yml                      # PR/main spec check, go vet/test, Linux + Windows cross-build
│   └── release.yml                 # Tag-triggered tests, dist/ (incl. .exe) builds, GitHub Release
└── dist/                           # Build output (gitignored): 6 cross-platform binaries + checksums.txt
```

### Version Injection Convention

`internal/version/version.go` exposes:

```go
package version

var (
    Version   = "dev"
    Commit    = "none"
    BuildDate = "unknown"
)
```

All release and cross-compile builds inject values via:

```bash
-ldflags="-s -w \
  -X github.com/pvkarthikk/FaktriOS/internal/version.Version=${VERSION} \
  -X github.com/pvkarthikk/FaktriOS/internal/version.Commit=${COMMIT} \
  -X github.com/pvkarthikk/FaktriOS/internal/version.BuildDate=${BUILD_DATE}"
```

---

## 3. Core Go Dependencies

| Library | Purpose | Phase | Cross-Compile (`CGO_ENABLED=0`) |
| --- | --- | :---: | --- |
| `github.com/spf13/cobra` | CLI command tree, flags, help, shell completion | P1 | Pure Go |
| `gopkg.in/yaml.v3` | `faktri.yml` parsing with line/column diagnostics | P1 | Pure Go |
| `github.com/santhosh-tekuri/jsonschema/v6` | Offline Draft 2020-12 JSON Schema validation | P1 | Pure Go |
| `github.com/getkin/kin-openapi` | Offline OpenAPI 3.0/3.1 parsing (`IsExternalRefsAllowed: false`) for Phase 1 contract diffing (P2) | P1 | Pure Go |
| `modernc.org/sqlite` | Embedded SQLite (WAL mode, `secure_delete`, migrations) | P2 | Pure Go (no CGO) |
| `github.com/zalando/go-keyring` | OS keystore (Keychain / Secret Service / WinCred) | P2 | Pure Go (plus DPAPI wrapper in P6) |
| `github.com/coder/websocket` | Local event stream, manager chat, and federation WS | P2 | Pure Go |
| `github.com/Microsoft/go-winio` | Windows Named Pipes with user-SID DACL | P2 / P6 | Pure Go (`windows` build tag) |
| `crypto/ed25519`, `crypto/sha256`, `crypto/aes`, `crypto/cipher`, `crypto/tls` | Signing, hash-chaining, AES-256-GCM backups, TLS 1.3/mTLS | P2–P7 | Go stdlib |
| `golang.org/x/crypto/argon2` | Backup passphrase key derivation | P6 | Pure Go |
| `go.opentelemetry.io/otel` | OpenTelemetry OTLP trace export | P6 | Pure Go |
| TypeScript + React + Vite (`web/`) | Embedded Web UI served via `go:embed` | P8 | Static assets baked into Go binary |

---

## 4. Phase Summary

| Phase | Plan Doc | Tag | Spec Milestone | Tier | Key Deliverable | Testable Binary Proof |
| :---: | --- | :---: | :---: | :---: | --- | --- |
| **1** | [Foundation, Validator & CI Mode](phase-01-foundation-ci.md) | `v0.1.0` | M1 Part A | `v1-core` | Manifest validator, DAG graph, OpenAPI adapter, stateless `--ci` mode, `--tier v1-core`, PR impact comment | `faktri validate --tier v1-core`, `check-contracts --ci`, `plan --ci` run daemonless on Linux & Windows `.exe` |
| **2** | [Daemon, Auth, Policy & Audit](phase-02-daemon-auth-audit.md) | `v0.2.0` | M1 Part B | `v1-core` | SQLite WAL store, IPC daemon, RBAC (`solo`/`team`), Safe Defaults gate, `faktri trust`, redactor, hash-chained audit | `admin init`, `login`, `register`, `policy approve`, `trust`, tamper-detected `audit verify` |
| **3** | [Single-Bay Engine & Assembly Lines](phase-03-single-bay-engine.md) | `v0.3.0` | **M1 Exit** | `v1-core` | Flow engine, universal sandbox, `git-worktree` lines, repair loop, combined `run_review`, `git-land`, `Q1–Q4` | Single-bay repo runs `build → verify (repair) → review → land → release` + parallel lines & rebase |
| **4** | [Handoffs, Multi-Bay & Pre-Flight](phase-04-handoffs-multibay.md) | `v0.4.0` | M2 Part A | `v1-core` | Signed handoffs, receipts, `deps_sync`, `when`, pause scopes, pre-flight, watchers, `migration_brief`, 3 more adapters, trace, badge | Multi-bay signed handoff, `"1 of 1 dependents pass/green"`, `simulate-handoff`, `faktri trace` |
| **5** | [Managers, ACP & `v1-core` GA](phase-05-managers-acp-v1core.md) | `v1.0.0` | **M2 Exit** | `v1-core` | Factory & Bay Managers, CLI chat + taint lock, guided interview, ACP harness, GitHub Issues intake, `faktri discover` | Official M2 exit test on [`examples/core-only/`](../../examples/core-only/README.md) passes end-to-end |
| **6** | [Ops, Withdraw, Windows & MCP](phase-06-ops-windows-mcp.md) | `v1.1.0` | M3 Part A | `later` | `withdraw`/`rollback`, staged rollout, environments, reminders/digest, `doctor`, encrypted backup/restore, Windows parity, MCP, OTel, chat channels, Jira/Linear, custom plugins | `withdraw` cancels queued runs, encrypted backup restore bumps epoch, MCP blocks approvals, native Windows suite |
| **7** | [Federation & Standards Provenance](phase-07-federation-provenance.md) | `v1.2.0` | **M3 Exit** | `later` | Pairing, TLS 1.3/mTLS, `S6–S9`, `S19–S20`, version handshake, remote pre-flight, in-toto/SLSA + CloudEvents, external audit anchor | Two paired daemons exchange signed releases/withdrawals/receipts across an outage + attestation verify |
| **8** | [Web UI, Templates & Evolution](phase-08-webui-templates-evolve.md) | `v1.3.0` | **M4 Exit** | `later` | Embedded React Web UI (`S18`), linked change sets (`G6`), composable templates (`F19`), 3-tier memory & daemon-graded evolution (`F20`) | Full 11-view Web UI from single binary, linked PR merge order, showcase examples pass end-to-end |

---

## 5. Complete Spec Traceability Matrix

Every numbered requirement across [`docs/spec/`](../spec/README.md) maps to an explicit phase and acceptance suite.

### 5.1 Base Product Capabilities (`B1–B14`)

| ID | Capability | Tier | Phase |
| --- | --- | :---: | :---: |
| `B1` | Bay manifest, `faktri validate`, `register`, `trust` | `v1-core` | P1 (`validate`), P2 (`register`, `trust`) |
| `B2` | Single-bay run engine (flow DAG, stage roles, retries, budgets, logs) | `v1-core` | P3 |
| `B3` | Typed handoffs (envelope, ledger, `deps`, replay, local signing) | `v1-core` | P4 |
| `B4` | Bay Manager runtime (status, `faktri chat`, interview) | `v1-core` | P5 |
| `B5` | Factory Manager runtime (bay interview, wiring, CLI chat) | `v1-core` | P5 |
| `B6` | Web UI and manager chat workspace | `later` | P8 |
| `B7` | Harnesses: `shell`, `docker`, `git-land`, `human-gate`, `claude-code`, `codex` | `v1-core` | P3 |
| `B8` | Harnesses: `openhands` and `custom` stdio plugin protocol | `later` | P6 |
| `B9` | Triggers: `cli`, `cron`, `git` via local polling | `v1-core` | P3 (`cli`), P4 (`cron`, `git`) |
| `B10` | Triggers: signed git/generic webhooks, Slack/Discord/Telegram | `later` | P6 |
| `B11` | Notifications: `cli:stdout` and generic webhook | `v1-core` | P4 (Slack/Discord/Telegram in P6) |
| `B12` | Federation: pairing, remote handoffs, remote chat and config | `later` | P7 |
| `B13` | Guided bay setup interview with three starter templates | `v1-core` | P5 |
| `B14` | SQLite state store, migrations, hash-chained audit | `v1-core` | P2 |

### 5.2 Security Controls (`S1–S21`)

| ID | Control | Tier | Phase |
| --- | --- | :---: | :---: |
| `S1` | Auth, RBAC & `solo`/`team` profiles | `v1-core` | P2 |
| `S2` | Outside data is never code (no `${inputs.*}` + `inputs.json`) | `v1-core` | P1 (static), P3 (runtime) |
| `S3` | Universal stage sandbox + role egress | `v1-core` | P3 |
| `S4` | Trusted verify & two-tier protected files | `v1-core` | P1 (static), P3 (runtime) |
| `S5` | Ceilings, Safe Defaults & admin escalation | `v1-core` | P2 |
| `S6` | Federation key lifecycle & rotation | `later` | P7 (local keystore in P2) |
| `S7` | Sender, target, expiry & sequence ordering | `later` | P7 |
| `S8` | Remote text has no authority | `later` | P7 |
| `S9` | Remote config allowlist | `later` | P7 |
| `S10` | No secrets for agents by default | `v1-core` | P3 |
| `S11` | Provider allowlist & universal redaction | `v1-core` | P2 |
| `S12` | Retention purge, file ACLs & encrypted backups | `later` | P2 (`0700`/`0600`), P6 (purge/backup) |
| `S13` | Trusted manifest & fork PR isolation | `v1-core` | P2 |
| `S14` | Pinned plugins & digest-pinned images | `v1-core` | P1 (validation), P6 (`plugin_sha256` exec) |
| `S15` | Path containment & offline schemas | `v1-core` | P1 |
| `S16` | Bound approvals & combined `run_review` | `v1-core` | P3 |
| `S17` | Tamper-evident hash-chained audit log | `v1-core` | P2 (external anchor in P7) |
| `S18` | Safe UI content & TLS beyond loopback | `later` | P8 |
| `S19` | Full rate limits, cascade cap & manager budgets | `later` | P3 (basic caps), P7 (full `429`/`413`) |
| `S20` | Full multi-factory threat table | `later` | P7 |
| `S21` | Integration boundaries (`G6–G14`) | `v1-core` | P5 (`G8/G11/G12/G13/G14`), P6–P8 (`G6/G7/G9/G10`) |

### 5.3 Features (`F1–F21`)

| ID | Feature | Tier | Phase |
| --- | --- | :---: | :---: |
| `F1` | Landing (`git-land`, PR, `wait_for_merge`) | `v1-core` | P3 |
| `F2` | Bounded `verify → build` repair loop | `v1-core` | P3 |
| `F3` | Multi-upstream sync (`deps_sync: any/all`) | `v1-core` | P4 |
| `F4` | Conditions (`when` on deps & stages) | `v1-core` | P4 |
| `F5` | Pause scopes (`factory` / `bay` / `link`) | `v1-core` | P4 |
| `F6` | Result receipts (`"X of Y green"`) | `v1-core` | P4 |
| `F7` | Withdraw a release (`withdraw` + `rollback`) | `later` | P6 |
| `F8` | Cascade preview (`faktri plan`) | `v1-core` | P1 (`--ci`), P4 (daemon) |
| `F9` | Simulated handoff (`simulate-handoff`) | `v1-core` | P4 |
| `F10` | Stage outputs & artifacts (`produces`/`consumes`) | `v1-core` | P3 |
| `F11` | Monorepo auto-discovery & path filters | `later` | P6 |
| `F12` | Environments & promotion (`staging` → `prod`) | `later` | P6 |
| `F13` | Cost & delivery metrics & daily budgets | `v1-core` | P4 |
| `F14` | Approval reminders, escalations & daily digest | `later` | P6 |
| `F15` | `faktri doctor` & encrypted backup/restore | `later` | P6 |
| `F16` | Federation version handshake | `later` | P7 |
| `F17` | Windows parity (Named Pipe, DPAPI, AppContainer) | `later` | P6 (`.exe` builds from P1) |
| `F18` | MCP server (`faktri mcp serve`, `operator` cap) | `later` | P6 |
| `F19` | Guided onboarding & composable template catalog | `later` | P8 (3 starter templates in P5) |
| `F20` | Memory & daemon-graded self-evolution | `later` | P8 |
| `F21` | Bay task queue & parallel Assembly Lines | `v1-core` | P3 |

### 5.4 Differentiators (`G1–G14`)

| ID | Differentiator | Tier | Phase |
| --- | --- | :---: | :---: |
| `G1` | CI-only mode (`validate`/`check-contracts`/`plan --ci`) | `v1-core` | P1 |
| `G2` | Contract adapters (`openapi`, `protobuf`, `graphql`, `ts-types`) | `v1-core` | P1 (`openapi`), P4 (other 3) |
| `G3` | Downstream pre-flight (`faktri preflight`) | `v1-core` | P4 (local), P7 (remote) |
| `G4` | One-sided adoption (`deps[].external` watchers) | `v1-core` | P4 |
| `G5` | Structured Migration Brief (`migration_brief`) | `v1-core` | P4 |
| `G6` | Linked change sets | `later` | P8 |
| `G7` | Staged rollout with auto-withdraw | `later` | P6 |
| `G8` | Impact comment on provider PR | `v1-core` | P1 (comment), P4 (check run) |
| `G9` | in-toto/SLSA attestation & CloudEvents export | `later` | P7 |
| `G10` | OpenTelemetry trace per cascade | `later` | P4 (local trace), P6 (OTLP export) |
| `G11` | Tracker intake & write-back | `v1-core` | P5 (GitHub), P6 (Jira/Linear) |
| `G12` | Dependency discovery (`faktri discover`) | `v1-core` | P5 |
| `G13` | Any-agent harness via ACP | `v1-core` | P5 |
| `G14` | Release status badge | `v1-core` | P4 |

### 5.5 Hardening, Review & Queue Fixes (`N1–N21`, `R1–R16`, `Q1–Q5`)

| IDs | Summary | Phase(s) |
| --- | --- | --- |
| `N1` | Universal sandbox on all workspace stages, block `7421`/`7422` | P3 |
| `N2` | MCP capped at `operator`, no `approve_gate` | P6 |
| `N3` | Only approved, non-withdrawn handoffs enter `latest_handoffs` | P4 |
| `N4` | `wait_for_merge` + `ignore_faktri_commits` loop guard | P3 |
| `N5` | Two-tier `immutable_paths` vs approval-gated `protected_paths` | P1 (static), P3 (runtime) |
| `N6` | Named service identities (`svc_manager:*`, cron/git/handoff) | P2 (model), P5 (managers) |
| `N7` | Bay/env-scoped roles & no self-approval in `team` profile | P2 |
| `N8` | Safe Defaults registration gate (incl. re-registration tombstone) | P2 |
| `N9` | Complete escalation diff list (`redact_secrets`, hosts, secrets, image/plugin, triggers) | P2 |
| `N10` | Untrusted text wrapped in `role: "tool_data"` + taint mutation lock | P5 |
| `N11` | Per-event dep schema/map/mode + `withdraw` origin check | P4 (per-event), P6 (`withdraw`) |
| `N12` | Simulations stop before `land`/`release`/`deploy`/`rollback`, zero secrets | P4 |
| `N13` | Skipped-stage propagation semantics for `when` & rollback path | P4 (propagation), P6 (rollback) |
| `N14` | Admin pause lock & running/trigger pause semantics | P4 |
| `N15` | Admin-pinned Git template packs (commit + SHA-256) + update diff | P8 |
| `N16` | No blind `allowed_hosts` set union (`protected_paths` only) | P2 (ceilings), P8 (templates) |
| `N17` | Daemon-only repo detection (managers have no FS access) | P5 |
| `N18` | Curated ~8 template combos with validity rules | P8 |
| `N19` | Template version 3-way diff & upgrade path | P8 |
| `N20` | Mandatory encrypted admin-only backup & audited restore | P6 |
| `N21` | OS-keystore bot landing token (`credential_ref`) | P2 (store), P3 (`git-land`) |
| `R1` | `solo`/`team` profiles + single combined `run_review` | P2 (profiles), P3 (`run_review`) |
| `R2` | Pinned container `sandbox.image` + `network_by_role` | P1 (schema), P3 (runtime) |
| `R3` | Daemon-computed evolution confidence/verdict/`requires_admin` | P8 |
| `R4` | Evolution local trial overlay → `git-land` PR + `faktri trust` | P8 |
| `R5` | `v1-core` vs `later` scope tier matrix (enforced by `--tier v1-core`) | P1 |
| `R6` | Memory taint propagation (`episode → fact → playbook`) | P8 |
| `R7` | Memory in purge scopes, bounded pin (365d), sharing off by default | P8 |
| `R8` | Evolution off by default + factory-wide open proposal cap | P8 |
| `R9` | Conversation-level taint lock until `--new`/`--clear-taint` | P5 |
| `R10` | Verified human-approved PR merge (never bot/auto-merge) | P3 |
| `R11` | `merge_timeout` limit on `wait_for_merge` | P3 |
| `R12` | Remote peers may only disable triggers (`enabled: false`) | P7 |
| `R13` | Map git push author to person for no-self-approval | P2 (mapping), P3 (check) |
| `R14` | Offline break-glass `admin recover` key | P2 |
| `R15` | External audit checkpoint anchor export & verify | P7 |
| `R16` | Sequence `epoch` bump on `backup restore` | P6 (bump), P7 (lex compare) |
| `Q1` | Serial `queue_gate` (`wait-merge` \| `stack`, `max_stack_depth`) | P3 |
| `Q2` | Parallel `on_conflict` (`rebase` \| `requeue` \| `fail`, `max_conflict_retries`) | P3 |
| `Q3` | Start-time authority re-check & withdraw cancels queued runs | P3 (role/expiry), P4/P6 (withdraw) |
| `Q4` | Remove `policy.max_concurrent_runs`; `min(max_lines, ceiling)` | P1 (reject), P3 (enforce) |
| `Q5` | Base product tier matrix + `examples/core-only/` exit test | P1 (`--tier`), P5 (M2 exit test) |

---

## 6. Standard Phase Completion & Release Protocol

Repeat this exact checklist at the end of every phase (`P1` → `P8`):

1. **Unit & race tests green:**
   ```bash
   go vet ./...
   go test -v -race -count=1 ./...
   ```
2. **Acceptance tests green:**
   ```bash
   go test -v -tags=acceptance -count=1 ./tests/acceptance/...
   ```
3. **Cross-platform `dist/` build verified locally (including Windows `.exe`):**
   ```bash
   mkdir -p dist
   CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -o dist/faktri-linux-amd64 ./cmd/faktri
   CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o dist/faktri-windows-amd64.exe ./cmd/faktri
   file dist/faktri-windows-amd64.exe
   ```
4. **Update `CHANGELOG.md`** (created in Phase 1) and verify all phase acceptance criteria checkboxes (`AC-X.Y`) are met.
5. **Tag and push to trigger automated GitHub Actions test, `dist/` build, and Release:**
   ```bash
   git tag -a vX.Y.Z -m "Phase N: <title>"
   git push origin main --tags
   ```
6. **Confirm GitHub Release assets:** Wait for [`.github/workflows/release.yml`](../../.github/workflows/release.yml) to pass all 4 jobs (`test-linux`, `test-windows`, `build-dist`, `release`) and verify the release page attaches:
   - `faktri-windows-amd64.exe`
   - `faktri-windows-arm64.exe`
   - `faktri-linux-amd64`
   - `faktri-linux-arm64`
   - `faktri-darwin-amd64`
   - `faktri-darwin-arm64`
   - `checksums.txt`
