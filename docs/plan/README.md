# FaktriOS — Phased Go Implementation Plan (Cordis Plugin Architecture)

**Language:** Go `1.24` (single static binary, `CGO_ENABLED=0`)  
**Module:** `github.com/pvkarthikk/FaktriOS`  
**Architecture:** **Cordis "Everything is a Plugin" Kernel** (Go adaptation inspired by **Cordis** and **[DeepSeek Harness (`dsh`)](https://github.com/deepseek-ai/deepseek-harness)**)  
**Spec Baseline:** [`docs/spec/`](../spec/README.md) (`0.1.0-draft`, commit `3a8346b`)  
**Release Strategy:** Every phase finishes with **testable software**, a passing **acceptance test suite**, a **Git tag (`vX.Y.Z`)**, and automated **cross-platform `dist/` artifacts including Windows `.exe`** published by GitHub Actions.

---

## 1. Goals & Cordis Plugin Architecture

1. **Everything is a Plugin.** Only `internal/cordis` — a tiny, domain-free runtime kernel — is fixed core. Every FaktriOS capability (schema validation, manifest loading, security rules, DAG graph, contract adapters, impact formatters, CLI commands, SQLite store, audit log, auth/RBAC, sandboxes, harnesses, handoffs, managers, channels, MCP, federation, Web UI, templates, memory, evolution) is a composable **Plugin** mounted via **Profiles**.
2. **Five Cordis Ideas in Go** (adapted directly from the Cordis primer in DeepSeek Harness):
   - **Plugins provide capabilities:** Every module implements `cordis.Plugin` (`Name()`, `Inject()`, `Apply(ctx, cfg)`) or wraps a function via `cordis.FuncPlugin`, mounting into its own `Scope`.
   - **Services live in Context:** Plugins register named services (`ctx.Provide(key, impl)`) and discover them through `cordis.Use[T](ctx, key)` instead of importing concrete implementations. `ctx.Isolate(keys...)` creates isolated realms so one bay or session can swap a provider (e.g., sandbox or LLM) without affecting siblings.
   - **Spatial composability via declarative `Inject`:** A plugin lists `Require` and `Optional` service keys. If a required service is missing, the plugin waits in `pending`; if its provider unloads, it automatically suspends (unwinding effects) and reactivates when a replacement provider mounts — eliminating manual boot sequencing.
   - **Five typed event dispatch modes:** Every event declares an immutable `DispatchMode` enforced at runtime:
     - `emit` — synchronous fire-and-forget observation in registration order.
     - `waterfall` — around-middleware `(ctx, payload, next)`; listeners may wrap, transform, or short-circuit; `Prepend: true` places security interceptors first.
     - `bail` — synchronous observation stopping at the first non-nil bail value.
     - `serial` — ordered execution returning an error/value, stopping on error.
     - `parallel` — concurrent fan-out via goroutines (`sync.WaitGroup`) joining errors.
   - **Temporal composability via reversible Effects:** Every registration (service, event listener, CLI command, contract adapter, HTTP route, timer) returns a `Disposer` registered via `ctx.Effect(fn)`. Unloading a plugin, suspending a dependency, or failing `Apply()` unwinds effects in strict **LIFO** order with zero dangling state.
3. **Three-Role Capability Seams (DeepSeek Harness pattern):**
   - **Service Definition (`internal/seams/<domain>`):** Pure Go interfaces, `ServiceKey` constants, DTO structs, and `EventSpec` definitions. Zero concrete implementation imports.
   - **Service Provider Plugin (`plugins/<category>/<name>`):** Swappable implementations registered on a seam key (e.g., `plugins/contract/openapi` registers on `contract.registry`, `plugins/sandbox/container` provides `sandbox.runner`).
   - **Consumer Plugin:** CLI commands, daemon handlers, engine schedulers, and managers depending solely on seam keys via `Inject()`.
4. **Security by Construction (`S5`, `S14`):** Core security interceptors (`rules-security`, `redact/default`, `auth/rbac`, `policy/ceilings`, `manager/taint`, `mcp/server`, `ratelimit/guard`, `webui/spa` CSP/CSRF) implement `SealedPlugin` (`Sealed() == true`) and attach with `Prepend: true` on `waterfall` hooks so profile overlays cannot silently disable or reorder them. External out-of-process plugins remain governed by `plugin_sha256` verification (`S14`).
5. **Testable binary & CI discipline:** Every push/PR to `main` runs [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml) on **both** `ubuntu-latest` (static `CGO_ENABLED=0` unit + acceptance tests, Windows `.exe` cross-build) and `windows-latest` (unit + acceptance tests, native `.exe` smoke test), plus a separate Ubuntu `CGO_ENABLED=1 go test -race` job; a `required` gate job needs every job so regressions are caught before tagging. Pushing a `v*` tag triggers [`.github/workflows/release.yml`](../../.github/workflows/release.yml), which builds all 6 static `CGO_ENABLED=0` binaries in `dist/`, smoke-tests Linux and Windows `.exe`, generates SHA-256 checksums, and publishes the GitHub Release.

---

## 2. Go Architecture & Plugin Repository Layout

```text
FaktriOS/
├── go.mod                          # module github.com/pvkarthikk/FaktriOS (go 1.24)
├── go.sum
├── cmd/
│   └── faktri/
│       └── main.go                 # Thin bootstrap (~35 lines): cordis.New() -> MountProfile -> Execute
├── internal/
│   ├── version/                    # Build-time Version, Commit, BuildDate via -ldflags
│   ├── exitcode/                   # CLI exit codes (0, 1, 2, 3, 4, 5)
│   ├── cordis/                     # Domain-free Go Cordis kernel: Context, Scope, Registry, Events, Isolate, Loader
│   └── seams/                      # Pure Go capability seam definitions (keys, interfaces, DTOs, event specs)
│       ├── cli/                    # cli.commands (P1)
│       ├── schema/                 # schema.registry (P1)
│       ├── manifest/               # manifest.{loader,validator,scaffold} + manifest/validate (P1)
│       ├── graph/                  # graph.service (P1)
│       ├── contract/               # contract.registry (P1)
│       ├── impact/                 # impact.formatter (P1)
│       ├── store/                  # store.db (P2)
│       ├── audit/                  # audit.log + audit/append (P2)
│       ├── redact/                 # redact.scrubber (P2)
│       ├── keystore/               # keystore.store (P2)
│       ├── auth/                   # auth.rbac (P2)
│       ├── policy/                 # policy.gate + policy/evaluate (P2)
│       ├── trust/                  # trust.pin (P2)
│       ├── ipc/                    # ipc.server + api/request (P2)
│       ├── daemon/                 # daemon.lifecycle (P2)
│       ├── worktree/               # worktree.pool (P3)
│       ├── sandbox/                # sandbox.runner (P3)
│       ├── harness/                # harness.registry (P3)
│       ├── approval/               # approval.service (P3)
│       ├── engine/                 # engine.scheduler + run/pre-stage, run/post-stage, run/event (P3)
│       ├── handoff/                # handoff.bus + handoff/emit, handoff/ingest (P4)
│       ├── receipt/                # receipt.ledger (P4)
│       ├── preflight/              # preflight.runner (P4)
│       ├── watcher/                # watcher.registry (P4)
│       ├── metrics/                # metrics.collector (P4)
│       ├── trace/                  # trace.recorder (P4)
│       ├── channel/                # channel.registry (P4)
│       ├── pause/                  # pause.controller (P4)
│       ├── manager/                # manager.bus, manager.llm + manager/tool-call, manager/msg (P5)
│       ├── interview/              # interview.engine (P5)
│       ├── tracker/                # tracker.registry (P5)
│       ├── discover/               # discover.scanner (P5)
│       ├── withdraw/               # withdraw.service (P6)
│       ├── rollout/                # rollout.engine (P6)
│       ├── env/                    # env.promoter (P6)
│       ├── doctor/                 # doctor.checks + doctor/check (P6)
│       ├── backup/                 # backup.archive (P6)
│       ├── mcp/                    # mcp.server (P6)
│       ├── platform/               # platform.os (P6)
│       ├── federation/             # federation.transport, federation.keys + federation/inbound (P7)
│       ├── ratelimit/              # ratelimit.guard (P7)
│       ├── attest/                 # attest.exporter (P7)
│       ├── webui/                  # webui.host + webui/panel (P8)
│       ├── changeset/              # changeset.coordinator (P8)
│       ├── template/               # template.catalog (P8)
│       ├── memory/                 # memory.store (P8)
│       └── evolve/                 # evolve.engine (P8)
├── plugins/                        # Swappable implementations & consumers (zero cross-plugin concrete imports)
│   ├── core/schemas/               # P1: offline Draft 2020-12 JSON Schema registry (S15)
│   ├── manifest/{loader,validator,rules-security,rules-tier,scaffold}/  # P1
│   ├── graph/core/                 # P1: DAG, Kahn cycle check, renderers, cascade planner
│   ├── contract/{registry,openapi}/ # P1; +{protobuf,graphql,tstypes} in P4
│   ├── impact/formatter/           # P1: text, github-pr-comment, gitlab-mr, json, sarif (T5 counts-only)
│   ├── cli/{root,cmd-version,cmd-plugins,cmd-init,cmd-validate,cmd-graph,cmd-contracts,cmd-plan,cmd-impact}/ # P1+
│   ├── store/sqlite/               # P2
│   ├── audit/{chain,anchor}/       # P2, P7
│   ├── redact/default/             # P2 (Sealed)
│   ├── keystore/os/                # P2 (+DPAPI in P6)
│   ├── auth/rbac/                  # P2 (Sealed)
│   ├── policy/ceilings/            # P2 (Sealed)
│   ├── trust/git/                  # P2
│   ├── api/http/                   # P2
│   ├── daemon/core/                # P2
│   ├── worktree/git/               # P3
│   ├── sandbox/{container,os}/     # P3
│   ├── harness/{shell,docker,gitland,humangate,claudecode,codex,acp,custom,openhands}/ # P3, P5, P6
│   ├── approval/combined/          # P3
│   ├── engine/{queue,runner,repair,artifacts}/ # P3
│   ├── handoff/local/              # P4
│   ├── receipt/rollup/             # P4
│   ├── preflight/local/            # P4
│   ├── watcher/{git,github,registry}/ # P4
│   ├── metrics/sqlite/             # P4
│   ├── trace/local/                # P4
│   ├── channel/{cron,gitpoll,stdout,webhook,webhookin,slack,discord,telegram}/ # P4, P6
│   ├── pause/scopes/               # P4
│   ├── manager/{factory,bay,taint}/ # P5 (taint Sealed)
│   ├── interview/starters/         # P5
│   ├── tracker/{github,jira,linear}/ # P5, P6
│   ├── discover/{npm,gomod,cargo}/ # P5
│   ├── withdraw/core/              # P6
│   ├── rollout/staged/             # P6
│   ├── env/promote/                # P6
│   ├── monorepo/scanner/           # P6
│   ├── reminder/digest/            # P6
│   ├── doctor/core/                # P6
│   ├── backup/aesgcm/              # P6
│   ├── purge/sqlite/               # P6
│   ├── mcp/server/                 # P6 (Sealed)
│   ├── telemetry/otlp/             # P6
│   ├── platform/{unix,windows}/    # P6
│   ├── federation/{pairing,handshake,outbox,config-overlay,chat-relay,preflight}/ # P7
│   ├── keys/ed25519/               # P7
│   ├── ratelimit/guard/            # P7 (Sealed)
│   ├── attest/{intoto,cloudevents}/ # P7
│   ├── webui/spa/                  # P8 (Sealed S18 middleware + go:embed web/dist)
│   ├── changeset/linked/           # P8
│   ├── template/{catalog,gitpack,upgrade}/ # P8
│   ├── memory/{episodic,semantic,procedural,taint}/ # P8
│   └── evolve/{grader,trial,adopt}/ # P8
├── profiles/                       # Composable plugin lists (ci, local-daemon, federated, full)
├── web/                            # Phase 8 React + TypeScript + Vite SPA (go:embed)
├── tests/
│   ├── testdata/openapi/           # base.yaml, additive.yaml, breaking.yaml (P1)
│   └── acceptance/                 # End-to-end tests behind //go:build acceptance
├── schemas/                        # Authoritative Draft 2020-12 JSON Schemas + embed.go
├── examples/                       # core-only (M1/M2 exit), showcase bays, sample envelopes/templates
├── docs/
│   ├── spec/                       # Authoritative specification suite (01–12)
│   └── plan/                       # This Cordis-architected 8-phase Go implementation plan
├── .github/workflows/
│   ├── ci.yml                      # PR/main spec check, Linux + Windows unit/acceptance tests & cross-builds
│   └── release.yml                 # Tag-triggered tests, dist/ (incl. .exe) builds, GitHub Release
└── dist/                           # Build output (gitignored): 6 cross-platform binaries + checksums.txt
```

### Version Injection Convention

`internal/version/version.go` exposes `Version = "dev"`, `Commit = "none"`, `BuildDate = "unknown"`, injected via:

```bash
-ldflags="-s -w \
  -X github.com/pvkarthikk/FaktriOS/internal/version.Version=${VERSION} \
  -X github.com/pvkarthikk/FaktriOS/internal/version.Commit=${COMMIT} \
  -X github.com/pvkarthikk/FaktriOS/internal/version.BuildDate=${BUILD_DATE}"
```

---

## 3. Composable Profiles

| Profile | Extends | Phase | Purpose |
| --- | --- | :---: | --- |
| `ci` | — | P1 | Offline, stateless validation, DAG graph, OpenAPI contract checks, cascade plan, PR impact, plugin inspection. Zero daemon, zero network. |
| `local-daemon` | `ci` | P2–P5 | Persistent SQLite store, IPC daemon, auth/RBAC, policy/trust/audit, single-bay engine & sandboxes, typed handoffs, receipts, pre-flight, watchers, managers, ACP, GitHub tracker, discovery (`v1-core` GA). |
| `federated` | `local-daemon` | P6–P7 | Release withdrawal, staged rollouts, environments, Windows parity, MCP server, OTel, chat/tracker channels, multi-factory TLS 1.3/mTLS federation, `S6–S9`/`S19–S20`, SLSA/CloudEvents export, audit anchors. |
| `full` | `federated` | P8 | Embedded React Web UI (`S18`), linked change sets (`G6`), 8-combo composable template catalog & pinned Git packs (`F19`), 3-tier memory & daemon-graded evolution (`F20`). |

---

## 4. Core Go Dependencies

| Library | Purpose | Phase | Cross-Compile (`CGO_ENABLED=0`) |
| --- | --- | :---: | --- |
| `github.com/spf13/cobra` | CLI command tree, flags, help (mounted by `plugins/cli/*`) | P1 | Pure Go |
| `gopkg.in/yaml.v3` | `yaml.Node` parsing preserving unquoted `on:` keys (`P5`) | P1 | Pure Go |
| `github.com/santhosh-tekuri/jsonschema/v6` | Offline Draft 2020-12 JSON Schema validation | P1 | Pure Go |
| `github.com/getkin/kin-openapi` (`v0.132.0`) | Offline OpenAPI 3.0/3.1 parsing (`IsExternalRefsAllowed: false`, `P2`) | P1 | Pure Go |
| `modernc.org/sqlite` | Embedded SQLite (WAL mode, `secure_delete`, migrations) | P2 | Pure Go (no CGO) |
| `github.com/zalando/go-keyring` | OS keystore (Keychain / Secret Service / WinCred) | P2 | Pure Go (+ DPAPI in P6) |
| `github.com/coder/websocket` | Local event stream, manager chat, and federation WS | P2 | Pure Go |
| `github.com/Microsoft/go-winio` | Windows Named Pipes with user-SID DACL | P2 / P6 | Pure Go (`windows` tag) |
| `crypto/ed25519`, `sha256`, `aes`, `cipher`, `tls` | Signing, hash-chaining, AES-256-GCM backups, TLS 1.3/mTLS | P2–P7 | Go stdlib |
| `golang.org/x/crypto/argon2` | Backup passphrase key derivation | P6 | Pure Go |
| `go.opentelemetry.io/otel` | OpenTelemetry OTLP trace export | P6 | Pure Go |
| TypeScript + React + Vite (`web/`) | Embedded Web UI served via `go:embed` | P8 | Static assets in Go binary |

---

## 5. Phase Summary

> **Tag history note:** `v0.1.0` was the initial non-plugin Phase 1 baseline. Starting at **`v0.1.1`**, the entire repository uses the Go Cordis plugin architecture.

| Phase | Plan Doc | Tag | Milestone / Profile | Tier | Seams & Plugins Added | Testable Binary Proof |
| :---: | --- | :---: | :---: | :---: | --- | --- |
| **1** | [Cordis Kernel & Stateless CI](phase-01-foundation-ci.md) | `v0.1.1` | M1 Part A · `ci` | `v1-core` | Kernel `internal/cordis`; 6 seam packages; 19 plugins (`core/schemas`, `manifest/*`, `graph/core`, `contract/{registry,openapi}`, `impact/formatter`, `cli/*`) | `faktri plugins list --graph`, `validate --tier v1-core`, `check-contracts --ci`, `plan --ci`, `impact --counts-only` |
| **2** | [Daemon, Auth, Policy & Audit](phase-02-daemon-auth-audit.md) | `v0.2.0` | M1 Part B · `local-daemon` | `v1-core` | 9 seams (`store`, `audit`, `redact`, `keystore`, `auth`, `policy`, `trust`, `ipc`, `daemon`); Sealed `redact/default`, `auth/rbac`, `policy/ceilings` | `admin init`, `login`, `register`, `policy approve`, `trust`, tamper-detected `audit verify` |
| **3** | [Single-Bay Engine & Assembly Lines](phase-03-single-bay-engine.md) | `v0.3.0` | **M1 Exit** · `local-daemon` | `v1-core` | 5 seams (`worktree`, `sandbox`, `harness`, `approval`, `engine`); `sandbox/{container,os}`, 6 harness plugins, `approval/combined`, `engine/*` | Single-bay `build → verify (repair) → review → land → release`, parallel lines, rebase, seam swap |
| **4** | [Handoffs, Multi-Bay & Pre-Flight](phase-04-handoffs-multibay.md) | `v0.4.0` | M2 Part A · `local-daemon` | `v1-core` | 8 seams (`handoff`, `receipt`, `preflight`, `watcher`, `metrics`, `trace`, `channel`, `pause`); `contract/{protobuf,graphql,tstypes}` plug in with zero core edits | Signed handoffs, `"1 of 1 dependents pass/green"`, `simulate-handoff`, `faktri trace`, `badge` |
| **5** | [Managers, ACP & `v1-core` GA](phase-05-managers-acp-v1core.md) | `v1.0.0` | **M2 Exit** · `local-daemon` | `v1-core` | 4 seams (`manager`, `interview`, `tracker`, `discover`); Sealed `manager/taint`, `harness/acp`, `tracker/github`, `discover/*` | Official M2 exit test on [`examples/core-only/`](../../examples/core-only/README.md) passes end-to-end |
| **6** | [Ops, Withdraw, Windows & MCP](phase-06-ops-windows-mcp.md) | `v1.1.0` | M3 Part A · `federated` | `later` | 7 seams (`withdraw`, `rollout`, `env`, `doctor`, `backup`, `mcp`, `platform`); Sealed `mcp/server`, parallel `doctor/check`, chat/tracker plugins | `withdraw` cancels queued runs, encrypted backup restore bumps epoch, MCP blocks approvals, Windows suite |
| **7** | [Federation & Standards Provenance](phase-07-federation-provenance.md) | `v1.2.0` | **M3 Exit** · `federated` | `later` | 3 seams (`federation`, `ratelimit`, `attest`); Sealed `ratelimit/guard`, `federation/*`, `keys/ed25519`, `attest/*`, `audit/anchor` | Two paired daemons exchange signed releases/withdrawals/receipts across an outage + attestation verify |
| **8** | [Web UI, Templates & Evolution](phase-08-webui-templates-evolve.md) | `v1.3.0` | **M4 Exit** · `full` | `later` | 5 seams (`webui`, `changeset`, `template`, `memory`, `evolve`); Sealed S18 `webui/spa`, `changeset/linked`, `template/*`, `memory/*`, `evolve/*` | Full Web UI from single binary, linked PR merge order, showcase examples pass end-to-end |

---

## 6. Complete Spec Traceability Matrix

Every numbered requirement across [`docs/spec/`](../spec/README.md) maps to an explicit phase, seam/plugin, and acceptance suite.

### 6.1 Base Product Capabilities (`B1–B14`)

| ID | Capability | Tier | Phase | Primary Plugin(s) |
| --- | --- | :---: | :---: | --- |
| `B1` | Bay manifest, `faktri validate`, `register`, `trust` | `v1-core` | P1, P2 | `manifest/*`, `trust/git`, `cli/cmd-validate` |
| `B2` | Single-bay run engine (flow DAG, stage roles, retries, budgets, logs) | `v1-core` | P3 | `engine/*` |
| `B3` | Typed handoffs (envelope, ledger, `deps`, replay, local signing) | `v1-core` | P4 | `handoff/local` |
| `B4` | Bay Manager runtime (status, `faktri chat`, interview) | `v1-core` | P5 | `manager/bay` |
| `B5` | Factory Manager runtime (bay interview, wiring, CLI chat) | `v1-core` | P5 | `manager/factory` |
| `B6` | Web UI and manager chat workspace | `later` | P8 | `webui/spa` |
| `B7` | Harnesses: `shell`, `docker`, `git-land`, `human-gate`, `claude-code`, `codex` | `v1-core` | P3 | `harness/{shell,docker,gitland,humangate,claudecode,codex}` |
| `B8` | Harnesses: `openhands` and `custom` stdio plugin protocol | `later` | P6 | `harness/{openhands,custom}` |
| `B9` | Triggers: `cli`, `cron`, `git` via local polling | `v1-core` | P3, P4 | `channel/{cron,gitpoll}` |
| `B10` | Triggers: signed git/generic webhooks, Slack/Discord/Telegram | `later` | P6 | `channel/{webhookin,slack,discord,telegram}` |
| `B11` | Notifications: `cli:stdout` and generic webhook | `v1-core` | P4 (chat P6) | `channel/{stdout,webhook}` |
| `B12` | Federation: pairing, remote handoffs, remote chat and config | `later` | P7 | `federation/*` |
| `B13` | Guided bay setup interview with three starter templates | `v1-core` | P5 | `interview/starters` |
| `B14` | SQLite state store, migrations, hash-chained audit | `v1-core` | P2 | `store/sqlite`, `audit/chain` |

### 6.2 Security Controls (`S1–S21`)

| ID | Control | Tier | Phase | Enforcement Plugin / Hook |
| --- | --- | :---: | :---: | --- |
| `S1` | Auth, RBAC & `solo`/`team` profiles | `v1-core` | P2 | `auth/rbac` (Sealed, `Prepend`) |
| `S2` | Outside data is never code (no `${inputs.*}` + `inputs.json`) | `v1-core` | P1, P3 | `manifest/rules-security` (Sealed), `sandbox/*` |
| `S3` | Universal stage sandbox + role egress | `v1-core` | P3 | `sandbox/{container,os}` |
| `S4` | Trusted verify & two-tier protected files | `v1-core` | P1, P3 | `manifest/rules-security` (Sealed), `engine/runner` |
| `S5` | Ceilings, Safe Defaults & admin escalation | `v1-core` | P2 | `policy/ceilings` (Sealed) |
| `S6` | Federation key lifecycle & rotation | `later` | P7 (P2 store) | `keys/ed25519`, `keystore/os` |
| `S7` | Sender, target, expiry & sequence ordering | `later` | P7 | `federation/handshake` (`federation/inbound`) |
| `S8` | Remote text has no authority | `later` | P7 | `federation/chat-relay`, `manager/taint` |
| `S9` | Remote config allowlist | `later` | P7 | `federation/config-overlay` |
| `S10` | No secrets for agents by default | `v1-core` | P3 | `sandbox/*`, `engine/runner` |
| `S11` | Provider allowlist & universal redaction | `v1-core` | P2 | `redact/default` (Sealed, `Prepend`) |
| `S12` | Retention purge, file ACLs & encrypted backups | `later` | P2, P6 | `store/sqlite`, `purge/sqlite`, `backup/aesgcm` |
| `S13` | Trusted manifest & fork PR isolation | `v1-core` | P2 | `trust/git` |
| `S14` | Pinned plugins & digest-pinned images | `v1-core` | P1, P6 | `manifest/rules-security` (Sealed), `harness/custom` |
| `S15` | Path containment & offline schemas | `v1-core` | P1 | `core/schemas`, `manifest/rules-security`, `contract/openapi` |
| `S16` | Bound approvals & combined `run_review` | `v1-core` | P3 | `approval/combined` |
| `S17` | Tamper-evident hash-chained audit log | `v1-core` | P2 (P7 anchor) | `audit/{chain,anchor}` |
| `S18` | Safe UI content & TLS beyond loopback | `later` | P8 | `webui/spa` (Sealed) |
| `S19` | Full rate limits, cascade cap & manager budgets | `later` | P3, P7 | `engine/queue`, `ratelimit/guard` (Sealed) |
| `S20` | Full multi-factory threat table | `later` | P7 | Acceptance threat matrix |
| `S21` | Integration boundaries (`G6–G14`) | `v1-core` | P5–P8 | `tracker/*`, `harness/acp`, `discover/*`, `changeset/*` |

### 6.3 Features (`F1–F21`)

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
| `F19` | Guided onboarding & composable template catalog | `later` | P8 (3 starters in P5) |
| `F20` | Memory & daemon-graded self-evolution | `later` | P8 |
| `F21` | Bay task queue & parallel Assembly Lines | `v1-core` | P3 |

### 6.4 Differentiators (`G1–G14`)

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

### 6.5 Hardening, Review, Queue & Phase 1 Fixes (`N1–N21`, `R1–R16`, `Q1–Q5`, `P1–P5`, `T2`, `T5`)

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
| `N9` | Complete escalation diff list | P2 |
| `N10` | Untrusted text wrapped in `role: "tool_data"` + taint mutation lock | P5 |
| `N11` | Per-event dep schema/map/mode + `withdraw` origin check | P4, P6 |
| `N12` | Simulations stop before `land`/`release`/`deploy`/`rollback`, zero secrets | P4 |
| `N13` | Skipped-stage propagation semantics for `when` & rollback path | P4, P6 |
| `N14` | Admin pause lock & running/trigger pause semantics | P4 |
| `N15` | Admin-pinned Git template packs (commit + SHA-256) + update diff | P8 |
| `N16` | No blind `allowed_hosts` set union (`protected_paths` only) | P2, P8 |
| `N17` | Daemon-only repo detection (managers have no FS access) | P5 |
| `N18` | Curated ~8 template combos with validity rules | P8 |
| `N19` | Template version 3-way diff & upgrade path | P8 |
| `N20` | Mandatory encrypted admin-only backup & audited restore | P6 |
| `N21` | OS-keystore bot landing token (`credential_ref`) | P2, P3 |
| `R1` | `solo`/`team` profiles + single combined `run_review` | P2, P3 |
| `R2` | Pinned container `sandbox.image` + `network_by_role` | P1, P3 |
| `R3` | Daemon-computed evolution confidence/verdict/`requires_admin` | P8 |
| `R4` | Evolution local trial overlay → `git-land` PR + `faktri trust` | P8 |
| `R5` | `v1-core` vs `later` scope tier matrix (`--tier v1-core`) | P1 |
| `R6` | Memory taint propagation (`episode → fact → playbook`) | P8 |
| `R7` | Memory in purge scopes, bounded pin (365d), sharing off by default | P8 |
| `R8` | Evolution off by default + factory-wide open proposal cap | P8 |
| `R9` | Conversation-level taint lock until `--new`/`--clear-taint` | P5 |
| `R10` | Verified human-approved PR merge (never bot/auto-merge) | P3 |
| `R11` | `merge_timeout` limit on `wait_for_merge` | P3 |
| `R12` | Remote peers may only disable triggers (`enabled: false`) | P7 |
| `R13` | Map git push author to person for no-self-approval | P2, P3 |
| `R14` | Offline break-glass `admin recover` key | P2 |
| `R15` | External audit checkpoint anchor export & verify | P7 |
| `R16` | Sequence `epoch` bump on `backup restore` | P6, P7 |
| `Q1` | Serial `queue_gate` (`wait-merge` \| `stack`, `max_stack_depth`) | P3 |
| `Q2` | Parallel `on_conflict` (`rebase` \| `requeue` \| `fail`, `max_conflict_retries`) | P3 |
| `Q3` | Start-time authority re-check & withdraw cancels queued runs | P3, P4, P6 |
| `Q4` | Remove `policy.max_concurrent_runs`; `min(max_lines, ceiling)` | P1, P3 |
| `Q5` | Base product tier matrix + `examples/core-only/` exit test | P1, P5 |
| `P1–P5`, `T2`, `T5` | OpenAPI fixtures, `kin-openapi` subset, Windows/acceptance PR CI, multi-repo checkout reminder, `--counts-only`, `on:` key test | P1 |

---

## 7. Standard Phase Completion & Release Protocol

Repeat this exact checklist at the end of every phase:

1. **Vet, unit & race tests green:**
   ```bash
   go vet ./...
   CGO_ENABLED=1 go test -v -race -count=1 ./...
   ```
2. **Acceptance tests green:**
   ```bash
   go test -v -tags=acceptance -count=1 ./tests/acceptance/...
   ```
3. **Cross-platform `dist/` build & plugin registry check:**
   ```bash
   mkdir -p dist
   CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -o dist/faktri-linux-amd64 ./cmd/faktri
   CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o dist/faktri-windows-amd64.exe ./cmd/faktri
   ./dist/faktri-linux-amd64 plugins list --graph
   file dist/faktri-windows-amd64.exe | grep -q "PE32+"
   ```
4. **Update `CHANGELOG.md`** and confirm every `AC-X.Y` checkbox for the phase passes.
5. **Tag and push:**
   ```bash
   git tag -a vX.Y.Z -m "Phase N: <title>"
   git push origin main --tags
   ```
6. **Verify GitHub Actions:** Confirm `CI` (`ubuntu-latest` + `windows-latest`) and `Test, Build Dist & Release` publish all 6 binaries (`faktri-windows-amd64.exe`, `faktri-windows-arm64.exe`, `faktri-linux-amd64`, `faktri-linux-arm64`, `faktri-darwin-amd64`, `faktri-darwin-arm64`) plus `checksums.txt`.
