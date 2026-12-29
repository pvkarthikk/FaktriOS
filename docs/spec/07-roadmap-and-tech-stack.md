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
│   ├── store/                   # SQLite migrations, backup/restore, doctor integrity checks (F15)
│   ├── federation/              # Pairing, version handshake (F16), HTTPS REST/WS, outbox/inbox worker
│   └── api/                     # Local Unix-socket / Windows Named Pipe & loopback HTTP/WS server
├── web/                         # Phase 2 React + TypeScript + Vite SPA (embedded via go:embed)
├── schemas/                     # Authoritative Draft 2020-12 JSON Schemas
├── examples/                    # Reference multi-bay manifests, handoff/receipt, template & proposal samples
└── docs/spec/                   # This specification suite
```

---

## 3. Security & Governance Threat Model

See [09 — Security & Governance](09-security-and-governance.md) for the authoritative contract covering **S1–S5**:

| Threat | Mitigation |
| --- | --- |
| **Unauthenticated local actions or spoofed approver (S1)** | Mandatory auth on `~/.faktri/faktri.sock` (`0600`) / Windows Named Pipe (F17) and `127.0.0.1:7421`; RBAC roles (`viewer`, `operator`, `approver`, `admin`); structured `provenance.approver`; verified chat ID and `mcp-session` mapping (F18). |
| **Shell or prompt injection via handoffs/triggers (S2)** | Hard ban on `${inputs.*}`/`${deps.*}`/`${trigger.*}` in `command` and `prompt`; read-only `.faktri/run-context/inputs.json`, `stage.argv` (`execve`), and out-of-band `data_payload`. |
| **Host/key/sibling-bay exposure or over-privileged manager (S3)** | Mandatory `container`/`os-sandbox` isolation for agent builds with allowlisted egress; Manager Agents get zero shell/FS tools and strictly scoped API tokens. |
| **Build agent weakens tests or manifest (S4)** | `faktri.yml`, `.faktri/**`, and `policy.protected_paths` snapshotted from trusted base branch; edits hard-fail (`protected_path_modified`); `allow_failure: true` forbidden on `verify`; `land`/`release`/`deploy` require passing `verify`. |
| **Silent privilege escalation in `faktri.yml` (S5)** | Admin-only `[security.ceilings]` clamp runtime permissions; manifest escalations (incl. `environments`, `budget`, `autonomy`) enter `pending_admin_approval` until `faktri policy approve`. |
| **Secret leaked inside a handoff payload** | Recursive runtime secret scan on `outputs.<event>.source`; hard-fails emission if any active secret value is found. |
| **Forged or replayed cross-factory handoff/receipt** | Detached Ed25519 signature verification against pinned peer pubkey + `payload_sha256` digest check + version handshake (F16) + timestamp/nonce replay window + `idempotency_key` dedup. |
| **Runaway agent token/cost loop** | Hard wall-clock `timeout`, `retries` cap, bounded `repair.max_rounds`, and per-run + per-day `budget` caps (`on_exceed: cancel \| pause-bay`, F13). |
| **Silent breaking contract change** | `faktri check-contracts` detects removed/incompatible fields against all registered local & synced remote Dependent Bays before release. |

---

## 4. Phased Implementation Roadmap

### M0 — Spec & Schema Freeze *(Current)*
- Modular `docs/spec/` suite (`01`–`12`) covering Manager Agents, Chat UI, Security **S1–S5**, and Features **F1–F20**, plus `USERGUIDE.md`.
- `schemas/faktri.v1.schema.json`, `schemas/handoff-envelope.v1.schema.json`, `schemas/handoff-receipt.v1.schema.json`, `schemas/template.v1.schema.json`, and `schemas/evolution-proposal.v1.schema.json` finalized.
- Concrete examples (`payments-api` → `web-app`, `handoff-sample.json`, `receipt-sample.json`, `examples/templates/rust-tauri-desktop.template.json`, `evolution-proposal-sample.json`).
- **Exit criterion:** Schema and terminology agreed with zero open structural contradictions.

### M1 — Authenticated CLI, Sandboxed Runner, Repair Loop, Artifacts & Landing
- `faktri admin init`, `login`, `logout`, `whoami`, `users`, `init`, `bay create`, `template`, `register [--scan]`, `validate`, `graph`, `run`, `promote`, `pause`, `resume`, `doctor`, `backup`, `status`, `logs`.
- Mandatory auth/RBAC on Unix socket & Windows Named Pipe (F17) + SQLite store, online backup/restore & `doctor` (F15).
- Composable template resolver (`bay > factory > builtin`) + built-in language/framework/app-type layers (F19).
- `git-worktree` (monorepo `repo.root` + path filters, F11) + sandboxing (S3), trusted `verify` & `protected_paths` (S4), `produces`/`consumes` artifacts (F10), `environments` promotion (F12), `git-land` (F1), bounded `repair` loops (F2), and `human-gate`.
- Per-bay **Bay Manager** runtime with strictly scoped API tools & bay configuration interview (`faktri chat <bay-id>`, F19).
- **Exit criterion:** One monorepo Bay created via template or guided interview executes end-to-end `build → verify (with repair) → land → gate → release → promote` locally with authenticated RBAC and `doctor` green.

### M2 — Typed Handoffs, Receipts, Withdraw, Metrics, Memory & Factory Manager
- `outputs` validation, JCS SHA-256 hashing, secret leak scanner, immutable `handoffs` + `handoff_receipts` (F6), `withdraw` + `rollback` (F7), `plan` cascade preview (F8), `simulate-handoff` (F9), `latest_handoffs` hydration, `replay`.
- Local cross-bay wiring (`deps[]` with `when`, `deps_sync` `any`/`all`, `notify`/`approve`/`auto`, `debounce`, `concurrency`, `map`, S2 safe `.faktri/run-context/inputs.json`).
- Per-run & per-day `budget` caps + `faktri metrics` (F13), approval `reminders` / escalations & daily digest (F14).
- Scoped 3-tier **Memory** (`memory_episodes`, `memory_facts`, `memory_playbooks`) & threshold-gated **Self-Evolution** (`faktri memory`, `faktri evolve`, `evolution_proposed`, trial windows & rollback, F20).
- **Factory Manager** runtime with guided bay creation & wiring interview (`create_bay`, F19), `faktri.msg/v1` bus, S5 `[security.ceilings]` + `faktri policy approve`, full `faktri chat`, and `faktri mcp serve` (F18).
- **Exit criterion:** Factory Manager interviews a user to create and wire a new Bay from a template; `faktri plan` predicts downstream cascade; `faktri release payments-api` emits a validated envelope, receives `"succeeded"` receipts, supports `withdraw`, enforces daily budgets, and emits threshold-gated evolution proposals.

### M3 — Channels & Remote Factory Federation
- Daemon scheduler (`cron`), `git`/generic `webhook` triggers (path-filtered, F11), and `slack`/`discord`/`telegram` adapters with verified user-ID mapping (S1) and approval reminders (F14).
- `faktri remote init / add / approve / list / config / rm`.
- `Factory Manager ↔ External Factory Manager` HTTPS REST + WebSocket stream with **Version Handshake** (`hello`/`hello_ack`, `426`, F16), Ed25519 tokens (plus optional mTLS), `receipt`/`withdraw` propagation, `federated_chat_relay`, heartbeats with `paused_scopes`, store-and-forward outbox/inbox, DLQ, and ceiling-clamped remote config overlays.
- **Exit criterion:** Factory B releases/withdraws while Factory A is offline or paused; on reconnect/resume, Factory A negotiates protocol version, verifies, deduplicates, runs dependents, and returns signed receipts.

### M4 — Authenticated Local Web UI & Multi-Manager Chat (`faktri ui`)
- Embedded React/TypeScript SPA served over `127.0.0.1:7421` with mandatory login, `HttpOnly`/`SameSite=Strict` cookies, and CSRF protection (S1).
- **Manager Chat Workspace** + **Guided Bay Setup & Template Picker** (F19) + **Memory & Evolution Center** (F20) + **Inter-Manager Transcript Inspector** + Daily Digest cards.
- Topology DAG with **Pause/Resume** (F5) & **Cascade Preview** (F8), Bay Flow Inspector (`repair`, `artifacts`, **Environment Promotion**, F12), Handoff Ledger with **Receipt Rollup Badges** (F6), **Cost & Delivery Dashboard** (F13), Approval & **Admin Escalation Inbox** (S5), Remote Factories Manager (showing protocol version, F16), and Live Run Log Streamer.
- **Exit criterion:** Full local, federated, and MCP-assisted workflow usable securely from the browser across Linux, macOS, and Windows with zero separate server install.
