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
6. **Seal envelope:** Generate ULID `handoff_id`, deterministic `idempotency_key` (`<factory_id>:<bay_id>:<run_id>:<event>`), populate `source`, `contract`, and `provenance`, and optionally attach an Ed25519 `signature` covering the canonical envelope excluding `signature`.
7. **Atomic persist:** Insert the envelope into `handoffs` and fan-out delivery rows into `handoff_deliveries` in a single SQLite transaction.

---

## 3. Consumer-Side Ingestion & Mapping

When a Dependent Bay receives a `HandoffEnvelope`:

1. **Verify envelope structure:** Validate against `faktri.handoff/v1`.
2. **Verify signature (remote):** If received from a remote Factory, verify `signature` against the sender's pinned Ed25519 public key and confirm `payload_sha256` matches JCS-canonicalized `payload`.
3. **Deduplicate:** Check `(target_bay_id, idempotency_key)`. Duplicate deliveries return `200 OK` (ACK) without triggering duplicate runs.
4. **Validate consumer contract:** If `deps[].input_schema` is specified, validate `envelope.payload` against it. On mismatch, record delivery state as `schema_mismatch`, emit `on_failure` notification, and **block** auto-execution.
5. **Evaluate condition (`deps[].when`, F4):** If `when` is defined and evaluates to `false`, persist the delivery as `filtered_out` (no run, no approval noise) and still update `latest_handoffs` only if desired by policy.
6. **Check pause state (F5):** If the `factory`, target `bay`, or specific `(target_bay_id, source_ref)` link is paused in `pause_states`, record delivery as `paused_queued`. Queued deliveries drain in order when resumed.
7. **Map & hydrate multi-upstream inputs (F3, S2):**
   - Update `latest_handoffs` for `(target_bay_id, dep_alias)` with the validated envelope.
   - Evaluate `deps[].map` expressions and write `.faktri/run-context/inputs.json` containing the triggering dependency (`fresh: true`) plus sibling dependencies hydrated from `latest_handoffs` (`present`, `fresh: false`, `payload`, `mapped`).
   - External values are written **strictly as JSON data**, never interpolated into `command` or `prompt` (S2).
8. **Apply `deps_sync` & reaction mode:**
   - If `deps_sync.strategy == "all"`, transition delivery to `waiting_sync` until every alias in `wait_for` has a fresh handoff within `window`.
   - `notify`: Record & send alerts to `notify_channels`.
   - `approve`: Enqueue approval record, send alerts to `notify_channels`, pause until an authenticated `approver`/`admin` decides.
   - `auto`: Apply `debounce` timer and `concurrency` rule (`queue`, `cancel-previous`, `drop`), then enqueue Run.

---

## 4. `HandoffEnvelope` Wire Format Summary

See [examples/handoff-sample.json](../../examples/handoff-sample.json) for a complete example.

| Field | Required | Purpose |
| --- | --- | --- |
| `envelope_version` | Yes | Constant `"faktri.handoff/v1"`. |
| `handoff_id` | Yes | Unique ULID for traceability and replay. |
| `idempotency_key` | Yes | `<factory_id>:<bay_id>:<run_id>:<event>` preventing duplicate side effects. |
| `event` | Yes | `"release"` or `"deploy"`. |
| `source` | Yes | `factory_id`, `bay_id`, `run_id`, `emitted_at`, optional `git_commit`, `git_ref`, `release_tag`, and `landing` (`branch`, `pr_url`, `merge_commit`, F1). |
| `contract` | Yes | `schema_id`, `schema_version` (semver), `payload_sha256`. |
| `payload` | Yes | Validated JSON object emitted by the Provider Bay. |
| `provenance` | No | `trigger_type`, per-stage summary (`id`, `role`, `harness`, `model`, `status`, `rounds`, `duration_ms`, F2), and structured authenticated `approver` (`principal_id`, `display_name`, `role`, `auth_method`, `approved_at`, S1). |
| `signature` | No | Detached Ed25519 signature (`algorithm`, `key_id`, `value`) required for cross-factory handoffs. |

---

## 5. Static Contract Compatibility Checking (`faktri check-contracts`)

Before releasing a Provider Bay, `faktri check-contracts` compares every Dependent Bay's `input_schema` (and `map` paths) against the Provider Bay's `outputs.<event>.schema`.

