# 01 — Overview & Domain Model

## 1. Vision & Problem Statement

Modern software delivery spans multiple repositories, services, packages, and machines. While AI coding agents make single-repo changes cheap, coordinating work **across dependent repositories** still fails in predictable ways:

1. **Untyped handoffs:** CI webhooks notify downstream repos with bare commit SHAs or ad-hoc blobs, forcing manual triage or fragile shell glue.
2. **Runner lock-in:** Teams want different harnesses per project (e.g., Claude Code on a backend API, Codex on a frontend, plain Docker/shell on a schema repo) without rebuilding orchestration.
3. **Disconnected machines:** Engineers run build loops across laptops, LAN workstations, and cloud VMs with no unified view of which bay released or why a downstream bay failed.
4. **Unverified autonomy:** Letting coding agents merge or trigger downstream deploys without deterministic gates or configurable human approval creates cascading breakages.

**FaktriOS** solves this by modeling software delivery as a network of independent **Bays** running inside one or more federated **Factories**. Each Bay declares its own flow in `faktri.yml` and wires explicit, JSON-Schema-validated release/deploy handoffs to the Bays it depends on.

---

## 2. Core Entities

```mermaid
flowchart LR
    User["User / Operator"]

    subgraph HostFactory["Factory (host: laptop-main)"]
        FM["Factory Manager"]
        BMA["Bay Manager (payments-api)"]
        BMB["Bay Manager (web-app)"]
        BayA["Bay: payments-api (provider)"]
        BayB["Bay: web-app (dependent / parent)"]
        Ledger["SQLite Ledger + Outbox/Inbox"]

        FM <-->|"faktri.msg/v1"| BMA
        FM <-->|"faktri.msg/v1"| BMB
        BMA --> BayA
        BMB --> BayB
        BayA -- "release handoff (faktri.handoff/v1)" --> Ledger
        Ledger -- "mode: approve" --> BMB
    end

    subgraph RemoteFactory["Remote Factory (build-box)"]
        ExtFM["External Factory Manager"]
        BMC["Bay Manager (design-tokens)"]
        BayC["Bay: design-tokens (provider)"]
        ExtFM <-->|"faktri.msg/v1"| BMC
        BMC --> BayC
    end

    User <-->|"Chat / CLI / Web UI"| FM
    User <-->|"Direct bay chat"| BMA
    User <-->|"Direct bay chat"| BMB
    FM <-->|"HTTPS/WS federation"| ExtFM
    BayC -- "signed handoff (mode: auto)" --> Ledger
```

