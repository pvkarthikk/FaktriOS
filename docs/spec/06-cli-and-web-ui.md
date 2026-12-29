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
| `2` | Manifest schema error, invalid `faktri.yml`, forbidden `${inputs.*}`/`${deps.*}` interpolation (S2), or dependency cycle |
| `3` | Typed contract mismatch (`check-contracts` breaking change or runtime payload validation failure) |
| `4` | Auth / RBAC / policy denied (unauthenticated, insufficient role, pending admin escalation, or remote consent disabled) |
| `5` | Timeout or run budget exceeded |

### 1.2 Command Tree

| Command | Arguments / Key Flags | Purpose |
| --- | --- | --- |
| `faktri admin init` | `[--user <id>]` | Bootstrap the initial `admin` principal and Factory identity store (S1). |
| `faktri login` / `logout` / `whoami` | `[--user <id>] [--oidc]` | Authenticate CLI session (OS keychain token), revoke session, or print active principal/role (S1). |
| `faktri users` | `list \| add <id> --role <role> \| link-chat <id> <provider>:<uid> \| rm <id>` | Admin-only principal, RBAC role, and external chat ID mapping management (S1). |
| `faktri init` | `[dir] [--bay <id>] [--template <name>]` | Scaffold a valid `faktri.yml` and `.faktri/outputs/` directory in a repository. |
| `faktri bay create` | `[--guided] [--template <id>] [--lang <l>] [--framework <f>] [--app <a>] [--path <dir>]` | Create a new Bay manually, from a composable template, or via a Factory Manager interview (F19). |
| `faktri template` | `list \| show <id> \| add <name> <path\|git-url> \| rm <name> \| validate <path>` | Browse built-in templates or register/validate custom user templates (F19). |
| `faktri register` | `[path] [--scan <repo-dir>]` | Register a Bay (or `--scan` a monorepo for all `faktri.yml` files, F11). |
| `faktri validate` | `[path] [--all] [--strict]` | Validate `faktri.yml` against `faktri.v1.schema.json`, check S2/S3/S4 rules (no injection, sandbox, verify `allow_failure: false`), and detect DAG cycles. |
| `faktri check-contracts` | `[bay-id] [--strict] [--against <ref>]` | Compare Provider `outputs` schemas against all local/remote Dependent `input_schema` and `map` paths; report breaking changes. |
| `faktri plan` | `<bay-id> [--event <e>] [--payload <file>]` | Read-only cascade preview listing affected downstream bays, `when` filters, pause states, and required approvals (F8). |
| `faktri simulate-handoff` | `<bay-id> --from <alias> --payload <file>` | Test a Dependent Bay from a JSON file with zero real outbound handoffs, receipts, or PR merges (F9). |
| `faktri withdraw` | `<bay-id> <handoff-id> [--reason <text>]` | Emit a `withdraw` handoff pulling a prior release and triggering dependent cancellations/rollbacks (F7). |
| `faktri promote` | `<bay-id> <run-id\|commit> --to <env>` | Promote a verified build to the next environment with per-environment approval gates (F12). |
| `faktri policy approve` | `<bay-id> [--diff]` | Admin-only command approving a Bay's privilege escalation baseline (`pending_admin_approval`, S5). |
| `faktri pause` | `--factory \| --bay <id> \| --link <src->dst> [--reason <text>]` | Pause execution while queuing incoming handoffs as `paused_queued` (F5). |
| `faktri resume` | `--factory \| --bay <id> \| --link <src->dst>` | Resume a paused scope and drain queued handoffs in order (F5). |
| `faktri graph` | `[--format ascii\|dot\|mermaid\|json] [--include-remote]` | Render the multi-bay and multi-factory dependency graph with reaction modes, conditions, and pause badges. |
| `faktri run` | `<bay-id> [--input <json\|@file>] [--ref <git-ref>] [--dry-run] [--wait]` | Start a Bay run via the `cli` trigger (or validate plan without executing using `--dry-run`). |
| `faktri release` | `<bay-id> [--ref <git-ref>] [--input <json\|@file>] [--wait]` | Execute a Bay's flow through its `role: release` stage and emit a typed `release` handoff. |
| `faktri deploy` | `<bay-id> [--ref <git-ref>] [--input <json\|@file>] [--wait]` | Execute a Bay's flow through its `role: deploy` stage and emit a typed `deploy` handoff. |
| `faktri approve` | `<approval-id> [--note <text>]` | Approve a paused `gate` stage or `mode: approve` handoff delivery (requires `approver` or `admin` role, S1). |
| `faktri reject` | `<approval-id> [--reason <text>]` | Reject a paused gate or handoff delivery (requires `approver` or `admin` role, S1). |
| `faktri replay` | `<handoff-id> [--bay <bay-id>]` | Re-dispatch an immutable stored `HandoffEnvelope` to a Dependent Bay (or retry a dead-letter delivery). |
| `faktri metrics` | `[bay-id] [--since 7d] [--json]` | Show spend per bay/day, lead time, failure rate, repair recovery, and budgets (F13). |
| `faktri memory` | `list \| show <id> \| pin <id> \| forget <id>` | Inspect, pin, or forget scoped Bay/Factory episodic, semantic, and procedural memories (F20). |
| `faktri evolve` | `list \| show <id> \| approve <id> \| reject <id> \| snooze <id> \| revert <id>` | Review, approve, snooze, reject, or revert threshold-gated optimization proposals (F20). |
| `faktri doctor` | `[--fix]` | Diagnose SQLite integrity, orphaned worktrees, sandbox readiness, harness CLIs, ACLs, clock skew, and queues (F15). |
| `faktri backup` | `create [--out <path>] \| restore <file> [--dry-run]` | Online SQLite backup (`VACUUM INTO`) and verified atomic restore (F15). |
| `faktri mcp serve` | `[--stdio \| --http <addr>] [--bay <id>]` | Run authenticated MCP server exposing daemon actions as tools/resources (F18). |
| `faktri status` | `[bay-id] [--approvals] [--dlq] [--paused] [--remotes]` | Show active runs, repair rounds, receipt rollups (`2 of 3 green`), approvals, paused queues, DLQ, and remotes. |
| `faktri logs` | `<run-id> [--stage <id>] [--round <n>] [--follow]` | Stream or inspect scrubbed stdout/stderr logs for a local or remote run (per repair round). |
| `faktri chat` | `[bay-id] [--factory <id>] [--ask <prompt>]` | Chat with the local Factory Manager (default), a Bay Manager (`<bay-id>`), or a paired External Factory Manager (`--factory`). |
| `faktri daemon` | `start \| stop \| status` | Manage the local FaktriOS daemon (scheduler, webhook listener, outbox/inbox worker, federation stream). |
| `faktri remote init` | `--id <factory-id> [--listen <addr>] [--scopes <list>]` | Initialize this Factory for incoming federation pairing and print an invite URI. |
| `faktri remote add` | `<name> <invite-uri>` | Enroll a remote Factory with this Host Factory. |
| `faktri remote approve` | `<peer-id> [--scopes <list>]` | Approve a pending inbound pairing request (`admin` only). |
| `faktri remote list` | `[--json]` | List paired remote Factories with status, last heartbeat, bay count, and scopes. |
| `faktri remote config` | `show <factory/bay> \| set <factory/bay> <key=val> \| reset <factory/bay>` | Inspect, push (opt-in), or reset non-secret remote config overrides. |
| `faktri remote rm` | `<name>` | Unpair a remote Factory and revoke its stored credentials (`admin` only). |
| `faktri ui` | `[--port 7421] [--no-open]` | Launch the authenticated local Web UI served by the daemon (Phase 2). |

