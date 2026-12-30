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
6. **Seal envelope:** Generate canonical 26-character uppercase Crockford Base32 ULID `handoff_id` (`^[0-7][0-9A-HJKMNP-TV-Z]{25}$`; persisted pre-ULID `ho_*` historical records remain readable and replayable without mutating `envelope_json`, while malformed IDs are rejected), deterministic `idempotency_key` (`<factory_id>:<bay_id>:<run_id>:<event>`), populate `source` (including `epoch` and monotonic `sequence`, R16), `contract`, and `provenance`, and attach a detached Ed25519 `signature` covering the canonical envelope excluding `signature` (**mandatory** for all cross-factory handoffs; optional for local same-factory handoffs, C3).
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
| `handoff_id` | Yes | Canonical 26-char uppercase Crockford Base32 ULID for new handoffs (`^[0-7][0-9A-HJKMNP-TV-Z]{25}$`); historical persisted `ho_*` IDs remain readable/replayable unchanged. |
| `idempotency_key` | Yes | `<factory_id>:<bay_id>:<run_id>:<event>` preventing duplicate side effects. |
| `event` | Yes | `"release"`, `"deploy"`, or `"withdraw"` (F7). |
| `target` | Remote | `{ factory_id, bay_id? }` bound under the signature preventing cross-peer misrouting (S7). |
| `expires_at` | Remote | RFC 3339 UTC expiry timestamp; consumers reject expired envelopes as `expired_rejected` (S7). |
| `source` | Yes | `factory_id`, `bay_id`, `run_id`, `emitted_at`, restore `epoch` + monotonic `sequence` (S7, R16), `cascade_depth` / `root_run_id` (S19), `external` (G4), optional `git_commit`, `git_ref`, `release_tag`, and `landing` (`branch`, `pr_url`, `merge_commit`, F1). |
| `contract` | Yes | `schema_id`, `schema_version` (semver), `payload_sha256`, optional `adapter_kind` and `spec_sha256` (G2). |
| `payload` | Yes | Validated JSON object emitted by the Provider Bay. |
| `migration_brief` | Breaking | Structured change note (`breaking`, `summary`, `adapter_kind`, `schema_diff`, `changes[]` with `before`/`after`/`guidance`; untrusted data, G5). |
| `provenance` | No | `trigger_type` (incl. `external-watch`, G4), per-stage summary (`id`, `role`, `harness`, `model`, `status`, `rounds`, `duration_ms`, F2), `preflight` scorecard (G3), and structured authenticated `approver` (`principal_id`, `display_name`, `role`, `auth_method`, `approved_at`, `approval_id`, `approved_digest`, `self_approved`, S1, S16). |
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

### 5.1 CI-Only Mode (`--ci`, G1)

Teams can adopt FaktriOS in ten minutes as a stateless CI step in **GitHub Actions** or **GitLab CI** — **zero daemon, zero login, zero AI agents**:

- **Commands:** `faktri validate --ci`, `faktri check-contracts --ci --manifests "<glob>"`, and `faktri plan <provider-bay-id> --ci --manifests "<glob>"` (e.g. `faktri plan api-service --ci --manifests "examples/core-only/*/faktri.yml"`).
- **Output formats (`--format`):** `text`, `json`, `github-pr-comment` (Markdown table), `gitlab-mr` (Markdown table), or `sarif` (code-scanning upload).
- **Exit codes:** `0` compatible, `2` invalid manifest/cycle, `3` breaking contract change.
- **Multi-repo checkout (T2):** `--ci` mode only sees manifests present in the checked-out workspace. In multi-repo setups, the CI job must also check out dependent repositories (e.g., sibling directories matched by `--manifests`) or pass a fetched manifests directory; when zero dependent bays match, `--ci` prints a reminder instead of assuming none exist.
- **Security (S15):** Runs fully offline — reads only checked-out workspace manifests and local contract specs with zero network `$ref` fetches.

### 5.2 Contract Adapters (`outputs.<event>.adapter`, G2)

Instead of hand-maintaining a second JSON Schema, Bays point `adapter.spec` at the contract the repository already owns. All parsers run **offline static AST/schema analysis** (never executing repo code or fetching remote `$ref`s, S15):

