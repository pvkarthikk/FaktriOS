# 03 — Typed Handoff Protocol

The Typed Handoff Protocol guarantees that when a **Provider Bay** releases or deploys, every **Dependent (Parent) Bay** receives a strongly typed, immutable, secret-free JSON envelope — locally or across remote Factories.

The authoritative wire schema is [schemas/handoff-envelope.v1.schema.json](../../schemas/handoff-envelope.v1.schema.json).

---

## 1. End-to-End Handoff Pipeline

```mermaid
flowchart LR
    Prod["Provider Stage (release/deploy)"] --> File[".faktri/outputs/release.json"]
    File --> SecretScan["Secret Scan (reject on leak)"]
    SecretScan --> ProdVal["Validate vs Producer Output Schema"]
    ProdVal --> Seal["Seal HandoffEnvelope + SHA-256 + Ed25519"]
    Seal --> Ledger["Persist to SQLite Ledger & Outbox"]
    Ledger --> LocalDisp["Local Dependent Dispatch"]
    Ledger --> RemoteDisp["Remote HTTPS/WS Delivery"]
    LocalDisp --> ConsVal["Validate vs Consumer input_schema + map"]
    RemoteDisp --> ConsVal
    ConsVal --> Action["notify / approve / auto"]
```

---

## 2. Producer-Side Emission & Validation

When a stage with `role: release` or `role: deploy` completes with exit status `0`:

1. **Locate payload:** Read `stage.outputs_file` if set; otherwise read `outputs.<event>.source`. If the Bay defines `outputs.<event>` and the file is missing or unreadable, the stage **fails**.
2. **Parse JSON:** Reject trailing garbage, comments, or non-object top-level values.
3. **Secret leak check:** Compare all string values recursively against the Factory's active secret values for that Run (when `policy.redact_secrets` is `true`, which is default). **Hard-fail** emission if a secret value appears verbatim in a handoff payload — never silently emit a redacted token into a machine contract without alerting the operator.
4. **Schema validation:** Validate `payload` against `outputs.<event>.schema` using JSON Schema Draft 2020-12 (`format` assertions enabled).
5. **Canonicalize & hash:** Canonicalize `payload` using RFC 8785 (JCS) and compute lowercase hex `payload_sha256`.
6. **Seal envelope:** Generate ULID `handoff_id`, deterministic `idempotency_key` (`<factory_id>:<bay_id>:<run_id>:<event>`), populate `source` (including `epoch` and monotonic `sequence`, R16), `contract`, and `provenance`, and attach a detached Ed25519 `signature` covering the canonical envelope excluding `signature` (**mandatory** for all cross-factory handoffs; optional for local same-factory handoffs, C3).
7. **Atomic persist:** Insert the envelope into `handoffs` and fan-out delivery rows into `handoff_deliveries` in a single SQLite transaction.

---

## 3. Consumer-Side Ingestion & Mapping

When a Dependent Bay receives a `HandoffEnvelope`:

1. **Verify envelope structure & size (S19):** Reject oversized envelopes (`> max_handoff_bytes`, HTTP `413`), check `source.cascade_depth <= max_cascade_depth` (`cascade_limit_exceeded`), and validate against `faktri.handoff/v1`.
2. **Verify sender, target, expiry, signature & ordering (S7, R16):**
   - For remote deliveries, confirm `envelope.source.factory_id` matches the authenticated peer session and `signature` verifies against an active/retiring pinned public key owned by that peer (`403 Forbidden` otherwise).
   - Confirm `envelope.target.factory_id` matches this Factory (and `target.bay_id`, if present, matches the destination bay).
   - Reject expired envelopes (`now > expires_at`) as `expired_rejected`.
   - Confirm `payload_sha256` matches JCS-canonicalized `payload`.
   - For `release`/`deploy`, compare `(source.epoch, source.sequence)` lexicographically against `(latest_handoffs.last_accepted_epoch, latest_handoffs.last_accepted_sequence)` for `(target_bay_id, dep_alias)`; older arrivals after offline periods are recorded as `stale_ignored` and never overwrite newer state. A higher `epoch` after `faktri backup restore` resets sequence ordering cleanly (R16).
