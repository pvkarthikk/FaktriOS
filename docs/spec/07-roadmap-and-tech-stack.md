# 07 — Roadmap & Tech Stack ADR

## 1. Architecture Decision Record (ADR-001): Core Implementation Stack

### Decision
Build **FaktriOS** as:
- **Core CLI, Daemon, Federation Engine & Ledger:** **Go** (single static cross-platform binary)
- **Database:** Embedded **SQLite** (WAL mode, pure-Go driver such as `modernc.org/sqlite` or `mattn/go-sqlite3`)
- **JSON Schema Validation:** Draft 2020-12 Go validator (`santhosh-tekuri/jsonschema/v6`) with RFC 8785 JSON canonicalization
- **Crypto & Federation:** Go standard library `crypto/ed25519`, `crypto/tls` (TLS 1.3 + mTLS), `net/http`, WebSocket
- **Phase 2 Local Web UI:** **TypeScript + React (Vite)** built into static assets and embedded directly into the Go binary via `go:embed`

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
├── web/                         # Phase 2 React + TypeScript + Vite SPA (embedded via go:embed)
├── schemas/                     # Authoritative Draft 2020-12 JSON Schemas
├── examples/                    # Reference multi-bay manifests, handoff/receipt, template & proposal samples
└── docs/spec/                   # This specification suite
```

---

## 3. Security & Governance Threat Model

See [09 — Security & Governance](09-security-and-governance.md) for the authoritative contract covering **S1–S20**:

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

## 4. Phased Implementation Roadmap

### M0 — Spec & Schema Freeze *(Current)*
- Modular `docs/spec/` suite (`01`–`12`) covering Manager Agents, Chat UI, Security **S1–S20** & **N1–N21**, and Features **F1–F21**, plus `USERGUIDE.md`.
- `schemas/faktri.v1.schema.json`, `schemas/handoff-envelope.v1.schema.json`, `schemas/handoff-receipt.v1.schema.json`, `schemas/template.v1.schema.json`, and `schemas/evolution-proposal.v1.schema.json` finalized.
- Concrete examples (`payments-api` → `web-app`, `handoff-sample.json`, `receipt-sample.json`, `examples/templates/rust-tauri-desktop.template.json`, `evolution-proposal-sample.json`).
- **Exit criterion:** Schema and terminology agreed with zero open structural contradictions.

### M1 — Authenticated CLI, Sandboxed Runner, Repair Loop, Artifacts & Landing
- `faktri admin init`, `login`, `logout`, `whoami`, `users grant|revoke`, `keys`, `trust`, `audit`, `data purge`, `init`, `bay create`, `template add|update|diff|upgrade`, `register [--scan]`, `validate`, `graph`, `run`, `queue`, `promote`, `pause [--cancel-running]`, `resume`, `doctor`, `backup create|restore`, `status`, `logs`.
- Scoped human RBAC + no self-approval (N7), fixed-scope service identities (N6), Safe Defaults registration gate (N8), mandatory auth on Unix socket & Windows Named Pipe (F17), OS keystore (S6), mandatory encrypted admin-only backups (S12, N20), append-only hash-chained `audit_events` (S17), and `doctor` (F15).
- 8 curated v1 combos + `compatible_with` rules + `admin`-pinned Git template packs + 3-way upgrades (F19, N15, N16, N18, N19).
- **Bay Task Queue & Parallel Assembly Lines (`git-worktree`):** default serial FIFO queueing (`execution_mode: queue`), opt-in parallel Assembly Lines (`--parallel`) up to `bay.assembly_lines.max_lines`, `faktri queue`, per-repo Git mutex, per-env deploy mutex, and `awaiting_merge` slot release (F21).
- `git-worktree` (monorepo `repo.root` + path filters, F11) + universal stage sandboxing blocking `7421`/`7422` (S3, N1, N2), trusted `verify` & `trusted_branch` / fork-PR isolation (S4, S13), two-tier `immutable_paths` vs. approval-gated `protected_paths` (N5), pinned plugins/images (S14), path containment & offline schemas (S15), `needs_policy` skipped stages (N13), `produces`/`consumes` artifacts (F10), `environments` promotion (F12), `git-land` with OS-keystore bot token (`credential_ref`, N21) + `wait_for_merge` + `ignore_faktri_commits` (F1, N4), bounded `repair` loops (F2), and human-only `human-gate` with bound approvals (S16, N2).
- Per-bay **Bay Manager** runtime (`svc_manager:*`, N6) with daemon repo detection (`/api/v1/repo/detect`, N17), taint-gated mutation lock (N10), provider allowlist, universal redaction, budgets, & bay configuration interview (`faktri chat <bay-id>`, F19, S11, S19).
- **Exit criterion:** One monorepo Bay created via template or guided interview executes end-to-end `build → verify (with repair) → land → gate → release → promote` locally with authenticated RBAC, `audit verify`, and `doctor` green.

### M2 — Typed Handoffs, Receipts, Withdraw, Metrics, Memory & Factory Manager
- `outputs` validation, JCS SHA-256 hashing, universal secret leak scanner (S11), immutable `handoffs` (with `target`, `expires_at`, `source.sequence`, `cascade_depth`, `withdrawn`, S7, S19, N3) + `handoff_receipts` (F6), `withdraw` (origin check + evicting `latest_handoffs`, F7, N3, N11), `plan` cascade preview (F8), `simulate-handoff` (zero-secret stop before `land`/`release`/`deploy`/`rollback`, F9, N12), approved-only `latest_handoffs` hydration (N3), `replay`.
- Local cross-bay wiring (`deps[]` with per-event `events.{release,deploy,withdraw}`, `when`, `deps_sync` `any`/`all`, `notify`/`approve`/`auto`, `debounce`/`approve_supersede`, `concurrency`, `map`, S2 safe `.faktri/run-context/inputs.json`, S16 bound approvals, N11).
- Per-run & per-day `budget` caps + Manager budgets + `faktri metrics` (F13, S19), approval `reminders` / escalations & daily digest (F14).
- Scoped 3-tier **Memory** (`memory_episodes`, `memory_facts`, `memory_playbooks`) & threshold-gated **Self-Evolution** (`faktri memory`, `faktri evolve`, `evolution_proposed`, trial windows & rollback, F20).
- **Factory Manager** runtime with guided bay creation & wiring interview (`create_bay`, F19), `faktri.msg/v1` bus, S5 `[security.ceilings]` + `faktri policy approve`, full `faktri chat`, and `operator`-capped `faktri mcp serve` (F18, N2).
- **Exit criterion:** Factory Manager interviews a user to create and wire a new Bay from a template; `faktri plan` predicts downstream cascade; `faktri release payments-api` emits a validated envelope, receives `"succeeded"` receipts, supports `withdraw`, enforces daily/manager budgets, and emits threshold-gated evolution proposals.

### M3 — Channels & Remote Factory Federation
- Daemon scheduler (`cron`), `git`/generic `webhook` triggers (path-filtered, rate-limited, fork-isolated, F11, S13, S19), and `slack`/`discord`/`telegram` adapters with verified user-ID mapping (S1), universal redaction (S11), and approval reminders (F14).
- `faktri remote init / add / approve / list / config / rotate-token / revoke / rm`.
- `Factory Manager ↔ External Factory Manager` HTTPS REST + WebSocket stream with **Version Handshake** (`hello`/`hello_ack`, `426`, F16), OS-keystore key lifecycle & revocation (S6), sender/target/expiry/monotonic order checks (S7), `remote_untrusted` chat scope isolation (S8), strict remote config allowlist (S9), `receipt`/`withdraw` propagation, `federated_chat_relay`, heartbeats with `paused_scopes`, store-and-forward outbox/inbox, and DLQ.
- **Exit criterion:** Factory B releases/withdraws while Factory A is offline or paused; on reconnect/resume, Factory A negotiates protocol version, verifies sender/target/expiry/order, deduplicates, runs dependents, and returns signed receipts.

### M4 — Authenticated Local Web UI & Multi-Manager Chat (`faktri ui`)
- Embedded React/TypeScript SPA served over `127.0.0.1:7421` with mandatory login, `HttpOnly`/`SameSite=Strict` cookies, CSRF protection, sanitized Markdown, strict CSP, daemon-only Action Cards, `Host`/`Origin` anti-DNS-rebinding, and TLS 1.3 required beyond loopback (S1, S18).
- **Manager Chat Workspace** + **Guided Bay Setup & Template Picker** (F19) + **Memory & Evolution Center** (F20) + **Inter-Manager Transcript Inspector** + Daily Digest cards.
- Topology DAG with **Pause/Resume** (F5) & **Cascade Preview** (F8), Bay Flow Inspector (`repair`, `artifacts`, **Environment Promotion**, F12), Handoff Ledger with **Receipt Rollup Badges** (F6), **Cost & Delivery Dashboard** (F13), Approval & **Admin Escalation Inbox** (S5, S16), Remote Factories Manager (showing protocol version & key expiry, F16, S6), and Live Run Log Streamer.
- **Exit criterion:** Full local, federated, and MCP-assisted workflow usable securely from the browser across Linux, macOS, and Windows with zero separate server install.