| Producer Schema Change | Classification | Effect |
| --- | --- | --- |
| Adding a new **optional** property | Non-breaking | Allowed (even if consumer sets `additionalProperties: false`? **Warn** — flagged as incompatible if consumer forbids extra properties). |
| Adding a new **required** property | Non-breaking for consumers unless missing from producer | Allowed for consumers that only read existing fields; **Breaking** if consumer fails validation on extra fields. |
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
  event             TEXT NOT NULL CHECK (event IN ('release', 'deploy')),
  source_factory_id TEXT NOT NULL,
  source_bay_id     TEXT NOT NULL,
  source_run_id     TEXT NOT NULL,
  schema_id         TEXT NOT NULL,
  schema_version    TEXT NOT NULL,
  payload_sha256    TEXT NOT NULL,
  envelope_json     TEXT NOT NULL,
  emitted_at        TEXT NOT NULL,
  received_at       TEXT NOT NULL
);

CREATE TABLE handoff_deliveries (
  delivery_id       TEXT PRIMARY KEY,
  handoff_id        TEXT NOT NULL REFERENCES handoffs(handoff_id),
  target_factory_id TEXT NOT NULL,
  target_bay_id     TEXT NOT NULL,
  mode              TEXT NOT NULL CHECK (mode IN ('notify', 'approve', 'auto')),
  status            TEXT NOT NULL, -- queued, retrying, delivered, filtered_out, paused_queued, waiting_sync, awaiting_approval, triggered, schema_mismatch, dead_letter, dismissed
  attempt_count     INTEGER NOT NULL DEFAULT 0,
  next_attempt_at   TEXT,
  last_error        TEXT,
  triggered_run_id  TEXT,
  updated_at        TEXT NOT NULL,
  UNIQUE (handoff_id, target_factory_id, target_bay_id)
);

-- Multi-upstream hydration cache (F3)
CREATE TABLE latest_handoffs (
  target_bay_id     TEXT NOT NULL,
  dep_alias         TEXT NOT NULL,
  handoff_id        TEXT NOT NULL REFERENCES handoffs(handoff_id),
  mapped_json       TEXT NOT NULL,
  updated_at        TEXT NOT NULL,
  PRIMARY KEY (target_bay_id, dep_alias)
);

-- Pause scopes for factory, bay, or single dep link (F5)
CREATE TABLE pause_states (
  scope_kind        TEXT NOT NULL CHECK (scope_kind IN ('factory', 'bay', 'link')),
  scope_id          TEXT NOT NULL, -- '*' for factory, '<bay-id>' for bay, '<source_ref>-><bay-id>' for link
  paused_by         TEXT NOT NULL, -- authenticated principal_id (S1)
  reason            TEXT,
  paused_at         TEXT NOT NULL,
  PRIMARY KEY (scope_kind, scope_id)
);
```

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

## 9. Release Withdrawal (`withdraw` Event, F7)

`faktri withdraw <bay-id> <handoff-id> [--reason <text>]` emits a signed `faktri.handoff/v1` envelope with:
- `event: "withdraw"`
- `supersedes_handoff_id: "<original-handoff-id>"`
- Built-in preset `faktri://presets/withdraw/v1` (required: `reason`, `superseded_release_tag`; optional: `recommended_rollback_tag`, `severity`).

When a Dependent Bay subscribing to `on: [..., withdraw]` receives a withdrawal:
1. Any unstarted `awaiting_approval`, `waiting_sync`, or `paused_queued` deliveries referencing `supersedes_handoff_id` are canceled immediately.
2. If the original release already ran, the Bay executes any matching `role: rollback` stage (`when: "trigger.event == 'withdraw'"`) and returns a receipt with `outcome: "rolled_back"`.

---

## 10. Cascade Preview (`faktri plan`, F8)

`faktri plan <bay-id> [--event release|deploy|withdraw] [--payload <file>] [--json]` performs a **read-only** simulation across the multi-factory DAG:
- Lists every transitive Dependent Bay (local and synced remote) that would be affected.
- Evaluates `when` filters against the sample/current schema payload (`filtered_out` vs. `will_trigger`).
- Shows each link's reaction mode (`notify`, `approve`, `auto`), `deps_sync` barrier status, active `pause_states`, contract compatibility warnings, and **every human approval gate required**.

---

## 11. Simulated Handoffs (`faktri simulate-handoff`, F9)

`faktri simulate-handoff <bay-id> --from <dep-alias> --payload <file.json> [--dry-run]` tests a Dependent Bay end-to-end without waiting for a real upstream release:
- Validates `<file.json>` against `deps[].input_schema`, evaluates `deps[].when` and `deps[].map`, and writes `.faktri/run-context/inputs.json`.
- Marks the Run `simulated: true` in SQLite.
- **Safety guarantee:** Simulated runs **never** emit real outbound handoffs, **never** send `Result Receipt`s to upstream Providers, **never** open/merge real PRs (`land` stops at dry-run diff), and are excluded from production `run_metrics` / daily failure rates.
