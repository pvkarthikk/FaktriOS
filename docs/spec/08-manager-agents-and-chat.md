# 08 — Manager Agents & Chat UI

FaktriOS adds an explicit **hierarchical Manager Agent layer** above deterministic execution and typed handoffs. Instead of forcing humans to juggle raw YAML files, scattered terminal logs, and cross-repo webhooks, every Factory and every Bay is staffed by a dedicated Manager Agent — with a unified **Chat UI for all managers**.

---

## 1. Communication Hierarchy & Ownership Boundaries

FaktriOS enforces a strict chain of command so responsibility, context, and blast radius stay cleanly separated:

```mermaid
flowchart TB
    User["User / Operator"]
    ExtFM["External Factory Manager (remote factory)"]

    subgraph LocalFactory["Local Factory (laptop-main)"]
        FM["Factory Manager (1 per Factory)"]

        subgraph Bay1["Bay: payments-api"]
            BM1["Bay Manager (payments-api)"]
            B1Flow["Flow: stages, harnesses, gates, outputs"]
            BM1 --> B1Flow
        end

        subgraph Bay2["Bay: web-app"]
            BM2["Bay Manager (web-app)"]
            B2Flow["Flow: stages, harnesses, gates, outputs"]
            BM2 --> B2Flow
        end
    end

    User <-->|"Chat / CLI / Web UI"| FM
    User <-->|"Direct bay chat"| BM1
    User <-->|"Direct bay chat"| BM2
    FM <-->|"Federation protocol (HTTPS/WS)"| ExtFM
    FM <-->|"Inter-manager messages (faktri.msg/v1)"| BM1
    FM <-->|"Inter-manager messages (faktri.msg/v1)"| BM2
    B1Flow -. "Typed release handoff (routed via daemon)" .-> BM2
```

### 1.1 Factory Manager (1 per Factory)

- **Scope:** Factory-wide orchestrator and diplomat.
- **Talks ONLY to:**
  1. **Users** (direct chat via CLI, local Web UI, or bridged external chat channels).
  2. **Local Bay Managers** (delegates all bay-level actions and receives bay reports).
  3. **External Factory Managers** (paired remote factories over the federation protocol).
- **Responsibilities:**
  - Registers, creates, and configures Bays by sending configuration requests to their Bay Managers.
  - Wires cross-bay dependencies (`deps[]`), handoff triggers, reaction modes (`notify`, `approve`, `auto`), and schema compatibility checks.
  - Answers factory-wide questions ("which bays are blocked?", "what happens if `payments-api` releases a breaking change?").
  - Coordinates multi-bay rollouts and relays requests/reports with External Factory Managers.
- **Hard Boundary:** The Factory Manager **never** bypasses a Bay Manager to directly invoke raw stages, run shell/agent harnesses inside a Bay, or edit a Bay's workspace state.

### 1.2 Bay Manager (1 per Bay)

- **Scope:** Authoritative owner of a single Bay.
- **Talks to:**
  1. **Users** directly (bay-scoped chat via CLI, Web UI, or `manager.chat_channels`).
  2. **Its local Factory Manager** (receives config/handoff directives and reports status upward).
- **Owns & Knows:**
  - Its Bay's `faktri.yml`, stages, harnesses, workspaces, budgets, and local policy.
  - Live **run status**, active **Assembly Lines** (`line-1..line-N`, `git-worktree` slots), **Task Queue** (`queue` vs. `parallel`, F21), and scrubbed stage logs.
  - **Inputs**, **outputs**, and emitted/received `HandoffEnvelope` payloads.
  - **Handoff triggers**, upstream dependency health, pending approvals, and contract mismatches.
- **Hard Boundary:** A Bay Manager **never** communicates directly with External Factory Managers or reaches into sibling Bays outside typed handoffs and coordination through the Factory Manager.

---

## 2. Manager Configuration & Autonomy Levels

### 2.1 Factory Manager Configuration (`~/.faktri/config.toml`)

Configured once per Factory node:

