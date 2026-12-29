# 09 — Security & Governance

This document is the authoritative security contract for FaktriOS. Every feature — local CLI runs, Manager Agents, typed handoffs, PR landing, and multi-factory federation — MUST enforce **S1 through S5** below.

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
- **Bootstrap:** `faktri admin init` creates the initial `admin` principal (strong random secret or passkey/OIDC binding) and initializes the Factory identity store in SQLite (`principals`, `sessions`).
- **CLI sessions:** `faktri login` stores a short-lived signed session token (default TTL `12h`, renewable) in the OS keychain (macOS Keychain / Linux Secret Service / encrypted fallback). `faktri whoami` displays the active principal and role; `faktri logout` revokes it immediately.
- **Chat channel identity (Slack / Discord / Telegram):** External actions (approvals, triggers, pause/resume) verify platform webhook signatures AND resolve the sender's immutable platform user ID against an `admin`-maintained `principal_external_ids` table. Unmapped chat users are denied (`403 Forbidden`).
- **MCP sessions (F18):** `faktri mcp serve` authenticates as a real principal (`auth_method: "mcp-session"`), enforcing RBAC roles identically and supporting `--bay <bay-id>` least-privilege scoping (S3).
- **Windows IPC parity (F17):** On Windows, the local socket is a Named Pipe (`\\.\pipe\faktri-<user-sid>`) restricted by user-SID DACL, still requiring bearer session authentication.

### 1.3 Structured Authenticated Approval Provenance

In `faktri.handoff/v1` ([schemas/handoff-envelope.v1.schema.json](../../schemas/handoff-envelope.v1.schema.json)), `provenance.approver` is an immutable object populated exclusively by the daemon from the verified session — never from user-supplied text:

```json
"approver": {
  "principal_id": "usr_karthik",
  "display_name": "Karthik",
  "role": "approver",
  "auth_method": "cli-session",
  "approved_at": "2026-12-29T08:44:50Z"
}
```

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
| **Agentic `build` stages (`claude-code`, `codex`, `openhands`)** | `stage.prompt` holds **static trusted instructions** only. External data is mounted read-only at `.faktri/run-context/inputs.json` (and `.faktri/run-context/repair-feedback.json` during repair rounds) and passed out-of-band as a structured `data_payload` clearly demarcated as untrusted data. |
| **Input schema hardening** | `bay.inputs` and `deps[].input_schema` enforce strict types, `enum`, `pattern`, `format`, and `maxLength` before any stage begins. |
| **Memory taint & secret scrubbing (F20)** | Episodes derived from external handoffs/triggers are flagged `tainted = 1` (data-only, never interpolated); active secret values are hard-blocked from persisting into any memory table. |

---

## S3 — Agents Get the Minimum (Least-Privilege Sandboxing)

A `git-worktree` isolates Git branches, **not the host machine**. Without OS/container sandboxing, a compromised build agent can read `~/.ssh`, `~/.faktri`, API keys, sibling bays, or the local daemon socket.

### 3.1 Build Agent Sandbox (`bay.workspace.sandbox`)

- **Mandatory isolation:** Stages executed by agentic harnesses (`claude-code`, `codex`, `openhands`, or `custom` with `agentic: true`) MUST run with `sandbox.isolation: container` *(default)* or `os-sandbox` (Linux Landlock/seccomp/bubblewrap, macOS Seatbelt, or Windows AppContainer / WSL2 container, F17). Setting `isolation: none` fails validation unless an `admin` explicitly enables `allow_unsandboxed_agents = true` in `[security.ceilings]`.
- **Minimal mounts:**
  - Read-write: **only** the single Run worktree directory.
  - Read-only: `.faktri/run-context/` (inputs, repair feedback, trusted metadata) and any declared `sandbox.read_only_paths`.
  - **Explicitly blocked:** `$HOME`, `~/.ssh`, `~/.aws`, `~/.faktri`, sibling bay directories, `/var/run/docker.sock`, and the daemon's Unix socket / Named Pipe / loopback port `7421`.
- **Network egress:** Default `sandbox.network: allowlist`, restricting outbound connections to hostnames listed in `sandbox.allowed_hosts` (e.g., model API endpoint + package registry). `none` blocks all egress.

### 3.2 Manager Agent Capability Scoping

Manager Agents (Factory Manager and Bay Managers) run with **zero shell execution tools and zero raw filesystem access**:

