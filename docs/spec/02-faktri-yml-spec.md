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
| `inputs` | `object` (JSON Schema) | No | Schema validating inputs supplied on manual or channel-triggered runs. |
| `outputs` | `{ release?, deploy? }` | No | Typed output contracts emitted when `release` or `deploy` stages finish. |
| `flow` | `Stage[]` | Yes | Non-empty DAG of stages executed for each Run. |
| `notifications` | `object` | No | Outbound human notification routing (`on_release`, `on_deploy`, `on_failure`, `on_approval_needed`). |
| `policy` | `object` | No | Remote consent, concurrency cap, and secret redaction settings. |

---

## 2. Section Reference

### 2.1 `bay`

| Field | Type | Required | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | `slug` | Yes | — | 3–64 lowercase chars `[a-z0-9-]`. Unique within its Factory. |
| `name` | `string` | Yes | — | Display label shown in CLI and Web UI. |
| `description` | `string` | No | `""` | Short summary of what this Bay builds/releases. |
| `repo.url` | `string` | No | — | Git clone URL or local path. |
| `repo.default_branch` | `string` | No | `"main"` | Default ref when triggered without an explicit branch/tag. |
| `tags` | `string[]` | No | `[]` | Unique labels for filtering (`backend`, `frontend`, `core-service`). |
| `workspace.strategy` | `"git-worktree" \| "ephemeral-dir" \| "in-place"` | No | `"git-worktree"` | Isolation mode per Run. See [04 — Harnesses & Channels](04-harnesses-and-channels.md). |
| `workspace.workdir` | `string` | No | `"."` | Relative subdirectory inside the workspace. |

### 2.2 `harnesses`

Each entry maps a slug key (e.g. `agent-builder`, `ci-shell`) to an adapter definition:

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `type` | `"shell" \| "docker" \| "claude-code" \| "codex" \| "openhands" \| "custom"` | Yes | Built-in or plugin harness kind. |
| `image` | `string` | No | OCI container image (for `docker`). |
| `command` | `string` | No | Binary/shell executable path. |
| `args` | `string[]` | No | Default CLI arguments. |
| `model` | `string` | No | Model identifier for agentic harnesses. |
| `env` | `map<string, string>` | No | Non-secret environment variables. |
| `timeout` | `duration` | No | Default stage timeout (e.g. `20m`, `5m30s`). |
| `plugin` | `string` | No | Built-in plugin ref (e.g. `builtin/human-gate`) or path to JSON-RPC adapter binary. |

Stages may also reference built-in shorthand identifiers (`shell`, `docker`, `human-gate`) without declaring an entry in `harnesses`.

### 2.3 `triggers`

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `id` | `slug` | Yes | Unique trigger ID within the Bay. |
| `type` | `"cli" \| "git" \| "webhook" \| "cron" \| "slack" \| "discord" \| "telegram"` | Yes | Inbound event source. Cross-bay handoffs are wired in `deps`, not `triggers`. |
| `events` | `string[]` | No | Accepted event names (e.g., `["push", "tag"]` or `["mention"]`). |
| `branch` | `string` | No | Glob filter for `git` triggers. |
| `schedule` | `string` | No | Standard 5-field cron expression (for `cron`). |
| `channel` | `string` | No | Channel identifier (e.g., `"#payments-releases"`). |
| `filter` | `string` | No | Optional predicate expression on trigger metadata. |
| `enabled` | `boolean` | No | Defaults to `true`. |

### 2.4 `deps` (Cross-Bay Wiring)

Each item binds this Dependent (Parent) Bay to an upstream Provider Bay:

