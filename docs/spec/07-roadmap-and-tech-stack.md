# 07 — Roadmap & Tech Stack ADR

## 1. Architecture Decision Record (ADR-001): Core Implementation Stack

### Decision
Build **FaktriOS** as:
- **Core CLI, Daemon, Federation Engine & Ledger:** **Go** (single static cross-platform binary)
- **Database:** Embedded **SQLite** (WAL mode, pure-Go driver such as `modernc.org/sqlite` or `mattn/go-sqlite3`)
- **JSON Schema Validation:** Draft 2020-12 Go validator (`santhosh-tekuri/jsonschema/v6`) with RFC 8785 JSON canonicalization
- **Crypto & Federation:** Go standard library `crypto/ed25519`, `crypto/tls` (TLS 1.3 + mTLS), `net/http`, WebSocket
- **Phase 4 (M4) Local Web UI:** **TypeScript + React (Vite)** built into static assets and embedded directly into the Go binary via `go:embed`

### Why Go + Embedded React/TS?

| Criterion | Go + Embedded React/TS *(Chosen)* | TypeScript / Node.js *(Alternative)* |
| --- | --- | --- |
| **Distribution for a local OS/daemon** | Single static binary (`faktri`) for Linux, macOS, and Windows (F17) — zero runtime version issues, native Named Pipe/Unix socket support. | Requires Node.js runtime + `node_modules` management on every remote factory host. |
| **Concurrency & process supervision** | First-class goroutines/channels for managing parallel harness subprocesses, worktrees, cron, timeouts, and WebSocket streams. | Single-threaded event loop; subprocess/worker supervision and stream backpressure take more care. |
| **Federation & security** | Mature stdlib `crypto/tls`, `crypto/ed25519`, mTLS, and low memory footprint (~15–30 MB idle daemon). | Higher idle RAM footprint; native TLS/mTLS tooling is workable but heavier. |
| **Web UI DX** | Full React/TypeScript ecosystem for rich DAG graphs (e.g., React Flow) and live log viewers, served with zero extra process via `go:embed`. | Shares one language with backend, simplifying early full-stack prototyping. |
| **Plugin ecosystem** | External harnesses/channels can still be written in **any language** (TS, Python, Bash, Go) via stdio JSON-RPC. | Native TS plugin imports are convenient, though process isolation is weaker. |

*Revisit trigger:* If the team later decides to prioritize sharing validation code directly inside an npm-distributed SDK or prefers pure TypeScript contributors, the `schemas/*.json` files remain 100% language-agnostic so the spec is never locked to Go.

---

## 2. Proposed Repository Layout

```text
FaktriOS/
├── cmd/
│   └── faktri/                  # CLI entrypoint & daemon bootstrap
├── internal/
│   ├── manifest/                # faktri.yml loader, JSON Schema validator, expression evaluator
│   ├── template/                # Composable template resolver (bay > factory > builtin) & interview engine (F19)
│   ├── graph/                   # Cross-bay DAG builder, Kahn cycle check, cascade preview, contract checker
│   ├── engine/                  # Run scheduler, stage executor, artifacts, environments, worktrees, budgets
│   ├── manager/                 # Factory Manager, Bay Manager runtimes, faktri.msg/v1 bus, chat threads, digest
│   ├── memory/                  # Scoped 3-tier memory (episodic, semantic, procedural) & secret scrubbing (F20)
│   ├── evolve/                  # Threshold-gated evolution proposals, trial evaluator, regression revert (F20)
│   ├── harness/                 # Built-in adapters (shell, docker, git-land, claude-code, codex, human-gate) + JSON-RPC host
│   ├── channel/                 # Trigger & notification adapters (git, webhook, cron, slack, discord, telegram)
│   ├── handoff/                 # Envelope & receipt sealing, withdraw, simulate, JCS hash, Ed25519, secret scanner
│   ├── metrics/                 # Cost/delivery telemetry, daily budgets, reminders & escalation scheduler (F13, F14)
│   ├── mcp/                     # Authenticated MCP server exposing tools & resources (F18)
│   ├── audit/                   # Append-only hash-chained audit log & signed checkpoints (S17)
│   ├── store/                   # SQLite migrations, backup/restore, retention purge, doctor checks (F15, S12)
│   ├── federation/              # Pairing, version handshake (F16), key lifecycle (S6), HTTPS REST/WS, outbox/inbox worker
│   └── api/                     # Local Unix-socket / Windows Named Pipe & loopback/TLS HTTP/WS server (S18)
├── web/                         # Phase 4 (M4) React + TypeScript + Vite SPA (embedded via go:embed)
├── schemas/                     # Authoritative Draft 2020-12 JSON Schemas
├── examples/                    # Reference multi-bay manifests, handoff/receipt, template & proposal samples
└── docs/spec/                   # This specification suite
```