| Agent | Granted Capability Token Scope | Explicitly Denied |
| --- | --- | --- |
| **Bay Manager** | Scoped FaktriOS API token restricted to **its own single `bay_id`** (incl. its own bay memory tables only, F20): read status/inputs/outputs/logs, validate manifest, propose diffs/evolutions, request runs (within autonomy & RBAC). | Any other bay's API or memory, external Factory Managers, shell/exec, host filesystem, secrets, `policy` ceiling edits. |
| **Factory Manager** | Factory-level read API (registry, DAG, contract checks), Factory memory + anonymized semantic facts, `faktri.msg/v1` channel to local Bay Managers, and scoped federation relay to paired External Factory Managers. | Direct stage execution, harness invocation, direct bay worktree access, secret values, `admin` escalation approvals. |

---

## S4 — The Builder Cannot Weaken the Checker (Trusted Verification)

If a build agent edits the same checkout that holds `faktri.yml` or `Makefile`, it can rewrite `make test` to `exit 0` or set `allow_failure: true` on a verify stage. FaktriOS prevents this structurally:

1. **Trusted Base Snapshot:** At Run start, the daemon reads `faktri.yml`, `.faktri/**`, and every path matching `policy.protected_paths` (e.g., `Makefile`, `scripts/check-*`, `package.json`) from the **trusted base branch** (`bay.repo.default_branch` or admin-configured trusted ref) — never from the agent's working branch.
2. **Immutable Protected Paths:** Before running `role: verify`, the daemon diffs the build worktree against the trusted baseline. Any modification, deletion, or symlink swap affecting `faktri.yml`, `.faktri/**`, or `policy.protected_paths` **immediately hard-fails the Run** with reason `protected_path_modified`. This failure **NEVER** enters an automatic repair loop (F2).
3. **No `allow_failure` on `verify`:** Enforced directly in [schemas/faktri.v1.schema.json](../../schemas/faktri.v1.schema.json) (`if role == "verify" then allow_failure == false`) and by `faktri validate`.
4. **Mandatory Verification Gate:** Every `role: land`, `role: release`, and `role: deploy` stage MUST transitively `needs:` at least one `role: verify` stage. Nothing can land, release, or deploy without a passing `verify` stage bound to the **exact commit SHA** being landed or emitted.
5. **Trusted Verification Execution:** `role: verify` stages execute commands and scripts overlaid from the trusted baseline snapshot so agent edits cannot shadow or tamper with checker binaries.

---

## S5 — No Silent Privilege Increase (Factory Ceilings & Admin Escalation)

A Bay's `faktri.yml` lives inside a project repo and can be modified by PRs or collaborators. A Bay must never be able to quietly grant itself higher autonomy or remove safety gates.

### 5.1 Admin-Only Factory Ceilings (`~/.faktri/config.toml`)

Only an `admin` principal can edit `[security.ceilings]` (file mode `0600` or Windows user-SID ACL, checksum-tracked in SQLite):

```toml
[security.ceilings]
max_manager_autonomy = "supervised"   # assist < supervised < autonomous
max_dep_mode = "approve"              # notify < approve < auto
require_gate_before_release = true
allow_remote_trigger_ceiling = false
allow_remote_config_ceiling = false
allow_unsandboxed_agents = false
max_daily_usd = 100.0                 # F13 daily spend cap ceiling
```

Effective runtime permissions are always `min(bay_manifest_value, factory_ceiling)`.

### 5.2 Approved Privilege Baseline & Escalation Gate

For every registered Bay, the Factory stores an immutable **approved privilege snapshot** in SQLite (`bay_privilege_baselines`). Whenever a `faktri.yml` sync, PR, or **evolution proposal (`requires_admin: true`, F20)** introduces any **privilege escalation**, the change requires an authenticated `admin` (`faktri policy approve <bay-id>` or `faktri evolve approve <id>`):

- Increasing `manager.autonomy` (e.g., `supervised` → `autonomous`)
- Relaxing any `deps[].mode` (e.g., `notify` → `approve` or `approve` → `auto`)
- Removing a `role: gate` or `role: verify` stage, or loosening `needs:` so `land`/`release`/`deploy` no longer depends on `verify`
- Lowering `environments[].require_approval` or `required_approvers` (F12)
- Raising `budget.max_daily_usd` / `max_daily_tokens` or weakening `budget.on_exceed` (F13)
- Removing entries from `policy.protected_paths`
- Flipping `policy.allow_remote_trigger` or `policy.allow_remote_config` from `false` to `true`
- Weakening `bay.workspace.sandbox.isolation` (e.g., `container` → `none`) or `sandbox.network` (`allowlist` → `full`)
- Relaxing `bay.landing.strategy` (e.g., `pr-only` → `pr-auto-merge` or `direct-push`)

Privilege *reductions* (tightening security, e.g., `auto` → `approve`) take effect immediately without requiring admin escalation approval.
