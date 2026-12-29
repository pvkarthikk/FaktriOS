# 12 — Memory & Governed Self-Evolution (F20)

Every **Bay** and every **Factory** in FaktriOS maintains its own scoped **3-tier memory** (episodic, semantic, and procedural) and a **practical, threshold-gated self-evolution loop**. Instead of blindly rewriting configs on every failure, managers accumulate real evidence across runs, wait until configurable learning thresholds are met, report concrete optimization proposals up the chain of command, and evaluate approved changes in a bounded trial window with clean rollback.

The authoritative proposal schema is [schemas/evolution-proposal.v1.schema.json](../../schemas/evolution-proposal.v1.schema.json), with a sample proposal in [examples/evolution-proposal-sample.json](../../examples/evolution-proposal-sample.json).

---

## 1. Three-Tier Scoped Memory Architecture

| Memory Tier | SQLite Table | What It Stores | Scope |
| --- | --- | --- | --- |
| **Episodic Memory** | `memory_episodes` | Timestamped concrete events: run outcomes, secret-scrubbed input summaries, repair-loop `error → fix` pairs, handoff receipts, burst cancellations, contract mismatches, and operator chat corrections. | Per Bay (`bay_id`) or Factory (`scope: factory`) |
| **Semantic Memory** | `memory_facts` | Distilled evidence-backed facts clustered from multiple episodes, with `confidence` (`0..1`), hit count, and `episode_ids[]`. Example: *"71% of design-tokens deploys arrive in bursts under 150s."* | Per Bay or Factory |
| **Procedural Memory** | `memory_playbooks` | Versioned reusable optimization recipes, checklists, and known-good repair hints injected read-only as structured data context (never as executable shell code or interpolated prompts, S2). | Per Bay or Factory |

### Strict Isolation & Sharing Boundaries (S3)
- **Bay Memory** belongs solely to that Bay. A Bay Manager can read/write **only** its own `bay_id` memory tables — never sibling bays.
- **Factory Memory** stores cross-bay cascade patterns, approval wait bottlenecks, contract drift trends, template refinements, and remote peer reliability metrics.
- When `memory.share_patterns_with_factory: true` (default), **anonymized semantic facts** (zero secret values, zero raw payloads) bubble up to inform Factory-wide learning.

### SQLite Schema

```sql
CREATE TABLE memory_episodes (
  episode_id     TEXT PRIMARY KEY,
  scope          TEXT NOT NULL CHECK (scope IN ('bay', 'factory')),
  bay_id         TEXT, -- NULL when scope='factory'
  kind           TEXT NOT NULL, -- run_outcome, repair_pair, handoff_receipt, burst_cancel, approval_wait, operator_correction, contract_mismatch
  summary        TEXT NOT NULL, -- secret-scrubbed concise record
  tainted        INTEGER NOT NULL DEFAULT 0, -- 1 when derived from external handoff/trigger (S2)
  data_json      TEXT NOT NULL,
  pinned         INTEGER NOT NULL DEFAULT 0,
  created_at     TEXT NOT NULL
);

CREATE TABLE memory_facts (
  fact_id        TEXT PRIMARY KEY,
  scope          TEXT NOT NULL CHECK (scope IN ('bay', 'factory')),
  bay_id         TEXT,
  category       TEXT NOT NULL,
  statement      TEXT NOT NULL,
  confidence     REAL NOT NULL CHECK (confidence >= 0 AND confidence <= 1),
  episode_ids    TEXT NOT NULL, -- JSON array
  evidence_count INTEGER NOT NULL,
  updated_at     TEXT NOT NULL
);

CREATE TABLE memory_playbooks (
  playbook_id    TEXT PRIMARY KEY,
  scope          TEXT NOT NULL CHECK (scope IN ('bay', 'factory')),
  bay_id         TEXT,
  title          TEXT NOT NULL,
  version        INTEGER NOT NULL DEFAULT 1,
  content_json   TEXT NOT NULL, -- structured checklist/hints (read-only data, S2)
  active         INTEGER NOT NULL DEFAULT 1,
  updated_at     TEXT NOT NULL
);

CREATE TABLE evolution_proposals (
  proposal_id    TEXT PRIMARY KEY,
  scope          TEXT NOT NULL CHECK (scope IN ('bay', 'factory')),
  bay_id         TEXT,
  proposed_by    TEXT NOT NULL,
  category       TEXT NOT NULL,
  title          TEXT NOT NULL,
  proposal_json  TEXT NOT NULL, -- validates against faktri.evolve/v1
  status         TEXT NOT NULL,
  requires_admin INTEGER NOT NULL DEFAULT 0,
  trial_runs     INTEGER NOT NULL DEFAULT 0,
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL
);
```

