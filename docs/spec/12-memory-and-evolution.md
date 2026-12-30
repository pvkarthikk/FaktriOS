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

### Strict Isolation, Opt-In Sharing & Anonymization (S3, R7)
- **Bay Memory** belongs solely to that Bay. A Bay Manager can read/write **only** its own `bay_id` memory tables — never sibling bays.
- **Factory Memory** stores cross-bay cascade patterns, approval wait bottlenecks, contract drift trends, template refinements, and remote peer reliability metrics.
- **Opt-in sharing (`share_patterns_with_factory: false` default, R7):** When explicitly enabled, the daemon exports **anonymized** insights only — stripping all raw payloads, URLs, file/repo paths, branches, commit SHAs, emails, usernames, secrets, and tainted free-form prose, keeping **only** structured numeric aggregate tuples (`{ category, metric_name, delta_pct, sample_count, stack_tags }`).
- **Taint propagation (R6):** Any `memory_facts` row distilled from `>= 1` tainted episode inherits `tainted = 1`. Any `memory_playbooks` row derived from `>= 1` tainted episode or fact inherits `tainted = 1`, starts with `active = 0` (`pending_review`), and is **never injected into build agents or managers** until a human (`operator`+ / `admin`, CLI/UI/chat — never MCP) approves it via `faktri memory approve-playbook <id>` (audited in S17).
- **Retention, purge & bounded pins (R7):** Memory tables obey `policy.retention.memory_days` (default `90d`) and `faktri data purge --scope memory` (S12). Pinned entries (`pinned = 1`) are bounded by `pin_expires_at` (max `365d` via `memory.max_pin_days` / `[storage.retention].max_pin_days`) and expire unless explicitly re-pinned.

### SQLite Schema

```sql
CREATE TABLE memory_episodes (
  episode_id     TEXT PRIMARY KEY,
  scope          TEXT NOT NULL CHECK (scope IN ('bay', 'factory')),
  bay_id         TEXT, -- NULL when scope='factory'
  kind           TEXT NOT NULL, -- run_outcome, repair_pair, handoff_receipt, burst_cancel, approval_wait, operator_correction, contract_mismatch
  summary        TEXT NOT NULL, -- secret-scrubbed concise record
  tainted        INTEGER NOT NULL DEFAULT 0, -- 1 when derived from external handoff/trigger (S2, R6)
  data_json      TEXT NOT NULL,
  pinned         INTEGER NOT NULL DEFAULT 0,
  pin_expires_at TEXT, -- bounded max 365d (R7)
  created_at     TEXT NOT NULL
);

CREATE TABLE memory_facts (
  fact_id        TEXT PRIMARY KEY,
  scope          TEXT NOT NULL CHECK (scope IN ('bay', 'factory')),
  bay_id         TEXT,
  category       TEXT NOT NULL,
  statement      TEXT NOT NULL,
  confidence     REAL NOT NULL CHECK (confidence >= 0 AND confidence <= 1),
  tainted        INTEGER NOT NULL DEFAULT 0, -- inherited if any source episode is tainted (R6)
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
  tainted        INTEGER NOT NULL DEFAULT 0, -- inherited from source episodes/facts (R6)
  active         INTEGER NOT NULL DEFAULT 0, -- tainted playbooks stay inactive until human approval (R6)
  approved_by    TEXT, -- authenticated principal_id for tainted playbooks (S1, R6)
  approved_at    TEXT,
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
  status         TEXT NOT NULL, -- observing..trial, adopting_pr, adopted, reverted, rejected, snoozed
  graded_by      TEXT NOT NULL DEFAULT 'daemon' CHECK (graded_by = 'daemon'),
  requires_admin INTEGER NOT NULL DEFAULT 0, -- daemon-computed from diff.target_kind + S5/N9 (R3)
  trial_runs     INTEGER NOT NULL DEFAULT 0,
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL
);

CREATE TABLE evolution_trials (
  proposal_id           TEXT PRIMARY KEY REFERENCES evolution_proposals(proposal_id),
  bay_id                TEXT NOT NULL,
  overlay_path          TEXT NOT NULL, -- ~/.faktri/trial-overlays/<bay-id>/<proposal-id>.json
  bound_manifest_sha256 TEXT NOT NULL, -- S13 base manifest hash this overlay applies over
  expires_after_runs    INTEGER NOT NULL,
  runs_evaluated        INTEGER NOT NULL DEFAULT 0,
  adoption_pr_url       TEXT,
  adoption_merge_commit TEXT,
  created_at            TEXT NOT NULL
);
```

---

