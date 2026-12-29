# 04 — Harnesses & Channels

FaktriOS decouples **orchestration** (DAGs, typed handoffs, gates, ledger) from **execution** (Harnesses) and **communication** (Channels/Triggers). Any Bay can mix AI coding agents, shell commands, containers, and human gates in the same flow.

---

## 1. Pluggable Harness Model

### 1.1 Built-In Harnesses

| `type` | Purpose | Invocation Pattern |
| --- | --- | --- |
| `shell` | Deterministic commands, scripts, builds, tests | Executes static trusted `command` or shell-free `argv` (`execve`) inside workspace. Reads untrusted inputs via `$FAKTRI_INPUT_FILE` (S2). |
| `docker` | Reproducible containerized builds/tests | Runs `image` with minimal bind mounts, resource limits, allowlisted egress, and scoped env (S3). |
| `git-land` | Source control landing (`builtin/git-land`) | Daemon-owned commit, branch, PR creation, and optional merge/auto-merge with provenance trailers (F1). |
| `claude-code` | Agentic coding via Claude Code CLI | Passes static trusted `prompt`, out-of-band structured `data_payload`, `model`, and sandboxed workspace path; parses token/cost telemetry (S2, S3). |
| `codex` | Agentic coding via Codex CLI | Passes static trusted `prompt`, out-of-band structured `data_payload`, `model`, and sandboxed workspace path; parses usage telemetry (S2, S3). |
| `openhands` | Agentic coding via OpenHands runner | Drives OpenHands CLI/API inside the mandatory container/OS sandbox (S3). |
| `custom` | User-supplied runner or built-in extension (e.g., `builtin/human-gate`) | Communicates over the stdio JSON-RPC Harness Adapter Protocol below. |

### 1.2 Custom Harness Adapter Protocol (stdio JSON-RPC 2.0)

Any executable implementing this newline-delimited JSON-RPC 2.0 protocol can be plugged in via `plugin: /path/to/adapter`:

| Method | Direction | Payload Summary |
| --- | --- | --- |
| `harness.describe` | Daemon → Plugin | Returns `{ name, version, capabilities: ["stream_logs", "usage_metrics", "cancel"], agentic: bool }`. |
| `harness.execute` | Daemon → Plugin | Sends `{ run_id, stage_id, round, workspace_dir, command, argv, prompt, data_payload, repair_feedback, args, env, timeout_ms, budget, outputs_file }`. |
| `harness.log` | Plugin → Daemon (notification) | Streams `{ stream: "stdout" \| "stderr", line, ts }`. |
| `harness.usage` | Plugin → Daemon (notification) | Reports incremental `{ input_tokens, output_tokens, cost_usd, model }`. |
| `harness.cancel` | Daemon → Plugin | Requests graceful shutdown (`SIGTERM`, escalating to `SIGKILL` after grace period). |
| Result | Plugin → Daemon (response) | `{ status: "succeeded" \| "failed" \| "canceled", exit_code, summary, usage, artifacts: [] }`. |

Secrets referenced in `stage.secrets` are injected solely into the child process environment map (`env`), never written to disk by the daemon, and automatically scrubbed from `harness.log` lines before storage or WebSocket streaming. External handoff/trigger data is **never** interpolated into `command` or `prompt` — it arrives strictly in `data_payload` and read-only `.faktri/run-context/inputs.json` (`$FAKTRI_INPUT_FILE`, S2).

---

## 2. Builder vs. Verifier Separation & Trusted Verification (S4)

To prevent unreviewed or self-approved agentic output from cascading across dependent Bays:

1. **Agentic harnesses** (`claude-code`, `codex`, `openhands`, or `custom` plugins declaring `agentic: true`) are permitted in `role: build` stages.
2. **`role: verify` stages MUST use a deterministic harness** (`shell`, `docker`, or `custom` with `agentic: false`). `allow_failure: true` is **forbidden** on `role: verify` (enforced by JSON Schema and `faktri validate`).
3. **Trusted base baseline:** `faktri.yml`, `.faktri/**`, and `policy.protected_paths` are snapshotted from `bay.repo.default_branch` at run start. Any `build` edit to those paths hard-fails the run (`protected_path_modified`) and never triggers a repair loop. `verify` executes commands overlaid from the trusted baseline.
4. **Mandatory verify gate:** Every `role: land`, `role: release`, and `role: deploy` stage MUST transitively `needs:` at least one `role: verify` stage passing on the exact commit SHA.
5. **`role: gate` stages pause execution** using `builtin/human-gate` until an authenticated `approver` or `admin` principal approves/rejects (S1).
6. **Release/deploy traceability:** `provenance.stages[]` records `role`, `harness`, `model`, `status`, `rounds`, and `duration_ms` for every stage preceding an emitted handoff.

---

## 3. Workspace Isolation & OS/Container Sandboxing (S3)