---

## 2. Practical Threshold-Gated Evolution Pipeline

```mermaid
flowchart LR
    Runs["Runs, Inputs, Repairs, Receipts & Chat"] --> Ep["Episodic Memory (memory_episodes)"]
    Ep --> Distill["Pattern Clustering (memory_facts)"]
    Distill --> Gate{"Thresholds Met? (min_episodes, confidence, impact, cooldown)"}
    Gate -- "No" --> Obs["Keep Observing (no noise)"]
    Gate -- "Yes (Bay)" --> BM["Bay Manager emits evolution_proposed"]
    BM --> FM["Factory Manager checks cascade & contracts"]
    FM --> User["Report to User (Chat / Digest / CLI)"]
    Gate -- "Yes (Factory)" --> FM
    User -- "Approve (S1/S5)" --> Trial["Trial Window (eval_window_runs)"]
    Trial -- "Improved" --> Adopt["Adopted + Playbook Saved"]
    Trial -- "Regressed" --> Revert["Revert Diff + Record Negative Episode"]
```

### 2.1 Threshold Gate (Anti-Noise Protection)

A candidate optimization stays silently in `observing` until **all** configured thresholds pass (`evolve:` in `faktri.yml`, or `[evolve]` in `~/.faktri/config.toml` for the Factory Manager):

| Threshold | Default | Why It Exists |
| --- | --- | --- |
| `min_episodes` | `5` | Prevents proposing tweaks from a single flaky run or outlier. |
| `min_confidence` | `0.80` | Requires consistent repeating evidence across episodes. |
| `min_impact_pct` | `15` | Filters out trivial 1–2% tweaks that aren't worth operator attention. |
| `cooldown` | `168h` | Avoids nagging after a user rejects, snoozes, or reverts a similar proposal. |
| `max_open_proposals` | `5` | Caps unresolved proposals so teams never drown in AI suggestions. |
| `eval_window_runs` | `5` | Defines the post-adoption trial window measuring real vs. baseline metrics. |
| `auto_revert_on_regression` | `false` | Optional automatic rollback if trial metrics degrade past tolerance. |

### 2.2 Hierarchical Reporting Chain

- **Bay-level evolution:**
  1. The **Bay Manager** detects a threshold-passing optimization (e.g., burst cancellations on a dep, slow cold installs, recurring repair pattern, or high-cost build prompt).
  2. It sends `evolution_proposed` (`faktri.msg/v1`) upward to the **Factory Manager** with full evidence (`episode_ids`, `baseline_metrics`, `projected_metrics`, `diff`).
  3. The **Factory Manager** checks cross-bay blast radius (`faktri check-contracts` / `faktri plan`) and **reports to the User** via Manager Chat, Daily Digest, and `faktri evolve list`.
- **Factory-level evolution:**
  1. The **Factory Manager** learns from factory-wide memory (e.g., two upstream bays always release together → propose `deps_sync: all`; approvals routinely wait past `reminders.after` → propose adjusting reminder schedule; three bays apply the same template tweak → propose updating the factory template).
  2. Once `[evolve]` thresholds pass, the Factory Manager reports directly to the User.
  3. After approval, it delegates any per-bay edits downward via `configure_bay` / `configure_handoff` / `evolution_decision`.

### 2.3 Proposal Lifecycle State Machine