---

## 3. Security & Governance Threat Model

See [09 — Security & Governance](09-security-and-governance.md) for the authoritative contract covering **S1–S21**:

| Threat | Mitigation |
| --- | --- |
| **Compromised peer factory (S6–S9, N3, N11)** | Immediate key/token revocation in OS keystore (S6); `source.factory_id`/`key_id` binding, signed `target`, `expires_at`, monotonic `source.sequence` -> `stale_ignored` (S7); `chat` scope required and `remote_untrusted` text cannot mutate without human confirmation (S8); strict remote config allowlist (S9); only approved, non-withdrawn handoffs enter `latest_handoffs` (N3); per-event schemas + `withdraw` origin check (N11). |
| **Prompt injection via Manager chat, logs, or handoffs (S2, N10, N17)** | Untrusted payloads, logs, PR text, tainted memory, and remote messages wrapped in `role: "tool_data"` with a **taint-gated mutation lock** disabling auto-mutations even in `autonomous` mode (N10); `svc_manager:*` zero shell/FS (N6); daemon-only repo detection (N17). |
| **Malicious manifest or PR / fork PR (S4, S5, S10, S13, S15, N1, N4, N5, N8, N9, N21)** | Two-tier `immutable_paths` vs. approval-gated `protected_paths` & `allow_failure: false` (S4, N5); Safe Defaults registration gate (N8) & complete escalation list (N9); no agent secrets & secrets wait for human review (S10, N1); `bay.repo.trusted_branch`, `faktri trust`, zero-secret fork PR isolation (S13); path containment & offline schemas (S15); `wait_for_merge` + `ignore_faktri_commits` (N4); OS-keystore bot landing token (N21). |
| **Local program or malicious browser tab (S1, S6, S12, S18, N1, N2, N20)** | Mandatory auth/RBAC/CSRF on Unix socket/Named Pipe & Web UI (S1); universal sandbox on ALL workspace-executing stages blocking `7421` & MCP `7422` (S3, N1, N2); OS keystore (S6); `0700`/`0600`, Windows user-SID DACL, mandatory encrypted admin-only backups + rollback diff (S12, N20); HTML sanitization, strict CSP, daemon-only Action Cards, `Host`/`Origin` anti-DNS-rebinding, and TLS 1.3 beyond loopback (S18). |
| **Compromised plugin, template pack, or model provider (S3, S10, S11, S14, N1, N15, N16)** | Universal `container`/`os-sandbox` isolation & allowlisted egress (S3, N1); brokered API keys / no agent secrets (S10); `policy.allowed_model_providers` & universal pre-send redaction (S11); `plugin_sha256`, `@sha256:` image digests, `admin`-pinned Git template packs (N15), `allowed_harness_types` (S14); no blind `allowed_hosts` set union (N16). |
| **Unauthorized approver / approval swap / self-approval (S1, S16, S17, N2, N3, N6, N7, N14)** | MCP capped at `operator` & `approve_gate` removed (human CLI/UI/chat required, N2); fixed-scope service identities cannot approve (N6); bay/env-scoped roles + no self-approval (N7); admin pause lock (N14); frozen `bound_digest` + `expires_at` + `supersede`/`409 Conflict` (`protected_path_change`, S16); hash-chained `audit_events` + Ed25519 checkpoints (S17); approved-only `latest_handoffs` (N3). |
| **Overload / runaway DoS & cost exhaustion (S12, S19, N4, N12, F5, F13)** | Retention & secure purge (S12); API/federation/webhook rate limits (`429`), payload/log/artifact/chat size caps (`413`), `max_cascade_depth`, and Manager token/USD budgets (S19); `ignore_faktri_commits` stops self-trigger loops (N4); simulations stop before `land`/`release`/`deploy`/`rollback` with zero secrets (N12); pause scopes (F5, N14) and bay/stage daily spend caps (F13). |
| **Shell/prompt injection or silent contract break (S2)** | Hard ban on `${inputs.*}`/`${deps.*}`/`${trigger.*}` in `command`/`prompt` with read-only `.faktri/run-context/inputs.json` (S2); `faktri check-contracts` catches incompatible schema changes before release. |