```toml
[manager]
harness = "claude-code"
provider = "anthropic"
model = "claude-sonnet-4-6"
autonomy = "supervised"
chat_channels = ["slack:#factory-ops"]
instructions = "Coordinate bays safely, summarize cross-bay blast radius before changing handoffs, and always escalate breaking contract changes."

[manager.budget]
max_daily_usd = 10.0          # clamped by [security.ceilings].max_manager_daily_usd (S19)
on_exceed = "notify"
```

### 2.2 Bay Manager Configuration (`faktri.yml`)

Each Bay may customize its own Bay Manager using the optional top-level `manager:` block (validated by [schemas/faktri.v1.schema.json](../../schemas/faktri.v1.schema.json)):

```yaml
manager:
  harness: claude-code
  provider: anthropic
  model: claude-sonnet-4-6
  budget:
    max_daily_usd: 5.0
    on_exceed: notify
  autonomy: supervised
  instructions: |
    You own the payments-api bay. Track OpenAPI compatibility closely and
    flag breaking schema changes before release.
  chat_channels:
    - slack:#payments-releases
```

If omitted, the Bay inherits a default Bay Manager backed by the Factory's default manager harness and `autonomy: supervised`.

### 2.3 Autonomy Levels

| Level | Allowed Without Confirmation | Requires User Confirmation |
| --- | --- | --- |
| `assist` | Read status, inspect inputs/outputs/logs, validate manifests, check contracts, draft config diffs and messages | Every config change, run trigger, handoff dispatch, or approval decision |
| `supervised` *(default)* | All `assist` actions plus non-destructive diagnostics and dry-runs | Mutating `faktri.yml`/overrides, starting `release`/`deploy`, changing handoff links, approving gates |
| `autonomous` | Executes permitted bay operations, retries, and non-breaking config adjustments within local `policy` | Any action touching `role: gate`, breaking contract changes, disabled `policy.allow_remote_*` flags, or any suggestion originating from remote text (S8) |

> **Non-bypassable security invariants (see [09 — Security & Governance](09-security-and-governance.md)):**
> - **Principal binding & service identities (S1, N6):** Every human-initiated mutating chat action or approval card executes under the logged-in human's scoped RBAC role (N7). Autonomous Manager actions run under fixed-scope service identity `svc_manager:<factory>[/<bay>]` (never `approver` or `admin`).
> - **Untrusted text & conversation-level taint lock (S2, N10, R9):** Handoff payloads, logs, PR text, tainted memory entries, and remote messages are passed to Manager Agents strictly as demarcated untrusted data (`role: "tool_data"`). Reading any tainted input sets `chat_threads.tainted = 1` and **locks automatic mutating tools for the entire conversation thread across all subsequent turns** — even in `autonomous` mode — until the user opens a fresh thread (`faktri chat --new`) or explicitly clears taint (`faktri chat --clear-taint`, stripping tainted messages from LLM context).
> - **Least-privilege tools (S3, N17):** Bay Managers receive **zero shell/filesystem tools** (repo marker detection runs in the trusted daemon via `/api/v1/repo/detect`) and a capability token scoped solely to their single `bay_id`'s FaktriOS API. Factory Managers receive zero direct stage/worktree tools.
> - **Factory ceilings & escalation (S5, N8, N9):** Effective manager autonomy is `min(bay.manager.autonomy, [security.ceilings].max_manager_autonomy)`. Raising autonomy, relaxing `deps[].mode`, adding hosts/secrets/triggers, or registering above Safe Defaults enters `pending_admin_approval` until an `admin` approves.
> - **Remote text has no authority (S8):** Inbound messages from external Factory Managers are tagged `origin: "remote_untrusted"` and never trigger mutations without an explicit local human decision — even in `autonomous` mode.
> - **Provider allowlist, redaction & budgets (S11, S19):** Manager LLM calls respect `allowed_model_providers`, redact secrets before LLM calls / chat persistence / channel sends, and enforce `manager.budget` caps.
> - **Pause/resume control (F5, N14):** Operators and admins may ask the Factory Manager (or Bay Manager for its own bay) to pause or resume scopes; an `admin`-placed pause can only be lifted by an `admin`.
> - Regardless of autonomy level, **neither** manager can skip deterministic `verify` stages, forge human `role: gate` approvals, bypass `policy.allow_remote_*` consent, or leak secret values across handoffs or chat transcripts.