| `adapter.kind` | Source Format | Breaking Changes Detected |
| --- | --- | --- |
| `openapi` | OpenAPI 3.0 / 3.1 (`.yaml` / `.json`) | Removed path/method, new required param/header/body field, narrowed response schema, removed enum value, status code change. |
| `protobuf` | `.proto` (proto2 / proto3) | Removed field or changed tag number, field type change, removed RPC/service, changed cardinality (`repeated` ↔ scalar), removed enum value. |
| `graphql` | `.graphql` / `.gql` SDL | Removed type/field/argument, new non-null input field/argument, changed return type, removed enum value, narrowed interface. |
| `ts-types` | TypeScript `.d.ts` exports | Removed exported type/function/interface, narrowed parameter type, widened return type, added required object property on input types. |
| `json-schema` | Draft 2020-12 `.schema.json` | Standard rules in Section 5 table above. |

`compat_mode: strict` *(default)* flags all breaking removals and additions disallowed by closed consumers; `backward` permits additive optional fields. On release, the daemon stores `contract.adapter_kind` and `contract.spec_sha256`.

---

## 6. Built-In Schema Presets

To minimize boilerplate, Bays can reference built-in Draft 2020-12 presets by URI in `outputs.<event>.schema` or `deps[].input_schema`:

| Preset URI | Required Fields | Optional Fields |
| --- | --- | --- |
| `faktri://presets/git-release/v1` | `release_tag`, `commit_sha`, `repo_url` | `changelog_url`, `breaking_changes` |
| `faktri://presets/deploy/v1` | `environment`, `base_url`, `commit_sha` | `health_url`, `region`, `image_digest` |
| `faktri://presets/package/v1` | `name`, `version`, `registry_url` | `integrity`, `tarball_url` |
| `faktri://presets/external-release/v1` | `source`, `ref`, `version` | `release_notes_url`, `published_at`, `tag`, `integrity` |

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
  -- Transport retries reuse the existing delivery row for (handoff_id, target_factory_id, target_bay_id);
  -- explicit `faktri replay` allocates a new delivery_id row while rollups collapse by unique consumer.
  UNIQUE (delivery_id)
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
  subject_kind      TEXT NOT NULL CHECK (subject_kind IN ('handoff_delivery', 'stage_gate', 'env_promotion', 'protected_path_change', 'run_review', 'change_set_review')),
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
  -- Explicit replays record a new delivery_id and receipt attempt; rollups count the latest receipt per (responder_factory, responder_bay).
  UNIQUE (handoff_id, delivery_id)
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
3. Any unstarted `awaiting_approval`, `waiting_sync`, or `paused_queued` deliveries referencing `supersedes_handoff_id` are canceled immediately. **Queued runs (Q3):** any `Queued` run started from `supersedes_handoff_id` is canceled with `cancel_reason: handoff_withdrawn`, and an in-flight run from it is stopped before its next `land`, `release`, or `deploy` stage. Start-time admission re-checks this as a backstop (see [04](04-harnesses-and-channels.md) §3.1 rule 10).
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

---

## 12. Downstream Pre-Flight (`faktri preflight`, G3)

Before a Provider Bay emits a release, **Downstream Pre-Flight** runs each Dependent Bay's `build` (optional, default deterministic `verify` only) and `verify` stages against the **release candidate** — giving the approver `"3 of 3 dependents pass"` **before** releasing, not after:

- **Execution & safety (N12):** Uses the same zero-secret isolated runner as `simulate-handoff` (`bay.preflight`: `dependents: "all" | [...]`, `require_all_pass: true`, `allow_agent_build: false`, `timeout: 20m`, `max_parallel_dependents: 3`). Stops before `land`/`release`/`deploy`/`rollback`, never touches `latest_handoffs`, and never emits real handoffs.
- **Release gate scorecard:** Results attach to the Provider's `run_review` / `gate` approval card and `provenance.preflight` (`total_dependents`, `passed`, `failed`, `skipped`, `summary`, `results[]`). When `require_all_pass: true`, a failing dependent blocks release unless an `approver`/`admin` explicitly overrides with an audited reason.
- **Scope:** Local dependents run in **M2**; federated remote dependents execute via signed pre-flight requests in **M3**.

---

## 13. One-Sided Adoption: External Unmanaged Upstreams (G4)

Dependent Bays can depend on repositories or packages that have **no `faktri.yml`** using `deps[].external` (plus required `alias`):

