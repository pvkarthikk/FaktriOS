# 02 — `faktri.yml` Manifest Specification

Every FaktriOS Bay is defined by a `faktri.yml` file (usually at the repository root). The authoritative machine-readable contract is [schemas/faktri.v1.schema.json](../../schemas/faktri.v1.schema.json) (`https://json-schema.org/draft/2020-12/schema`).

Unknown top-level keys are rejected (`additionalProperties: false`) so typos are caught immediately by `faktri validate`.

---

## 1. Top-Level Structure

| Key | Type | Required | Description |
| --- | --- | --- | --- |
| `apiVersion` | `"faktri/v1"` | Yes | Manifest schema version constant. |
| `bay` | `object` | Yes | Identity, repo metadata, tags, and workspace isolation strategy. |
| `manager` | `object` | No | Optional Bay Manager agent config (`harness`, `model`, `autonomy`, `instructions`, `chat_channels`). |
| `harnesses` | `map<slug, Harness>` | No | Named execution adapters available to stages in `flow`. |
| `triggers` | `Trigger[]` | No | Inbound CLI, Git, webhook, cron, or chat channels that can start this Bay. |
| `deps` | `Dependency[]` | No | Upstream Provider Bays (local or `<factory>/<bay>`) whose events notify this Bay. |
| `deps_sync` | `object` | No | Multi-upstream sync strategy (`any` with latest-handoff hydration, or `all` barrier) (F3). |
| `inputs` | `object` (JSON Schema) | No | Schema validating inputs supplied on manual or channel-triggered runs. |
| `outputs` | `{ release?, deploy?, withdraw? }` | No | Typed output contracts emitted when `release` or `deploy` stages finish; `withdraw` contracts (`outputs.withdraw`) are emitted by `faktri withdraw`. |
| `flow` | `Stage[]` | Yes | Non-empty DAG of stages executed for each Run. |
| `environments` | `Environment[]` | No | Named deployment targets and staging-to-production promotion gates (F12). |
| `budget` | `object` | No | Bay-level per-run (`max_tokens`, `max_usd`) and per-day (`max_daily_tokens`, `max_daily_usd`, `on_exceed`) spend caps (F13). |
| `notifications` | `object` | No | Outbound routing (`on_release`, `on_deploy`, `on_withdraw`, `on_failure`, `on_approval_needed`), `reminders`, and `daily_digest` (F14). |
| `policy` | `object` | No | Remote consent, secret redaction, and `protected_paths` (S4). Concurrency is configured via `bay.assembly_lines.max_lines`, not `policy.max_concurrent_runs`. |
| `memory` | `object` | No | Per-bay episodic/semantic/procedural memory retention, redaction, and sharing settings (F20). |
| `evolve` | `object` | No | Threshold-gated self-evolution settings (`min_episodes`, `min_confidence`, `min_impact_pct`, `cooldown`, `eval_window_runs`) (F20). |

---

## 2. Section Reference

### 2.1 `bay`