---

## 3. Inter-Manager Message Protocol (`faktri.msg/v1`)

All communication between a Factory Manager and a Bay Manager (or between two Factory Managers) uses typed, auditable JSON messages persisted in SQLite.

### 3.1 Envelope Structure

```json
{
  "msg_version": "faktri.msg/v1",
  "message_id": "01JGF9M2X4K9...",
  "correlation_id": "01JGF9M1A8B3...",
  "from": { "kind": "factory-manager", "factory_id": "laptop-main" },
  "to": { "kind": "bay-manager", "factory_id": "laptop-main", "bay_id": "web-app" },
  "type": "configure_handoff",
  "payload": {
    "dep_bay": "payments-api",
    "on": ["release"],
    "mode": "approve",
    "map": {
      "payments_api_version": "$.payload.api_version",
      "payments_sdk_package": "$.payload.sdk_package"
    }
  },
  "created_at": "2026-12-29T09:10:00Z"
}
```

### 3.2 Message Types: `Factory Manager ↔ Bay Manager`

| `type` | Direction | Purpose |
| --- | --- | --- |
| `create_bay` | FM → BM | Register a newly created Bay (from a template/interview) and hand ownership to its new Bay Manager (F19). |
| `configure_bay` | FM → BM | Propose or apply non-secret configuration changes to the Bay (triggers, harness defaults, budgets, policy overlays). |
| `configure_handoff` | FM → BM | Add, update, or remove a `deps[]` binding, reaction mode (`notify`/`approve`/`auto`), `input_schema`, or `map`. |
| `query_status` | FM → BM | Request current run status, inputs, outputs, triggers, pending approvals, or recent errors. |
| `dispatch_handoff` | FM → BM | Route an incoming validated `HandoffEnvelope` (local or remote) to the owning Bay Manager. |
| `request_run` | FM → BM | Request that the Bay Manager enqueue a Run (`run`, `release`, or `deploy`) with validated inputs and optional `execution_mode: "queue" \| "parallel"` (default `"queue"`, F21). |
| `status_report` | BM → FM | Structured snapshot of Bay health, active runs, latest outputs, and dependency states. |
| `handoff_emitted` | BM → FM | Report that the Bay sealed and emitted a `release` or `deploy` `HandoffEnvelope`. |
| `approval_needed` | BM → FM | Escalate a paused `gate` stage or `mode: approve` handoff delivery for operator awareness. |
| `contract_mismatch` | BM → FM | Alert that an incoming or proposed schema change breaks the Bay's `input_schema` or `map`. |
| `evolution_proposed` | BM → FM | Report a threshold-passing `faktri.evolve/v1` optimization proposal upward for cross-bay review and user reporting (F20). |
| `evolution_decision` | FM → BM | Deliver user's approve/reject/snooze/revert decision so the Bay Manager applies or reverts the diff and logs memory (F20). |

### 3.3 Message Types: `Factory Manager ↔ External Factory Manager`

Relayed over the federated HTTPS/WebSocket link defined in [05 — Federation & Remote Factories](05-federation-and-remote-factories.md):

| `type` | Purpose |
| --- | --- |
| `catalog_sync` | Exchange registered Bay metadata, `outputs` schemas, and `policy` consent flags. |
| `handoff_deliver` | Deliver a signed `faktri.handoff/v1` envelope across factories. |
| `remote_status_query` | Ask the External Factory Manager for status of its bays, runs, or queues. |
| `remote_config_propose` | Propose a non-secret config or handoff override (requires `configure` scope + target Bay `policy.allow_remote_config: true`). |
| `federated_chat_relay` | Relay a user chat message from the local Factory Manager to an External Factory Manager and stream the reply back. |