---

## 2. Phase 2 — Local Web UI (`faktri ui`)

The Web UI is a single-page app compiled to static assets and embedded inside the FaktriOS binary (`http://127.0.0.1:7421` by default). **Login is mandatory** — all endpoints enforce authenticated session cookies (`HttpOnly`, `SameSite=Strict`), CSRF tokens, and RBAC roles (S1).

### Core Views

| View | Key Capabilities |
| --- | --- |
| **Manager Chat Workspace** | Unified chat UI for **all managers** — local Factory Manager, every Bay Manager, and paired External Factory Managers — with unread badges, streaming replies, and inline action cards (config diffs, interview forms, evolution proposals, approval gates, handoff envelopes, pause/resume controls, daily digest, run progress). |
| **Guided Bay Setup & Template Picker** | Filterable template catalog (`lang × framework × app_type` + `builtin` / `factory` / `bay` user templates) paired with Factory/Bay Manager interview cards and live `faktri.yml` diff preview (F19). |
| **Memory & Evolution Center** | Scoped episodic timeline, distilled semantic facts with confidence bars, versioned playbooks, threshold-gated Evolution Proposal Cards (`Evidence`, `Diff`, `Projected Impact`), and active trial scorecards with revert (F20). |
| **Inter-Manager Transcript Inspector** | Audited side panel showing live `Factory Manager ↔ Bay Manager` and `Factory Manager ↔ External Factory Manager` (`faktri.msg/v1`) exchanges. |
| **Multi-Factory Topology DAG & Cascade Preview** | Interactive graph grouping Bays by Factory node (local + remote); edges show `release`/`deploy`/`withdraw`, `when` filter, `notify`/`approve`/`auto`, **Pause/Resume toggle with queued count badge** (F5), and **Cascade Preview** overlay (F8). |
| **Bay Flow Inspector & Environment Promotion** | Visual DAG of a single Bay's stages (`build`, `verify`, `gate`, `land`, `release`, `deploy`, `rollback`), `repair` loop indicator, `produces`/`consumes` artifacts (F10), and **Environment Promotion Pipeline** (`staging` → `production`, F12). |
| **Handoff Ledger & Receipt Rollup Viewer** | Searchable timeline of emitted/received `HandoffEnvelope` records, **Receipt Rollup Badges (`2 of 3 dependents green`, F6)**, SHA-256 + Ed25519 badge, structured `approver` provenance, **Withdraw**, and **Replay**. |
| **Cost & Delivery Dashboard** | Per-bay and per-day spend vs. budgets, lead time, failure rate, first-pass vs. repair recovery rate, and approval wait times (F13). |
| **Approval & Escalation Inbox** | Unified queue for (a) paused `gate` stages / `mode: approve` handoffs with reminder/escalation timers (F14) and (b) **Admin Privilege Escalation** requests (`pending_admin_approval`, `admin` only, S5). |
| **Remote Factories Manager** | Peer cards showing online/degraded/offline status, negotiated protocol version (F16), paused scopes, heartbeat latency, granted scopes, outbox/DLQ depth, pairing invite generator, and opt-in remote config override editor. |
| **Live Run Log Streamer** | Real-time WebSocket log viewer split by stage and **repair-loop round timeline** (F2), showing scrubbed stdout/stderr, elapsed duration, exit code, PR link, and cumulative token/USD budget meter. |