```mermaid
stateDiagram-v2
    [*] --> Observing : Pattern detected (< thresholds)
    Observing --> Proposed : All thresholds met
    Proposed --> ReportedToFactory : Bay Manager -> Factory Manager
    Proposed --> AwaitingUser : Factory Manager direct proposal
    ReportedToFactory --> AwaitingUser : Sanity check passed
    AwaitingUser --> Trial : Approved by operator/admin
    AwaitingUser --> Rejected : Rejected (starts cooldown)
    AwaitingUser --> Snoozed : Snoozed (starts cooldown)
    Trial --> Adopted : eval_window_runs improved
    Trial --> Reverted : Regressed (manual or auto-revert)
    Adopted --> [*]
    Rejected --> [*]
    Reverted --> [*]
```

When a trial proposal **regresses**, FaktriOS logs a negative episodic record (*"EV-0014 reverted due to regression"*) so the manager does not repeat the failed hypothesis.

---

## 3. Optimization Categories

| Category | Example Learned Proposal |
| --- | --- |
| `verify-speed` | Add dependency caching playbook or reorder slow checks after fast lint/typecheck. |
| `repair-prevention` | Distill recurring `verify` failure → fix pairs into a read-only procedural playbook for the build agent. |
| `cost-optimization` | Switch a routine stage to a smaller/cheaper model or tighten redundant retries when quality stays flat. |
| `handoff-tuning` | Raise `debounce` to absorb burst deploys or switch sibling deps to `deps_sync: all`. |
| `template-refinement` | Promote a configuration pattern used by 3+ bays into a reusable factory user template (F19). |
| `schedule-reminders` | Tune `notifications.reminders.after` / `escalate_after` based on actual approval wait times. |
| `playbook` | Add/update a structured procedural checklist based on repeated operator chat corrections. |

---

## 4. Security & Governance Invariants (S1–S5)

- **No silent self-mutation (S1, S5):** Managers **never** silently apply evolution diffs. Non-privileged optimizations (e.g., `debounce` tuning, procedural playbooks) require `operator`+ approval. Any proposal touching `manager.autonomy`, `deps[].mode`, `verify`, `protected_paths`, `sandbox`, `environments`, or `budget` ceilings sets **`requires_admin: true`** and requires an authenticated `admin`.
- **Zero secrets in memory:** The secret scanner runs before every insert into `memory_episodes`, `memory_facts`, or `memory_playbooks` and hard-blocks persisting active secret values.
- **Untrusted taint tracking (S2):** Episodes originating from external handoffs or webhook triggers are flagged `tainted = 1`; they may inform statistics and playbooks as plain data, never as shell/prompt interpolations.
- **Operator control:** Users can inspect, pin important memories (exempt from retention expiry), or forget stale/wrong memories anytime.

---

## 5. CLI, Web UI, API & MCP Integration

- **CLI:**
  - `faktri memory list [--bay <id> | --factory] [--tier episodic|semantic|procedural]`
  - `faktri memory show <id>` · `faktri memory pin <id>` · `faktri memory forget <id>`
  - `faktri evolve list [--status awaiting_user|trial|adopted] [--bay <id>]`
  - `faktri evolve show <proposal-id>`
  - `faktri evolve approve <proposal-id>` · `reject <proposal-id> [--reason <text>]` · `snooze <proposal-id> [--for 7d]` · `revert <proposal-id>`
- **Web UI (`faktri ui`):** **Memory & Evolution Center** showing episodic timeline, distilled semantic facts with confidence bars, editable playbooks, open Evolution Proposal Cards with `Evidence` + `Diff` + `Projected Impact`, and active trial scorecards.
- **Local HTTP API:**
  - `GET /api/v1/memory` · `POST /api/v1/memory/{id}/pin` · `DELETE /api/v1/memory/{id}`
  - `GET /api/v1/evolve/proposals` · `POST /api/v1/evolve/proposals/{id}/decision` · `POST /api/v1/evolve/proposals/{id}/revert`
- **MCP (F18):** `query_memory` (`viewer`), `list_evolution_proposals` (`viewer`), `review_evolution_proposal` (`operator` / `admin` when `requires_admin: true`).