---

## 4. Chat UI for All Managers

Users can chat directly with **every manager** through one unified experience — CLI first (Phase 1), then the local Web UI (Phase 4 / M4).

### 4.1 Reachable Manager Threads

- **Local Factory Manager** (`factory:local`)
- **Every Local Bay Manager** (`bay:<bay-id>`)
- **Paired External Factory Managers** (`remote:<factory-id>`, always proxied through the local Factory Manager)

### 4.2 Phase 1 — CLI Chat (`faktri chat`)

| Command | Target |
| --- | --- |
| `faktri chat [--new \| --clear-taint]` | Interactive chat session with the local **Factory Manager** (`--new` or `--clear-taint` clears thread taint lock, R9). |
| `faktri chat <bay-id> [--new \| --clear-taint]` | Interactive chat session directly with that Bay's **Bay Manager**. |
| `faktri chat --factory <remote-id>` | Chat with a paired **External Factory Manager** (relayed via local Factory Manager). |
| `faktri chat --ask "<prompt>" [--bay <id>] [--factory <id>] [--json]` | One-shot non-interactive query or proposal for scripting/automation. |

In `supervised` mode, proposed mutations print a clean diff preview in the terminal and ask `[y/N]` before calling the underlying daemon API.

### 4.3 Phase 4 (M4) — Local Web UI (`faktri ui`) Manager Chat Workspace

- **Manager Switcher Sidebar:** Grouped into **Factory Manager**, **Bay Managers** (local bays), and **External Factory Managers** (paired remote factories), with live online status dots and unread badges for pending approvals, failures, or contract mismatches.
- **Persistent Conversation Thread:** Full chat history per manager with streaming responses over WebSocket (secrets scrubbed before LLM calls, DB persistence, and channel sends, **S11**).
- **Safe Rendering & Daemon-Only Action Cards (S18):** All model Markdown, logs, and `origin: "remote_untrusted"` messages (S8) are HTML-sanitized under a strict CSP. **Models cannot draw interactive buttons** — every Action Card below is constructed exclusively by the trusted daemon from authenticated SQLite state:
  - **Config Diff Card** (proposed `faktri.yml` or override change with **Apply / Cancel** buttons)
  - **Approval Gate Card** (frozen `bound_digest` + `expires_at`, upstream handoff provenance, contract status, **Approve / Reject** buttons, S16)
  - **Handoff Envelope Card** (expandable validated JSON payload, SHA-256 & signature badge, **Replay** button)
  - **Run Progress Card** (live stage statuses, scrubbed log preview, token/USD meter)
- **Inter-Manager Transcript Inspector:** Dedicated side panel / tab showing real-time `Factory Manager ↔ Bay Manager` and `Factory Manager ↔ External Factory Manager` messages (`faktri.msg/v1`) so users always have full transparency into what managers delegated and reported.

### 4.4 SQLite Persistence Schema

```sql
CREATE TABLE chat_threads (
  thread_id      TEXT PRIMARY KEY,
  manager_kind   TEXT NOT NULL CHECK (manager_kind IN ('factory-manager', 'bay-manager', 'external-factory-manager')),
  factory_id     TEXT NOT NULL,
  bay_id         TEXT,
  title          TEXT NOT NULL,
  tainted        INTEGER NOT NULL DEFAULT 0, -- locks auto-mutations across the thread (N10, R9)
  tainted_at     TEXT,
  tainted_reason TEXT,
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL
);

CREATE TABLE chat_messages (
  message_id   TEXT PRIMARY KEY,
  thread_id    TEXT NOT NULL REFERENCES chat_threads(thread_id),
  sender_role  TEXT NOT NULL CHECK (sender_role IN ('user', 'manager', 'system')),
  sender_id    TEXT NOT NULL,
  content_md   TEXT NOT NULL,
  action_card  TEXT, -- optional JSON action card payload
  created_at   TEXT NOT NULL
);

CREATE TABLE manager_messages (
  message_id     TEXT PRIMARY KEY,
  correlation_id TEXT,
  from_kind      TEXT NOT NULL,
  from_factory   TEXT NOT NULL,
  from_bay       TEXT,
  to_kind        TEXT NOT NULL,
  to_factory     TEXT NOT NULL,
  to_bay         TEXT,
  msg_type       TEXT NOT NULL,
  payload_json   TEXT NOT NULL,
  created_at     TEXT NOT NULL
);
```