---

## 4. Scope Tier Matrix (`v1-core` vs. `later`, R5)

Before adding more controls or features, every existing security control (`S1–S21`) and feature (`F1–F21`) is classified into **`v1-core`** (required for the lean single-bay runner M1 and local multi-bay M2) or **`later`** (deferred to M3/M4 so M1 ships cleanly and rapidly).

### 4.1 Security Controls (`S1–S21`)

| ID | Control | Tier | Milestone / Scope Note |
| --- | --- | :---: | --- |
| `S1` | Auth, RBAC & `solo`/`team` profiles (R1) | `v1-core` | M1 (local auth, `solo` default allows self-approval, `team` two-person rule) |
| `S2` | Outside data is never code (no `${inputs.*}`) | `v1-core` | M1 (static prompts/commands + `.faktri/run-context/inputs.json`) |
| `S3` | Universal stage sandbox + role egress (R2) | `v1-core` | M1 (pinned `sandbox.image` + `network_by_role`) |
| `S4` | Trusted verify & two-tier protected files | `v1-core` | M1 (`immutable_paths` vs. `protected_paths`, `allow_failure: false`) |
| `S5` | Ceilings, Safe Defaults & admin escalation | `v1-core` | M1 (local `[security.ceilings]` + `faktri policy approve`) |
| `S10` | No secrets for agents by default | `v1-core` | M1 (deterministic stages only; secrets wait for human review) |
| `S11` | Provider allowlist & universal redaction | `v1-core` | M1 (provider allowlist + redaction before logs/handoffs/prompts) |
| `S13` | Trusted manifest & fork PR isolation | `v1-core` | M1 (`trusted_branch` + `faktri trust` + zero-secret forks) |
| `S14` | Pinned plugins & digest-pinned images | `v1-core` | M1 (`@sha256:` `sandbox.image` & `docker` images, `plugin_sha256`) |
| `S15` | Path containment & offline schemas | `v1-core` | M1 (no `..`/symlink escape, no HTTP `$ref`) |
| `S16` | Bound approvals & combined `run_review` (R1) | `v1-core` | M1 (frozen `bound_digest` + `expires_at` + single combined review) |
| `S17` | Tamper-evident hash-chained audit log | `v1-core` | M1 (append-only `audit_events` + `faktri audit verify`) |
| `S6` | Federation key lifecycle & rotation | `later` | M3 (local OS-keystore login/landing creds remain in M1 via `S1`/`N21`) |
| `S7` | Sender, target, expiry & sequence ordering | `later` | M3 (federation protocol) |
| `S8` | Remote text has no authority | `later` | M3 (federation chat isolation) |
| `S9` | Remote config allowlist | `later` | M3 (federation config overlays) |
| `S12` | Automated retention purge & encrypted backups | `later` | M3 (basic `0700`/`0600` ACLs ship in M1) |
| `S18` | Safe UI content & TLS beyond loopback | `later` | M4 (embedded Web UI) |
| `S19` | Full rate limits, cascade cap & manager budgets | `later` | M3 (basic stage budget & `max_queue_depth` ship in M1) |
| `S20` | Full multi-factory threat table | `later` | M3 (complete federation/UI review) |
| `S21` | Integration boundaries (tracker, ACP, change set, rollout, attestation, telemetry, discovery) | `v1-core` | M2 (tracker/ACP/impact/discover/badge hardening); M3-M4 for later items |

**Summary:** `13` `v1-core` · `8` `later`

### 4.2 Features (`F1–F21`)