| Strategy | Behavior | When to Use |
| --- | --- | --- |
| `git-worktree` *(default)* | Creates `.faktri/worktrees/<run_id>` from the target commit/branch using `git worktree add`. Cleans up automatically on completion (configurable retain-on-failure). | Parallel runs, safe agent edits, zero corruption of developer's working tree. |
| `ephemeral-dir` | Copies or clones into a fresh temp directory under `.faktri/runs/<run_id>`. | Non-git bays or fully clean builds. |
| `in-place` | Executes directly inside the Bay's root directory (forces `max_concurrent_runs: 1`). | Local developer workflows with explicit opt-in only. |

Because a Git worktree isolates branches but **not the host OS**, agentic `build` stages MUST run inside `bay.workspace.sandbox` (`isolation: container` or `os-sandbox`, default `container`):
- **Allowed mounts:** Run worktree (`rw`), `.faktri/run-context/` (`ro`), and `sandbox.read_only_paths` (`ro`).
- **Denied:** `$HOME`, `~/.ssh`, `~/.faktri`, sibling bays, Docker socket, and the daemon's Unix socket / loopback port `7421`.
- **Network:** Default `allowlist` limited to `sandbox.allowed_hosts` (or `none`).

See [09 — Security & Governance](09-security-and-governance.md#s3--agents-get-the-minimum-least-privilege-sandboxing) for full enforcement details.

---

## 4. Repair Loops (`verify → build → verify`, F2)

When a `role: verify` stage fails and declares `repair: { target_stage, max_rounds, include_logs, max_log_bytes }`:

1. **Security violations stop immediately:** If failure reason is `protected_path_modified`, `budget_exceeded`, or `secret_leak`, the run hard-fails without repairing.
2. **Write structured diagnostics:** Daemon truncates (to `max_log_bytes`) and secret-scrubs stdout/stderr plus exit code and round counter, writing read-only `.faktri/run-context/repair-feedback.json`.
3. **Re-run target build stage:** Invokes `repair.target_stage` with `round = current + 1`, then re-runs the failing `verify` stage.
4. **Bounded loop & cumulative budgets:** Repeats until `verify` passes or `max_rounds` (1–10) is exhausted. Token/USD budgets (`stage.budget`) accumulate **across all repair rounds** — a repair loop cannot reset spend.
5. **Provenance:** Both stages record their total `rounds` count in `provenance.stages[]`.

---

## 5. Landing the Change (`role: land`, F1)

`builtin/git-land` converts verified workspace edits into source-control history cleanly and deterministically:

1. **Verify precondition:** Confirms a `role: verify` stage passed on the exact workspace tree and no `protected_paths` were touched.
2. **Branch & commit:** Creates branch `<landing.branch_prefix><run_id>` (e.g., `faktri/payments-api/run-20261229-0042`). The **daemon** (not the build agent) commits staged edits with `Signed-off-by` (when `commit_signoff: true`) and structured provenance trailers (`Faktri-Run`, `Faktri-Bay`, `Faktri-Handoff`, `Faktri-Rounds`).
3. **Landing strategy (`bay.landing.strategy`):**
   - `pr-only` *(default)*: Pushes branch and opens a pull request (`draft_pr` respected).
   - `pr-auto-merge`: Opens PR and enables provider auto-merge using `merge_method` (`squash`, `merge`, `rebase`) once branch checks pass.
   - `direct-push`: Pushes directly to `default_branch` (requires `admin` privilege ceiling approval, S5).
4. **Conflicts & cleanup:** Rebase/push conflicts fail the `land` stage cleanly (no force-push to `default_branch`). On merge, deletes the temporary branch when `delete_branch_on_merge: true`.
5. **Handoff metadata:** Populates `source.landing` (`branch`, `pr_url`, `merge_commit`) on emitted `HandoffEnvelope` records.

---

## 6. Budgets, Timeouts & Retries

- **Wall-clock timeout:** Enforced per stage (`stage.timeout` overrides `harness.timeout`, default `30m` for execution stages and `24h` for `gate` stages).
- **Token & USD budgets:** For agentic harnesses reporting `harness.usage`, the daemon cancels the stage immediately if cumulative `total_tokens > budget.max_tokens` or `cost_usd > budget.max_usd` (across all repair rounds), marking the stage `failed` with reason `budget_exceeded`.
- **Retries:** Applied only to transient stage failures (`retries: N`) with short backoff (`5s * 2^attempt`, capped at `60s`). `budget_exceeded`, `protected_path_modified`, and `gate` rejections are never retried automatically.

---

## 7. Pluggable Channels & Triggers

### 7.1 Inbound Trigger Adapters

Each trigger configured in `bay.triggers[]` emits a normalized `TriggerEvent` to the local Factory daemon:

```json
{
  "trigger_id": "git-main",
  "type": "git",
  "bay_id": "payments-api",
  "event": "push",
  "ref": "refs/heads/main",
  "commit": "4f8e9a2c1b7d3e6f0a5c8b9d2e1f4a7c3b6d9e0f",
  "actor_principal_id": "usr_karthik",
  "payload": {}
}
```

| Type | Transport / Mechanism | Typical Events |
| --- | --- | --- |
| `cli` | Authenticated local Unix socket / loopback HTTP (`Authorization: Bearer`) | `manual` (`faktri run`, `faktri release`, `faktri deploy`) |
| `git` | Inbound webhook (GitHub/GitLab/Gitea, signature verified) or local polling fallback | `push`, `pull_request`, `tag` |
| `webhook` | Generic HMAC-SHA256-signed HTTP POST `/v1/webhooks/<bay>/<trigger>` | Custom JSON payload |
| `cron` | Built-in daemon scheduler (UTC or configured TZ) | `schedule` |
| `slack` / `discord` / `telegram` | Bot webhook or Socket Mode/long-poll adapter (no public port required) | `mention`, `command`, `approval_action` |
| `bay-handoff` | Internal ledger dispatch or remote federation endpoint | `release`, `deploy` (wired via `deps[]`) |

If `bay.inputs` is defined, non-handoff trigger payloads are validated against `bay.inputs` before queueing the Run. Trigger payloads are written to read-only `.faktri/run-context/inputs.json` and **never** pasted into `command` or `prompt` (S2).

### 7.2 Outbound Notification Routing

Outbound channels follow the syntax `<provider>:<target>` (e.g., `slack:#payments-releases`, `webhook:ops-pager`, `cli:stdout`):

| Lifecycle Hook | Triggered When | Typical Content |
| --- | --- | --- |
| `on_release` | Provider Bay emits `release` handoff | Bay ID, version, `handoff_id`, git ref, PR/merge URL, affected Dependent Bays |
| `on_deploy` | Provider Bay emits `deploy` handoff | Bay ID, environment, `base_url`/`preview_url`, commit SHA |
| `on_approval_needed` | Dependency `mode: approve` or `role: gate` pauses | Source event, payload summary, diff link, exact `faktri approve <id>` command |
| `on_failure` | Stage fails, protected path touched, contract mismatch, or DLQ | Run ID, failed stage, scrubbed error excerpt, replay command |

Chat adapters (`slack`, `discord`, `telegram`) optionally render Approve / Reject buttons. Every button click verifies the platform webhook signature AND maps the immutable platform user ID to a FaktriOS principal holding `approver` or `admin` role before calling the daemon (S1). Unmapped users receive `403 Forbidden`. Pending approvals trigger nudges and escalations per `notifications.reminders` (F14).

---

## 8. Stage Outputs & Artifacts (`produces` / `consumes`, F10)

Stages pass structured JSON values and binary/file artifacts to downstream stages inside the **same Run**:

- **Producing:** `stage.produces.values_file` is copied read-only to `.faktri/run-context/stages/<stage-id>/values.json`. Each declared artifact in `stage.produces.artifacts[]` is SHA-256 hashed, stored in the local run artifact store (`run_artifacts` SQLite table), and linked by `name`.
- **Consuming:** `stage.consumes[]` mounts upstream values/artifacts read-only under `.faktri/run-context/` (at `mount_as` or default `stages/<from_stage>/<artifact>`). Secrets are never stored in stage artifacts.
- **Cross-platform shells (F17):** Default shell is `/bin/sh` on Linux/macOS and `pwsh.exe` (`powershell.exe` fallback) on Windows. Prefer `stage.argv` arrays or `docker` for fully portable stages.

```sql
CREATE TABLE run_artifacts (
  artifact_id  TEXT PRIMARY KEY,
  run_id       TEXT NOT NULL,
  stage_id     TEXT NOT NULL,
  name         TEXT NOT NULL,
  sha256       TEXT NOT NULL,
  size_bytes   INTEGER NOT NULL,
  storage_path TEXT NOT NULL,
  created_at   TEXT NOT NULL,
  UNIQUE (run_id, stage_id, name)
);
```

---

## 9. Monorepo Bay Discovery & Path Filtering (F11)

Multiple Bays can live inside a single Git repository using `bay.repo.root` and `bay.repo.manifest_path`:

- **Auto-discovery:** `faktri register --scan <repo-dir>` walks the repo for `**/faktri.yml` files and registers each Bay against the shared repository URL.
- **Shared `.git` worktrees:** Each Bay Run creates its own isolated worktree scoped to `bay.repo.root` without duplicating the Git object store.
- **Path-filtered triggers:** Git webhooks evaluate `triggers[].paths` and `triggers[].paths_ignore` (canonical forward-slash globs) against changed files so a change in `services/payments-api/` does not needlessly trigger `apps/web-app/`.

---

## 10. Environments & Promotion (`staging` → `production`, F12)

Top-level `environments[]` defines ordered targets with independent gates, approver roles, and secrets:

- Stages bind to an environment via `stage.environment: production`.
- `promotes_from: staging` enforces that a run/commit succeeded in `staging` before promotion to `production` is permitted.
- `faktri promote <bay-id> <run-id|commit> --to <env>` runs promotion stages, injecting only that environment's scoped `secrets` and `env` and pausing for `required_approvers` holding `approver_roles`.
- Lowering `require_approval` or `required_approvers` is treated as a privilege escalation under **S5**.