| Field | Type | Required | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | `slug` | Yes | — | 3–64 lowercase chars `[a-z0-9-]`. Unique within its Factory. |
| `name` | `string` | Yes | — | Display label shown in CLI and Web UI. |
| `description` | `string` | No | `""` | Short summary of what this Bay builds/releases. |
| `repo.url` | `string` | No | — | Git clone URL or local path. |
| `repo.default_branch` | `string` | No | `"main"` | Default ref used when triggering runs without an explicit ref. |
| `repo.trusted_branch` | `string` | No | `"main"` | Authoritative branch whose `faktri.yml` and `protected_paths` govern runs (S4, S13). |
| `repo.root` | `string` | No | `"."` | Forward-slash relative root directory for monorepo bays (F11, contained within workspace, S15). |
| `repo.manifest_path` | `string` | No | — | Forward-slash relative path to `faktri.yml` inside a monorepo (F11, S15). |
| `tags` | `string[]` | No | `[]` | Unique labels for filtering (`backend`, `frontend`, `core-service`). |
| `workspace.strategy` | `"git-worktree" \| "ephemeral-dir" \| "in-place"` | No | `"git-worktree"` | Isolation mode per Run. See [04 — Harnesses & Channels](04-harnesses-and-channels.md). |
| `workspace.workdir` | `string` | No | `"."` | Relative subdirectory inside the workspace (no `..`/absolute/symlink escape, S15). |
| `workspace.sandbox` | `{ isolation, image?, network, allowed_hosts?, network_by_role?, read_only_paths? }` | No | `container` / `none` | OS/container boundary isolating **ALL** workspace-executing stages (`build`, `verify`, `release`, `deploy`, `rollback`), blocking host FS, daemon sockets/pipes, and loopback ports `7421`/`7422` (S3, N1, N2). `image` (`@sha256:` pinned toolchain image) is **required** for `container`, and `network_by_role` isolates `build` from `release`/`deploy` targets (R2). |
| `landing` | `{ strategy, wait_for_merge?, merge_timeout?, credential_ref?, branch_prefix?, merge_method?, draft_pr?, commit_signoff?, delete_branch_on_merge? }` | No | `pr-only` / `wait_for_merge: true` / `72h` / `faktri/` / `squash` | How verified build edits become branches, commits, PRs, and merges using an OS-keystore bot account (`credential_ref`, N21); pauses in `awaiting_merge` (freeing the assembly line slot, expiring after `merge_timeout`, R11) before `release`/`deploy` run from `merge_commit` (F1, N4). |
| `review` | `{ mode, pr_merge_satisfies_review? }` | No | `combined` / `true` | Consolidates `protected_paths` diffs, PR merge, and `release`/`deploy` secret authorization into **one combined human review per run** (`per-gate` restores separate stops, R1). |
| `preflight` | `{ enabled, dependents?, require_all_pass?, allow_agent_build?, timeout?, max_parallel_dependents? }` | No | `enabled: false` / `all` / `true` / `false` | Runs zero-secret downstream `verify` (and optional `build`) across dependents against the RC before releasing (`"3 of 3 dependents pass"`, G3, N12). |
| `change_set` | `{ enabled, merge_order?, atomic?, require_preflight?, max_bays?, timeout? }` | No | `enabled: false` / `dependency` / `true` / `true` / `5` / `72h` | Participates in linked change sets: linked PRs merged in dependency order; no release unless all merged (G6). |
| `rollout` | `{ strategy, waves[], continue_on?, failure_threshold?, auto_withdraw?, wave_timeout? }` | No | `strategy: all` / `green-receipt` / `max_failed: 1` / `true` / `24h` | Staged release to dependents wave by wave with automatic `withdraw` past the threshold (G7). |
| `impact_comment` | `{ enabled, target?, mode?, include_preflight?, max_dependents_listed?, block_merge_on_break? }` | No | `false` / `github` / `comment` / `false` / `20` / `false` | Posts which dependents would break on the provider's PR before merge (G8). |
| `badge` | `{ enabled, publish[], visibility? }` | No | `false` / `[]` / `private` | Release status line such as `v2.4.0 · 3 of 3 dependents green` (G14). |
| `attestations` | `{ formats[], sign?, attach_to_release?, sink_ref? }` | No | off / `true` / `true` | Exports envelopes as `in-toto-slsa-v1` and/or `cloudevents-1.0` (G9). |
| `telemetry` | `{ enabled, sampling?, exporter_ref?, include_payloads }` | No | `false` / `1` / — / `false` (const) | OpenTelemetry spans for the cascade; payloads never exported (G10). |
| `assembly_lines.max_lines` | `integer` (`>= 1`) | No | `1` | Max simultaneous Assembly Lines (each in its own isolated `git-worktree` and sandbox), clamped by `[security.ceilings].max_assembly_lines_per_bay` and `[security.limits].max_total_assembly_lines`. `workspace.strategy: "in-place"` forbids `max_lines > 1` (F21). |
| `assembly_lines.default_mode` | `"queue" \| "parallel"` | No | `"queue"` | Default task mode when none is specified (`queue` runs one-by-one in FIFO order; `parallel` allocates another free line up to `max_lines`). `in-place` forbids `"parallel"` (F21). |
| `assembly_lines.max_queue_depth` | `integer` (`>= 1`) | No | `50` | Max pending tasks allowed in this Bay's queues before new submissions return HTTP `429 queue_full` (F21). |
| `assembly_lines.worktree_cleanup` | `"on-finish" \| "retain-on-failure"` | No | `"on-finish"` | Whether to remove a line's `git-worktree` immediately on completion or retain failed worktrees up to `failed_worktree_hours` (S12, F21). |
| `assembly_lines.queue_gate` | `"wait-merge" \| "stack"` | No | `"wait-merge"` | Serial tasks: wait for the previous PR to merge before starting, or stack on the open PR branch (`max_stack_depth`, default `3`, max `5`). Parallel tasks are not gated (Q1). |
| `assembly_lines.on_conflict` | `"rebase" \| "requeue" \| "fail"` | No | `"rebase"` | When the trusted branch moved: daemon rebase + full re-verify (textual conflict falls back to requeue), requeue from the new head, or fail. `max_conflict_retries` default `2` (Q2). |
| `template` | `{ id, version?, source?, stack? }` | No | — | Origin template metadata (`builtin`, `factory`, `bay`, `git`) and `lang`/`framework`/`app_type` stack (F19). |

