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
| **Distribution for a local OS/daemon** | Single static binary (`faktri`) — zero runtime version issues across dev laptops, CI runners, and remote build boxes. | Requires Node.js runtime + `node_modules` management on every remote factory host. |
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
│   ├── graph/                   # Cross-bay DAG builder, Kahn cycle check, contract compat checker
│   ├── engine/                  # Run scheduler, stage executor, git-worktree manager, budgets
│   ├── manager/                 # Factory Manager, Bay Manager runtimes, faktri.msg/v1 bus, chat threads
│   ├── harness/                 # Built-in adapters (shell, docker, claude-code, codex, human-gate) + JSON-RPC host
│   ├── channel/                 # Trigger & notification adapters (git, webhook, cron, slack, discord, telegram)
│   ├── handoff/                 # Envelope sealing, JCS hash, Ed25519 sign/verify, secret scanner, replay
│   ├── store/                   # SQLite migrations, runs/handoffs/deliveries/approvals/chat repositories
│   ├── federation/              # Pairing, HTTPS REST handlers, WS stream multiplexer, outbox/inbox worker
│   └── api/                     # Local Unix-socket & loopback HTTP/WS server for CLI and Web UI
├── web/                         # Phase 2 React + TypeScript + Vite SPA (embedded via go:embed)
├── schemas/                     # Authoritative Draft 2020-12 JSON Schemas
├── examples/                    # Reference multi-bay manifests & sample handoff envelopes
└── docs/spec/                   # This specification suite
```

---

## 3. Security & Governance Threat Model

| Threat | Mitigation |
| --- | --- |
| **Agentic stage approves its own release** | Static rule in `faktri validate`: `verify` stages must use deterministic harnesses; `gate` stages require human/policy decision. |
| **Prompt injection or unauthorized mutation via Manager Chat** | Schema validation on all proposed changes, `supervised` confirmation cards by default, strict `Factory Manager ↔ Bay Manager` hierarchy, non-bypassable `verify`/`gate` stages, and Bay `policy` boundaries. |
| **Secret leaked inside a handoff payload** | Recursive runtime secret scan on `outputs.<event>.source`; hard-fails emission if any active secret value is found. |
| **Unwanted remote trigger or config overwrite** | Deny-by-default: `allow_remote_trigger` and `allow_remote_config` both default to `false`; peer scopes intersect with Bay policy. |
| **Forged or replayed cross-factory handoff** | Detached Ed25519 signature verification against pinned peer pubkey + `payload_sha256` digest check + timestamp/nonce replay window + `idempotency_key` dedup. |
| **Runaway agent token/cost loop** | Hard wall-clock `timeout`, `retries` cap, and real-time `budget.max_tokens` / `budget.max_usd` cancellation. |
| **Corrupted local git working tree** | Default `workspace.strategy: git-worktree` isolates every Run from the developer's active checkout. |
| **Silent breaking contract change** | `faktri check-contracts` detects removed/incompatible fields against all registered local & synced remote Dependent Bays before release. |

---

## 4. Phased Implementation Roadmap

### M0 — Spec & Schema Freeze *(Current)*
- Modular `docs/spec/` suite (including Manager Agents & Chat UI) reviewed and approved.
- `schemas/faktri.v1.schema.json` and `schemas/handoff-envelope.v1.schema.json` finalized.
- Concrete examples (`payments-api` → `web-app`, remote `build-box/design-tokens`).
- **Exit criterion:** Schema and terminology agreed with zero open structural contradictions.

### M1 — Local CLI, Single-Bay Runner & Bay Manager
- `faktri init`, `register`, `validate`, `graph`, `run`, `status`, `logs`.
- SQLite store for Bays, Runs, Stages, and basic chat transcripts.
- `git-worktree` isolation + `shell` and `docker` harnesses + `human-gate` (`approve`/`reject`).
- Per-bay **Bay Manager** runtime tracking live status, inputs, outputs, and triggers (`faktri chat <bay-id>` baseline).
- **Exit criterion:** One Bay executes end-to-end `build → verify → gate → release` locally with `--json` output, scrubbed logs, and an interactive Bay Manager aware of its run state.

### M2 — Typed Handoffs, Factory Manager & Agentic Harnesses
- `outputs` validation, JCS SHA-256 hashing, secret leak scanner, immutable `handoffs` ledger, `replay`.
- Local cross-bay wiring (`deps[]` with `notify`, `approve`, `auto`, `debounce`, `concurrency`, `map`).
- **Factory Manager** runtime and `faktri.msg/v1` inter-manager bus (configuring bays & handoffs exclusively through Bay Managers) plus full `faktri chat`.
- Static compatibility checker (`faktri check-contracts`).
- Built-in `claude-code`, `codex`, and stdio JSON-RPC `custom` harness adapters with `budget` enforcement.
- **Exit criterion:** Running `faktri release payments-api` emits a validated envelope that pauses `web-app` for approval and passes mapped SDK fields to a coding agent upon `faktri approve` — all inspectable via `faktri chat`.

### M3 — Channels & Remote Factory Federation
- Daemon scheduler (`cron`), `git`/generic `webhook` triggers, and `slack`/`discord`/`telegram` adapters bridged to managers.
- `faktri remote init / add / approve / list / config / rm`.
- `Factory Manager ↔ External Factory Manager` HTTPS REST + WebSocket stream with Ed25519 tokens (plus optional mTLS), `federated_chat_relay` (`chat` scope), heartbeats, catalog sync, store-and-forward outbox/inbox, DLQ, and opt-in remote config overlays.
- **Exit criterion:** A Bay on Factory B (`build-box`) releases while Factory A (`laptop-main`) is offline; on reconnect, Factory A's Factory Manager receives, verifies, deduplicates, and routes the handoff to the owning Bay Manager automatically.

### M4 — Local Web UI & Multi-Manager Chat (`faktri ui`)
- Embedded React/TypeScript SPA served over `127.0.0.1:7421`.
- **Manager Chat Workspace** (unified chat for local Factory Manager, every Bay Manager, and External Factory Managers with inline action cards) + **Inter-Manager Transcript Inspector**.
- Multi-Factory Topology DAG, Bay Flow Inspector, Handoff Ledger & Schema Diff Viewer, Approval Inbox, Remote Factories Manager, Live Run Log Streamer.
- **Exit criterion:** Full local and federated workflow (chat with every manager, inspect inter-manager transcripts, view DAG, approve handoff, tail logs, replay DLQ, toggle remote config override) usable from the browser with zero separate server install.
