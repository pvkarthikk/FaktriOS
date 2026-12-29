# 06 — CLI & Local Web UI

FaktriOS ships **CLI-first (Phase 1)** followed by a **local self-hosted Web UI (Phase 2)** served directly from the daemon (`faktri ui`). Both talk to the exact same local daemon HTTP/WebSocket API so there is zero behavioral drift.

---

## 1. Phase 1 — CLI Specification (`faktri`)

### 1.1 Global Flags & Exit Codes

**Global flags:** `--home <path>` (override `~/.faktri`), `--factory <id>` (target a paired remote Factory), `--json` (machine-readable JSON stdout), `--verbose`, `--no-color`.

| Exit Code | Meaning |
| --- | --- |
| `0` | Success |
| `1` | General runtime or command failure |
| `2` | Manifest schema error, invalid `faktri.yml`, or dependency cycle detected |
| `3` | Typed contract mismatch (`check-contracts` breaking change or runtime payload validation failure) |
| `4` | Auth / policy denied (e.g., remote trigger/config disabled by Bay policy) |
| `5` | Timeout or run budget exceeded |

### 1.2 Command Tree

| Command | Arguments / Key Flags | Purpose |
| --- | --- | --- |
| `faktri init` | `[dir] [--bay <id>] [--template <name>]` | Scaffold a valid `faktri.yml` and `.faktri/outputs/` directory in a repository. |
| `faktri register` | `[path]` | Register a Bay's `faktri.yml` with the local Factory daemon (aliases: `faktri bay add`, `list`, `rm`). |
| `faktri validate` | `[path] [--all] [--strict]` | Validate `faktri.yml` against `faktri.v1.schema.json`, check harness/role rules, and detect DAG cycles across registered Bays. |
| `faktri check-contracts` | `[bay-id] [--strict] [--against <ref>]` | Compare Provider `outputs` schemas against all local/remote Dependent `input_schema` and `map` paths; report breaking changes. |
| `faktri graph` | `[--format ascii\|dot\|mermaid\|json] [--include-remote]` | Render the multi-bay and multi-factory dependency graph with reaction modes (`notify`/`approve`/`auto`). |
| `faktri run` | `<bay-id> [--input <json\|@file>] [--ref <git-ref>] [--dry-run] [--wait]` | Start a Bay run via the `cli` trigger (or validate plan without executing using `--dry-run`). |
| `faktri release` | `<bay-id> [--ref <git-ref>] [--input <json\|@file>] [--wait]` | Execute a Bay's flow through its `role: release` stage and emit a typed `release` handoff. |
| `faktri deploy` | `<bay-id> [--ref <git-ref>] [--input <json\|@file>] [--wait]` | Execute a Bay's flow through its `role: deploy` stage and emit a typed `deploy` handoff. |
| `faktri approve` | `<approval-id> [--note <text>]` | Approve a paused `gate` stage or `mode: approve` handoff delivery so the Run proceeds. |
| `faktri reject` | `<approval-id> [--reason <text>]` | Reject a paused gate or handoff delivery. |
| `faktri replay` | `<handoff-id> [--bay <bay-id>]` | Re-dispatch an immutable stored `HandoffEnvelope` to a Dependent Bay (or retry a dead-letter delivery). |
| `faktri status` | `[bay-id] [--approvals] [--dlq] [--remotes]` | Show active runs, pending approvals, dead-letter handoffs, and remote Factory health. |
| `faktri logs` | `<run-id> [--stage <id>] [--follow]` | Stream or inspect scrubbed stdout/stderr logs for a local or remote run. |
| `faktri chat` | `[bay-id] [--factory <id>] [--ask <prompt>]` | Chat with the local Factory Manager (default), a Bay Manager (`<bay-id>`), or a paired External Factory Manager (`--factory`). |
| `faktri daemon` | `start \| stop \| status` | Manage the local FaktriOS daemon (scheduler, webhook listener, outbox/inbox worker, federation stream). |
| `faktri remote init` | `--id <factory-id> [--listen <addr>] [--scopes <list>]` | Initialize this Factory for incoming federation pairing and print an invite URI. |
| `faktri remote add` | `<name> <invite-uri>` | Enroll a remote Factory with this Host Factory. |
| `faktri remote approve` | `<peer-id> [--scopes <list>]` | Approve a pending inbound pairing request. |
| `faktri remote list` | `[--json]` | List paired remote Factories with status, last heartbeat, bay count, and scopes. |
| `faktri remote config` | `show <factory/bay> \| set <factory/bay> <key=val> \| reset <factory/bay>` | Inspect, push (opt-in), or reset non-secret remote config overrides. |
| `faktri remote rm` | `<name>` | Unpair a remote Factory and revoke its stored credentials. |
| `faktri ui` | `[--port 7421] [--no-open]` | Launch the local Web UI served by the daemon (Phase 2). |