### 2.2 `harnesses`

Each entry maps a slug key (e.g. `agent-builder`, `ci-shell`) to an adapter definition:

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `type` | `"shell" \| "docker" \| "claude-code" \| "codex" \| "copilot" \| "openhands" \| "acp" \| "custom"` | Yes | Built-in or plugin harness kind (restricted by `[security.ceilings].allowed_harness_types`, S14). |
| `image` | `string` | No | OCI container image (for `docker`); must be `@sha256:<64-hex>` digest-pinned unless ceiling permits tags (S14). |
| `command` | `string` | No | Binary/shell executable path. |
| `args` | `string[]` | No | Default CLI arguments. |
| `provider` | `string` | No | Model provider identifier checked against `policy.allowed_model_providers` and factory ceiling (S11). |
| `model` | `string` | No | Model identifier for agentic harnesses. |
| `env` | `map<string, string>` | No | Non-secret environment variables. |
| `timeout` | `duration` | No | Default stage timeout (e.g. `20m`, `5m30s`). |
| `plugin` | `string` | No | Built-in plugin ref (e.g. `builtin/human-gate`) or path to JSON-RPC adapter binary. |
| `acp` | `{ protocol_version?, capabilities?{fs,terminal}, permission_policy?, forward_mcp_servers? }` | `type: acp` | Agent Client Protocol client settings; `command` is required with `type: acp` and must be digest-pinned (G13, see [04](04-harnesses-and-channels.md)). |
| `plugin_sha256` | `string` | External plugins | Mandatory 64-char hex SHA-256 digest pin verified before executing non-`builtin/*` plugins (S14). |

Stages may also reference built-in shorthand identifiers (`shell`, `docker`, `git-land`, `human-gate`) without declaring an entry in `harnesses`.

### 2.3 `triggers`

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `id` | `slug` | Yes | Unique trigger ID within the Bay. |
| `type` | `"cli" \| "git" \| "webhook" \| "cron" \| "slack" \| "discord" \| "telegram" \| "github-issue" \| "jira" \| "linear"` | Yes | Inbound event source. Cross-bay handoffs are wired in `deps`, not `triggers`. |
| `events` | `string[]` | No | Accepted event names (e.g., `["push", "tag"]` or `["mention"]`). |
| `branch` | `string` | No | Glob filter for `git` triggers. |
| `paths` / `paths_ignore` | `string[]` | No | Forward-slash glob filters matching changed files for monorepo `git` triggers (F11). |
| `schedule` | `string` | No | Standard 5-field cron expression (for `cron`). |
| `channel` | `string` | No | Channel identifier (e.g., `"#payments-releases"`). |
| `filter` | `string` | No | Optional predicate expression on trigger metadata. |
| `tracker` | `{ project, labels?, statuses?, allowed_reporters?, writeback?{pr_link,receipt,transition_to} }` | Tracker types | Ticket intake and write-back; ticket text arrives as tainted `ticket` input data (G11). |
| `allow_fork_prs` | `boolean` | No | Defaults to `false`. When `true`, fork PRs run zero-secret builds using `trusted_branch` manifest only (S13). |
| `ignore_faktri_commits` | `boolean` | No | Defaults to `true`. Skips `git` pushes authored or merged by FaktriOS (`Faktri-Run:` / `landed_commits`) to prevent loops (N4). |
| `execution_mode` | `"queue" \| "parallel"` | No | Defaults to `bay.assembly_lines.default_mode` (`"queue"`). Controls whether runs from this trigger serialize one-by-one or allocate a free parallel Assembly Line (F21). |
| `enabled` | `boolean` | No | Defaults to `true`. |