| Entity | Responsibility | Lifecycle / Persistence |
| --- | --- | --- |
| **Factory** | Local daemon hosting a registry of Bays, credentials, SQLite ledger, HTTP/WS API, and remote peer table. Identified by a unique `factory_id` slug and Ed25519 keypair. | Persistent node config (`~/.faktri/config.toml` or `$FAKTRI_HOME`). |
| **Factory Manager** | Single manager agent per Factory. Configures Bays and cross-bay handoffs; talks **only** to users, local Bay Managers, and external Factory Managers (never bypasses Bay Managers to run stages directly). | Configured in `~/.faktri/config.toml`; messages stored in SQLite. |
| **Bay** | A single repo/project directory containing `faktri.yml`. Owns its `manager`, `harnesses`, `triggers`, `deps`, `inputs`, `outputs`, `flow`, `notifications`, and `policy`. | Registered in a Factory; version-controlled in Git. |
| **Assembly Line** | One isolated execution slot (`line-1` .. `line-N`) inside a Bay, each running a single task inside its own `git-worktree` and sandbox up to `bay.assembly_lines.max_lines` (F21). | Tracked in SQLite `assembly_lines`; worktree cleaned on finish or merge wait. |
| **Bay Manager** | Dedicated owner agent per Bay. Owns its Bay, knows live status/inputs/outputs/handoff triggers, and talks directly to users and its Factory Manager (never directly to external Factory Managers). | Configured via `manager:` in `faktri.yml` (or inherited default). |
| **Principal** | Authenticated human identity with scoped RBAC roles (`factory`, `bay`, `environment`; audited self-review allowed in `solo` for ordinary work only, independent non-self review required in `team` and for every linked change-set member in both profiles, N7) or fixed-scope non-human service identity (`svc_cron`, `svc_git`, `svc_handoff`, `svc_manager`; never `approver`/`admin`, N6). | Stored in SQLite `principals`, `principal_role_bindings` & `sessions`. |
| **PauseState** | Operator/admin pause scope targeting a `factory`, `bay`, or single `dep` link with defined trigger semantics and admin pause lock (F5, N14). | Stored in SQLite `pause_states`. |
| **Environment** | Named deployment target (e.g., `staging`, `production`) defining promotion order, approver gates, and scoped secrets (F12). | Defined in `faktri.yml`. |
| **Flow** | A directed acyclic graph (DAG) of **Stages** executed during a Run. | Defined in `faktri.yml`. |
| **Stage** | One unit of work with a `role` (`build`, `verify`, `gate`, `land`, `release`, `deploy`, `rollback`) executed by a **Harness**. | Defined in `faktri.yml`; recorded per Run. |
| **Harness** | Execution adapter translating a Stage invocation into a deterministic command, container run, agent session, git landing step, or human gate pause. | Built-in or external JSON-RPC plugin. |
| **Trigger / Channel** | Inbound event source (`cli`, `git`, `webhook`, `cron`, `slack`, `discord`, `telegram`, or `bay-handoff`) and outbound notification sink. | Configured per Bay; routed by Factory daemon. |
| **Handoff** | Typed JSON payload wrapped in a `faktri.handoff/v1` envelope emitted on `release`, `deploy`, or `withdraw` (F7). | Immutable row in SQLite ledger with SHA-256 digest and optional Ed25519 signature. |
| **Result Receipt** | Immutable `faktri.receipt/v1` message sent by a Dependent Bay back to its Provider Bay reporting pass/fail outcome (F6). | Stored in SQLite `handoff_receipts`. |
| **MemoryStore** | Scoped 3-tier memory (episodic, semantic, procedural) owned independently by each Bay and each Factory (F20). | Stored in SQLite `memory_episodes`, `memory_facts`, `memory_playbooks`. |
| **EvolutionProposal** | Threshold-gated, evidence-backed `faktri.evolve/v1` optimization diff reported upward (`Bay Manager → Factory Manager → User`) with trial tracking and rollback (F20). | Stored in SQLite `evolution_proposals`. |
| **Run** | One concrete execution of a Bay's Flow, bound to a trigger source, validated input payload, sandboxed workspace snapshot, and stage results. | State-tracked in SQLite ledger with streamed logs. |

---

## 3. Dependency Graph Semantics & Cycle Detection

A Bay declares what it depends on via `deps[]`:

- **Local reference:** `bay: payments-api` resolves to the Bay with ID `payments-api` on the same Factory.
- **Remote reference:** `bay: build-box/design-tokens` resolves to Bay `design-tokens` hosted on paired remote Factory `build-box`.
- **Event direction:** Dependencies point from **Dependent (Parent) Bay → Provider (Upstream) Bay** in configuration, while **notifications and payloads flow Provider → Dependent** at runtime.

### Validation Rules
1. **No self-dependency:** A Bay cannot list its own `<bay-id>` (or `<own-factory-id>/<bay-id>`) in `deps`.
2. **Global DAG acyclicity:** `faktri validate` and `faktri graph` run Kahn's topological sort across all locally registered Bays (and cached remote Bay catalogs). Any cycle across local or federated edges is rejected with exit code `2`.
3. **Unresolved remote refs:** If a remote Factory is paired but currently offline, validation warns against the last synced catalog rather than hard-failing local edits; `faktri check-contracts --strict` turns unresolved refs into errors.
4. **Fan-out & fan-in:** One Provider Bay release may notify N Dependent Bays independently. Each Dependent Bay applies its own `when`, `mode`, `debounce`, `concurrency`, and `deps_sync` (`any` or `all`) rules.