---

## 3. Local Daemon HTTP / WebSocket API

Served over a Unix domain socket (`~/.faktri/faktri.sock`, mode `0600`) on Linux/macOS — or a user-SID-restricted Named Pipe (`\\.\pipe\faktri-<user-sid>`) on Windows (F17) — for the CLI, and loopback HTTP (`127.0.0.1:7421`) for the Web UI. **Every endpoint except `/api/v1/auth/login` requires an authenticated session token or cookie and enforces RBAC role checks (S1).**

| Endpoint | Method | Purpose |
| --- | --- | --- |
| `/api/v1/auth/login` | `POST` | Authenticate principal and issue session cookie / bearer token (S1). |
| `/api/v1/auth/logout` | `POST` | Revoke the active session token/cookie (S1). |
| `/api/v1/auth/me` | `GET` | Return current authenticated principal ID, display name, and RBAC role (S1). |
| `/api/v1/templates` | `GET` / `POST` | List built-in and user templates or register a custom template pack (`operator`+ for `POST`, F19). |
| `/api/v1/interviews` | `POST` | Start a Factory Manager or Bay Manager guided setup interview (F19). |
| `/api/v1/interviews/{id}/answer` | `POST` | Submit an interview answer and receive the next question or validated `faktri.yml` diff card (F19). |
| `/api/v1/memory` | `GET` | Query scoped episodic/semantic/procedural memory (`?scope=`, `?bay_id=`, `?tier=`, F20). |
| `/api/v1/memory/{id}/pin` | `POST` | Pin a memory entry exempting it from retention expiry (`operator`+, F20). |
| `/api/v1/memory/{id}` | `DELETE` | Forget a stale or incorrect memory entry (`operator`+, F20). |
| `/api/v1/evolve/proposals` | `GET` | List evolution proposals filtered by status, scope, or bay (F20). |
| `/api/v1/evolve/proposals/{id}/decision` | `POST` | Approve, reject, or snooze a proposal (`admin` when `requires_admin: true`, F20). |
| `/api/v1/evolve/proposals/{id}/revert` | `POST` | Revert a trial or adopted proposal and record negative episode (`operator`+, F20). |
| `/api/v1/pause` / `/api/v1/resume` | `POST` | Pause or resume a `factory`, `bay`, or single `link` scope (`operator`+, F5). |
| `/api/v1/policy/approvals` | `GET` | List Bays in `pending_admin_approval` with privilege escalation diffs (`admin`, S5). |
| `/api/v1/policy/approvals/{id}/decision` | `POST` | Approve or deny a privilege escalation baseline (`admin`, S5). |
| `/api/v1/bays` | `GET` / `POST` | List or register local Bays (plus cached remote Bays with `?include_remote=true`). |
| `/api/v1/bays/{id}/plan` | `POST` | Run read-only cascade preview across downstream bays (F8). |
| `/api/v1/bays/{id}/simulate-handoff` | `POST` | Run isolated simulated handoff test (F9). |
| `/api/v1/bays/{id}/withdraw` | `POST` | Emit a `withdraw` envelope superseding a prior release (`operator`+, F7). |
| `/api/v1/bays/{id}/promote` | `POST` | Promote a verified build to the next environment (`operator`+, F12). |
| `/api/v1/graph` | `GET` | Return nodes, edges, pause badges, cycle status, and contract compatibility badges. |
| `/api/v1/bays/{id}/runs` | `GET` / `POST` | List runs or trigger a new run for a Bay (`operator`+ for `POST`). |
| `/api/v1/runs/{id}` | `GET` | Run detail, stage statuses, repair rounds, landing PR metadata, artifacts, and emitted outputs. |
| `/api/v1/runs/{id}/cancel` | `POST` | Cancel an active run (`operator`+). |
| `/api/v1/handoffs` | `GET` | Filterable handoff ledger (direction, bay, event, status). |
| `/api/v1/handoffs/{id}/receipts` | `GET` | Fetch result receipts and `"X of Y green"` rollup for a handoff (F6). |
| `/api/v1/handoffs/{id}/replay` | `POST` | Replay an immutable handoff envelope (`operator`+). |
| `/api/v1/approvals` | `GET` | Pending approval queue (`gate` stages and `mode: approve` deliveries). |
| `/api/v1/approvals/{id}/decision` | `POST` | Submit `{ decision: "approve" \| "reject", note }` (`approver`/`admin` only). |
| `/api/v1/metrics` | `GET` | Query cost & delivery metrics and daily budget utilization (F13). |
| `/api/v1/doctor` | `GET` | Run health diagnostics (`faktri doctor`, F15). |
| `/api/v1/backups` | `GET` / `POST` | List or create online SQLite backups (`admin`, F15). |
| `/api/v1/remotes` | `GET` / `POST` | List or pair remote Factories (`admin` for `POST`). |
| `/api/v1/chats` | `GET` | List all manager chat threads (local Factory Manager, Bay Managers, paired External Factory Managers). |
| `/api/v1/chats/{manager_id}/messages` | `GET` / `POST` | Fetch conversation history or send a message / action-card confirmation. |
| `/api/v1/chats/{manager_id}/stream` | `GET` (WS) | Stream manager replies and inline action cards in real time. |
| `/api/v1/managers/transcripts` | `GET` | Query audited `faktri.msg/v1` inter-manager message transcripts. |
| `/api/v1/events` | `GET` (WS) | Unified live event bus pushing run updates, log lines, approvals, pause states, receipts, handoffs, and heartbeats. |