### 2.4 `deps` & `deps_sync` (Cross-Bay Wiring)

Each item in `deps[]` binds this Dependent (Parent) Bay to **either** a managed Provider Bay (`bay`) **or** an unmanaged external repo/package (`external` + `alias`, G4):

| Field | Type | Required | Default | Notes |
| --- | --- | --- | --- | --- |
| `bay` | `bayRef` | One of `bay`/`external` | — | Local `<bay-id>` or remote `<factory-id>/<bay-id>`. |
| `external` | `{ source, ref, version_range?, poll_interval?, adapter? }` | One of `bay`/`external` | — | One-sided adoption watcher (`git-tags`, `github-release`, `gitlab-release`, `npm`, `pypi`, `crates`, `go-proxy`) synthesizing tainted `faktri.handoff/v1` envelopes without upstream `faktri.yml` (G4). |
| `alias` | `slug` | Required w/ `external` | derived from `bay` | Alias exposing this dependency inside `.faktri/run-context/inputs.json` and `when` predicates. |
| `on` | `("release" \| "deploy" \| "withdraw")[]` | Yes | — | Non-empty unique list of upstream events that fire this link (F7 adds `withdraw`). |
| `events` | `{ release?, deploy?, withdraw? }` | Conditional | — | Per-event overrides (`mode`, `when`, `input_schema`, `map`, `notify_channels`, `debounce`, `approve_supersede`, `concurrency`, `execution_mode`) so `withdraw` and `release` use distinct schemas and modes (N11, F21). Required if top-level `mode` is omitted. |
| `mode` | `"notify" \| "approve" \| "auto"` | Conditional | — | Default reaction policy (clamped by factory `[security.ceilings].max_dep_mode`, S5). Required if `events` is omitted. |
| `when` | `string` | No | — | Safe condition predicate evaluated against the incoming envelope (e.g., `"$.payload.environment == 'production'"`). Non-matches become `filtered_out` (F4). |
| `required` | `boolean` | No | `false` | In `deps_sync.strategy: any`, requires at least one historical handoff from this dep before runs can start (F3). |
| `input_schema` | `object \| string` | No | — | Consumer-side Draft 2020-12 JSON Schema (inline or relative file path) validating incoming `payload`. |
| `map` | `map<string, string>` | No | identity | Maps local input keys to JSONPath/dot-path expressions against the incoming `HandoffEnvelope`. |
| `notify_channels` | `string[]` | No | `[]` | Outbound channels alerted when this dependency fires. |
| `debounce` | `duration` | No | `0s` | Coalesces burst events for `auto`/`notify` modes only; **never** mutates an open `mode: approve` payload (S16). |
| `approve_supersede` | `"supersede" \| "queue"` | No | `"supersede"` | On newer arrival while an approval is pending: `supersede` invalidates the old approval and opens a new one; `queue` holds it separately (S16). |
| `concurrency` | `"queue" \| "cancel-previous" \| "drop"` | No | `"queue"` | Policy when a new handoff arrives while a run triggered by this same dependency is still running. |
| `execution_mode` | `"queue" \| "parallel"` | No | `bay.assembly_lines.default_mode` / `"queue"` | Precedence: `deps[].events.<event>.execution_mode` > `deps[].execution_mode` > `bay.assembly_lines.default_mode` > `"queue"` (F21). |