- **Supported sources:** `git-tags`, `github-release`, `gitlab-release`, `npm`, `pypi`, `crates`, `go-proxy`.
- **Service identity & egress safety (N6, S5):** Polling runs under fixed-scope **`svc_watcher:<bay>:<alias>`** (minimum interval `5m`, S19) restricted strictly to `[security.ceilings].allowed_external_watcher_hosts` (blocking loopback, metadata `169.254.169.254`, and RFC 1918 CIDRs).
- **Synthesized handoff & tainting (S2):** On a new version matching optional `version_range`, the watcher synthesizes an immutable `faktri.handoff/v1` envelope with `source.external: true`, `provenance.trigger_type: "external-watch"`, and payload matching `faktri://presets/external-release/v1` (optionally enriched by an offline `external.adapter` diff, G2). All synthesized payloads and release notes are marked **tainted untrusted data**.

---

## 14. Migration Briefs (`migration_brief`, G5)

Whenever a release contains contract changes (especially breaking changes), FaktriOS attaches a structured **`migration_brief`** directly to the `HandoffEnvelope`:

- **Generation:** The daemon deterministically computes `breaking`, `adapter_kind`, `schema_diff`, and structured `changes[]` (`kind`, `symbol`, `impact`, `before`, `after`, `guidance`) by diffing the previous release contract against the new one (G2). Providers may optionally supply `outputs.<event>.migration_brief_file` (workspace-contained JSON, S15) to add human-authored `before`/`after` examples and upgrade hints.
- **Size & safety (S2, S11, S18, S19):** Capped at `max_migration_brief_bytes` (`64 KiB`), secret-scrubbed before sealing, rendered HTML-sanitized on approval cards for one-glance human review, and mounted read-only at `.faktri/run-context/migration-brief.json` for the Dependent Bay's agent as **strictly untrusted data** (never interpolated into prompts or commands).

---

## 15. Linked Change Sets (`bay.change_set`, G6)

One change that spans several bays (e.g., a provider API change plus its consumer update) lands as **linked PRs merged in dependency order, or not released at all**.

1. **Create:** `faktri changeset create --title "<t>" --bays payments-api,web-app` allocates `change_set.id` (`cs_<ulid>`) and queues one run per member bay (default `queue` mode, F21). Each member's `land` stage opens a PR on branch `faktri/<bay>/<cs-id>` carrying a `Faktri-Change-Set: <id>` trailer and cross-links the sibling PRs in its description (`provenance.change_set.linked_prs`).
2. **Prepare (nothing merged yet):** Every member must reach `AWAITING_MERGE` with a passed `verify`. Pre-flight (G3) tests each dependent against the **provider PR head plus the other member heads**, so the set is validated together rather than one repo at a time.
3. **One bundle review:** A `change_set_review` approval binds `bound_digest = SHA-256(cs_id || sorted(member run_review bound_digests))` (S16). Each member still needs an approver who holds a role **scoped to that bay** with independent (non-self) approval in **both** `solo` and `team` profiles (N7); one human holding all scopes may approve the bundle in a single action (R1).
4. **Merge in dependency order:** With `merge_order: dependency` the daemon topologically sorts members by `deps[]` (providers first) and merges one at a time using each bay's own landing credential (N21), waiting for platform checks and re-verifying the merge commit before moving on.
5. **No release unless complete:** `release`/`deploy` stages of all members are held until **every** PR is merged. Handoffs then emit in dependency order with `provenance.change_set { id, position, total }`.

**Failure semantics (stated honestly):** Git hosts offer no cross-repo atomic merge. FaktriOS guarantees *no release is emitted* unless the whole set merged. If a PR fails or times out (`change_set.timeout`, default `72h`) **before** the first merge, the set aborts and nothing lands. If it fails **after** ≥1 merge, remaining PRs are labeled and held, the landed members are listed on the set, and the daemon drafts **revert PRs** that still need normal approval (never auto-merged). Limits: `max_bays` (default `5`, S19).

---

## 16. Staged Rollout (`bay.rollout`, G7)

A provider can release to one dependent first, continue on a green receipt, and withdraw automatically past a failure threshold.