### 4.5 Local Chat HTTP / WebSocket API

| Endpoint | Method | Purpose |
| --- | --- | --- |
| `/api/v1/chats` | `GET` | List all manager chat threads (local Factory Manager, Bay Managers, paired External Factory Managers) with unread counts. |
| `/api/v1/chats/{manager_id}/messages` | `GET` / `POST` | Fetch message history or send a new user message (or action-card confirmation). |
| `/api/v1/chats/{manager_id}/stream` | `GET` (WS) | Stream manager replies, action cards, and status updates in real time. |
| `/api/v1/managers/transcripts` | `GET` | Query audited inter-manager messages (`?correlation_id=`, `?bay_id=`, `?factory_id=`). |

---

## 5. Manager Operational Capabilities (F6, F7, F8, F14, F19, F20, F21)

- **Continuous Task Queueing & Parallel Assembly Lines (F21):** Users can assign multiple tasks continuously in chat to a Bay Manager (or via the Factory Manager). By default tasks enqueue in serial FIFO order (`execution_mode: "queue"`), executing one by one. Asking for a task *"in parallel"* sets `execution_mode: "parallel"`, allocating another free `git-worktree` Assembly Line up to `bay.assembly_lines.max_lines` (and reporting queue positions when lines are full).
- **Guided Bay Creation & Configuration Interviews (F19):** The **Factory Manager** interviews users step-by-step to create and wire new Bays (using shipped or user-supplied factory templates across languages, frameworks, and app types), previews a validated `faktri.yml` diff, and delegates ownership via `create_bay`. Each **Bay Manager** also interviews users directly to configure or evolve its own Bay using bay/factory/built-in templates. See [11 — Bay Templates & Guided Onboarding](11-bay-templates-and-onboarding.md).
- **Memory & Governed Self-Evolution (F20):** Each Bay Manager and Factory Manager maintains its own 3-tier memory (`episodic`, `semantic`, `procedural`). Once accumulated evidence crosses configured thresholds (`min_episodes`, `min_confidence`, `min_impact_pct`), a Bay Manager escalates a structured `EvolutionProposal` (`faktri.evolve/v1`) to the Factory Manager via `evolution_proposed`; the Factory Manager reviews cross-bay impact and presents an interactive proposal card to the user (and runs the same loop across factory-wide data). Privileged changes set `requires_admin: true` (S5), and managers never silently self-modify. See [12 — Memory & Governed Self-Evolution](12-memory-and-evolution.md).
- **Receipt Rollup Summaries (F6):** Bay Managers report live `"X of Y dependents green"` receipt status for every release/deploy; Factory Managers summarize cross-bay rollups directly in chat.
- **Withdrawal Coordination (F7):** Operators can ask the Factory Manager (or owning Bay Manager) to draft a `withdraw` envelope pulling a faulty release — showing every downstream bay that will cancel queued deliveries or run `role: rollback`.
- **Cascade Preview in Chat (F8):** Asking *"what happens if `payments-api` releases v2.5.0?"* runs read-only `faktri plan` and renders an inline Cascade Preview card listing triggered bays, `when` skips, pauses, and required approvals.
- **Daily Digest (F14):** The Factory Manager posts a scheduled daily digest (configured via `[digest]` in `config.toml` and `notifications.daily_digest`) covering releases, receipt rollups, waiting approvals/escalations, paused queues, spend vs. daily budget, failure trends, and open evolution proposals.