**`deps_sync` (F3):**
- `strategy`: `"any"` *(default)* triggers immediately when any dependency fires and hydrates sibling deps from their latest known handoff (`present`, `fresh`, `mapped`); `"all"` waits until every alias in `wait_for` has delivered a fresh handoff.
- `wait_for`: `slug[]` — dependency aliases included in the `all` barrier.
- `window`: `duration` — optional max wait time before expiring pending barrier arrivals.

#### Reaction Modes (`mode`)
| Mode | Behavior when upstream emits matching event |
| --- | --- |
| `notify` | Validates & records handoff in ledger, posts to `notify_channels`, does **not** queue a Run. |
| `approve` | Validates & records handoff, creates a pending approval item, notifies `notify_channels`, and waits for an authenticated `approver`/`admin` before running. |
| `auto` | Validates & records handoff, applies `when`/`debounce`/`concurrency`/`deps_sync`, and immediately queues a Run with hydrated structured inputs. |

### 2.5 `outputs`

A Bay can declare typed output contracts under `outputs.release`, `outputs.deploy`, and/or `outputs.withdraw` (F7). At least one of `schema` or `adapter` is required (G2):

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `version` | `semver` | Yes | Semantic version of the output contract (e.g., `1.2.0`). |
| `source` | `string` | Yes | Relative path in the workspace where the JSON payload is written (e.g., `.faktri/outputs/release.json`). |
| `schema` | `object \| string` | One of `schema`/`adapter` | Draft 2020-12 JSON Schema (inline object or relative `.schema.json` file path). |
| `adapter` | `{ kind, spec, export_symbols?, compat_mode? }` | One of `schema`/`adapter` | Native contract adapter (`openapi`, `protobuf`, `graphql`, `ts-types`, `json-schema`) parsed offline from `spec` (S15, G2). |
| `migration_brief_file` | `string` | No | Optional workspace-contained JSON file enriching the daemon-generated `migration_brief` with `before`/`after` examples and guidance (S15, G5). |

When a stage with `role: release` (or `deploy`) finishes successfully (or `faktri withdraw` emits `outputs.withdraw`), FaktriOS reads `outputs_file` (falling back to `outputs.<event>.source`), validates it against `outputs.<event>.schema`, rejects any leaked secret values, seals it into a `HandoffEnvelope`, and dispatches it to all Dependent Bays.

### 2.6 `flow` (Stages)