| ID | Feature | Tier | Milestone / Scope Note |
| --- | --- | :---: | --- |
| `F1` | Landing (`git-land`, PR, `wait_for_merge`) | `v1-core` | M1 |
| `F2` | Bounded `verify → build` repair loop | `v1-core` | M1 |
| `F10` | Stage outputs & artifacts (`produces`/`consumes`) | `v1-core` | M1 |
| `F21` | Bay task queue & parallel Assembly Lines | `v1-core` | M1 (`queue` default, `--parallel` `git-worktree` lines) |
| `F3` | Multi-upstream sync (`deps_sync: any/all`) | `v1-core` | M2 |
| `F4` | Conditions (`when` on deps & stages) | `v1-core` | M2 |
| `F5` | Pause scopes (`factory` / `bay` / `link`) | `v1-core` | M2 |
| `F6` | Result receipts (`"2 of 3 green"`) | `v1-core` | M2 |
| `F8` | Cascade preview (`faktri plan`) | `v1-core` | M2 |
| `F9` | Simulated handoff (`simulate-handoff`) | `v1-core` | M2 |
| `F13` | Cost & delivery metrics & daily budgets | `v1-core` | M2 |
| `F7` | Withdraw a release (`withdraw` + rollback) | `later` | M3 |
| `F11` | Monorepo auto-discovery & path filters | `later` | M3 |
| `F12` | Environments & promotion (`staging` → `prod`) | `later` | M3 |
| `F14` | Approval reminders, escalations & daily digest | `later` | M3 |
| `F15` | `faktri doctor` & encrypted backup/restore | `later` | M3 |
| `F16` | Federation version handshake | `later` | M3 |
| `F17` | Windows parity (Named Pipe, DPAPI, AppContainer) | `later` | M3 |
| `F18` | MCP server (`faktri mcp serve`, `operator` cap) | `later` | M3 |
| `F19` | Guided onboarding & composable template catalog | `later` | M4 |
| `F20` | Memory & daemon-graded self-evolution (R3, R4) | `later` | M4 |

**Summary:** `11` `v1-core` · `10` `later`

### 4.3 Adoption & Contract Differentiators (`G1–G14`)

| ID | Feature | Tier | Milestone / Scope Note |
| --- | --- | :---: | --- |
| `G1` | CI-only mode (`validate`/`check-contracts`/`plan <bay> --ci`) | `v1-core` | M1 (stateless single binary, GitHub Actions / GitLab CI) |
| `G2` | Contract adapters (`openapi`, `protobuf`, `graphql`, `ts-types`) | `v1-core` | M1 (`openapi`); M2 (`protobuf`, `graphql`, `ts-types`) |
| `G3` | Downstream pre-flight (`faktri preflight`) | `v1-core` | M2 (local dependents); M3 (remote federated pre-flight) |
| `G4` | One-sided adoption (`deps[].external` watchers) | `v1-core` | M2 (tags, GitHub/GitLab releases, npm/PyPI/crates/Go proxy) |
| `G5` | Structured Migration Brief (`migration_brief`) | `v1-core` | M2 (schema diff, before/after examples, untrusted data) |
| `G6` | Linked change sets (linked PRs, dependency-order merge) | `later` | M4 (multi-repo coordination on top of F6/F7) |
| `G7` | Staged rollout with auto-withdraw | `later` | M3 (needs receipts F6 and withdraw F7) |
| `G8` | Impact comment on provider PR | `v1-core` | M1 (`plan <bay> --ci` comment); M2 (check run, optional pre-flight) |
| `G9` | in-toto/SLSA attestation and CloudEvents export | `later` | M3 (needs key lifecycle S6) |
| `G10` | OpenTelemetry trace per cascade | `later` | M3 (local `faktri trace` ships in M2) |
| `G11` | Tracker intake and write-back | `v1-core` | M2 (GitHub Issues); Jira/Linear `later` (M3) |
| `G12` | Dependency discovery (`faktri discover`) | `v1-core` | M2 (`package.json`, `go.mod`, `Cargo.toml`) |
| `G13` | Any-agent harness via ACP | `v1-core` | M2 (protocol v1, conformance against two agents) |
| `G14` | Release status badge | `v1-core` | M2 (receipt-based; private/team visibility) |

**Summary:** `10` `v1-core` · `4` `later`

### 4.4 Base Product Capabilities (`B1–B14`)

The tables above tier controls and features. This table tiers the **base product** itself, so `v1-core` is one complete, shippable scope.