---

## 4. State Machines

### 4.1 Run Lifecycle

```mermaid
stateDiagram-v2
    [*] --> Pending : Triggered (CLI / Channel / Handoff)
    Pending --> PendingAdminApproval : Privilege escalation detected (S5)
    PendingAdminApproval --> Queued : Admin policy approve
    PendingAdminApproval --> Rejected : Admin denied
    Pending --> WaitingApproval : mode=approve or gate stage
    WaitingApproval --> Queued : Approved by approver/admin
    WaitingApproval --> Rejected : Rejected or timed out
    Pending --> Queued : mode=auto or direct trigger
    Queued --> Running : Assembly line acquired + sandboxed worktree ready (F21)
    Running --> Repairing : verify failed with repair loop (F2)
    Repairing --> Running : Repair round started (max_rounds)
    Repairing --> Failed : max_rounds exhausted or immutable_path_modified
    Running --> Landing : role=land (branch / PR / merge, F1)
    Landing --> AwaitingMerge : PR opened (frees assembly line, N4)
    AwaitingMerge --> Queued : PR merged (re-acquires line at merge_commit)
    Landing --> Running : Landed (commit SHA bound)
    Landing --> Failed : Merge conflict / push error
    Running --> WaitingApproval : Reached gate stage
    Running --> Succeeded : All required stages passed
    Running --> Failed : Stage failed (retries exhausted)
    Running --> Canceled : User cancel or concurrency policy
    Succeeded --> [*]
    Failed --> [*]
    Rejected --> [*]
    Canceled --> [*]
```

### 4.2 Handoff Delivery Lifecycle

```mermaid
stateDiagram-v2
    [*] --> Validated : Output matches producer schema
    Validated --> QueuedOutbox : Written to immutable ledger
    QueuedOutbox --> Delivered : Local dispatch or remote 2xx ACK
    QueuedOutbox --> Retrying : Remote offline / transient error
    Retrying --> Delivered : Backoff retry succeeds
    Retrying --> DeadLetter : Max attempts exceeded
    Delivered --> FilteredOut : dep.when evaluated false (F4)
    Delivered --> PausedQueued : Factory, bay, or link paused (F5)
    PausedQueued --> AwaitingApproval : Resumed (mode=approve)
    PausedQueued --> RunTriggered : Resumed (mode=auto)
    Delivered --> NotifiedOnly : Consumer mode=notify
    Delivered --> AwaitingApproval : Consumer mode=approve
    Delivered --> WaitingSync : deps_sync=all waiting on peers (F3)
    WaitingSync --> RunTriggered : All required fresh handoffs arrived
    Delivered --> RunTriggered : Consumer mode=auto
    AwaitingApproval --> RunTriggered : Approved
    AwaitingApproval --> Dismissed : Rejected
    DeadLetter --> QueuedOutbox : Manual replay (faktri replay)
```

---

## 5. Explicit Non-Goals for v1

To keep v1 focused, reliable, and implementable as a single cohesive system, the following are **out of scope**:

- **Multi-tenant SaaS billing/hosting:** v1 targets self-hosted CLI + local daemon + federated peer factories owned by a team or developer.
- **Built-in cloud VM/sandbox provisioning:** FaktriOS runs on the host machine's local filesystem, `git-worktree`, or Docker engine; remote cloud sandboxes are delegated to Harness plugins or remote Factories.
- **Dynamic arbitrary scripting language in `faktri.yml`:** Expressions are limited to safe path interpolation and JSONPath mapping (no Turing-complete inline JS/Lua).
- **Automatic schema migration / LLM rewriting of contracts:** FaktriOS detects breaking contract changes and alerts dependent Bays; it does not silently mutate consumer schemas.
- **Secret vault replacement:** FaktriOS reads secrets from local OS keychain / environment / `.env` files and enforces redaction; it does not replace Vault/1Password/KMS.
- **Replacing CI providers:** FaktriOS orchestrates *multi-bay assembly lines and agent/tool stages*; existing GitHub Actions or CI jobs can be invoked as a stage or triggered downstream.