| Field | Type | Required | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | `slug` | Yes | — | Unique stage ID within this Bay. |
| `name` | `string` | No | `id` | Human-readable label. |
| `role` | `"build" \| "verify" \| "gate" \| "land" \| "release" \| "deploy" \| "rollback"` | Yes | — | Stage class enforcing builder/verifier separation, trusted verification, PR landing, and withdrawal rollback (S4, F1, F7). |
| `environment` | `slug` | No | — | Optional target environment from top-level `environments[]` (F12). |
| `harness` | `string` | Yes | — | Key in `harnesses` or built-in identifier (`shell`, `docker`, `git-land`, `human-gate`). |
| `needs` | `slug[]` | No | `[]` | Upstream stage IDs within this same Flow. Must form a DAG. `land`/`release`/`deploy` MUST transitively depend on `verify` (S4). |
| `needs_policy` | `"all-succeeded" \| "allow-skipped"` | No | `"all-succeeded"` | Behavior when an upstream in `needs` was skipped by `when`: `allow-skipped` runs if non-skipped upstreams succeeded and ≥1 ran (S4 still requires an executed passing `verify`, N13). |
| `when` | `string` | No | — | Safe condition predicate evaluated against trigger/run/hydrated `deps` state; non-matching stages are skipped (F4). |
| `command` | `string` | No | — | Static trusted command for deterministic harnesses. **No `${inputs.*}`/`${deps.*}`/`${trigger.*}` interpolation (S2).** |
| `argv` | `string[]` | No | — | Shell-free executable + argument vector (`execve`) preventing shell injection (S2). |
| `prompt` | `string` | No | — | Static trusted instructions for agentic harnesses. **No `${inputs.*}`/`${deps.*}`/`${trigger.*}` interpolation (S2).** |
| `args` | `string[]` | No | `[]` | Extra arguments appended to harness invocation. |
| `env` | `map<string, string>` | No | `{}` | Stage-scoped non-secret environment variables. |
| `secrets` | `string[]` | No | `[]` | Local secret names injected into deterministic stages only by default (S10); stages running agent-modified workspace code with secrets MUST transitively depend on a human review boundary (`role: gate` or human-merged PR, N1); never persisted to logs, prompts, chat, or handoffs (S11). |
| `allow_agent_secrets` | `boolean` | No | `false` | Triple-gate opt-in required alongside admin ceiling and `faktri policy approve` to pass `secrets` to agentic stages (S10). |
| `timeout` | `duration` | No | harness default | Hard wall-clock limit for this stage. |
| `retries` | `integer` | No | `0` | Number of ADDITIONAL attempts (default `0`) for transient failures only: exit code `75` or an explicit transient harness error. Backoff 5s, 10s, 20s, 40s, then 60s max; respects cancellation, cumulative budget and timeout. Never applied to ordinary non-zero exits, `gate` rejections, budget exhaustion or immutable-path violations, and never replays irreversible side effects unless the adapter explicitly supports idempotent retry. Separate from `repair` rounds. |
| `repair` | `{ target_stage, max_rounds, include_logs?, max_log_bytes? }` | No | — | Bounded `verify → build → verify` repair loop sending scrubbed diagnostics to a prior `build` stage (F2). |
| `budget` | `{ max_tokens?, max_usd?, max_daily_tokens?, max_daily_usd?, on_exceed? }` | No | — | Per-run and per-day spend guardrails (F13). |
| `produces` | `{ values_file?, artifacts? }` | No | — | Structured JSON values and file artifacts passed to later stages in the same run (F10, paths contained in workspace, S15). |
| `consumes` | `{ from_stage, artifact?, mount_as? }[]` | No | `[]` | Mounts upstream stage values/artifacts read-only under `.faktri/run-context/` (F10, S15). |
| `outputs_file` | `string` | No | — | Relative JSON file path produced by this stage for contract validation (contained in workspace, S15). |
| `sandbox_image` | `string` | No | `bay.workspace.sandbox.image` | Optional digest-pinned (`@sha256:`) per-stage toolchain image override (S14, S5, R2). |
| `allow_failure` | `boolean` | No | `false` | **Forbidden (`false` required)** on `role: verify` stages (enforced in schema, S4). |

### 2.7 `notifications`, `environments`, `budget` & `policy`

- **`notifications`:** Lifecycle hooks (`on_release`, `on_deploy`, `on_withdraw`, `on_failure`, `on_approval_needed`) plus `reminders` (`after`, `repeat`, `escalate_after`, `escalate_to`) and `daily_digest` (`enabled`, `schedule`, `channel`) (F7, F14). All outbound messages are redacted (S11).
- **`environments` (F12):** Array of `{ name, promotes_from?, require_approval?, required_approvers?, approver_roles?, secrets?, env?, when? }` enabling staged promotion (e.g., `staging` → `production`).
- **`budget` (F13):** Top-level per-run (`max_tokens`, `max_usd`) and per-UTC-day (`max_daily_tokens`, `max_daily_usd`) caps with `on_exceed: cancel | pause-bay | notify`.
- **`policy`:**
  - `allow_remote_trigger` (default `false`): Remote factories may trigger runs only when `true` (and within factory ceiling, S5).
  - `allow_remote_config` (default `false`): Remote factories may push allowlisted non-secret config overrides only when `true` (and within factory ceiling, S5, S9).
  - `redact_secrets` (default `true`): Scrubs known secret values before logs, prompts, `data_payload`, chat history, notifications, memory, and handoff payloads (S11).
  - `immutable_paths` (default `[]`): Control/checker paths snapshotted from `bay.repo.trusted_branch`; any `role: build` edit hard-fails (`immutable_path_modified`) without entering repair loops (`faktri.yml` and `.faktri/**` are always implicitly immutable, S4, S13, N5).
  - `protected_paths` (default `[]`): Dependency/manifest paths (e.g., `package.json`, `Cargo.toml`, `go.mod`) whose edits by `role: build` pause **before `role: verify`** for human diff approval (`protected_path_change`, S16, N2, N5) instead of hard-failing.
  - `allowed_model_providers` (optional): Allowlist of model providers intersected with factory `[security.ceilings].allowed_model_providers` (S11).
  - `retention` (optional): `{ run_logs_days?, chat_history_days?, failed_worktree_hours?, artifacts_days? }` tightening factory `[storage.retention]` limits (S12).