| ID | Capability | Tier | Milestone / Scope Note |
| --- | --- | :---: | --- |
| `B1` | Bay manifest, `faktri validate`, `register`, `trust` | `v1-core` | M1 |
| `B2` | Single-bay run engine (flow DAG, stage roles, retries, budgets, logs) | `v1-core` | M1 |
| `B3` | Typed handoffs (envelope, ledger, `deps`, replay, local signing) | `v1-core` | M2 |
| `B4` | Bay Manager runtime (status, `faktri chat` in CLI, interview) | `v1-core` | M2 |
| `B5` | Factory Manager runtime (bay interview and wiring, CLI chat) | `v1-core` | M2 |
| `B6` | Web UI and manager chat workspace | `later` | M4 (`S18`) |
| `B7` | Harnesses: `shell`, `docker`, `git-land`, `human-gate`, `claude-code`, `codex` | `v1-core` | M1 (`acp` is `G13`, M2) |
| `B8` | Harnesses: `openhands` and the `custom` stdio plugin protocol | `later` | M3 |
| `B9` | Triggers: `cli`, `cron`, `git` via local polling | `v1-core` | M1 (`cli`); M2 (`cron`, `git`) |
| `B10` | Triggers: signed git/generic webhooks and Slack/Discord/Telegram | `later` | M3 |
| `B11` | Notifications: `cli:stdout` and generic webhook | `v1-core` | M2 (Slack/Discord/Telegram `later`, M3) |
| `B12` | Federation: pairing, remote handoffs, remote chat and config | `later` | M3 (`S6`–`S9`, `F16`) |
| `B13` | Guided bay setup interview with three starter templates | `v1-core` | M2 (full catalog is `F19`, `later`) |
| `B14` | SQLite state store, migrations, hash-chained audit | `v1-core` | M1 |

**Summary:** `10` `v1-core` · `4` `later`

### 4.5 Reference Examples & Exit Tests

| Example | Tier | Use |
| --- | :---: | --- |
| [`examples/core-only/`](../../examples/core-only/README.md) (`api-service` → `web-client`) | `v1-core` only | **M1 and M2 exit tests.** `faktri validate --tier v1-core` must pass on it. |
| [`examples/payments-api`](../../examples/payments-api/faktri.yml) | showcase | Uses `later` features: `F7` withdraw, `F11` monorepo paths, `F12` environments, `F14` reminders and digest, `F20` memory/evolve, `G6`, `G7`, `G9`, `G10`, Slack (`B10`, `B11`). |
| [`examples/web-app`](../../examples/web-app/faktri.yml) | showcase | Uses `later` features: `F7` withdraw subscription, `F11` monorepo paths, remote dep `build-box/design-tokens` (`B12`), Slack. |

---

## 5. Phased Implementation Roadmap

### M0 — Spec & Schema Freeze *(Current)*
- Modular `docs/spec/` suite (`01`–`12`) covering Manager Agents, Chat UI, Security **S1–S21** & **N1–N21**, Review Fixes **R1–R16** & Consistency Fixes **C1–C5**, Features **F1–F21**, and Adoption/Contract Differentiators **G1–G14**, plus `USERGUIDE.md`.
- `schemas/faktri.v1.schema.json`, `schemas/handoff-envelope.v1.schema.json`, `schemas/handoff-receipt.v1.schema.json`, `schemas/template.v1.schema.json`, and `schemas/evolution-proposal.v1.schema.json` finalized.
- Concrete examples (`examples/core-only/` v1-core reference, plus showcase `payments-api` → `web-app`, `handoff-sample.json`, `receipt-sample.json`, `examples/templates/rust-tauri-desktop.template.json`, `evolution-proposal-sample.json`).
- **Exit criterion:** Schema, tier matrix, and terminology agreed with zero open structural contradictions.

