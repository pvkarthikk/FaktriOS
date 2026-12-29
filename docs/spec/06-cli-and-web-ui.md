# 06 — CLI & Local Web UI

FaktriOS ships **CLI-first (Phase 1)** followed by a **local self-hosted Web UI (Phase 4 / M4)** served directly from the daemon (`faktri ui`). Both talk to the exact same local daemon HTTP/WebSocket API so there is zero behavioral drift.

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
| `faktri admin init` | `[--user <id>] [--profile solo\|team]` | Bootstrap initial `admin`, one-time offline recovery key (R14), and governance profile (`solo`/`team`, R1). Refuses re-run once initialized. |
| `faktri admin recover` | `--user <id>` | Break-glass admin recovery (daemon stopped + offline recovery key); rotates key, logs `admin_break_glass_recovery` audit event & alerts (R14). |
| `faktri login` / `logout` / `whoami` | `[--user <id>] [--oidc]` | Authenticate CLI session (OS keychain token), revoke session, or print active principal/role (S1). |
| `faktri users` | `list \| add <id> --role <r> \| grant\|revoke <id> --role <r> [--bay <id> \| --env <bay>/<env>] \| link-chat <id> <provider>:<uid> \| rm <id>` | Admin-only principal, scoped RBAC role bindings (no self-approval in `team` profile, N7, R1), and chat ID mapping management (S1). |
| `faktri init` | `[dir] [--bay <id>] [--template <name>]` | Scaffold a valid `faktri.yml` and `.faktri/outputs/` directory in a repository. |
| `faktri bay create` | `[--guided] [--template <id>] [--lang <l>] [--framework <f>] [--app <a>] [--path <dir>]` | Create a new Bay manually, from a curated v1 template, or via a Factory Manager interview (F19, N18). |
| `faktri template` | `list \| show <id> \| add <name> <path\|git-url> [--commit <sha> --sha256 <hash>] \| update <name> \| diff <bay> \| upgrade <bay> \| rm <name> \| validate <path>` | Browse built-ins, `admin`-pin/update Git template packs (N15), or 3-way diff/upgrade Bays (F19, N19). |
| `faktri register` | `[path] [--scan <repo-dir>]` | Register a Bay (or `--scan` a monorepo, F11); exceeding Safe Defaults pauses in `pending_admin_approval` (N8). |
| `faktri validate` | `[path] [--all] [--strict] [--tier v1-core] [--ci] [--format <fmt>]` | Validate `faktri.yml` against `faktri.v1.schema.json`, check S2/S3/S4 rules, and detect DAG cycles (stateless in `--ci`, G1). |
| `faktri check-contracts` | `[bay-id] [--strict] [--against <ref>] [--ci] [--manifests <glob>] [--counts-only] [--format github-pr-comment\|gitlab-mr\|json\|sarif]` | Compare Provider `outputs` (schema or adapter, G2) against Dependent `input_schema`/`map`; runs daemonless in `--ci` (G1). |
| `faktri plan` | `<bay-id> [--event <e>] [--payload <file>] [--ci] [--manifests <glob>] [--counts-only] [--format <fmt>]` | Read-only cascade preview listing downstream bays, `when` filters, pauses, and approvals (daemonless in `--ci`, F8, G1). |
| `faktri changeset` | `create --title <t> --bays <a,b> \| status <id> \| list \| abort <id>` | Create and track a linked change set; abort before first merge (`operator`+, G6). Approvals go through `faktri approve`. |
| `faktri rollout` | `<bay> [status \| continue \| pause \| withdraw] [--release <tag>]` | Inspect or steer a staged rollout (`continue`/`pause`/`withdraw` need `operator`+, G7). |
| `faktri impact` | `<bay> [--pr <number\|url>] [--post] [--counts-only] [--format github-pr-comment\|gitlab-mr\|json]` | Compute (and optionally post) the dependents-impact report for a provider PR; `--counts-only` hides private dependent names on public repos (G8, T5). |
| `faktri attest` | `export <handoff-id> --format in-toto-slsa-v1\|cloudevents-1.0 [--out <file>] \| verify <file>` | Export a sealed envelope as an in-toto/SLSA DSSE attestation or CloudEvents JSON, or verify one (G9). |
| `faktri trace` | `<root-run-id> [--format tree\|otlp-json]` | Show the cascade trace from first trigger to last receipt (G10). |
| `faktri discover` | `[--bay <id> \| --all] [--include-external --only <pattern>] [--apply]` | Propose `deps[]` from `package.json`, `go.mod`, `Cargo.toml` across registered bays; `--apply` opens the guided diff flow, never a silent write (G12). |
| `faktri badge` | `<bay> [--release <tag>] [--format text\|markdown\|json]` | Print the release status line, e.g. `v2.4.0 · 3 of 3 dependents green` (G14). |
| `faktri preflight` | `<bay-id> [--ref <git-ref>] [--payload <file>] [--dependents <list>] [--allow-agent-build]` | Run dependent bays' build/verify against the release candidate before releasing (`"3 of 3 dependents pass"`, zero secrets, G3, N12). |
| `faktri simulate-handoff` | `<bay-id> --from <alias> --payload <file>` | Test a Dependent Bay (`build`/`verify` only; zero secrets; stops before `land`/`release`/`deploy`/`rollback`, F9, N12). |
| `faktri withdraw` | `<bay-id> <handoff-id> [--reason <text>]` | Emit a `withdraw` handoff pulling a prior release and triggering dependent cancellations/rollbacks (F7, N11). |
| `faktri promote` | `<bay-id> <run-id\|commit> --to <env>` | Promote a verified build to the next environment with per-environment approval gates (F12). |
| `faktri policy approve` | `<bay-id> [--diff]` | Admin-only command approving a Bay's privilege escalation baseline (`pending_admin_approval`, S5, N8, N9). |
| `faktri trust` | `<bay-id> [--diff]` | Explicitly trust initial or changed `faktri.yml` hash on `bay.repo.trusted_branch` (S13). |
| `faktri keys` | `list \| rotate \| revoke <key-id>` | Manage OS-keystore Factory Ed25519 signing keys with retiring grace window and revocation (S6). |
| `faktri audit` | `list [--actor <id>] [--action <t>] [--since <d>] \| verify [--anchor <url\|file>]` | Query append-only audit log and verify SHA-256 hash chain + Ed25519 checkpoints (optional external anchor, S17, R15). |
| `faktri data` | `purge [--bay <id>] [--before <date>] [--scope logs\|chat\|artifacts\|worktrees\|memory]` | Securely delete expired logs, chat, artifacts, retained worktrees, or memory (`secure_delete` + `VACUUM`, S12, R7). |
| `faktri pause` | `--factory \| --bay <id> \| --link <src->dst> [--cancel-running] [--reason <text>]` | Pause execution (graceful drain or `--cancel-running`); admin pause cannot be lifted by operators (F5, N14). |
| `faktri resume` | `--factory \| --bay <id> \| --link <src->dst>` | Resume a paused scope and drain queued handoffs in order (`admin` required if paused by `admin`, F5, N14). |
| `faktri graph` | `[--format ascii\|dot\|mermaid\|json] [--include-remote]` | Render the multi-bay and multi-factory dependency graph with reaction modes, conditions, and pause badges. |
| `faktri run` | `<bay-id> [--input <json\|@file>] [--ref <git-ref>] [--mode queue\|parallel \| --parallel] [--stack \| --wait-merge] [--dry-run] [--wait]` | Start a Bay run via `cli` trigger (defaults to `queue` one-by-one; `--parallel` allocates a free Assembly Line, F21). |
| `faktri release` | `<bay-id> [--ref <git-ref>] [--input <json\|@file>] [--mode queue\|parallel \| --parallel] [--wait]` | Execute a Bay's flow through its `role: release` stage and emit a typed `release` handoff (F21). |
| `faktri deploy` | `<bay-id> [--ref <git-ref>] [--input <json\|@file>] [--mode queue\|parallel \| --parallel] [--wait]` | Execute a Bay's flow through its `role: deploy` stage and emit a typed `deploy` handoff (F21). |
| `faktri queue` | `<bay-id> [list \| cancel <run-id>]` | Inspect active Assembly Lines (`line-1..line-N`) and FIFO waiting queue for a Bay, or cancel a queued task (`operator`+, F21). |
| `faktri approve` | `<approval-id> [--expected-digest <sha>] [--note <text>]` | Approve a paused combined `run_review`, `gate`, `mode: approve` handoff, or `protected_path_change` diff bound to its frozen digest (human-only CLI/UI/chat, never MCP; S1, S16, N2, N5, R1). |
| `faktri reject` | `<approval-id> [--reason <text>]` | Reject a paused gate, handoff, or protected-file diff (human `approver`/`admin`, S1, N2). |
| `faktri replay` | `<handoff-id> [--bay <bay-id>]` | Re-dispatch an immutable stored `HandoffEnvelope` to a Dependent Bay (or retry a dead-letter delivery). |
| `faktri metrics` | `[bay-id] [--since 7d] [--json]` | Show spend per bay/day, lead time, failure rate, repair recovery, and budgets (F13). |
| `faktri memory` | `list \| show <id> \| pin <id> \| approve-playbook <id> \| forget <id>` | Inspect, pin (bounded max `365d`), approve tainted playbooks (R6), or forget scoped memories (F20, R7). |
| `faktri evolve` | `list \| show <id> \| approve <id> \| reject <id> \| snooze <id> \| revert <id>` | Review daemon-graded proposals, start a local trial overlay, adopt via `git-land` PR + `faktri trust`, or revert (F20, R3, R4). |
| `faktri doctor` | `[--fix]` | Diagnose SQLite integrity, audit chain (S17), key expiry (S6), orphaned worktrees, sandbox readiness, harness CLIs, ACLs, clock skew, and queues (F15). |
| `faktri backup` | `create [--out <path>] \| restore <file> [--dry-run] [--confirm-state-rollback]` | **`admin`-only** mandatory encrypted SQLite backup and rollback-checked audited restore (F15, S12, N20). |
| `faktri mcp serve` | `[--stdio \| --http <addr>] [--bay <id>]` | Run authenticated MCP server **capped at `operator`** (no gate approvals, port `7422` blocked in sandboxes; F18, N2). |
| `faktri status` | `[bay-id] [--lines] [--queue] [--approvals] [--dlq] [--paused] [--remotes]` | Show active runs, Assembly Lines (`--lines`), queued tasks (`--queue`), repair rounds, receipt rollups (`2 of 3 green`), approvals, paused queues, DLQ, and remotes (F21). |
| `faktri logs` | `<run-id> [--stage <id>] [--round <n>] [--follow]` | Stream or inspect scrubbed stdout/stderr logs for a local or remote run (per repair round). |
| `faktri chat` | `[bay-id] [--factory <id>] [--new \| --clear-taint] [--ask <prompt>]` | Chat with the Factory Manager, a Bay Manager, or External Factory Manager (`--new`/`--clear-taint` clears thread taint lock, R9). |
| `faktri daemon` | `start \| stop \| status` | Manage the local FaktriOS daemon (scheduler, webhook listener, outbox/inbox worker, federation stream). |
| `faktri remote init` | `--id <factory-id> [--listen <addr>] [--scopes <list>]` | Initialize this Factory for incoming federation pairing and print an invite URI. |
| `faktri remote add` | `<name> <invite-uri>` | Enroll a remote Factory with this Host Factory. |
| `faktri remote approve` | `<peer-id> [--scopes <list>]` | Approve a pending inbound pairing request (`admin` only). |
| `faktri remote list` | `[--json]` | List paired remote Factories with status, last heartbeat, bay count, and scopes. |
| `faktri remote config` | `show <factory/bay> \| set <factory/bay> <key=val> \| reset <factory/bay>` | Inspect, push (opt-in, S9 allowlist), or reset non-secret remote config overrides. |
| `faktri remote rotate-token` | `<peer-id>` | Rotate a paired peer's OS-keystore bearer token (`admin` only, S6). |
| `faktri remote revoke` / `rm` | `<name>` | Immediately revoke peer tokens/WS streams or unpair a remote Factory (`admin` only, S6). |
| `faktri ui` | `[--port 7421] [--no-open]` | Launch the authenticated local Web UI served by the daemon (Phase 4 / M4). |