> **Path containment & offline schemas (S15):** Every relative path (`workdir`, `repo.root`, `manifest_path`, `outputs.*`, `input_schema`, `outputs_file`, `produces`, `consumes`, `read_only_paths`) MUST stay within the workspace root (no `..`, absolute/UNC/drive paths, or escaping symlinks). Schema compilation disables all HTTP/HTTPS `$ref` network fetches.

### 2.8 `manager`

Optional configuration for the **Bay Manager** agent that owns this Bay, tracks its live status/inputs/outputs/handoff triggers, and communicates with users and the Factory Manager. See [08 — Manager Agents & Chat UI](08-manager-agents-and-chat.md) and [09 — Security & Governance](09-security-and-governance.md).

| Field | Type | Required | Default | Notes |
| --- | --- | --- | --- | --- |
| `harness` | `string` | No | Factory default | Harness/adapter powering this Bay Manager agent (e.g., `claude-code`, `codex`, or custom plugin). |
| `provider` | `string` | No | Harness default | Model provider checked against `policy.allowed_model_providers` and factory ceiling (S11). |
| `model` | `string` | No | Harness default | Model identifier for the Bay Manager. |
| `budget` | `Budget` | No | Factory default | Per-run and per-day token/USD budget caps clamped by `[security.ceilings].max_manager_daily_usd` (S19). |
| `autonomy` | `"assist" \| "supervised" \| "autonomous"` | No | `"supervised"` | Clamped by admin-only `[security.ceilings].max_manager_autonomy`; raising autonomy requires `admin` approval (S5). |
| `instructions` | `string` | No | `""` | Bay-specific domain instructions, guardrails, and persona. |
| `chat_channels` | `string[]` | No | `[]` | External chat surfaces bridged to this Bay Manager (e.g., `"slack:#payments-releases"`). |

### 2.9 `memory` & `evolve`

Optional configuration for per-bay 3-tier memory and threshold-gated self-evolution. See [12 — Memory & Governed Self-Evolution](12-memory-and-evolution.md).

- **`memory`:** `enabled` (default `true`), `retention_days` (`90`), `max_episodes` (`1000`), `max_pin_days` (`365`, R7), `redact_secrets` (`true`), `share_patterns_with_factory` (**`false`** opt-in, strictly anonymized numeric aggregates, R7).
- **`evolve`:** `enabled` (**`false`** opt-in, R8), `min_episodes` (`5`), `min_confidence` (`0.8`), `min_impact_pct` (`15`), `cooldown` (`168h`), `max_open_proposals` (`3`, clamped by factory `[evolve].max_open_proposals_factory = 10`, R8), `eval_window_runs` (`5`), `auto_revert_on_regression` (`true`).

---

## 3. Safe Expressions, Conditions & Data Delivery (S2, F3, F4)

Outside data is **never** pasted into `command` or `prompt`. FaktriOS separates safe declarative expressions from structured runtime data:

