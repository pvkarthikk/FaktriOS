# 09 — Security & Governance

This document is the authoritative security contract for FaktriOS. Every feature — local CLI runs, Manager Agents, typed handoffs, PR landing, and multi-factory federation — MUST enforce **S1 through S21** below.

> **Implementation scope (R5):** Controls are tiered into **`v1-core`** (`S1–S5`, `S10`, `S11`, `S13–S17`, `S21`: 13 controls) and **`later`** (`S6–S9`, `S12`, `S18–S20`: 8 controls). See the [Scope Tier Matrix](07-roadmap-and-tech-stack.md#4-scope-tier-matrix-v1-core-vs-later-r5).

---

## S1 — Identity, Authentication & RBAC ("Who Is Acting?")

Every mutating action, approval, pause/resume, config override, and manager chat command MUST be bound to a **logged-in principal** with an explicit RBAC role. Free-text identities (such as an unverified `"approver": "alice@..."` string) and unauthenticated loopback endpoints are **forbidden**.

### 1.1 Roles & Permission Matrix

| Action | `viewer` | `operator` | `approver` | `admin` |
| --- | :---: | :---: | :---: | :---: |
| View bays, DAG, runs, scrubbed logs, ledger, transcripts | ✓ | ✓ | ✓ | ✓ |
| Chat with managers (read-only questions / diagnostics) | ✓ | ✓ | ✓ | ✓ |
| Trigger `run` / `release` / `deploy`, cancel run, replay handoff | — | ✓ | ✓ | ✓ |
| Pause / resume a factory, bay, or dependency link (F5) | — | ✓ | ✓ | ✓ |
| Approve or reject `role: gate` / `mode: approve` handoffs | — | — | ✓ | ✓ |
| Manage users, roles, OIDC mapping, factory `[security.ceilings]` | — | — | — | ✓ |
| Pair/revoke remote factories & approve scope grants | — | — | — | ✓ |
| Approve privilege escalations (`faktri policy approve`, S5) | — | — | — | ✓ |

### 1.2 Mandatory Local API & Socket Authentication

- **Unix socket (`~/.faktri/faktri.sock`):** Mode `0600` (owner only) AND requires a valid signed session token header (`Authorization: Bearer <token>`). Local processes without a logged-in session token receive `401 Unauthorized`.
- **Loopback Web UI (`127.0.0.1:7421`):** Zero unauthenticated access. Requires login via `faktri login` / Web UI sign-in, issuing `HttpOnly`, `SameSite=Strict` session cookies plus an anti-CSRF header token on all state-changing requests (`POST`/`PATCH`/`DELETE`).
- **Bootstrap:** `faktri admin init --profile solo|team` creates the initial `admin` principal, prints a **one-time 256-bit offline break-glass recovery key** (R14), sets `[security].profile`, and initializes the Factory identity store in SQLite (`principals`, `sessions`). Re-running `admin init` on an initialized factory **refuses with `409 Conflict`**.
- **CLI sessions:** `faktri login` stores a short-lived signed session token (default TTL `12h`, renewable) in the OS keystore (macOS Keychain / Linux Secret Service / Windows DPAPI & Credential Manager — see **S6**). `faktri whoami` displays the active principal and role; `faktri logout` revokes it immediately.
- **Chat channel identity (Slack / Discord / Telegram):** External actions (approvals, triggers, pause/resume) verify platform webhook signatures AND resolve the sender's immutable platform user ID against an `admin`-maintained `principal_external_ids` table. Unmapped chat users are denied (`403 Forbidden`).
- **MCP sessions (F18, N2):** `faktri mcp serve` authenticates as a real principal (`auth_method: "mcp-session"`), supports `--bay <bay-id>` least-privilege scoping (S3), and is **hard-capped at `min(principal.role, operator)`** even if an `approver` or `admin` connects. Approvals (`role: gate`, `mode: approve` handoffs, environment promotions, `protected_path_change`, S5 policy escalations, and `requires_admin: true` evolutions) require a **direct human** via CLI, Web UI, or verified chat — never `mcp-session`.
- **Windows IPC parity (F17):** On Windows, the local socket is a Named Pipe (`\\.\pipe\faktri-<user-sid>`) restricted by user-SID DACL, still requiring bearer session authentication.

### 1.3 Structured Authenticated Approval Provenance

In `faktri.handoff/v1` ([schemas/handoff-envelope.v1.schema.json](../../schemas/handoff-envelope.v1.schema.json)), `provenance.approver` is an immutable object populated exclusively by the daemon from the verified session — never from user-supplied text:

```json
"approver": {
  "principal_id": "usr_karthik",
  "display_name": "Karthik",
  "role": "approver",
  "auth_method": "cli-session",
  "approved_at": "2026-12-29T08:44:50Z",
  "approval_id": "apr_8841",
  "approved_digest": "8d9b2d3b1e4b3c0e2a8d8f7e6c5b4a3f2e1d0c9b8a7f6e5d4c3b2a1f0e9d8c7b",
  "self_approved": false
}
```

### 1.4 Non-Human Service Identities (N6)

Automated triggers (`cron`, `git`, `mode: auto` handoffs) and autonomous Manager actions have no logged-in human. They MUST authenticate using named **service identities** (`principals.kind IN ('human', 'service')`) with fixed, minimal scopes:

| Service Identity Pattern | Permitted Actions | Explicitly Forbidden |
| --- | --- | --- |
| `svc_cron:<bay>:<trigger>` | Start scheduled runs for that exact `<bay>`/`<trigger>` only | Any other bay, config edits, approvals, `admin` |
| `svc_git:<bay>:<trigger>` | Start webhook-triggered runs for that exact `<bay>`/`<trigger>` (subject to S13 fork PR isolation) | Any other bay, config edits, approvals, `admin` |
| `svc_handoff:<src>-><dst>` | Enqueue/trigger runs on `<dst>` only from accepted handoffs emitted by `<src>` (S7, N3) | Any other link, unapproved/withdrawn handoffs, approvals |
| `svc_manager:<factory>[/<bay>]` | Read status/DAG/logs, draft proposals, request permitted operations within manager autonomy & taint lock (N10) | Shell/FS, secret values, `approver`/`admin` roles, policy/trust edits |
| `svc_watcher:<bay>:<alias>` | Poll allowlisted external hosts (`allowed_external_watcher_hosts`) for unmanaged upstream versions and emit tainted `external-watch` handoffs (G4) | Any other bay/host, loopback/RFC 1918, approvals, config edits |
| `svc_tracker:<bay>:<trigger>` | Receive verified tracker webhooks (or poll `allowed_tracker_hosts`) and start runs for that exact `<bay>`/`<trigger>`; post write-back comments (G11) | Any other bay/ticket, approvals, config edits |
| `svc_rollout:<bay>` | Emit `withdraw` for that bay's release only when the daemon-computed threshold is crossed (the daemon itself advances staged waves) (G7) | Advancing waves, releasing, deploying, approving, any other bay |
| `svc_changeset:<id>` | Sequence the merges of an already-approved change set in dependency order using each bay's landing credential (G6) | Approving, merging unapproved PRs, adding members |

Service identities are stored in `principals` with `kind = 'service'`, can **never** hold `approver` or `admin` roles, and are logged in `audit_events` under their exact service ID (never disguised as a human principal).

### 1.5 Scoped Roles & No Self-Approval (N7, R13)

Roles are granted with explicit scope in `principal_role_bindings(principal_id, role, scope_kind, scope_ref)` where `scope_kind IN ('factory', 'bay', 'environment')` (managed by `admin` via `faktri users grant` / `revoke`):

- A user with `approver` on `bay:payments-api` or `env:payments-api/staging` **cannot** approve `bay:web-app` or `env:payments-api/production`.
- **Git author mapping (R13):** Inbound `git` push/PR triggers run under `actor_principal_id = svc_git:<bay>:<trigger>` AND record **`origin_human_principal_id`** resolved from the verified webhook pusher / commit author ID via `principal_external_ids`.
- **No self-approval (`team` profile default):** Under `team`, the daemon rejects any approval (`403 self_approval_forbidden`) where `approver.principal_id` matches any of `{ triggered_by, origin_human_principal_id, pr_author_principal_id, proposal_author_principal_id }` (blocking git pushers from approving their own change). Under `solo` (or explicit `[security.ceilings].allow_self_approval = true`), self-approval is permitted and stamps `provenance.approver.self_approved: true` plus an audit flag (S17).

### 1.6 Named Governance Profiles (`solo` & `team`, R1)

Set during `faktri admin init --profile solo|team` (defaults to `solo` for single-developer local bootstrap; switching profiles requires `admin` and is logged in `audit_events`, S17):

| Setting | `solo` *(default local)* | `team` *(shared / prod)* |
| --- | :---: | :---: |
| `allow_self_approval` | `true` *(stamps `self_approved: true`)* | `false` *(strict two-person rule)* |
| `combined_review` (`bay.review.mode`) | `combined` *(1 review/run)* | `combined` *(1 review/run)* |
| `pr_merge_satisfies_review` | `true` | `true` |
| `max_dep_mode` ceiling | `auto` | `approve` |
| MCP role cap (N2) | `operator` *(never approves)* | `operator` *(never approves)* |

### 1.7 Audited Break-Glass Admin Recovery (R14)

- **One-time recovery key:** `faktri admin init` prints a 256-bit offline recovery key **once** and stores only its Argon2id/SHA-256 hash in SQLite `recovery_keys`. (`team` factories may also configure multiple `admin` principals or an OIDC admin group.)
- **Recovery command:** `faktri admin recover --user <id>` requires the daemon to be **stopped** and prompts for the offline recovery key. On match it grants/restores `admin`, **immediately rotates the recovery key**, appends a signed `admin_break_glass_recovery` event to `audit_events` (exported to any external anchor, R15), and emits a high-priority alert to security channels on next daemon start.

### 1.8 Authority Is Re-Checked When a Queued Run Starts (Q3)

Queued tasks and runs paused in `awaiting_merge` can outlive the permission that created them. Authorization is therefore **evaluated at start, not only at enqueue**: before a run leaves `Queued`, and again before its post-merge `release`/`deploy` phase, the daemon re-verifies (a) the initiating principal still exists, is enabled, and holds the required bay/environment-scoped role (N7), or for service identities that the identity, trigger, and trusted manifest hash are still valid (S13); (b) every approval the run relies on is `granted`, unexpired, and matches its `bound_digest` (S16); (c) the source handoff is not withdrawn or superseded and remains the accepted handoff (N3, N11); and (d) pauses (N14) and factory ceilings (S5) still permit it. A failed check cancels the run with a `cancel_reason` and an `audit_events` row; the enqueue-time `authz_snapshot` is evidence only and never grants anything. A `withdraw` additionally cancels already queued runs immediately rather than waiting for their turn.

---

## S2 — Outside Data Is Never Code (Injection Prevention)

Untrusted external data — handoff payloads (local or remote), webhook bodies, Git PR titles/branches, chat messages, and manual `--input` values — MUST NEVER be interpolated into shell commands or agent system prompts.

### 2.1 Forbidden Interpolations

`faktri validate` **rejects** (exit code `2`) any `faktri.yml` containing:
- `${inputs.*}`, `${deps.*}`, or `${trigger.*}` inside `stage.command` (prevents shell injection from upstream bays or remote factories).
- `${inputs.*}`, `${deps.*}`, or `${trigger.*}` inside `stage.prompt` (prevents prompt injection via untrusted payloads).

### 2.2 Safe Data Delivery Mechanisms

| Consumer Type | Safe Mechanism |
| --- | --- |
| **Deterministic `shell` / `docker` stages** | Daemon writes validated JSON to read-only `.faktri/run-context/inputs.json` and sets `$FAKTRI_INPUT_FILE` (plus `$FAKTRI_RUN_ID` metadata). Prefer `stage.argv` arrays (`execve`, no shell parsing) over `stage.command`. |
| **Agentic `build` stages (`claude-code`, `codex`, `openhands`)** | `stage.prompt` holds **static trusted instructions** only. External data is mounted read-only at `.faktri/run-context/inputs.json` (plus `.faktri/run-context/migration-brief.json` on breaking changes, G5, and `.faktri/run-context/repair-feedback.json` during repair rounds) and passed out-of-band as untrusted `data_payload` (including external release notes, G4). |
| **Input schema hardening** | `bay.inputs` and `deps[].input_schema` enforce strict types, `enum`, `pattern`, `format`, and `maxLength` before any stage begins. |
| **Memory taint propagation & scrubbing (F20, R6)** | Episodes derived from external handoffs/triggers are flagged `tainted = 1`. Taint propagates **`episode → fact → playbook`**; tainted playbooks stay `active = 0` and require human approval (`faktri memory approve-playbook`) before reaching build agents or managers. Active secrets are hard-blocked from all memory tables. |

### 2.3 Untrusted Text Shown to Manager Agents (N10, R9)

Factory Managers and Bay Managers routinely read handoff payloads, stage logs, PR titles/descriptions, tainted memory entries, and messages from external Factory Managers. To prevent **indirect prompt injection through manager chat**:

- **Structured data separation:** All external/untrusted text is passed to the Manager LLM strictly inside demarcated `role: "tool_data"` / `tainted: true` blocks — never concatenated into trusted system instructions.
- **Conversation-level taint lock (R9):** Reading any tainted payload, log, PR text, tainted memory entry, or `origin: "remote_untrusted"` message (S8) sets `chat_threads.tainted = 1` and **locks automatic mutating tool execution for the entire conversation thread across all subsequent turns** — even when `manager.autonomy` is `autonomous`. The lock persists until the user starts a fresh thread (`faktri chat --new`) or explicitly clears taint (`faktri chat --clear-taint`, stripping tainted messages from LLM context).

---

## S3 — Agents Get the Minimum (Least-Privilege Sandboxing)

A `git-worktree` isolates Git branches, **not the host machine**. Without OS/container sandboxing, a compromised build agent can read `~/.ssh`, `~/.faktri`, API keys, sibling bays, or the local daemon socket.

### 3.1 Universal Stage Sandbox (`bay.workspace.sandbox`, N1, N2, R2)

- **Mandatory isolation for ALL workspace-executing stages:** Not only `build`, but **every** stage executing commands, tests, or scripts from the repository tree (`build`, `verify`, `release`, `deploy`, `rollback`) MUST run inside `sandbox.isolation: container` *(default)* or `os-sandbox` (Linux Landlock/seccomp/bubblewrap, macOS Seatbelt, or Windows AppContainer / WSL2 container, F17). Only daemon-internal built-ins (`builtin/human-gate`, `builtin/git-land`) execute inside the daemon without running workspace code. Setting `isolation: none` fails validation unless an `admin` explicitly enables `allow_unsandboxed_agents = true` in `[security.ceilings]`.
- **Pinned toolchain image (R2, S14):** Whenever effective isolation is `container` (explicit OR implicit when `workspace`, `sandbox`, or `sandbox.isolation` is omitted), `bay.workspace.sandbox.image` (required, `@sha256:<64-hex>` digest-pinned; overridable per stage via `stage.sandbox_image`) supplies `make`, `npm`, `cargo`, `go`, `jq`, and all project build tools. When `isolation: os-sandbox`, host toolchains are used and checked by `faktri doctor`.
- **Minimal mounts:**
  - Read-write: **only** the single Run worktree directory.
  - Read-only: `.faktri/run-context/` (inputs, repair feedback, trusted metadata) and any declared `sandbox.read_only_paths`.
  - **Explicitly blocked:** `$HOME`, `~/.ssh`, `~/.aws`, `~/.faktri`, sibling bay directories, `/var/run/docker.sock`, the daemon's Unix socket / Named Pipe, **Web UI port `7421`, MCP port `7422`**, and all other host loopback listeners.
- **Role-scoped network egress (R2):** `sandbox.network_by_role.<role>` sets independent egress policies per stage role (`build`, `verify`, `release`, `deploy`, `rollback`), isolating `build` agents from `release`/`deploy` targets (e.g., `api.vercel.com`, `deploy.acme.internal`). Top-level `sandbox.network` defaults to `none` in schema, loader, and scaffold. Unlisted roles inherit the declared top-level `sandbox.network` fallback (default `none`), never implicit access. All hosts remain clamped by `[security.ceilings].allowed_egress_hosts` (N16).

### 3.2 Manager Agent Capability Scoping

Manager Agents (Factory Manager and Bay Managers) run with **zero shell execution tools and zero raw filesystem access**:

| Agent | Granted Capability Token Scope | Explicitly Denied |
| --- | --- | --- |
| **Bay Manager** | Scoped FaktriOS API token restricted to **its own single `bay_id`** (incl. its own bay memory tables only, F20): read status/inputs/outputs/logs, validate manifest, propose diffs/evolutions, request runs (within autonomy & RBAC). | Any other bay's API or memory, external Factory Managers, shell/exec, host filesystem, secrets, `policy` ceiling edits. |
| **Factory Manager** | Factory-level read API (registry, DAG, contract checks), Factory memory + anonymized semantic facts, `faktri.msg/v1` channel to local Bay Managers, and scoped federation relay to paired External Factory Managers. | Direct stage execution, harness invocation, direct bay worktree access, secret values, `admin` escalation approvals. |

---

## S4 — The Builder Cannot Weaken the Checker (Trusted Verification & Two-Tier Protected Files)

If a build agent edits the same checkout that holds `faktri.yml` or `Makefile`, it can rewrite `make test` to `exit 0` or set `allow_failure: true` on a verify stage. At the same time, blocking normal dependency manifest edits (`package.json`, `Cargo.toml`, `go.mod`) breaks real upgrade workflows. FaktriOS enforces a **two-tier model (N5)**:

1. **Trusted Base Snapshot:** At Run start, the daemon reads `faktri.yml`, `.faktri/**`, and every path matching `policy.immutable_paths` (e.g., `Makefile`, `scripts/check-*`, `scripts/deploy-preview.sh`) from `bay.repo.trusted_branch` — never from the agent's working branch.
2. **Tier 1 — Immutable Control Paths (`policy.immutable_paths` + implicit `faktri.yml`, `.faktri/**`):** Before running `role: verify`, the daemon diffs the build worktree against the trusted baseline. Any modification, deletion, or symlink swap affecting `faktri.yml`, `.faktri/**`, or `policy.immutable_paths` **immediately hard-fails the Run** with reason `immutable_path_modified`. This failure **NEVER** enters an automatic repair loop (F2).
3. **Tier 2 — Human-Approval-Gated Protected Paths (`policy.protected_paths`, e.g., `package.json`, `Cargo.toml`, `go.mod`):** When a `build` stage modifies a file matching `policy.protected_paths`, the daemon pauses **before running `role: verify`** (so untrusted `postinstall` or build scripts never execute unreviewed). Under `bay.review.mode: combined` *(default, R1)*, it opens a **single combined `run_review`** approval bundling `protected_paths` diffs plus downstream `land`/`release`/`deploy` secret authorization (invalidated if a later repair round mutates `tree_sha256`, S16). Under `mode: per-gate`, it opens a standalone `protected_path_change` approval. On approval, sandboxed `verify` runs against the approved tree (Tier 1 files remain overlaid from `trusted_branch`); on rejection, the Run stops as `protected_path_rejected`.
4. **No `allow_failure` on `verify`:** Enforced directly in [schemas/faktri.v1.schema.json](../../schemas/faktri.v1.schema.json) (`if role == "verify" then allow_failure == false`) and by `faktri validate`.
5. **Mandatory Verification & Verified Human Merge Gate (N4, R1, R10):** Every `role: land`, `role: release`, and `role: deploy` stage MUST transitively `needs:` at least one `role: verify` stage bound to the exact commit SHA. When `bay.landing.wait_for_merge` is `true` *(default)*, `role: release` and non-preview `role: deploy` stages execute **only** from the **merged commit** on `default_branch`/`trusted_branch`. When `bay.review.pr_merge_satisfies_review: true` *(default, R1)*, the daemon verifies via the Git provider API that `>= required_approvers` approved reviews on `verified_pr_head` came from an immutable Git user ID mapped in `principal_external_ids` (**never the landing bot or unreviewed `pr-auto-merge`**, R10). Unverified merges fall back to `WaitingApproval`.
6. **Trusted Verification Execution:** `role: verify` stages run inside `bay.workspace.sandbox` (N1) with Tier 1 commands and scripts overlaid from the trusted baseline snapshot so agent edits cannot shadow or tamper with checker binaries.

---

## S5 — No Silent Privilege Increase (Factory Ceilings & Admin Escalation)

A Bay's `faktri.yml` lives inside a project repo and can be modified by PRs or collaborators. A Bay must never be able to quietly grant itself higher autonomy or remove safety gates.

### 5.1 Admin-Only Factory Ceilings (`~/.faktri/config.toml`)

Only an `admin` principal can edit `[security]` / `[security.ceilings]` (file mode `0600` or Windows user-SID ACL, checksum-tracked in SQLite):

```toml
[security]
profile = "solo"                      # R1: "solo" (default local) or "team" (two-person rule)

[security.ceilings]
max_manager_autonomy = "supervised"   # assist < supervised < autonomous
max_dep_mode = "auto"                 # solo default: "auto"; team default: "approve" (R1)
require_gate_before_release = true
allow_self_approval = true            # solo default: true; team default: false (N7, R1)
allow_remote_trigger_ceiling = false
allow_remote_config_ceiling = false
allow_unsandboxed_agents = false
allow_agent_secrets = false           # S10
allowed_harness_types = ["shell", "docker", "git-land", "human-gate", "claude-code", "codex", "copilot"] # S14 (SPEC-17; openhands/acp/custom opt-in)
allow_unpinned_images = false         # S14
allowed_model_providers = ["anthropic", "openai"] # S11
allowed_egress_hosts = ["api.anthropic.com", "api.openai.com", "api.vercel.com", "registry.npmjs.org", "proxy.golang.org", "sum.golang.org", "crates.io", "static.crates.io", "pypi.org", "files.pythonhosted.org"] # N16, R2
allowed_tracker_hosts = ["api.github.com", "gitlab.com"] # G11 (Jira/Linear hosts added by admin)
allowed_otel_exporters = []           # G10 named OTLP exporters, empty = telemetry off
allowed_attestation_sinks = []        # G9 named sinks, empty = local export only
allowed_external_watcher_hosts = ["api.github.com", "gitlab.com", "registry.npmjs.org", "pypi.org", "crates.io", "proxy.golang.org"] # G4
max_daily_usd = 100.0                 # F13 daily spend cap ceiling
max_manager_daily_usd = 20.0          # S19 manager spend cap ceiling
max_assembly_lines_per_bay = 4        # F21 max parallel git-worktree assembly lines per bay
```

Effective runtime permissions are always `min(bay_manifest_value, factory_ceiling)`.

### 5.2 Safe Defaults, Registration Gate (N8) & Approved Privilege Baseline

A new Bay starts from **Factory Safe Defaults**: `manager.autonomy: supervised`, `deps[].mode: notify | approve`, `bay.assembly_lines.max_lines: 1`, `bay.assembly_lines.default_mode: queue`, `bay.review: { mode: combined, pr_merge_satisfies_review: true }`, `sandbox: container / network: none` (role-scoped default stack hosts only), `landing: pr-only`, `wait_for_merge: true`, `ignore_faktri_commits: true`, `allow_remote_*: false`, `allow_fork_prs: false`, `allow_agent_secrets: false`, `redact_secrets: true`, zero external `custom` plugins, and zero unpinned images.

- **Admin gate at registration (N8):** An `operator` registering a new Bay (`faktri register` / `bay create`) whose manifest exceeds Safe Defaults — **even if below `[security.ceilings]`** — enters `pending_admin_approval` until an `admin` approves (`faktri policy approve <bay-id>`). Removing and re-registering a Bay retains tombstoned baseline history in `audit_events` and re-evaluates from Safe Defaults so re-registration can never bypass admin approval.

For every registered Bay, the Factory stores an immutable **approved privilege snapshot** in SQLite (`bay_privilege_baselines`). Whenever a `faktri.yml` sync, PR, registration (N8), or **evolution proposal (`requires_admin: true`, F20, R3)** introduces any **privilege escalation**, the change requires an authenticated `admin` (`faktri policy approve <bay-id>` or `faktri evolve approve <id>`):

- Increasing `manager.autonomy` (e.g., `supervised` → `autonomous`)
- Relaxing any `deps[].mode` or `deps[].events.*.mode` (e.g., `notify` → `approve` or `approve` → `auto`)
- Removing a `role: gate` or `role: verify` stage, or loosening `needs:` so `land`/`release`/`deploy` no longer depends on `verify`
- Lowering `environments[].require_approval` or `required_approvers` (F12)
- Raising `budget.max_daily_usd` / `max_daily_tokens` or `manager.budget`, or weakening `budget.on_exceed` (F13, S19)
- Setting `policy.redact_secrets: false` (N9)
- Adding any entry to `bay.workspace.sandbox.allowed_hosts` or `network_by_role.*.allowed_hosts` (N9, N16, R2)
- Adding any new secret name to `stage.secrets` or `environments[].secrets` (N9)
- Changing `bay.workspace.sandbox.image`, `stage.sandbox_image`, any `harnesses.<name>.image` (even digest bumps), or adding/modifying `plugin` / `plugin_sha256` (N9, S14, R2)
- Enabling `bay.change_set`, `bay.rollout` (or disabling `auto_withdraw` / raising `failure_threshold`), `bay.impact_comment.include_preflight`, `bay.attestations`, or `bay.telemetry`, or changing `exporter_ref` / `sink_ref` (G6-G10)
- Adding a tracker trigger or widening `tracker.allowed_reporters` / `tracker.writeback.transition_to` (G11)
- Adding a `type: acp` harness, raising `acp.permission_policy`, enabling `acp.capabilities.terminal`, or `acp.forward_mcp_servers` (G13)
- Switching `[security].profile` (e.g., `team` → `solo`, R1)
- Enabling `bay.preflight.allow_agent_build: true` (G3) or adding `deps[].external` with `mode: auto` (G4)
- Adding or enabling any `triggers[]` entry, or widening `branch`, `paths`, or `events` (N9)
- Removing entries from `policy.immutable_paths` or `policy.protected_paths` (N5)
- Disabling `bay.landing.wait_for_merge` or `triggers[].ignore_faktri_commits` (N4)
- Flipping `policy.allow_remote_trigger`, `policy.allow_remote_config`, or `triggers[].allow_fork_prs` from `false` to `true` (S13)
- Setting `stage.allow_agent_secrets: true` (S10)
- Expanding `policy.allowed_model_providers` (S11)
- Changing `bay.repo.trusted_branch` (S13)
- Weakening `bay.workspace.sandbox.isolation` (e.g., `container` → `none`) or `sandbox.network` (`allowlist` → `full`)
- Relaxing `bay.landing.strategy` (e.g., `pr-only` → `pr-auto-merge` or `direct-push`)

Privilege *reductions* (tightening security, e.g., `auto` → `approve`) take effect immediately without requiring admin escalation approval.

---

## S6 — Key Lifecycle & OS Keystore Storage

File mode `0600` does not exist on Windows, and static long-lived peer tokens turn a single leak into permanent access.

- **Mandatory OS keystore:** All private keys (Factory Ed25519 signing keys, mTLS private keys), peer bearer tokens, CLI session tokens, and stored secrets MUST reside in the OS keystore — **macOS Keychain**, **Linux Secret Service** (or KMS/encrypted passphrase keyring for headless servers), or **Windows DPAPI / Credential Manager**. Plaintext secret material MUST NOT be stored in `peers.json`, `config.toml`, or SQLite.
- **Rotation with grace window:** Factory Ed25519 keys transition `active → retiring → revoked`. During the configurable grace window (default `24h`), the Factory signs with the new `key_id` and advertises both active and retiring public keys so in-flight envelopes verify without downtime.
- **Expiry TTLs:**
  - Pairing invite tokens: single-use, default TTL `15m`.
  - Peer bearer tokens: default TTL `30d` (auto-rotated via `/v1/federation/keys` before expiry when online; `faktri doctor` warns 7 days before expiry).
  - Factory Ed25519 keys: default TTL `365d` (rotation warning at 30 days).
- **Immediate revocation:** Revoking a key or peer (`faktri keys revoke <key-id>`, `faktri remote revoke <peer-id>`) immediately drops active WebSocket streams, marks the `key_id` rejected for all future handoffs/receipts, clears cached peer tokens, and writes a tamper-evident audit entry (S17).
- **CLI management:** `faktri keys list | rotate | revoke <key-id>` and `faktri remote rotate-token <peer-id> | revoke <peer-id>` (all `admin`-only for mutations).

---

## S7 — Right Sender, Target & Order

Cross-factory envelopes MUST prove *who* sent them, *who* they are for, that they have not *expired*, and that delayed traffic cannot roll state backward.

- **Authenticated sender binding:** On every federated delivery, `envelope.source.factory_id` MUST match the authenticated peer identity of the TLS/token session, AND `envelope.signature.key_id` MUST match an active/retiring pinned public key owned by that exact peer. Mismatches fail with `403 Forbidden` and write an audit event (S17).
- **Explicit target binding:** Cross-factory envelopes MUST set `target: { factory_id, bay_id? }` covered by the detached Ed25519 signature. A receiver MUST reject any envelope whose `target.factory_id` does not equal its own `factory_id` (or whose `target.bay_id`, if set, does not match the destination bay) — preventing misrouted or reflected replay across peers.
- **Envelope expiry:** Cross-factory envelopes MUST carry `expires_at` (RFC 3339 UTC, default `emitted_at + 24h`, configurable per bay). Consumers reject expired envelopes as `expired_rejected`.
- **Monotonic ordering (`(source.epoch, source.sequence)`, R16):** Producers assign a restore `epoch` (default `1`, bumped automatically on `faktri backup restore`) and strictly increasing integer `source.sequence` per `(source_factory_id, source_bay_id, epoch)`. Consumers persist `(last_accepted_epoch, last_accepted_sequence)` per `(target_bay_id, dep_alias)` in `latest_handoffs` and compare lexicographically so older releases become `stale_ignored` while post-restore handoffs advance cleanly. `withdraw` envelopes remain keyed explicitly to `supersedes_handoff_id` and are allowed to act on their target release even if newer releases exist.

---

## S8 — Remote Text Has No Authority

Free-form messages, status summaries, and chat relays from another Factory are **untrusted external text**.

- **Strict `chat` scope requirement:** `POST /v1/federation/messages` requires the explicit **`chat`** scope (the `readonly` scope MUST NOT allow posting manager messages).
- **Untrusted taint labeling:** All inbound remote manager messages and relayed summaries are tagged `origin: "remote_untrusted"` in SQLite (`manager_messages`, `chat_messages`), rendered with a clear external-source badge in CLI/Web UI, and passed to the local Factory Manager demarcated strictly as untrusted data.
- **Human confirmation required for side effects:** Remote text MUST NEVER directly or indirectly trigger runs, modify `faktri.yml`/overrides, change handoff links, approve gates, alter pause states, pin/write procedural memory, or apply evolution proposals — **even when a local manager's autonomy is set to `autonomous`**. Any action suggested by a remote message becomes at most a drafted proposal waiting for an explicit local human decision (`operator`/`approver`/`admin`).

---

## S9 — Remote Config Allowlist

When both peer scope `configure` and Bay `policy.allow_remote_config: true` are enabled (and `[security.ceilings].allow_remote_config_ceiling = true`), a remote peer may patch **only** an explicit allowlist of non-privileged overlay keys (`~/.faktri/overrides/<bay-id>.json`). Unknown or denied keys are rejected with `403 Forbidden` and audited (S17).

| Category | Allowed via Remote Config Overlay | Strictly Forbidden (Always Denied) |
| --- | --- | --- |
| **Triggers** | `triggers[].enabled = false` *(disable-only kill-switch, R12)* | `triggers[].enabled = true` (admin only, S5/R12), `triggers[].allow_fork_prs`, adding/removing triggers |
| **Dependencies** | `deps[].debounce` (bounded `0s`–`1h`) | `deps[].mode`, `deps[].bay`, `deps[].when`, `deps[].input_schema`, `deps[].approve_supersede` |
| **Harnesses** | `harnesses.<name>.model` (within `policy.allowed_model_providers` & ceiling), tightening `timeout` (reducing only) | `type`, `command`, `argv`, `prompt`, `plugin`, `plugin_sha256`, `image`, `args`, `env`, `secrets` |
| **Notifications** | Adding non-security notification channels | Removing `on_failure`/`on_approval_needed`/`reminders` or lowering escalation settings |
| **Governance & Runtime** | *(none)* | `policy.*`, `bay.repo.*`, `bay.workspace.*` (`sandbox`), `bay.landing.*`, `bay.assembly_lines.*`, `flow[].role`/`needs`/`allow_failure`/`allow_agent_secrets`, `environments.*`, `manager.autonomy`, raising `budget.*`, `memory.*`, `evolve.*` |

Every remote overlay change is attributed to both the peer factory identity and remote request metadata in `audit_events` (S17).

---

## S10 — No Secrets for Agents by Default

Probabilistic coding agents (`claude-code`, `codex`, `openhands`, or `custom` plugins with `agentic: true`) can leak injected credentials via prompt injection, tool calls, or accidental commits.

- **Default deny:** `stage.secrets` and `environments[].secrets` are permitted **only** on deterministic stages (`shell`, `docker`, or `custom` with `agentic: false`) such as `release` and `deploy`.
- **Triple-gate opt-in:** Declaring `secrets` on an agentic stage fails `faktri validate` unless **all three** hold:
  1. The stage sets `allow_agent_secrets: true`.
  2. An `admin` sets `[security.ceilings].allow_agent_secrets = true` in `~/.faktri/config.toml`.
  3. An `admin` approves the Bay's privilege escalation baseline (`faktri policy approve`, S5).
- **Secrets wait for human review (N1):** Even on deterministic stages (`release`, `deploy`), declaring `stage.secrets` or `environments[].secrets` on a stage that executes code from an agent-modified workspace requires a **transitive human review boundary** — either a human-approved `role: gate` stage or a human-reviewed merged PR on `default_branch`/`trusted_branch`. `faktri validate` rejects flows (exit code `2`) that hand secrets to unreviewed agent-modified code.
- **Brokered model API keys:** Model provider API keys used to invoke coding agent harnesses are held by the daemon (in the OS keystore, S6) and brokered out-of-band via a local egress proxy inside the sandbox whenever supported, so the agent process itself cannot read or print raw provider keys.

---

## S11 — Control What Leaves (Provider Allowlist & Universal Redaction)

Prevent sensitive source code, tokens, or payloads from leaving the machine to unapproved model providers or leaking out through chat/notification channels.

- **Model provider allowlist:** Each Bay declares `policy.allowed_model_providers` (e.g., `["anthropic", "openai"]` or `["local"]` for air-gapped bays). Effective providers are `policy.allowed_model_providers ∩ [security.ceilings].allowed_model_providers`. Both `harnesses.<name>.provider` and `manager.provider` are checked before every invocation; unapproved providers are blocked at validation and runtime.
- **Universal outbound redaction:** Previously redaction covered only run logs and handoffs. When `policy.redact_secrets` is `true` *(default)*, substring + high-entropy pattern scrubbing runs **before** data leaves or persists to **every** surface:
  - Stage prompts, out-of-band `data_payload`, and `repair-feedback.json`
  - Factory Manager and Bay Manager LLM API calls
  - Persisted `chat_messages`, `manager_messages`, and memory tables (`memory_episodes`, `memory_facts`, `memory_playbooks`, F20)
  - Outbound Slack, Discord, Telegram, generic webhook notifications, approval cards, and Daily Digests (F14)
  - Run logs, remote log streams, and `HandoffEnvelope` / `HandoffReceipt` payloads (hard-rejected on verbatim leak in handoff payloads)

---

## S12 — Stored Data (Retention, Deletion, File Protection & Encrypted Backup)

Logs, chat history, handoffs, artifacts, and retained worktrees accumulate sensitive project data on disk.

- **Configurable retention:** Factory defaults live in `[storage.retention]` (`config.toml`); bays may tighten limits via `policy.retention` (`run_logs_days`, `chat_history_days`, `failed_worktree_hours`, `artifacts_days`, `memory_days`). Default caps: `run_logs_days = 30`, `chat_history_days = 90`, `artifacts_days = 30`, `memory_days = 90`, `max_pin_days = 365` (R7), `failed_worktree_hours = 48`, `ledger_days = 365`, `audit_days = 365` (audit records cannot be shortened below `[storage.retention].min_audit_days` by non-admins).
- **Secure deletion:** Scheduled pruning and manual `faktri data purge [--bay <id>] [--before <date>] [--scope logs|chat|artifacts|worktrees|memory]` delete expired rows/files, run SQLite `PRAGMA secure_delete = ON` + periodic `VACUUM`, and remove orphaned worktree directories. Every purge is logged in `audit_events` (S17).
- **Cross-platform file protection:** `~/.faktri` uses mode `0700` (files `0600`) on Linux/macOS and a user-SID-only DACL (inheriting disabled, `SYSTEM` + owning user only) on Windows (F17). Verified by `faktri doctor`.
- **Mandatory encrypted backups & audited admin restore (N20):** `faktri backup create` is **`admin`-only** and **always encrypts** the SQLite backup archive (age / AES-256-GCM; plaintext archives are forbidden, and private keys stay in the OS keystore — never exported). `faktri backup restore <archive>` is **`admin`-only**, displays a privilege diff of reverted roles, `bay_privilege_baselines`, and `trusted_manifests` (requiring `--confirm-state-rollback` if privileges would revert), verifies checksums and audit chain integrity, and appends a signed `backup_restored` event into the restored hash-chained `audit_events` log (S17).

---

## S13 — Trusted Manifest & Fork PR Isolation

A Bay's `faktri.yml` lives in Git where any PR or fork contributor might propose malicious edits.

- **Authoritative trusted branch:** `bay.repo.trusted_branch` (defaults to `bay.repo.default_branch` / `"main"`) defines the sole branch whose `faktri.yml`, `.faktri/**`, and `policy.protected_paths` govern execution and verification (extending S4). PR head branches NEVER supply their own `faktri.yml` or checker scripts.
- **Explicit manifest trust:** Registering a Bay (`faktri register`) or modifying `faktri.yml` on `trusted_branch` records its SHA-256 hash in `trusted_manifests`. Any hash change pauses automated runs until an `operator`+ (or `admin` if S5 privilege escalation is triggered) runs **`faktri trust <bay-id>`** (with `--diff` preview). Initial registration records explicit operator consent and logs an audit event (S17).
- **Fork PR isolation:** Pull requests from forks (`is_fork == true`) are **ignored by default** unless `triggers[].allow_fork_prs: true`. Even when enabled:
  - Fork PR runs receive **zero secrets** (both `stage.secrets` and `environments[].secrets` stripped).
  - Manifest and `protected_paths` load strictly from `trusted_branch`.
  - Stages with `role: land`, `role: release`, or `role: deploy` are hard-blocked on fork PR runs.
  - Sandbox network egress defaults to `none` or strict allowlist without private/LAN CIDR access (no SSRF to `127.0.0.1`, `169.254.169.254`, or RFC 1918 ranges).

---

## S14 — Pinned Tools (Plugins, Images, Template Packs & Harness Allowlist)

Floating image tags (`:latest`), unpinned template packs, and unverified local adapter binaries allow silent supply-chain compromise.

- **Hash-pinned plugins:** Every non-`builtin/*` `custom` harness plugin MUST declare `plugin_sha256` (64-char lowercase hex SHA-256). Before every `exec`, the daemon verifies: (a) the file digest matches `plugin_sha256`, (b) the path is not a symlink escaping an approved plugin directory, and (c) the binary is not group/world-writable (Unix) or writable by untrusted SIDs (Windows).
- **Digest-pinned Docker images:** `harnesses.<name>.image` MUST be pinned by immutable digest (`@sha256:<64-hex>`, e.g., `node:22-slim@sha256:...`). Mutable tags (`:latest`, `:22`) fail `faktri validate` unless an `admin` sets `[security.ceilings].allow_unpinned_images = true`.
- **Pinned Git template packs (N15):** Adding a Git template pack (`faktri template add <name> <git-url> --commit <sha> --sha256 <hash>`) is **`admin`-only** and pins the pack to an immutable 40-char commit SHA and tree SHA-256 in `template_packs`. Updating a pack (`faktri template update`) requires a diff review and explicit `admin` approval.
- **Factory harness allowlist:** `[security.ceilings].allowed_harness_types` (managed by `admin` only) restricts which harness `type` values (`shell`, `docker`, `claude-code`, `codex`, `copilot`, `openhands`, `acp`, `custom`) may execute on that Factory node.

---

## S15 — Stay in the Folder (Path Containment & Offline Schemas)

Manifest paths like `../../etc/passwd` or remote `$ref: https://evil.example/schema.json` allow host file read, arbitrary writes, or SSRF.

- **Strict workspace path containment:** All relative paths in `faktri.yml` — `bay.workspace.workdir`, `bay.repo.root`, `bay.repo.manifest_path`, `outputs.*.source`, `outputs.*.schema`, `outputs.*.adapter.spec`, `outputs.*.migration_brief_file`, `deps[].input_schema`, `deps[].external.adapter.spec`, `flow[].outputs_file`, `flow[].produces.values_file`, `flow[].produces.artifacts[].path`, `flow[].consumes[].mount_as`, and `sandbox.read_only_paths` — are canonicalized and checked against the workspace root (and symlink targets resolved via `filepath.EvalSymlinks` / `openat2` semantics). Any absolute path, `..` traversal, Windows drive letter (`C:\...`), UNC path (`\\server\share`), or symlink escaping the workspace root **hard-fails** validation and runtime.
- **Offline-only schema compilation & static adapter parsing (G2):** The schema validator and contract adapters (`openapi`, `protobuf`, `graphql`, `ts-types`) disable **all** network fetches (`http://` / `https://`) for `$ref`/import resolution and use strictly offline static AST parsing (never executing user code). Only the embedded Draft 2020-12 meta-schema, built-in `faktri://presets/*`, internal JSON pointers (`#/...`), and workspace-contained relative files are permitted.

---

## S16 — Approve Exactly What You Saw

`debounce` ("latest payload wins") must never silently swap what a human approved.

- **Immutable approval binding:** Every `approvals` record computes and stores `bound_digest` (SHA-256) and `expires_at` (default `24h`, configurable per gate):
  - For `mode: approve` handoff deliveries: `bound_digest = SHA-256(handoff_id || payload_sha256 || source.git_commit || manifest_sha256)`.
  - For `role: gate` / environment promotions: `bound_digest = SHA-256(run_id || stage_id || git_commit || verified_tree_sha256 || manifest_sha256)`.
  - For `protected_path_change` diff approvals (`mode: per-gate`, N5): `bound_digest = SHA-256(run_id || tree_sha256 || protected_files_unified_diff_sha256 || manifest_sha256)`.
  - For combined **`run_review`** (`bay.review.mode: combined`, R1): `bound_digest = SHA-256(run_id || tree_sha256 || protected_files_unified_diff_sha256 || manifest_sha256 || authorized_roles)` (covers protected paths + `land`/`release`/`deploy` secret authorization in one review; invalidated and re-prompted if a subsequent repair round mutates `tree_sha256`).
- **Debounce never mutates open approvals:** `deps[].debounce` applies **only** to `mode: auto` and `mode: notify`. Once an approval item is opened for `mode: approve`, its payload and `bound_digest` are **frozen**.
- **Supersede vs. queue (`deps[].approve_supersede`):** When a newer handoff arrives while an approval is pending:
  - `supersede` *(default)*: marks the old approval `superseded` (invalidating its `approval_id`) and opens a **new** approval ID for the newer handoff, sending an updated notification. Clicking the stale Approve link/button returns **`409 Conflict`**.
  - `queue`: keeps the original approval open and queues the newer handoff separately.
- **Verify at decision time (human-only, N2):** `POST /api/v1/approvals/{id}/decision` (and CLI/chat equivalents — **never** MCP) accepts `expected_digest` and rejects expired, superseded, or digest-mismatched approvals with `409 Conflict`. Approved `handoff` envelopes record `approver.approval_id` and `approver.approved_digest` (S1, S16; `auth_method` excludes `mcp-session`).

---

## S17 — Tamper-Evident Audit Log

Recording only handoffs and manager messages leaves gaps across logins, config edits, pairings, and replays.

- **Comprehensive append-only `audit_events` table:** Every security-relevant event writes a row attributed to the authenticated principal (or peer/system actor):
  - Auth & RBAC (`login`, `logout`, `login_failed`, `user_add`, `role_change`, `user_rm`, `external_id_link`, `admin_break_glass_recovery`)
  - Approvals (`approval_created`, `approval_granted`, `approval_rejected`, `approval_superseded`, `approval_expired`)
  - Config, policy & trust (`bay_register`, `manifest_trusted`, `config_override_set`, `remote_config_applied`, `policy_escalation_approved`, `ceiling_changed`)
  - Federation & keys (`key_created`, `key_rotated`, `key_revoked`, `peer_paired`, `peer_scope_changed`, `peer_revoked`, `sender_rejected`, `stale_ignored`)
  - Operations & data (`run_triggered`, `run_canceled`, `pause_set`, `pause_cleared`, `handoff_replayed`, `release_withdrawn`, `evolution_decision`, `data_purged`, `backup_created`, `backup_restored`)
- **Hash chain & signed checkpoints:**
  - Each row stores `seq`, `prev_hash`, `event_hash = SHA-256(prev_hash || seq || ts || actor_id || action || target_ref || canonical_detail_json)`.
  - SQLite triggers reject `UPDATE` and `DELETE` on `audit_events` (except retention-verified archival by `admin` after checkpointing).
  - Periodically (e.g., hourly and before backup), the daemon signs the latest `event_hash` into `audit_checkpoints` using the Factory's Ed25519 key (S6).
- **Optional external checkpoint anchoring (R15):** Configure `[audit.checkpoint_export]` (`target: "s3-object-lock" | "webhook" | "git-repo" | "syslog"`, `endpoint`, `interval`) to export signed checkpoints off-host so compromising the local daemon account cannot rewrite and re-sign history undetected.
- **Verification:** `faktri audit list [--actor <id>] [--action <type>] [--since <dur>]`, **`faktri audit verify [--anchor <url|file>]`**, and `faktri doctor` recompute the entire hash chain and verify checkpoint signatures (plus external anchor match when supplied), immediately flagging any tampering, missing sequence numbers, or modified rows.

---

## S18 — Safe UI Content & Beyond-Loopback Hardening

Model outputs, PR titles, and remote messages must never inject scripts or fake approval buttons into the Web UI, and browser tabs must never hijack the local daemon.

- **Sanitized rendering & strict CSP:** All model replies, logs, PR metadata, handoff payloads, and remote text render through an allowlisted Markdown/HTML sanitizer (zero raw HTML, zero `javascript:`/`data:` URLs) under a strict Content Security Policy (`default-src 'self'; script-src 'self'; object-src 'none'; frame-ancestors 'none'`).
- **Daemon-constructed Action Cards:** Models **cannot** emit interactive buttons (especially **Approve / Reject**). All Action Cards are constructed solely by the trusted daemon from authenticated SQLite state (`approvals`, `evolution_proposals`, `bay_privilege_baselines`) and rendered separately from prose Markdown. A model writing fake `[Approve](...)` links or JSON button markup appears strictly as inert plain text.
- **Anti-DNS-rebinding (even on loopback):** Loopback `127.0.0.1:7421` validates strict `Host` and `Origin` header allowlists on every HTTP and WebSocket request, rejecting foreign browser origins (`403 Forbidden`).
- **Beyond-loopback binding guard:** Binding the Web UI to any non-loopback address (e.g., `0.0.0.0` or LAN IP) causes the daemon to **refuse startup** unless TLS 1.3 (configured certificate/key), mandatory login (S1), `Secure` + `HttpOnly` + `SameSite=Strict` cookies, `Strict-Transport-Security`, and explicit `allowed_origins` are all enabled.

---

## S19 — Limits & Manager Budgets

Only stages had budgets previously; runaway loops, oversized logs, deep cascades, or flooding requests can exhaust disk, CPU, or API spend.

- **Factory limits (`[security.limits]` in `config.toml`):**

```toml
[security.limits]
api_rate_per_min = 300          # per principal / IP; returns HTTP 429
federation_rate_per_min = 120   # per peer factory; returns HTTP 429
webhook_rate_per_min = 60       # per trigger endpoint; returns HTTP 429
max_handoff_bytes = 1048576     # 1 MiB envelope limit; returns HTTP 413
max_webhook_bytes = 1048576     # 1 MiB webhook limit; returns HTTP 413
max_log_bytes_per_stage = 10485760   # 10 MiB scrubbed log cap (truncate + marker)
max_artifact_bytes = 104857600  # 100 MiB per stage artifact (F10)
max_chat_message_bytes = 65536  # 64 KiB per chat message
max_migration_brief_bytes = 65536 # 64 KiB per migration brief (G5)
min_external_poll_interval = "5m" # minimum poll cadence for external watchers (G4)
max_cascade_depth = 8           # max hops via source.cascade_depth
max_total_assembly_lines = 16   # F21 global factory cap across all bays
max_queue_depth_per_bay = 50    # F21 max queued tasks per bay before HTTP 429
max_change_set_bays = 5         # G6 members per change set
max_tracker_body_bytes = 65536  # G11 ticket text kept as run input
max_impact_comment_bytes = 32768 # G8 PR comment size
```

- **Cascade depth enforcement:** Every derived handoff increments `source.cascade_depth = incoming.source.cascade_depth + 1` and preserves `source.root_run_id`. Any envelope exceeding `max_cascade_depth` is halted (`cascade_limit_exceeded`), preventing infinite ping-pong loops across bays or federated factories.
- **Manager budgets (`[manager.budget]` & `manager.budget`):** Both the Factory Manager (`config.toml`) and each Bay Manager (`faktri.yml`) enforce per-run and per-UTC-day token/USD budgets clamped by `[security.ceilings].max_manager_daily_usd` (S5). Exceeding a manager budget pauses autonomous LLM calls (`on_exceed: notify | pause-bay | cancel`) while keeping deterministic CLI status, approvals, and pause controls fully responsive.

---

## S20 — Comprehensive Threat Table

| Threat Class | Attack Scenario | Primary Controls |
| --- | --- | --- |
| **Compromised peer factory** | Malicious remote peer spoofs another factory's `source.factory_id`, replays an old release or forged `withdraw`, posts fake chat orders, or sends disallowed config overrides. | **S2** (data-only), **S6** (revoke key/token immediately), **S7** (peer/key binding, `target`, `expires_at`, monotonic `source.sequence`), **S8** (`chat` scope only, `remote_untrusted`, human confirmation required), **S9** (strict config allowlist), **S17** (audit trail), **N3** (approved non-withdrawn `latest_handoffs`), **N11** (per-event schemas + `withdraw` origin check). |
| **Prompt injection via Manager chat, logs, or handoffs (N10)** | Untrusted payload, stage log, PR description, tainted memory entry, or remote Factory Manager message instructs a Manager Agent to trigger runs, alter links, or change config. | **S2** (`role: "tool_data"` separation + taint-gated mutation lock disabling auto-mutations even in `autonomous` mode, **N10**), **S8** (`origin: "remote_untrusted"`), **S3** (`svc_manager:*` zero shell/FS, **N6**), **N17** (daemon-only repo detection). |
| **Malicious manifest or PR / fork PR** | PR or fork edits `faktri.yml`/`Makefile` to weaken tests, modifies `package.json`, adds hosts/secrets/triggers, registers an over-privileged bay, traverses paths (`../../`), or fetches an evil `$ref`. | **S4** (`immutable_paths` vs. approval-gated `protected_paths`, `allow_failure: false`, **N5**), **S5** (Safe Defaults gate at registration **N8**, complete escalation list **N9**), **S10** (no agent secrets; secrets wait for human review **N1**), **S13** (`trusted_branch`, `faktri trust`, zero-secret fork PR isolation), **S15** (path containment & offline schemas), **N4** (`wait_for_merge` + `ignore_faktri_commits`), **N21** (OS-keystore bot landing token). |
| **Local program or malicious browser tab** | Unprivileged local process hits socket/port `7421` or MCP `7422`, agent-modified `verify`/`release` code reads host keys, unencrypted backup leaks roles/ledger, or a website uses DNS rebinding / XSS. | **S1** (mandatory auth + RBAC + CSRF + `HttpOnly`/`SameSite=Strict`), **S3** (universal sandbox blocking `7421` & `7422`, **N1**, **N2**), **S6** (OS keystore), **S12** (`0700`/`0600`, Windows user-SID DACL, mandatory encrypted admin-only backups + rollback diff **N20**), **S18** (HTML sanitization, CSP, daemon-only Action Cards, `Host`/`Origin` check, TLS beyond loopback). |
| **Compromised plugin, template pack, or model provider** | Local plugin binary is swapped, Git template pack is updated maliciously, floating Docker `:latest` turns hostile, or a prompt sends secrets to an unapproved LLM provider. | **S3** (universal sandbox & allowlisted egress, **N1**), **S10** (no agent secrets by default, brokered API keys), **S11** (`allowed_model_providers` & universal pre-send redaction), **S14** (`plugin_sha256`, `@sha256:` image digests, `admin`-pinned Git template packs **N15**, `allowed_harness_types`), **N16** (no blind `allowed_hosts` set union). |
| **Unauthorized approver / approval swap / self-approval** | AI calls MCP to self-approve, user approves their own run or wrong bay/env, `debounce` swaps payload before click, operator lifts admin pause, or audit logs are altered. | **S1** & **N2** (MCP capped at `operator`, `approve_gate` removed, human CLI/UI/chat required), **N6** (service identities cannot approve), **N7** (bay/env-scoped roles + no self-approval), **N14** (admin pause lock), **S16** (frozen `bound_digest` + `expires_at` + `supersede`/`409`), **S17** (hash-chained `audit_events` + Ed25519 checkpoints), **N3** (approved-only `latest_handoffs`). |
| **Integration abuse (G6-G14)** | A malicious ticket instructs an agent, an ACP agent edits the checker or asks for broad permissions, a linked PR set half-merges, a flaky dependent triggers false auto-withdraw, an attestation or trace leaks code, or discovery proposes a rogue dependency. | **S21** (ticket text is tainted data, ACP permission policy and sandbox, per-bay bundle approval, receipt-only thresholds, metadata-only exports, proposal-only discovery), **S2**, **S3**, **S4**, **S14**, **N2**, **N7**, **N10**, **N11**. |
| **Overload / runaway DoS & cost exhaustion** | Flooded webhooks, giant log/payload uploads, self-triggering push-to-main loops, simulation running real deploys, cross-factory cascade ping-pong, or runaway Manager LLM token burn. | **S12** (retention caps & disk cleanup), **S19** (API/federation/webhook rate limits `429`, payload/log/artifact/chat size caps `413`, `max_cascade_depth`, Manager budgets), **N4** (`ignore_faktri_commits` stops self-trigger loops), **N12** (simulations stop before `land`/`release`/`deploy`/`rollback` with zero secrets), **F5/N14** (pause scopes), **F13** (stage/bay daily spend budgets). |

---

## S21 — Integration Boundaries (G6–G14)

The new reach features add inputs (tickets, agents, PRs) and outputs (comments, attestations, traces). Each stays a **data boundary**, never an authority.

- **Tracker intake (G11):** Webhooks are signature-verified; reporters must map to `allowed_reporters` (else ignored and audited). Ticket text is tainted data (S2, N10) and never reaches `command`/`prompt`. Write-back text is daemon-composed and redacted (S11); it can never carry payloads, logs, or model output. Runs as `svc_tracker:<bay>:<trigger>` with no approval rights.
- **ACP agents (G13):** FaktriOS is the client. The agent is a sandboxed subprocess (S3, N1) whose binary or image is digest-pinned (S14). `fs/*` is served by the daemon inside the worktree (S15) and respects `immutable_paths` (S4). `session/request_permission` is answered **by policy only**; `allow_always` is never granted, and nothing is routed to a human approval path (N2). `terminal/*` and MCP forwarding are off by default, and the FaktriOS MCP port is never forwarded.
- **Linked change sets (G6):** Merging is never an approval. Each member needs its own scoped, non-self approval (N7) bound into the bundle digest (S16). Release emission is blocked until the whole set merged; partial failure produces revert **drafts** that need normal approval. `svc_changeset:<id>` cannot add members or approve.
- **Staged rollout (G7):** Thresholds come from signed, peer-bound receipts (S7) computed by the daemon (not by a manager). Auto-withdraw is the only action `svc_rollout:<bay>` has, and it passes the N11 origin check. Missing receipts count as failures after `wave_timeout`, so an attacker cannot stall a rollout by silence.
- **Impact comment (G8):** Composed only from daemon-computed fields; no raw PR text, no buttons (S18). Fork PRs get static contract diffs only (S13).
- **Attestations (G9):** Metadata only (hashes, commit, image digest, identities); payload secrets scrubbed (S11). Signed with the factory key (S6) and verifiable across rotation. No SLSA level is asserted without an `admin`-set ceiling.
- **Telemetry (G10):** Attribute allowlist only; no payloads, prompts, logs, paths, or secrets. Exporters are admin-named (`allowed_otel_exporters`); a bay cannot point spans at an arbitrary host. Trace IDs are hashed from `root_run_id`.
- **Discovery (G12):** Read-only static parsing of trusted-branch files; output is a diff proposal with `mode: notify`, cycle-checked, never auto-applied.
- **Badge (G14):** Counts and a validated semver string only; authenticated endpoint; informational, never an authorization signal.