| Field | Type | Required | Default | Notes |
| --- | --- | --- | --- | --- |
| `bay` | `bayRef` | Yes | — | Local `<bay-id>` or remote `<factory-id>/<bay-id>`. |
| `alias` | `slug` | No | derived from `bay` | Short name for referencing in expressions (`${deps.<alias>.*}`). |
| `on` | `("release" \| "deploy")[]` | Yes | — | Non-empty unique list of upstream events that fire this link. |
| `mode` | `"notify" \| "approve" \| "auto"` | Yes | — | Reaction policy described below. |
| `input_schema` | `object \| string` | No | — | Consumer-side Draft 2020-12 JSON Schema (inline or relative file path) validating incoming `payload`. |
| `map` | `map<string, string>` | No | identity | Maps local input keys to JSONPath/dot-path expressions against the incoming `HandoffEnvelope`. |
| `notify_channels` | `string[]` | No | `[]` | Outbound channels alerted when this dependency fires. |
| `debounce` | `duration` | No | `0s` | Coalesces rapid burst releases from the upstream bay; latest payload wins. |
| `concurrency` | `"queue" \| "cancel-previous" \| "drop"` | No | `"queue"` | Policy when a new handoff arrives while a run triggered by this same dependency is still running. |

#### Reaction Modes (`mode`)
| Mode | Behavior when upstream emits matching event |
| --- | --- |
| `notify` | Validates & records handoff in ledger, posts to `notify_channels`, does **not** queue a Run. |
| `approve` | Validates & records handoff, creates a pending approval item, notifies `notify_channels`, and waits for `faktri approve` (or Web UI click) before running. |
| `auto` | Validates & records handoff, applies `debounce`/`concurrency`, and immediately queues a Run with mapped inputs. |

### 2.5 `outputs`

A Bay can declare typed output contracts under `outputs.release` and/or `outputs.deploy`:

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `version` | `semver` | Yes | Semantic version of the output contract (e.g., `1.2.0`). |
| `source` | `string` | Yes | Relative path in the workspace where the JSON payload is written (e.g., `.faktri/outputs/release.json`). |
| `schema` | `object \| string` | Yes | Draft 2020-12 JSON Schema (inline object or relative `.schema.json` file path). |

When a stage with `role: release` (or `deploy`) finishes successfully, FaktriOS reads `outputs_file` (falling back to `outputs.<event>.source`), validates it against `outputs.<event>.schema`, redacts/rejects any leaked secret values, seals it into a `HandoffEnvelope`, and dispatches it to all Dependent Bays.

### 2.6 `flow` (Stages)

| Field | Type | Required | Default | Notes |
| --- | --- | --- | --- | --- |
| `id` | `slug` | Yes | — | Unique stage ID within this Bay. |
| `name` | `string` | No | `id` | Human-readable label. |
| `role` | `"build" \| "verify" \| "gate" \| "release" \| "deploy"` | Yes | — | Stage classification enforcing builder/verifier separation. |
| `harness` | `string` | Yes | — | Key in `harnesses` or built-in identifier (`shell`, `docker`, `human-gate`). |
| `needs` | `slug[]` | No | `[]` | Upstream stage IDs within this same Flow. Must form a DAG. |
| `command` | `string` | No | — | Command string for deterministic harnesses. |
| `prompt` | `string` | No | — | Prompt template for agentic harnesses. |
| `args` | `string[]` | No | `[]` | Extra arguments appended to harness invocation. |
| `env` | `map<string, string>` | No | `{}` | Stage-scoped non-secret environment variables. |
| `secrets` | `string[]` | No | `[]` | Local secret names injected at runtime; never persisted to logs or handoffs. |
| `timeout` | `duration` | No | harness default | Hard wall-clock limit for this stage. |
| `retries` | `integer` | No | `0` | Retry count on non-zero exit (not applied to `gate` stages). |
| `budget` | `{ max_tokens?, max_usd? }` | No | — | Spend guardrails enforced for agentic harnesses. |
| `outputs_file` | `string` | No | — | Relative JSON file path produced by this stage for contract validation. |
| `allow_failure` | `boolean` | No | `false` | If `true`, downstream stages still run when this stage fails. |

### 2.7 `notifications` & `policy`