| Context | Mechanism / Syntax | Example |
| --- | --- | --- |
| `deps[].map` values | `$.<path>` against the `HandoffEnvelope` | `$.payload.api_version`, `$.source.release_tag` |
| `deps[].when` predicate (F4) | Safe boolean expression over envelope (`==`, `!=`, `&&`, `\|\|`, `!`, `in`, literals) | `$.payload.environment == 'production'` |
| `flow[].when` predicate (F4) | Safe boolean expression over `trigger` (`type`, `event`, `alias`, `ref`, `actor_principal_id`, `origin_human_principal_id`), `run`, and hydrated `deps.<alias>` (C4, R13) | `deps.payments.fresh && deps.payments.payload.breaking_changes == true` |
| Deterministic stages (S2, G5) | Read-only `$FAKTRI_INPUT_FILE` (`.faktri/run-context/inputs.json`) + optional `.faktri/run-context/migration-brief.json` (on breaking changes) + `stage.argv` | `jq -r '.inputs.payments_sdk_package' "$FAKTRI_INPUT_FILE"` |
| Agentic `build` stages (S2, G5) | Static trusted `prompt` + read-only `.faktri/run-context/inputs.json` + `.faktri/run-context/migration-brief.json` (when present, marked untrusted) + `repair-feedback.json` on repair rounds | Out-of-band structured `data_payload` marked untrusted |

### Hydrated `.faktri/run-context/inputs.json` Shape (F3, C4)

```json
{
  "run": { "id": "run-20261229-0101", "bay_id": "web-app", "event": "release" },
  "trigger": { "type": "bay-handoff", "event": "release", "alias": "payments", "ref": "main", "actor_principal_id": "svc_handoff:payments-api->web-app" },
  "inputs": { "payments_api_version": "2.4.0", "payments_sdk_package": "@acme/payments-sdk@2.4.0" },
  "deps": {
    "payments": { "present": true, "fresh": true, "payload": { "api_version": "2.4.0", "breaking_changes": false }, "mapped": { "payments_api_version": "2.4.0" } },
    "tokens":   { "present": true, "fresh": false, "payload": { "theme_version": "3.1.0" }, "mapped": { "design_tokens_version": "3.1.0" } }
  }
}
```

Missing required `deps[].map` fields or any forbidden `${inputs.*}`/`${deps.*}`/`${trigger.*}` interpolation inside `command`/`prompt` fails `faktri validate` (exit code `2`) **before** any harness starts.

---

## 4. Walkthrough: `payments-api` → `web-app`

See the full working manifests in [examples/payments-api/faktri.yml](../../examples/payments-api/faktri.yml) and [examples/web-app/faktri.yml](../../examples/web-app/faktri.yml):

1. `payments-api` runs inside pinned `toolchain-node22` with role-scoped egress (`network_by_role`: `build` → `api.anthropic.com`, `verify`/`release` → `registry.npmjs.org`, `deploy` → `deploy.acme.internal`, R2). Flow: `implement` → `verify-tests` (`allow_failure: false`, 3-round `repair`) → `land-pr` (`pr-only`, `wait_for_merge: true`, `merge_timeout: 72h`) → `publish-release` (merging the PR satisfies the **single combined review** via `bay.review.pr_merge_satisfies_review: true`, R1) → `deploy-staging` → conditional `deploy-prod` (`environments[production]`, `promotes_from: staging`, C5).
2. FaktriOS validates `.faktri/outputs/release.json` against `outputs.release.schema` and seals [examples/handoff-sample.json](../../examples/handoff-sample.json) with `source.landing`, repair `rounds`, and structured authenticated `approver`.
3. `web-app` uses `deps_sync: { strategy: any }`, `bay.review: { mode: combined, pr_merge_satisfies_review: true }`, and `network_by_role` giving `deploy` egress to `api.vercel.com` only (R2). It declares `payments-api` with per-event `events.release` (`mode: approve`) and `events.withdraw` (`input_schema: faktri://presets/withdraw/v1`, N11), plus remote `build-box/design-tokens` (`mode: auto`, `when: "$.payload.environment == 'production'"`).
4. When `payments-api` releases, `web-app` validates the payload, alerts `slack:#web-app-deploys`, and awaits approval (only accepted handoffs enter `latest_handoffs`, N3; in `solo` profile, `max_dep_mode: auto` can remove even this stop, R1). Once started, `sync-deps` runs in `toolchain-node22`, `verify-build` (`needs_policy: allow-skipped`, N13) validates the tree, `land-pr` opens a PR (using OS-keystore bot token `credential_ref`, N21), and **one combined review / PR merge** unlocks `deploy-preview` with `api.vercel.com` egress and `VERCEL_TOKEN`.