## 2. Practical Threshold-Gated Evolution Pipeline

```mermaid
flowchart LR
    Runs["Runs, Inputs, Repairs, Receipts & Chat"] --> Ep["Episodic Memory (memory_episodes)"]
    Ep --> Distill["Pattern Clustering (memory_facts)"]
    Distill --> Gate{"Daemon Thresholds & Grading (R3)"}
    Gate -- "No" --> Obs["Keep Observing (no noise)"]
    Gate -- "Yes (Bay)" --> BM["Bay Manager emits evolution_proposed"]
    BM --> FM["Factory Manager checks cascade & contracts"]
    FM --> User["Report to User (Chat / Digest / CLI)"]
    Gate -- "Yes (Factory)" --> FM
    User -- "Approve (S1/S5)" --> Trial["Local Trial Overlay (R4, eval_window_runs)"]
    Trial -- "Daemon verdict: improved" --> AdoptPR["Adoption PR via git-land (R4)"]
    AdoptPR -- "Merged + faktri trust (S13)" --> Adopt["Adopted + Overlay Removed"]
    Trial -- "Daemon verdict: regressed" --> Revert["Delete Overlay + Negative Episode"]
```

### 2.1 Threshold Gate (Anti-Noise Protection)

A candidate optimization stays silently in `observing` until **all** configured thresholds pass (`evolve:` in `faktri.yml`, or `[evolve]` in `~/.faktri/config.toml` for the Factory Manager). **Evolution is opt-in (`enabled: false` by default, R8)** so large factories never get flooded with proposals:

| Threshold | Default | Why It Exists |
| --- | --- | --- |
| `enabled` | `false` | Opt-in per bay and factory so evolution never generates unexpected noise (R8). |
| `min_episodes` | `5` | Prevents proposing tweaks from a single flaky run or outlier. |
| `min_confidence` | `0.80` | Requires consistent repeating evidence across episodes. |
| `min_impact_pct` | `15` | Filters out trivial 1–2% tweaks that aren't worth operator attention. |
| `cooldown` | `168h` | Avoids nagging after a user rejects, snoozes, or reverts a similar proposal. |
| `max_open_proposals` | `3` | Per-bay cap, further clamped by factory-wide **`[evolve].max_open_proposals_factory = 10`** (R8). |
| `eval_window_runs` | `5` | Bounded trial evaluation window measuring real vs. baseline metrics before verdict and adopt/revert. |
| `auto_revert_on_regression` | `true` | **SPEC-24 resolution:** bounded local trial overlays auto-revert (delete overlay + log negative episode) once `eval_window_runs` complete with `verdict: "regressed"`. Set `false` to retain `status: "trial"` with `verdict: "regressed"`, log the negative episode, block adoption, and require manual `faktri evolve revert`. |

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
    Observing --> Proposed : Daemon thresholds met (R3)
    Proposed --> ReportedToFactory : Bay Manager -> Factory Manager
    Proposed --> AwaitingUser : Factory Manager direct proposal
    ReportedToFactory --> AwaitingUser : Sanity check passed
    AwaitingUser --> Trial : Approved (writes local trial overlay, R4)
    AwaitingUser --> Rejected : Rejected (starts cooldown)
    AwaitingUser --> Snoozed : Snoozed (starts cooldown)
    Trial --> AdoptingPR : Daemon verdict improved (opens git-land PR, R4)
    AdoptingPR --> Adopted : PR merged + faktri trust (deletes overlay)
    Trial --> Reverted : Daemon verdict regressed (deletes overlay)
    Adopted --> [*]
    Rejected --> [*]
    Reverted --> [*]