- **Waves:** `rollout.strategy: staged` with ordered `waves[]` (`name`, `bays[]`, optional `soak`). Bays not listed form an implicit final wave `rest`. Only wave 1 receives the release; later waves stay `held` in the ledger and show `provenance.rollout { wave, wave_index, wave_count }` when delivered.
- **Continue rule:** `continue_on: green-receipt` *(default)* advances when every bay in the wave returned a verified `succeeded` receipt (F6, S7) and `soak` elapsed. `continue_on: manual` needs `faktri rollout <bay> continue` (`operator`+).
- **Failure threshold:** `failure_threshold { max_failed (default 1), max_failure_pct }` is evaluated **by the daemon from signed receipts only** (`failed`, `rejected`, `schema_mismatch`, `rolled_back`, or no receipt before `wave_timeout`, default `24h`). Crossing it stops all remaining waves.
- **Automatic withdraw:** With `auto_withdraw: true` the daemon emits a `withdraw` event (F7) to every bay already notified, under the fixed service identity `svc_rollout:<bay>` (N6, N11). That identity may **only** withdraw — never release, deploy, or approve. Dependents' own `mode` rules (approve/auto) still apply to the withdraw event.
- **Interplay:** Rollout gates *delivery*; it does not replace dependents' own approvals. Pre-flight (G3) runs before wave 1.

---

## 17. Impact Comment on the Provider PR (`bay.impact_comment`, G8)

Before merge, the provider's PR shows which dependents would break.

- **Trigger:** `pull_request` events from the Bay's `git` trigger (opened, synchronize). Runs `check-contracts` of the **PR head contract** (schema or adapter, G2) against each dependent's `input_schema`/`map` read from their `trusted_branch` manifests. With `include_preflight: true` it also runs zero-secret pre-flight against the PR head (never for fork PRs, S13).
- **Output:** One upserted comment (hidden marker `<!-- faktri-impact -->`) and/or a check run (`mode: comment | check | both`): table of dependents with `ok`, `warning`, `breaking`, `unknown`, the exact symbols that break (from the Migration Brief diff, G5), required approvals, and the current release badge (G14). `block_merge_on_break: true` makes the check fail on `breaking`.
- **Stateless variant (G1):** `faktri plan <provider-bay-id> --ci --format github-pr-comment` produces the same table inside GitHub Actions/GitLab CI with no daemon.
- **Public-repo privacy (`visibility: counts-only`, T5):** Set `bay.impact_comment.visibility: counts-only` (or pass `--counts-only` to `impact`, `plan`, or `check-contracts`) to emit only aggregate counts (total impacted, breaking, compatible, approvals required) without naming private dependent bays.
- **Safety:** Text is composed only from daemon-computed fields; PR title/body are never echoed raw (S2, S18); the comment carries no approval buttons; the bot token is scoped to PR comments/checks (N21); capped at `max_impact_comment_bytes` (S19).

---

## 18. Standard Provenance Export (`bay.attestations`, G9)

Each sealed envelope can be exported in formats security teams already accept. Export is derived from the immutable ledger and never changes what was signed.

| Format | Shape |
| --- | --- |
| `in-toto-slsa-v1` | in-toto Statement v1 (`_type: https://in-toto.io/Statement/v1`) with `predicateType: https://slsa.dev/provenance/v1`, wrapped in a DSSE envelope (`payloadType: application/vnd.in-toto+json`) signed with the factory Ed25519 key (S6). |
| `cloudevents-1.0` | CloudEvents 1.0 JSON (structured mode): `specversion: "1.0"`, `id = handoff_id`, `source = faktri://<factory>/<bay>`, `type = dev.faktrios.<event>.v1`, `subject = release_tag`, `time = emitted_at`, `datacontenttype: application/json`, `data` = the envelope (payload included only when the bay allows it). |

**Field mapping to SLSA provenance:**

| SLSA field | Source in FaktriOS |
| --- | --- |
| `subject[]` | Declared release artifacts (`produces.artifacts[]` SHA-256) plus the handoff `payload_sha256` |
| `buildDefinition.buildType` | `https://faktrios.dev/buildtypes/bay-run/v1` |
| `buildDefinition.externalParameters` | Trigger type, event, ref (**untrusted values stay data**, never executed) |
| `buildDefinition.resolvedDependencies[]` | `source.git_commit`, sandbox image digest (R2), harness identity and `plugin_sha256` (S14), manifest SHA-256 |
| `runDetails.builder.id` | `faktri://<factory_id>` (key `source.key_id`) |
| `runDetails.metadata` | `invocationId = run_id`, start/finish times, `provenance.stages[]` summary, `provenance.preflight`, `provenance.approver` |