---

## 2. Phase 4 (M4) — Local Web UI (`faktri ui`)

The Web UI is a single-page app compiled to static assets and embedded inside the FaktriOS binary (`http://127.0.0.1:7421` by default). **Login is mandatory** — all endpoints enforce authenticated session cookies (`HttpOnly`, `SameSite=Strict`), CSRF tokens, `Host`/`Origin` allowlists (anti-DNS-rebinding), and RBAC roles (S1, S18). Model/remote content is HTML-sanitized under a strict CSP, models cannot draw Approve buttons (Action Cards are daemon-constructed), and binding beyond loopback refuses startup without TLS 1.3 + `Secure` cookies + HSTS (S18).

### Core Views

| View | Key Capabilities |
| --- | --- |
| **Manager Chat Workspace** | Unified chat UI for **all managers** — local Factory Manager, every Bay Manager, and paired External Factory Managers — with unread badges, streaming replies, and inline action cards (config diffs, interview forms, evolution proposals, approval gates, handoff envelopes, pause/resume controls, daily digest, run progress). |
| **Guided Bay Setup & Template Picker** | Filterable template catalog (`lang × framework × app_type` + `builtin` / `factory` / `bay` user templates) paired with Factory/Bay Manager interview cards and live `faktri.yml` diff preview (F19). |
| **Memory & Evolution Center** | Scoped episodic timeline, distilled semantic facts with confidence bars, versioned playbooks, threshold-gated Evolution Proposal Cards (`Evidence`, `Diff`, `Projected Impact`), and active trial scorecards with revert (F20). |
| **Inter-Manager Transcript Inspector** | Audited side panel showing live `Factory Manager ↔ Bay Manager` and `Factory Manager ↔ External Factory Manager` (`faktri.msg/v1`) exchanges. |
| **Multi-Factory Topology DAG & Cascade Preview** | Interactive graph grouping Bays by Factory node (local + remote); edges show `release`/`deploy`/`withdraw`, `when` filter, `notify`/`approve`/`auto`, **Pause/Resume toggle with queued count badge** (F5), and **Cascade Preview** overlay (F8). |
| **Bay Flow Inspector, Assembly Lines & Task Queue** | Visual DAG of a single Bay's stages (`build`, `verify`, `gate`, `land`, `release`, `deploy`, `rollback`), live **Assembly Lines (`line-1..line-N`)** side-by-side (each showing its `git-worktree`, stage, and budget), interactive **Task Queue** (continuous submission in `queue` or `parallel` mode, cancel queued tasks, F21), `repair` loop indicator, `produces`/`consumes` artifacts (F10), and **Environment Promotion Pipeline** (`staging` → `production`, F12). |
| **Handoff Ledger & Receipt Rollup Viewer** | Searchable timeline of emitted/received `HandoffEnvelope` records, **Receipt Rollup Badges (`2 of 3 dependents green`, F6)**, SHA-256 + Ed25519 badge, structured `approver` provenance, **Withdraw**, and **Replay**. |
| **Cost & Delivery Dashboard** | Per-bay and per-day spend vs. budgets, lead time, failure rate, first-pass vs. repair recovery rate, and approval wait times (F13). |
| **Change Sets & Rollouts** | Linked-PR board (merge order, bundle approval, partial-failure revert drafts, G6) and wave timeline with receipt colors, threshold meter, and release badge (G7, G14); cascade trace view (G10). |
| **Approval & Escalation Inbox** | Unified queue for (a) paused `run_review` / `gate` / `mode: approve` handoffs with **Pre-Flight Scorecard (`"3 of 3 dependents pass"`, G3)**, **sanitized Migration Brief diff (G5)**, and reminder/escalation timers (F14), and (b) **Admin Privilege Escalation** requests (`pending_admin_approval`, `admin` only, S5). |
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
| `/api/v1/templates` | `GET` / `POST` | List built-in and user templates or register a pinned template pack (`admin` for Git packs, F19, N15). |
| `/api/v1/repo/detect` | `POST` | Daemon-executed bounded read-only repo marker detection feeding guided interviews (S3, N17). |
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
| `/api/v1/keys` / `/api/v1/keys/rotate` / `/api/v1/keys/{id}/revoke` | `GET` / `POST` | List, rotate, or revoke OS-keystore Factory signing keys (`admin` for mutations, S6). |
| `/api/v1/bays/{id}/trust` | `POST` | Explicitly trust initial or changed `faktri.yml` hash on `trusted_branch` (`operator`+, S13). |
| `/api/v1/audit` / `/api/v1/audit/verify` | `GET` | Query append-only `audit_events` or verify hash chain + Ed25519 checkpoints (`viewer`+, S17). |
| `/api/v1/data/purge` | `POST` | Securely delete expired logs, chat, artifacts, or retained worktrees (`admin`, S12). |
| `/api/v1/bays` | `GET` / `POST` | List or register local Bays (plus cached remote Bays with `?include_remote=true`). |
| `/api/v1/bays/{id}/plan` | `POST` | Run read-only cascade preview across downstream bays (F8). |
| `/api/v1/changesets` | `GET` / `POST` | List or create linked change sets (`viewer`+ / `operator`+, G6). |
| `/api/v1/changesets/{id}` | `GET` / `DELETE` | Set detail with member PRs, merge order, bundle approval; `DELETE` aborts before first merge (G6). |
| `/api/v1/bays/{id}/rollout` | `GET` / `POST` | Rollout waves and receipts; `POST` actions `continue`, `pause`, `withdraw` (`operator`+, G7). |
| `/api/v1/bays/{id}/impact` | `POST` | Compute the PR impact report (`operator`+, G8). |
| `/api/v1/handoffs/{id}/attestation` | `GET` | Download the DSSE/in-toto or CloudEvents export (`viewer`+, `?format=`, G9). |
| `/api/v1/traces/{root_run_id}` | `GET` | Cascade trace tree (`viewer`+, G10). |
| `/api/v1/discover` | `POST` | Produce dependency proposals (`operator`+, G12). |
| `/api/v1/bays/{id}/badge` | `GET` | Shields-style JSON for a release badge (authenticated, G14). |
| `/v1/trackers/{bay}/{trigger}` | `POST` | Signed tracker webhook intake for `github-issue`/`jira`/`linear` triggers (G11). |
| `/api/v1/bays/{id}/preflight` | `POST` | Run zero-secret downstream pre-flight verification across dependents (`operator`+, G3). |
| `/api/v1/bays/{id}/simulate-handoff` | `POST` | Run isolated simulated handoff test (F9). |
| `/api/v1/bays/{id}/withdraw` | `POST` | Emit a `withdraw` envelope superseding a prior release (`operator`+, F7). |
| `/api/v1/bays/{id}/promote` | `POST` | Promote a verified build to the next environment (`operator`+, F12). |
| `/api/v1/graph` | `GET` | Return nodes, edges, pause badges, cycle status, and contract compatibility badges. |
| `/api/v1/bays/{id}/runs` | `GET` / `POST` | List runs or enqueue a new run for a Bay (`execution_mode: "queue" \| "parallel"`, default `"queue"`; `operator`+ for `POST`, F21). |
| `/api/v1/bays/{id}/queue` | `GET` | List active Assembly Lines (`line-1..line-N`) and waiting task queue for a Bay (`viewer`+, F21). |
| `/api/v1/bays/{id}/queue/{run_id}` | `DELETE` | Cancel a pending queued task before it starts (`operator`+, F21). |
| `/api/v1/runs/{id}` | `GET` | Run detail, stage statuses, repair rounds, landing PR metadata, artifacts, and emitted outputs. |
| `/api/v1/runs/{id}/cancel` | `POST` | Cancel an active run (`operator`+). |
| `/api/v1/handoffs` | `GET` | Filterable handoff ledger (direction, bay, event, status). |
| `/api/v1/handoffs/{id}/receipts` | `GET` | Fetch result receipts and `"X of Y green"` rollup for a handoff (F6). |
| `/api/v1/handoffs/{id}/replay` | `POST` | Replay an immutable handoff envelope (`operator`+). |
| `/api/v1/approvals` | `GET` | Pending approval queue (`gate` stages and `mode: approve` deliveries) with `bound_digest` and `expires_at` (S16). |
| `/api/v1/approvals/{id}/decision` | `POST` | Submit `{ decision: "approve" \| "reject", expected_digest, note }` (`approver`/`admin` only; `409` on digest mismatch/superseded/expired, S16). |
| `/api/v1/metrics` | `GET` | Query cost & delivery metrics and daily budget utilization (F13). |
| `/api/v1/doctor` | `GET` | Run health diagnostics (`faktri doctor`, F15). |
| `/api/v1/backups` | `GET` / `POST` | List or create mandatorily encrypted SQLite backups (`admin`, F15, S12, N20). |
| `/api/v1/remotes` | `GET` / `POST` | List or pair remote Factories (`admin` for `POST`). |
| `/api/v1/chats` | `GET` | List all manager chat threads (local Factory Manager, Bay Managers, paired External Factory Managers). |
| `/api/v1/chats/{manager_id}/messages` | `GET` / `POST` | Fetch conversation history or send a message / action-card confirmation. |
| `/api/v1/chats/{manager_id}/stream` | `GET` (WS) | Stream manager replies and inline action cards in real time. |
| `/api/v1/managers/transcripts` | `GET` | Query audited `faktri.msg/v1` inter-manager message transcripts. |
| `/api/v1/events` | `GET` (WS) | Unified live event bus pushing run updates, log lines, approvals, pause states, receipts, handoffs, and heartbeats. |