```

When a trial proposal **regresses**, FaktriOS deletes the trial overlay and logs a negative episodic record (*"EV-0014 reverted due to regression"*) so the manager does not repeat the failed hypothesis.

### 2.4 Daemon-Computed Grading & Privilege Classification (R3)

An AI manager **never grades its own work**. When a manager submits a proposal, it supplies only its hypothesis, `episode_ids[]`, `diff`, and `projected_metrics`. The **trusted daemon** deterministically computes and overwrites three authoritative fields before persisting or displaying the proposal:

1. **`evidence.confidence` & `evidence.baseline_metrics`:** Calculated directly from verified SQLite `memory_episodes` and `run_metrics` rows (fixed empirical rate + Wilson lower bound); any AI-supplied values are discarded.
2. **`requires_admin`:** Computed by parsing `diff.target_kind` and diffing the patched YAML/JSON against **S5/N9** escalation rules. Proposals with `target_kind: "factory-config"` or `target_kind: "template"` are **ALWAYS `requires_admin: true`** (enforced in both daemon logic and [schemas/evolution-proposal.v1.schema.json](../../schemas/evolution-proposal.v1.schema.json)).
3. **`trial_evaluation` (`computed_by: "daemon"`):** After `eval_window_runs` complete, the daemon compares SQLite `run_metrics` against `baseline_metrics` and records `verdict: "improved" | "regressed" | "inconclusive"`.

### 2.5 S13-Compliant Delivery: Local Trial Overlay → Adoption PR (R4)

Because **S13** trusts only `faktri.yml` on `bay.repo.trusted_branch`, local edits are ignored and direct pushes skip landing:

- **During `trial` (`faktri-yml` targets):** Approving a proposal writes a signed, bounded **local trial overlay** at `~/.faktri/trial-overlays/<bay-id>/<proposal-id>.json` (tracked in `evolution_trials` with `bound_manifest_sha256` and `expires_after_runs = eval_window_runs`). The daemon layers this overlay in memory over the `trusted_branch` manifest — never editing the checkout or pushing to `main`. Reverting deletes the overlay cleanly. If `trusted_branch` changes `manifest_sha256`, the trial pauses cleanly.
- **During adoption (`status: "adopting_pr"` → `"adopted"`):** Once the daemon computes `verdict == "improved"`, `builtin/git-land` opens a normal PR (`branch: faktri/evolve/<proposal-id>`, trailer `Faktri-Proposal: <id>`). After human merge into `trusted_branch` and `faktri trust <bay-id>`, the overlay is deleted and status becomes `"adopted"`.
- **Non-`faktri-yml` targets:** `playbook` updates persist to SQLite `memory_playbooks`; `factory-config` and `template` updates require `admin` and apply directly under the approving `admin` principal (S1, S17).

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

## 4. Security & Governance Invariants (S1–S5, R3, R4)

- **No silent self-mutation & daemon-computed admin gates (S1, S5, R3):** Managers **never** silently apply evolution diffs. Non-privileged optimizations (e.g., `debounce` tuning, procedural playbooks) require `operator`+ approval. Any proposal touching `manager.autonomy`, `deps[].mode`, `verify`, `immutable_paths`/`protected_paths`, `sandbox`, `environments`, `budget` ceilings, or targeting `factory-config` / `template` is **daemon-marked `requires_admin: true`** and requires an authenticated `admin`.
- **Zero secrets in memory:** The secret scanner runs before every insert into `memory_episodes`, `memory_facts`, or `memory_playbooks` and hard-blocks persisting active secret values.
- **Untrusted taint tracking (S2, R6):** Episodes originating from external handoffs or webhook triggers are flagged `tainted = 1`. Taint propagates automatically `episode → fact → playbook`; tainted playbooks stay inactive (`active = 0`) and never feed build agents or managers until a human approves them via `faktri memory approve-playbook <id>` (CLI/UI/chat, never MCP).
- **Operator control & bounded pins (R7):** Users can inspect, pin important memories (bounded by `max_pin_days`, default `365d`), purge via `faktri data purge --scope memory`, or forget stale/wrong memories anytime.

---

## 5. CLI, Web UI, API & MCP Integration

- **CLI:**
  - `faktri memory list [--bay <id> | --factory] [--tier episodic|semantic|procedural]`
  - `faktri memory show <id>` · `faktri memory pin <id>` · `faktri memory approve-playbook <id>` (R6) · `faktri memory forget <id>`
  - `faktri evolve list [--status awaiting_user|trial|adopted] [--bay <id>]`
  - `faktri evolve show <proposal-id>`
  - `faktri evolve approve <proposal-id>` · `reject <proposal-id> [--reason <text>]` · `snooze <proposal-id> [--for 7d]` · `revert <proposal-id>`
- **Web UI (`faktri ui`):** **Memory & Evolution Center** showing episodic timeline, distilled semantic facts with confidence bars, editable playbooks, open Evolution Proposal Cards with `Evidence` + `Diff` + `Projected Impact`, and active trial scorecards.
- **Local HTTP API:**
  - `GET /api/v1/memory` · `POST /api/v1/memory/{id}/pin` · `DELETE /api/v1/memory/{id}`
  - `GET /api/v1/evolve/proposals` · `POST /api/v1/evolve/proposals/{id}/decision` · `POST /api/v1/evolve/proposals/{id}/revert`
- **MCP (F18):** `query_memory` (`viewer`), `list_evolution_proposals` (`viewer`), `review_evolution_proposal` (`operator` / `admin` when `requires_admin: true`).