**Honesty rule:** FaktriOS asserts what it measured and **does not claim a SLSA build level** unless an `admin` sets one in factory config after review. `faktri attest verify <file>` checks the DSSE signature against the factory key history (including rotated keys). Sinks are named by `sink_ref` and configured only by an `admin` (`allowed_attestation_sinks`, S11); secrets and tainted payload fields are scrubbed first.

---

## 19. One Trace per Cascade (OpenTelemetry, G10)

- **Trace identity:** `trace_id` = first 16 bytes of `SHA-256("faktri-trace" || source.root_run_id)` (hex). Every hop in a cascade therefore joins the same trace without sharing run IDs in clear text. `provenance.trace { trace_id, span_id }` travels in the envelope; receipts return a W3C `traceparent` so the trace closes at the last receipt.
- **Spans:** `faktri.cascade` (root, first trigger) → `faktri.run` (per bay) → `faktri.stage` (per stage and repair round) plus `faktri.approval.wait`, `faktri.handoff` (emit → deliver), `faktri.preflight`, `faktri.rollout.wave`, and `faktri.receipt`.
- **Attributes (allowlist):** `faktri.factory`, `faktri.bay`, `faktri.run.id`, `faktri.stage.role`, `faktri.status`, `faktri.rounds`, `faktri.cost_usd`, `faktri.cascade_depth`, `faktri.change_set.id`, `faktri.rollout.wave`. **Never** payloads, prompts, logs, file paths, or secrets (S11).
- **Export:** Each factory exports its own spans over OTLP to an admin-configured exporter (`exporter_ref`, `allowed_otel_exporters`); the backend joins them by `trace_id`. `faktri trace <root-run-id>` renders a local tree without any backend.

---

## 20. Dependency Discovery (`faktri discover`, G12)

`faktri discover` proposes `deps[]` entries so nobody has to map a dozen repos by hand.

- **Inputs (offline, read-only):** For every registered bay, the `trusted_branch` copies of `package.json` (`name`, `dependencies`, `devDependencies`, `workspaces`), `go.mod` (`module`, `require`, local `replace`), and `Cargo.toml` (`[package]`, `[dependencies]` including `path`/`git`, `[workspace]`). Parsed as static data; no install scripts or build tools run.
- **Matching:** Build a map *published identity → bay* (package name, Go module, crate name). When bay B depends on an identity published by registered bay A, propose `deps: [{ bay: A, alias, on: [release], mode: notify }]` with `evidence` (`file:line`) and a `confidence` score. Local `path`/`replace` links raise confidence; version-only matches stay `medium`.
- **External upstreams (optional):** `--include-external` proposes `deps[].external` watchers (G4) for matching npm/crates/Go modules you select with `--only <pattern>`; nothing is proposed in bulk.
- **Safety:** Output is a **proposal and manifest diff**, never a silent write. Proposed `mode` is always `notify` (never `auto`); the cycle checker runs before display; package names are untrusted data (S2). Applying goes through the guided diff flow (S5/N8) so relaxing a mode still needs an `admin`.

---

## 21. Release Status Badge (`bay.badge`, G14)

A shareable one-liner per release, computed by the daemon from receipts (F6) and rollout state (G7):

```text
payments-api v2.4.0 · 3 of 3 dependents green
payments-api v2.4.0 · 2 of 3 dependents green · 1 pending
payments-api v2.4.0 · withdrawn (1 of 3 failed)
```

- **States:** `green` (verified `succeeded` receipt), `red` (`failed`, `rejected`, `schema_mismatch`), `pending` (no receipt yet or held in a later wave), `rolled_back`, `withdrawn`.
- **Surfaces (`publish[]`):** `pr-comment`, `release-notes`, `chat`, and `json-endpoint` (`GET /api/v1/bays/{id}/badge?release=<tag>` returning shields-style JSON `{ schemaVersion, label, message, color }`).
- **Visibility:** `private` *(default)* or `team`; the endpoint requires authentication (S1). There is no anonymous public badge, because it would reveal dependent bay counts. The badge is informational and never authorizes anything.