### M1 — Lean `v1-core` Single-Bay Runner (Linux/macOS)
- **Auth & profiles (`S1`, `R1`):** `faktri admin init --profile solo|team`, `login`, `logout`, `whoami`, `users grant|revoke`, Unix socket (`0600` + Bearer auth), and OS-keystore credentials for local login & `git-land` (`N21`).
- **Core security (`S2–S5`, `S10`, `S11`, `S13–S17`):** No `${inputs.*}` interpolation, pinned container `sandbox.image` + `network_by_role` (`R2`), trusted `verify` + two-tier `immutable_paths`/`protected_paths` (`N5`), ceilings & `faktri policy approve`, `trusted_branch`/`faktri trust`, path containment & offline schemas, bound **combined `run_review`** (`R1`), and hash-chained `audit_events`.
- **Single-bay engine & stateless CI (`F1`, `F2`, `F10`, `F21`, `G1`, `G2`):** `git-worktree` Bay Task Queue (`queue` default) & parallel Assembly Lines (`faktri queue`, per-repo Git mutex), bounded `repair` loop, `produces`/`consumes` artifacts, `builtin/git-land` with `wait_for_merge` + `ignore_faktri_commits` (`N4`), stateless `--ci` mode (`validate`/`check-contracts`/`plan`), and offline `openapi` contract adapter.
- **Exit criterion:** One single-bay repo on Linux/macOS runs `build → verify (with repair) → land → release` end-to-end under `--profile solo` with **one combined review**, pinned container toolchain, `audit verify` green, and `faktri check-contracts --ci` runs in GitHub Actions with zero daemon.

### M2 — `v1-core` Local Multi-Bay & Managers
- Local cross-bay handoffs (`outputs`, JCS SHA-256, secret scan, `handoffs`, `replay`), `deps_sync` (`any`/`all`, **F3**), `when` conditions (**F4**), `pause`/`resume` (**F5**), result receipts (**F6**), `faktri plan` (**F8**), `simulate-handoff` (**F9**), per-run/daily budgets + `faktri metrics` (**F13**), remaining contract adapters (`protobuf`/`graphql`/`ts-types`, **G2**), local **Downstream Pre-Flight** (**G3**), **One-Sided Adoption** watchers (**G4**), and **Migration Briefs** (**G5**).
- Local **Bay Manager** & **Factory Manager** runtimes (`svc_manager:*`, taint lock `N10`, `faktri.msg/v1`, `faktri chat`).
- **Exit criterion:** Using only [`examples/core-only/`](../../examples/core-only/README.md) (`faktri validate --tier v1-core` green), `api-service` runs `preflight` (`"1 of 1 dependents pass"`), releases a validated envelope with a `migration_brief` to `web-client` (which stacks its next task on the open PR), and receipts report `"1 of 1 dependents green"`. The showcase examples are validated against the schemas but are not part of this test.
- **Reach & trust (`G8`, `G11`, `G12`, `G13`, `G14`, `S21`):** PR impact report, GitHub Issues intake/write-back, `faktri discover`, ACP harness (protocol v1), and release badges; local `faktri trace`.

### M3 — `later`: Ops, Platform, Federation & MCP
- `F7` (`withdraw` + rollback), `F11` (monorepo path filters), `F12` (environments promotion), `F14` (reminders & digest), `F15` (`faktri doctor` & encrypted backup/restore, `S12`), `F16` (version handshake), `F17` (Windows parity), `F18` (`operator`-capped MCP server), and remote federated pre-flight (**G3**).
- Full federation security (`S6`–`S9`, `S19`, `S20`), `git`/generic webhooks, `slack`/`discord`/`telegram` adapters, and `faktri remote` HTTPS/WS store-and-forward engine.
- **Exit criterion:** Two remote factories pair across Linux/macOS/Windows, exchange signed releases/withdrawals/receipts across outages, enforce full rate/cascade/manager limits, and pass `doctor` + encrypted backup restore drills.
- **Across repos & standards (`G7`, `G9`, `G10`, Jira/Linear for `G11`):** staged rollout with auto-withdraw, in-toto/SLSA and CloudEvents export, OpenTelemetry export, Jira/Linear adapters.

### M4 — `later`: Embedded Web UI, Templates & Daemon-Graded Evolution
- Authenticated local Web UI (`faktri ui`, `S18`) with Manager Chat Workspace, Assembly Lines view, Topology DAG, Receipt Rollups, Approval Inbox, and Live Log Streamer.
- **Linked change sets (`G6`):** multi-repo linked PRs with bundle approval and dependency-order merge.
- Guided onboarding & 8 curated composable templates (`F19`, `N15–N19`).
- Scoped 3-tier **Memory** & **daemon-graded Self-Evolution** (`F20`, `R3` daemon computes confidence/baseline/`requires_admin`/verdict, `R4` local trial overlay → `git-land` adoption PR + `faktri trust`).
- **Exit criterion:** Full local, federated, template-driven, and evolution-assisted workflow usable securely from the browser with zero AI self-grading or S13 bypasses.