3. **Deduplicate:** Check `(target_bay_id, idempotency_key)`. Duplicate deliveries return `200 OK` (ACK) without triggering duplicate runs.
4. **Validate consumer contract (N11):** Resolve the effective per-event config from `deps[].events.<event>` (falling back to top-level `deps[]` defaults) so `release`, `deploy`, and `withdraw` each validate against their own `input_schema`, `when`, `map`, and `mode`. On mismatch, record delivery state as `schema_mismatch`, emit `on_failure` notification, and **block** auto-execution.
5. **Evaluate condition (`when`, F4):** If `when` is defined and evaluates to `false`, persist the delivery as `filtered_out` (no run, no approval noise, and **do not** update `latest_handoffs`).
6. **Check pause state (F5, N14):** If the `factory`, target `bay`, or specific `(target_bay_id, source_ref)` link is paused in `pause_states`, record delivery as `paused_queued`. Queued deliveries drain in order when resumed (an `admin`-placed pause can only be lifted by an `admin`, see Section 7.1).
7. **Apply `deps_sync` & reaction mode (N3):**
   - If `deps_sync.strategy == "all"`, transition delivery to `waiting_sync` until every alias in `wait_for` has an accepted, non-withdrawn handoff within `window`.
   - `notify`: Record & send alerts (redacted, S11) to `notify_channels` (may coalesce via `debounce`). **Does NOT update `latest_handoffs`.**
   - `approve`: Freeze the incoming envelope and create an `approvals` record bound to `bound_digest` and `expires_at` (**`debounce` never mutates an open approval**, S16). **Do NOT update `latest_handoffs` while `awaiting_approval`, `rejected`, `expired`, or `superseded` (N3).** Newer arrivals either `supersede` the old approval or `queue` separately (`deps[].approve_supersede`). Notify `notify_channels` and wait for a **direct human** `approver`/`admin` (CLI/Web UI/chat — never MCP, N2).
   - `auto`: Apply `debounce` timer and `concurrency` rule (`queue`, `cancel-previous`, `drop`), accept the delivery, then proceed to Step 8.
8. **Commit accepted handoff to `latest_handoffs` & hydrate inputs (F3, S2, N3):**
   - **Only after acceptance** (`mode: auto` passing all checks, OR `mode: approve` after authenticated human approval and confirming `handoffs.withdrawn == 0`), upsert `latest_handoffs` for `(target_bay_id, dep_alias)` with `handoff_id`, `last_accepted_epoch`, `last_accepted_sequence`, `approval_id`, and `accepted_at`.
   - Evaluate `deps[].map` expressions and write `.faktri/run-context/inputs.json` containing the triggering dependency (`fresh: true`) plus approved, non-withdrawn sibling dependencies hydrated from `latest_handoffs` (`present`, `fresh: false`, `payload`, `mapped`).
   - External values are written **strictly as JSON data**, never interpolated into `command` or `prompt` (S2).

---

## 4. `HandoffEnvelope` Wire Format Summary

See [examples/handoff-sample.json](../../examples/handoff-sample.json) for a complete example.

| Field | Required | Purpose |
| --- | --- | --- |
| `envelope_version` | Yes | Constant `"faktri.handoff/v1"`. |
| `handoff_id` | Yes | Unique ULID for traceability and replay. |
| `idempotency_key` | Yes | `<factory_id>:<bay_id>:<run_id>:<event>` preventing duplicate side effects. |
| `event` | Yes | `"release"`, `"deploy"`, or `"withdraw"` (F7). |
| `target` | Remote | `{ factory_id, bay_id? }` bound under the signature preventing cross-peer misrouting (S7). |
| `expires_at` | Remote | RFC 3339 UTC expiry timestamp; consumers reject expired envelopes as `expired_rejected` (S7). |
| `source` | Yes | `factory_id`, `bay_id`, `run_id`, `emitted_at`, restore `epoch` + monotonic `sequence` (S7, R16), `cascade_depth` / `root_run_id` (S19), optional `git_commit`, `git_ref`, `release_tag`, and `landing` (`branch`, `pr_url`, `merge_commit`, F1). |
| `contract` | Yes | `schema_id`, `schema_version` (semver), `payload_sha256`. |
| `payload` | Yes | Validated JSON object emitted by the Provider Bay. |
| `provenance` | No | `trigger_type`, per-stage summary (`id`, `role`, `harness`, `model`, `status`, `rounds`, `duration_ms`, F2), and structured authenticated `approver` (`principal_id`, `display_name`, `role`, `auth_method`, `approved_at`, `approval_id`, `approved_digest`, `self_approved`, S1, S16). |
| `signature` | Remote | Detached Ed25519 signature (`algorithm`, `key_id`, `value`); mandatory for cross-factory handoffs (C3). |