---

## 2. Phase 2 — Local Web UI (`faktri ui`)

The Web UI is a single-page app compiled to static assets and embedded inside the FaktriOS binary (`http://127.0.0.1:7421` by default — bound to loopback unless explicitly exposed with authentication).

### Core Views

| View | Key Capabilities |
| --- | --- |
| **Manager Chat Workspace** | Unified chat UI for **all managers** — local Factory Manager, every Bay Manager, and paired External Factory Managers — with unread badges, streaming replies, and inline action cards (config diffs, approval gates, handoff envelopes, run progress). |
| **Inter-Manager Transcript Inspector** | Audited side panel showing live `Factory Manager ↔ Bay Manager` and `Factory Manager ↔ External Factory Manager` (`faktri.msg/v1`) exchanges. |
| **Multi-Factory Topology DAG** | Interactive graph grouping Bays by Factory node (local + remote), color-coded by live run status; edges labeled with `release`/`deploy` and `notify`/`approve`/`auto`. Click any edge to inspect contract compatibility. |
| **Bay Flow Inspector** | Visual DAG of a single Bay's stages (`build`, `verify`, `gate`, `release`, `deploy`), configured harnesses, triggers, budgets, active remote overrides, and quick-run form generated from `bay.inputs`. |
| **Handoff Ledger & Schema Diff Viewer** | Searchable timeline of every emitted and received `HandoffEnvelope`, expandable JSON payload inspector, SHA-256 + Ed25519 verification badge, consumer mapping preview, side-by-side schema diff on compatibility warnings, and one-click **Replay**. |
| **Approval Inbox** | Unified queue of paused `gate` stages and `mode: approve` handoffs across local and remote Bays, showing upstream provenance, breaking-change flags, and Approve/Reject actions. |
| **Remote Factories Manager** | Peer cards showing online/degraded/offline status, heartbeat latency, granted scopes, outbox/DLQ depth, pairing invite generator, and opt-in remote config override editor. |
| **Live Run Log Streamer** | Real-time WebSocket log viewer split by stage, showing scrubbed stdout/stderr, elapsed duration, exit code, and live token/USD budget meter for agentic harnesses. |

---

## 3. Local Daemon HTTP / WebSocket API

Served over a Unix domain socket (`~/.faktri/faktri.sock`) for the CLI and loopback HTTP (`127.0.0.1:7421`) for the Web UI:

| Endpoint | Method | Purpose |
| --- | --- | --- |
| `/api/v1/bays` | `GET` / `POST` | List or register local Bays (plus cached remote Bays with `?include_remote=true`). |
| `/api/v1/graph` | `GET` | Return nodes, edges, cycle status, and contract compatibility badges. |
| `/api/v1/bays/{id}/runs` | `GET` / `POST` | List runs or trigger a new run for a Bay. |
| `/api/v1/runs/{id}` | `GET` | Run detail, stage statuses, usage metrics, and emitted outputs. |
| `/api/v1/runs/{id}/cancel` | `POST` | Cancel an active run. |
| `/api/v1/handoffs` | `GET` | Filterable handoff ledger (direction, bay, event, status). |
| `/api/v1/handoffs/{id}/replay` | `POST` | Replay an immutable handoff envelope. |
| `/api/v1/approvals` | `GET` | Pending approval queue (`gate` stages and `mode: approve` deliveries). |
| `/api/v1/approvals/{id}/decision` | `POST` | Submit `{ decision: "approve" \| "reject", note }`. |
| `/api/v1/remotes` | `GET` / `POST` | List or pair remote Factories. |
| `/api/v1/chats` | `GET` | List all manager chat threads (local Factory Manager, Bay Managers, paired External Factory Managers). |
| `/api/v1/chats/{manager_id}/messages` | `GET` / `POST` | Fetch conversation history or send a message / action-card confirmation. |
| `/api/v1/chats/{manager_id}/stream` | `GET` (WS) | Stream manager replies and inline action cards in real time. |
| `/api/v1/managers/transcripts` | `GET` | Query audited `faktri.msg/v1` inter-manager message transcripts. |
| `/api/v1/events` | `GET` (WS) | Unified live event bus pushing run updates, log lines, approvals, handoffs, and heartbeats to the UI/CLI. |