- **`notifications`:** Maps lifecycle hooks (`on_release`, `on_deploy`, `on_failure`, `on_approval_needed`) to arrays of channel target strings (e.g., `"slack:#payments-releases"`, `"webhook:ops-pager"`).
- **`policy`:**
  - `allow_remote_trigger` (default `false`): Remote factories may trigger runs only when `true`.
  - `allow_remote_config` (default `false`): Remote factories may push non-secret config overrides only when `true`.
  - `max_concurrent_runs` (default `1`): Per-bay concurrency ceiling.
  - `redact_secrets` (default `true`): Scrubs known secret values from logs, handoff payloads, and remote status streams.

### 2.8 `manager`

Optional configuration for the **Bay Manager** agent that owns this Bay, tracks its live status/inputs/outputs/handoff triggers, and communicates with users and the Factory Manager. See [08 — Manager Agents & Chat UI](08-manager-agents-and-chat.md) for the full communication hierarchy and protocol.

| Field | Type | Required | Default | Notes |
| --- | --- | --- | --- | --- |
| `harness` | `string` | No | Factory default | Harness/adapter powering this Bay Manager agent (e.g., `claude-code`, `codex`, or custom plugin). |
| `model` | `string` | No | Harness default | Model identifier for the Bay Manager. |
| `autonomy` | `"assist" \| "supervised" \| "autonomous"` | No | `"supervised"` | Controls whether changes/triggers require explicit confirmation. Never bypasses `verify`, `gate`, or `policy`. |
| `instructions` | `string` | No | `""` | Bay-specific domain instructions, guardrails, and persona. |
| `chat_channels` | `string[]` | No | `[]` | External chat surfaces bridged to this Bay Manager (e.g., `"slack:#payments-releases"`). |

---

## 3. Expression & Mapping Syntax

FaktriOS intentionally supports **safe, non-executable** path expressions only:

| Context | Syntax | Example |
| --- | --- | --- |
| `deps[].map` values | `$.<path>` against the `HandoffEnvelope` | `$.payload.api_version`, `$.source.git_commit`, `$.source.release_tag` |
| `flow[].prompt` / `command` / `env` | `${inputs.<key>}` | `${inputs.payments_sdk_package}` |
| Raw dependency field access | `${deps.<alias>.payload.<key>}` | `${deps.payments.payload.breaking_changes}` |
| Run metadata | `${run.id}`, `${run.bay_id}`, `${run.event}`, `${run.git_ref}` | `${run.id}` |
| Non-secret env lookup | `${env.<NAME>}` | `${env.NODE_ENV}` |

Missing required fields in `deps[].map` or unresolved `${inputs.*}` placeholders fail the run **before** any harness starts.

---

## 4. Walkthrough: `payments-api` → `web-app`

See the full working manifests in [examples/payments-api/faktri.yml](../../examples/payments-api/faktri.yml) and [examples/web-app/faktri.yml](../../examples/web-app/faktri.yml):

1. `payments-api` runs `implement` (`claude-code` builder) → `verify-tests` (`shell` verifier) → `release-approval` (`human-gate`) → `publish-release` (`shell`, writes `.faktri/outputs/release.json`).
2. FaktriOS validates `.faktri/outputs/release.json` against `outputs.release.schema`, producing the envelope in [examples/handoff-sample.json](../../examples/handoff-sample.json).
3. `web-app` declares `deps: [{ bay: payments-api, on: [release], mode: approve, map: ... }]`. Its `input_schema` accepts the `payments-api` release payload, maps `$.payload.sdk_package` to `payments_sdk_package`, posts to `slack:#web-app-deploys`, and waits for approval.
4. Once approved, `web-app` runs `sync-deps` (`codex`) with `${inputs.payments_sdk_package}` → `verify-build` (`shell`) → `deploy-preview` (`shell`).
5. `web-app` also declares a remote dependency `build-box/design-tokens` (`on: [deploy]`, `mode: auto`, `concurrency: cancel-previous`) so design token deploys on a separate machine automatically trigger frontend updates.