---

## 5. Static Contract Compatibility Checking (`faktri check-contracts`)

Before releasing a Provider Bay, `faktri check-contracts` compares every Dependent Bay's `input_schema` (and `map` paths) against the Provider Bay's `outputs.<event>.schema`.

| Producer Schema Change | Classification | Effect |
| --- | --- | --- |
| Adding a new property (consumer allows extra properties) | Non-breaking | Allowed; existing consumer `map` paths keep working unchanged. |
| Adding a new property (consumer sets `additionalProperties: false`) | **Breaking** | Fails `check-contracts` (exit code `3`); consumer rejects unknown fields. |
| Consumer adds a new `required` field missing from producer schema | **Breaking** | Fails `check-contracts` (exit code `3`); producer does not guarantee the field. |
| Removing a property referenced by consumer `required` or `map` | **Breaking** | Fails `check-contracts` (exit code `3`). |
| Changing a property's `type` (e.g., `string` → `integer`) | **Breaking** | Fails `check-contracts`. |
| Widening an `enum` (adding a value not in consumer `enum`) | **Breaking** | Fails `check-contracts`. |
| Tightening `pattern`, `minLength`, or `minimum` beyond producer guarantees | **Warning** | Reports risk of runtime validation failures. |
| Semver check: breaking change without major bump | **Breaking** | Advises bumping `outputs.<event>.version` major segment. |

---

## 6. Built-In Schema Presets

To minimize boilerplate, Bays can reference built-in Draft 2020-12 presets by URI in `outputs.<event>.schema`:

| Preset URI | Required Fields | Optional Fields |
| --- | --- | --- |
| `faktri://presets/git-release/v1` | `release_tag`, `commit_sha`, `repo_url` | `changelog_url`, `breaking_changes` |
| `faktri://presets/deploy/v1` | `environment`, `base_url`, `commit_sha` | `health_url`, `region`, `image_digest` |
| `faktri://presets/package/v1` | `name`, `version`, `registry_url` | `integrity`, `tarball_url` |

---

## 7. Durable SQLite Handoff Ledger, Hydration & Pause Tables

Every Factory persists handoffs locally in SQLite (WAL mode):

```sql
CREATE TABLE handoffs (
  handoff_id        TEXT PRIMARY KEY,
  idempotency_key   TEXT NOT NULL UNIQUE,
  direction         TEXT NOT NULL CHECK (direction IN ('outbound', 'inbound')),
  event             TEXT NOT NULL CHECK (event IN ('release', 'deploy', 'withdraw')),
  source_factory_id TEXT NOT NULL,
  source_bay_id     TEXT NOT NULL,
  source_run_id     TEXT NOT NULL,
  source_epoch      INTEGER NOT NULL DEFAULT 1, -- bumped on backup restore (R16)
  source_sequence   INTEGER,                -- monotonic per (source_factory_id, source_bay_id, source_epoch) (S7, R16)
  target_factory_id TEXT,                   -- bound recipient factory (S7)
  target_bay_id     TEXT,                   -- optional bound recipient bay (S7)
  cascade_depth     INTEGER NOT NULL DEFAULT 0, -- bounded by max_cascade_depth (S19)
  expires_at        TEXT,                   -- RFC 3339 expiry timestamp (S7)
  schema_id         TEXT NOT NULL,
  schema_version    TEXT NOT NULL,
  payload_sha256    TEXT NOT NULL,
  envelope_json     TEXT NOT NULL,
  withdrawn         INTEGER NOT NULL DEFAULT 0, -- set to 1 on withdraw; excluded from latest_handoffs (N3)
  emitted_at        TEXT NOT NULL,
  received_at       TEXT NOT NULL
);

CREATE TABLE handoff_deliveries (
  delivery_id       TEXT PRIMARY KEY,
  handoff_id        TEXT NOT NULL REFERENCES handoffs(handoff_id),
  target_factory_id TEXT NOT NULL,
  target_bay_id     TEXT NOT NULL,
  mode              TEXT NOT NULL CHECK (mode IN ('notify', 'approve', 'auto')),
  status            TEXT NOT NULL, -- queued, retrying, delivered, filtered_out, stale_ignored, expired_rejected, paused_queued, waiting_sync, awaiting_approval, triggered, schema_mismatch, cascade_limit_exceeded, dead_letter, dismissed
  attempt_count     INTEGER NOT NULL DEFAULT 0,
  next_attempt_at   TEXT,
  last_error        TEXT,
  triggered_run_id  TEXT,
  updated_at        TEXT NOT NULL,
  UNIQUE (handoff_id, target_factory_id, target_bay_id)
);

-- Multi-upstream hydration cache (F3) + monotonic order tracking (S7, R16) — APPROVED & NON-WITHDRAWN ONLY (N3)
CREATE TABLE latest_handoffs (
  target_bay_id          TEXT NOT NULL,
  dep_alias              TEXT NOT NULL,
  handoff_id             TEXT NOT NULL REFERENCES handoffs(handoff_id),
  last_accepted_epoch    INTEGER NOT NULL DEFAULT 1,
  last_accepted_sequence INTEGER,
  approval_id            TEXT,              -- NULL for mode: auto; required for mode: approve (N3)
  accepted_at            TEXT NOT NULL,
  mapped_json            TEXT NOT NULL,
  updated_at             TEXT NOT NULL,
  PRIMARY KEY (target_bay_id, dep_alias)
);

-- Immutable approval binding table (S1, S16, N2, N5, R1)
CREATE TABLE approvals (
  approval_id       TEXT PRIMARY KEY,
  subject_kind      TEXT NOT NULL CHECK (subject_kind IN ('handoff_delivery', 'stage_gate', 'env_promotion', 'protected_path_change', 'run_review')),
  subject_ref       TEXT NOT NULL,
  bound_digest      TEXT NOT NULL,          -- SHA-256 binding exact payload/commit/manifest/diff shown to human approver
  status            TEXT NOT NULL CHECK (status IN ('pending', 'approved', 'rejected', 'superseded', 'expired')),
  superseded_by     TEXT,
  expires_at        TEXT NOT NULL,
  decided_by        TEXT,
  decided_at        TEXT
);

-- Pause scopes for factory, bay, or single dep link (F5, N14)
CREATE TABLE pause_states (
  scope_kind        TEXT NOT NULL CHECK (scope_kind IN ('factory', 'bay', 'link')),
  scope_id          TEXT NOT NULL, -- '*' for factory, '<bay-id>' for bay, '<source_ref>-><bay-id>' for link
  paused_by         TEXT NOT NULL, -- authenticated principal_id (S1)
  paused_by_role    TEXT NOT NULL CHECK (paused_by_role IN ('operator', 'approver', 'admin')),
  reason            TEXT,
  paused_at         TEXT NOT NULL,
  PRIMARY KEY (scope_kind, scope_id)
);
```

### 7.1 Pause Semantics (`faktri pause`, F5, N14)
- **In-flight runs:** Default **graceful drain** (currently executing stage finishes cleanly, then no further stages start until resumed); passing `--cancel-running` immediately cancels active runs.
- **Trigger behavior while paused:**
  - `bay-handoff`: acknowledged (`200 OK`) and stored durably as `paused_queued` (drained in sequence order on resume).
  - `cron`: skipped and recorded as `paused_skipped` (no backlog storm on resume).
  - `git` / `webhook`: stored as `paused_queued`, coalesced per branch/trigger key.
  - Manual `cli` / `chat` / `mcp`: rejected with HTTP `423 Locked` (unless `--force-queue` is specified).
- **Admin pause lock:** An `operator` or `approver` **cannot** lift a pause placed by an `admin` (`paused_by_role == 'admin'` returns `403 admin_pause_locked`).

### Replay Semantics
`faktri replay <handoff-id> [--bay <bay-id>]`:
- Re-dispatches the **exact immutable `envelope_json`** (never re-runs the Provider Bay).
- Generates a new `delivery_id` / run attempt reference linked to the original `handoff_id` so provenance shows the run is a replay.
- Re-validates against the Dependent Bay's **current** `input_schema`, `when`, and `map` before running.

---

## 8. Result Receipts (`faktri.receipt/v1`, F6)

Dependent Bays report terminal outcomes back to the Provider Bay so teams can see `"2 of 3 dependents green"` directly on every release. Schema: [schemas/handoff-receipt.v1.schema.json](../../schemas/handoff-receipt.v1.schema.json); example: [examples/receipt-sample.json](../../examples/receipt-sample.json).

- **Outcomes:** `succeeded`, `failed`, `rejected`, `schema_mismatch`, `filtered_out`, `rolled_back`.
- **Signature:** Signed with the responder Factory's Ed25519 key when crossing factories (`POST /v1/federation/receipts`).
- **SQLite table:**

```sql
CREATE TABLE handoff_receipts (
  receipt_id         TEXT PRIMARY KEY,
  handoff_id         TEXT NOT NULL REFERENCES handoffs(handoff_id),
  delivery_id        TEXT NOT NULL,
  responder_factory  TEXT NOT NULL,
  responder_bay      TEXT NOT NULL,
  responder_run_id   TEXT,
  outcome            TEXT NOT NULL,
  summary            TEXT,
  pr_url             TEXT,
  error_code         TEXT,
  receipt_json       TEXT NOT NULL,
  completed_at       TEXT NOT NULL,
  UNIQUE (handoff_id, responder_factory, responder_bay)
);
```

---

## 9. Release Withdrawal (`withdraw` Event, F7, N11)

`faktri withdraw <bay-id> <handoff-id> [--reason <text>]` emits a signed `faktri.handoff/v1` envelope with:
- `event: "withdraw"`
- `supersedes_handoff_id: "<original-handoff-id>"`
- Built-in preset `faktri://presets/withdraw/v1` (required: `reason`, `superseded_release_tag`; optional: `recommended_rollback_tag`, `severity`). Dependent Bays configure `deps[].events.withdraw` with its own `input_schema`, `map`, and `mode` (distinct from `events.release`, **N11**).

When a Dependent Bay subscribing to `on: [..., withdraw]` receives a withdrawal:
1. **Verify origin matches superseded release (N11):** Look up `supersedes_handoff_id` in `handoffs` and confirm `withdraw.source.factory_id == original.source_factory_id && withdraw.source.bay_id == original.source_bay_id`. Mismatches are rejected with `403 withdraw_origin_mismatch` and logged to `audit_events` (S17).
2. **Evict from `latest_handoffs` (N3):** Mark `handoffs.withdrawn = 1` for `supersedes_handoff_id`. If `latest_handoffs` currently points to it for `(target_bay_id, dep_alias)`, immediately roll back to the most recent prior approved, non-withdrawn handoff (or delete the row so sibling-triggered runs see `present: false, withdrawn: true`).
3. Any unstarted `awaiting_approval`, `waiting_sync`, or `paused_queued` deliveries referencing `supersedes_handoff_id` are canceled immediately.
4. If the original release already ran, the Bay executes any matching `role: rollback` stage (`when: "trigger.event == 'withdraw'"`, routed through `verify` and `land` via `needs_policy: allow-skipped`, N13) and returns a receipt with `outcome: "rolled_back"`.

---

## 10. Cascade Preview (`faktri plan`, F8)

`faktri plan <bay-id> [--event release|deploy|withdraw] [--payload <file>] [--json]` performs a **read-only** simulation across the multi-factory DAG:
- Lists every transitive Dependent Bay (local and synced remote) that would be affected.
- Evaluates `when` filters against the sample/current schema payload (`filtered_out` vs. `will_trigger`).
- Shows each link's reaction mode (`notify`, `approve`, `auto`), `deps_sync` barrier status, active `pause_states`, contract compatibility warnings, and **every human approval gate required**.

---

## 11. Simulated Handoffs (`faktri simulate-handoff`, F9, N12)

`faktri simulate-handoff <bay-id> --from <dep-alias> --payload <file.json> [--dry-run]` tests a Dependent Bay end-to-end without waiting for a real upstream release:
- Validates `<file.json>` against `deps[].events.<event>.input_schema` (or top-level `input_schema`), evaluates `when` and `map`, and writes `.faktri/run-context/inputs.json`.
- Marks the Run `simulated: true` in SQLite.
- **Safety guarantee (N12):** Simulated runs execute **ONLY** `role: build` and `role: verify` stages — they **stop before `role: land`, `role: release`, `role: deploy`, and `role: rollback`** (marked `simulated_skipped`). They receive **zero secrets** (`stage.secrets` and `environments[].secrets` stripped), **never** write to `latest_handoffs`, **never** emit real outbound handoffs or `Result Receipt`s, **never** open/merge PRs, and are excluded from production `run_metrics` / daily failure rates.
