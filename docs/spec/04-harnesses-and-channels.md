# 04 — Harnesses & Channels

FaktriOS decouples **orchestration** (DAGs, typed handoffs, gates, ledger) from **execution** (Harnesses) and **communication** (Channels/Triggers). Any Bay can mix AI coding agents, shell commands, containers, and human gates in the same flow.

---

## 1. Pluggable Harness Model

### 1.1 Built-In Harnesses

| `type` | Purpose | Invocation Pattern |
| --- | --- | --- |
| `shell` | Deterministic commands, scripts, builds, tests | Executes static trusted `command` or shell-free `argv` (`execve`) inside workspace. Reads untrusted inputs via `$FAKTRI_INPUT_FILE` (S2). |
| `docker` | Reproducible containerized builds/tests | Runs `image` with minimal bind mounts, resource limits, allowlisted egress, and scoped env (S3). |
| `copilot` | Agentic coding via GitHub Copilot CLI | Passes static trusted `prompt`, out-of-band structured `data_payload`, `model`, and sandboxed workspace path (S2, S3). |
| `claude-code` | Agentic coding via Claude Code CLI | Passes static trusted `prompt`, out-of-band structured `data_payload`, `model`, and sandboxed workspace path; parses token/cost telemetry (S2, S3). |
| `codex` | Agentic coding via Codex CLI | Passes static trusted `prompt`, out-of-band structured `data_payload`, `model`, and sandboxed workspace path; parses usage telemetry (S2, S3). |
| `openhands` | Agentic coding via OpenHands runner | Drives OpenHands CLI/API inside the mandatory container/OS sandbox (S3). |
| `acp` | Any agent that speaks the Agent Client Protocol (G13) | FaktriOS is the ACP client; the agent runs as a sandboxed stdio subprocess (see 1.3). |
| `custom` | User-supplied runner | Communicates over the stdio JSON-RPC Harness Adapter Protocol below. |

> **Built-in stage shorthands vs. factory defaults (SPEC-17):** `shell`, `docker`, `git-land`, and `human-gate` are built-in stage identifiers usable directly in `flow[].harness` without a `harnesses:` block. Supported manifest `harnesses.<name>.type` values are `shell`, `docker`, `claude-code`, `codex`, `copilot`, `openhands`, `acp`, and `custom`. Factory-enabled defaults (`[security.ceilings].allowed_harness_types`) are `["shell", "docker", "git-land", "human-gate", "claude-code", "codex", "copilot"]`; `openhands`, `acp`, and `custom` are opt-in via factory config.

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

Secrets referenced in `stage.secrets` are restricted to **deterministic stages by default** (agentic stages require `allow_agent_secrets: true`, admin factory ceiling, and `faktri policy approve`, **S10**), injected solely into the child process environment map (`env`), never written to disk by the daemon, and automatically scrubbed from logs, prompts, `data_payload`, `repair-feedback.json`, chat history, and outbound notifications (**S11**). Non-`builtin/*` custom plugins MUST match `plugin_sha256`, Docker images MUST be `@sha256:` digest-pinned, and harness `type` values are restricted by `[security.ceilings].allowed_harness_types` (**S14**). Model providers are validated against `policy.allowed_model_providers` (**S11**). External handoff/trigger data is **never** interpolated into `command` or `prompt` — it arrives strictly in `data_payload` and read-only `.faktri/run-context/inputs.json` (`$FAKTRI_INPUT_FILE`, S2).

### 1.3 Any-Agent Harness via the Agent Client Protocol (`type: acp`, G13)

Instead of one adapter per tool, a stage can use **any agent that implements the [Agent Client Protocol](https://agentclientprotocol.com)** (JSON-RPC 2.0 over stdio; created by Zed and JetBrains, Apache-2.0). Protocol facts below were checked against the published v1 spec on 2026-12-29; `acp.protocol_version` is pinned to `1`.

| Step | ACP message | FaktriOS behavior |
| --- | --- | --- |
| Spawn | (stdio subprocess) | Start `command` + `args` **inside the stage sandbox** (S3, N1). Binary pinned by `plugin_sha256` or image digest (S14). Newline-delimited JSON only on stdout; stderr goes to scrubbed logs. |
| Handshake | `initialize` | Send `protocolVersion: 1` and `clientCapabilities` (`fs.readTextFile`/`writeTextFile` per `capabilities.fs`, `terminal` per `capabilities.terminal`). Fail `acp_version_mismatch` if the agent answers with another version. Unsupported agent methods get JSON-RPC `-32601`. |
| Auth | `authenticate` (if required) | Only for the harness `provider`, using the S10 brokered credential path; no other secrets. |
| Session | `session/new` | `cwd` = the stage worktree path inside the sandbox; `mcpServers: []` unless `forward_mcp_servers: true` (the FaktriOS MCP server on `7422` is **never** forwarded, N2). |
| Work | `session/prompt` | Content blocks: (1) static trusted `prompt`; (2) a separate block labeled **untrusted data** with `data_payload` and the path of read-only `inputs.json` (S2). |
| Stream | `session/update` | Map message chunks to scrubbed logs, `tool_call`/`tool_call_update` to a stage activity timeline, usage updates to `harness.usage` budgets (S19). |
| Permission | `session/request_permission` | **Answered by policy, never forwarded to a human or chat.** In-policy requests get `allow_once`; everything else gets `reject_once`. `allow_always` is never granted. |
| File access | `fs/read_text_file`, `fs/write_text_file` | Served by the daemon, confined to the worktree (S15). Writes to `immutable_paths` fail the stage `immutable_path_modified` (S4); `protected_paths` edits queue the usual diff approval (N5). |
| Shell | `terminal/*` | Off by default. When enabled, runs only in the stage sandbox under that role's `network_by_role` rules. |
| End | `stopReason` | `end_turn` → succeeded; `cancelled` → canceled; `max_tokens`, `max_turn_requests`, `refusal` → failed with `acp_stop_<reason>`. Cancel sends `session/cancel`, then `SIGTERM` after a grace period. |

`acp.permission_policy`: `deny-all` (read-only inspection is also denied), `allow-workspace-reads`, or `allow-workspace-edits` *(default)*. The harness type `acp` must be listed in `[security.ceilings].allowed_harness_types` (S14); raising the policy, enabling `terminal`, or forwarding MCP servers is a privilege escalation (S5). Conformance is tested against at least two independent ACP agents in M2.

---

## 2. Builder vs. Verifier Separation, Trusted Verification & Two-Tier Protected Files (S4, N1, N5)

To prevent unreviewed or self-approved agentic output from cascading across dependent Bays:

1. **Agentic harnesses** (`claude-code`, `codex`, `openhands`, or `custom` plugins declaring `agentic: true`) are permitted in `role: build` stages (no `secrets` unless S10 triple-gate opt-in).
2. **`role: verify` stages MUST use a deterministic harness** (`shell`, `docker`, or `custom` with `agentic: false`). `allow_failure: true` is **forbidden** on `role: verify` (enforced by JSON Schema and `faktri validate`).
3. **Trusted manifest & two-tier protected files (S4, S13, N5):** `faktri.yml`, `.faktri/**`, and `policy.immutable_paths` are snapshotted from `bay.repo.trusted_branch` at run start (and manifest hash changes require `faktri trust <bay-id>`).
   - **Immutable paths (`faktri.yml`, `.faktri/**`, `policy.immutable_paths`):** Any `build` edit hard-fails (`immutable_path_modified`) and never triggers a repair loop. `verify` executes commands overlaid from the trusted baseline.
   - **Approval-gated protected paths (`policy.protected_paths`, e.g., `package.json`, `Cargo.toml`, `go.mod`):** With `bay.review.mode: combined` *(default, R1)*, edits by `role: build` pause **once** before `verify` for a bundled `run_review` approval covering `protected_paths` + downstream `land`/`release`/`deploy` secret authorization (invalidated if a repair round mutates `tree_sha256`, S16, N2, N5). With `mode: per-gate`, it opens a standalone `protected_path_change` approval before `verify`.
   - **Fork PRs** (`is_fork == true`) are ignored unless `allow_fork_prs: true`, receive zero secrets, and cannot execute `land`/`release`/`deploy` (S13).
4. **Mandatory verify, human-review secret gate & skipped stages (S4, N1, N13, R1):**
   - Every `role: land`, `role: release`, and `role: deploy` stage MUST transitively `needs:` at least one `role: verify` stage passing on the exact commit SHA. Any stage declaring `secrets` that executes agent-modified workspace code MUST transitively depend on a human review boundary — either a human-approved `role: gate`, a combined `run_review`, or a human-merged PR when `bay.review.pr_merge_satisfies_review: true` (default, R1).
   - **Skipped stage semantics (`stage.needs_policy`, N13):** When an upstream stage in `needs` is skipped by `when`: `all-succeeded` *(default)* skips the downstream stage too; `allow-skipped` runs the downstream stage if all non-skipped upstreams succeeded and at least one upstream actually ran. `rollback` paths route through `verify` and `land` via `needs_policy: allow-skipped`, and S4 requires at least one *executed* passing `verify` before `land`/`release`/`deploy`.
5. **`role: gate` stages pause execution** using `builtin/human-gate` until a **direct human** `approver` or `admin` approves/rejects the frozen `bound_digest` via CLI, Web UI, or verified chat — **never MCP** (S1, S16, N2).
6. **Release/deploy traceability:** `provenance.stages[]` records `role`, `harness`, `model`, `status`, `rounds`, and `duration_ms` for every stage preceding an emitted handoff.

---

## 3. Workspace Isolation & Universal Stage Sandboxing (S3, S15, N1, N2, R2)

| Strategy | Behavior | When to Use |
| --- | --- | --- |
| `git-worktree` *(default)* | Creates `.faktri/worktrees/<bay_id>/<line_id>-<run_id>` from the target commit/branch using `git worktree add` (serialized by `repo_git_lock`). Cleans up automatically on completion or PR wait (configurable `worktree_cleanup: retain-on-failure` bounded by `failed_worktree_hours`, S12, F21). | Parallel assembly lines, safe agent edits, zero corruption of developer's working tree. |
| `ephemeral-dir` | Copies or clones into a fresh temp directory under `.faktri/runs/<run_id>`. | Non-git bays or fully clean builds. |
| `in-place` | Executes directly inside the Bay's root directory (forces `assembly_lines.max_lines: 1` and forbids `default_mode: parallel`, F21). | Local developer workflows with explicit opt-in only. |

Because a Git worktree isolates branches but **not the host OS**, **EVERY stage executing commands or files from the workspace** (`build`, `verify`, `release`, `deploy`, `rollback`) MUST run inside `bay.workspace.sandbox` (`isolation: container` or `os-sandbox`, default `container`, **N1**). Only daemon-internal built-ins (`builtin/human-gate`, `builtin/git-land`) run outside the sandbox without executing workspace code:
- **Pinned toolchain image (R2, S14):** Whenever effective isolation is `container` (explicit OR implicit when `workspace`, `sandbox`, or `sandbox.isolation` is omitted), `bay.workspace.sandbox.image` (required, `@sha256:` digest-pinned; overridable per stage via `stage.sandbox_image`) supplies `make`, `npm`, `cargo`, `go`, `jq`, and project build tools. Setting `isolation: none` fails validation by default; the separate S3 admin exception (`[security.ceilings].allow_unsandboxed_agents = true`) is disabled by default. When `isolation: os-sandbox`, host toolchains are used and verified by `faktri doctor`.
- **Allowed mounts:** Run worktree (`rw`), `.faktri/run-context/` (`ro`), and `sandbox.read_only_paths` (`ro`). All declared output, schema, artifact, and workdir paths are strictly contained inside the workspace root with symlink-escape checks (**S15**).
- **Denied:** `$HOME`, `~/.ssh`, `~/.faktri`, sibling bays, Docker socket, the daemon's Unix socket / Named Pipe, **Web UI port `7421`, MCP port `7422`**, and all other loopback listeners (**N1, N2**).
- **Role-scoped network egress (R2):** `sandbox.network_by_role.<role>` sets independent egress rules per stage role (`build`, `verify`, `release`, `deploy`, `rollback`), keeping `build` isolated from deploy/publish endpoints (e.g., `api.vercel.com`, `deploy.acme.internal`). Top-level `sandbox.network` defaults to `none` in schema, loader, and scaffold. Unlisted roles inherit the declared top-level `sandbox.network` fallback (default `none`), never implicit access. Fork PR runs also block loopback, metadata (`169.254.169.254`), and RFC 1918 CIDRs (**S13**).

See [09 — Security & Governance](09-security-and-governance.md#s3--agents-get-the-minimum-least-privilege-sandboxing) for full enforcement details.

### 3.1 Bay Task Queue & Parallel Assembly Lines (F21)

Operators can assign tasks **continuously** to a Bay without waiting for the previous run to finish. By default every task enters the Bay's **serial FIFO queue** (`execution_mode: "queue"`) so the Bay works one-by-one. Tasks explicitly marked **`parallel`** allocate another free **Assembly Line** (`line-1` .. `line-N`), each running in its own isolated **`git-worktree`** and sandbox up to `bay.assembly_lines.max_lines`.

```mermaid
flowchart LR
    In["Continuous Tasks (CLI / Chat / API / Trigger / Handoff / MCP)"] --> Sched["Bay Task Scheduler"]
    Sched -- "mode: queue (default)" --> SQ["Serial FIFO Queue (1 active at a time)"]
    Sched -- "mode: parallel" --> PQ["Parallel Overflow Queue"]
    SQ --> L1["Assembly Line 1 (git-worktree + sandbox)"]
    PQ --> L2["Assembly Line 2 (git-worktree + sandbox)"]
    PQ --> LN["Assembly Line N (up to max_lines)"]
```

#### Scheduling & Isolation Rules
1. **Serial FIFO default (`execution_mode: "queue"`):** At most **one** `queue`-mode task executes per Bay at any time, strictly in FIFO order, so continuous task assignments execute predictably one by one.
2. **Parallel opt-in (`execution_mode: "parallel"` / `--parallel`):** Allocates a free Assembly Line (`line-2`, `line-3`, …) with its own `.faktri/worktrees/<bay_id>/<line_id>-<run_id>` and sandbox, running concurrently alongside active tasks up to the effective line limit:
   `effective_max_lines = min(bay.assembly_lines.max_lines, [security.ceilings].max_assembly_lines_per_bay)` (also bounded globally by `[security.limits].max_total_assembly_lines`). `max_lines` defaults to `1`, so set it to `2` or more to enable parallel lines. The old `policy.max_concurrent_runs` setting was removed (Q4); `faktri validate` rejects it with a hint to use `bay.assembly_lines.max_lines`.
3. **Overflow & fairness:** When all lines are busy (`active_lines == effective_max_lines`), incoming `parallel` tasks wait in the Bay's overflow queue (`Queued`, `queue_reason: "assembly_lines_full"`) instead of failing. As soon as a line frees, the scheduler dispatches fairly in FIFO order across serial (when no serial task is running) and parallel queues so neither starves. Submissions exceeding `max_queue_depth` return HTTP **`429 queue_full`**.
4. **`awaiting_merge` frees the line but not the serial gate (N4, Q1):** When `wait_for_merge: true` pauses a run in `awaiting_merge`, its worktree is cleaned up and the Assembly Line slot returns to `idle`, so parallel tasks can use it. The **serial queue**, however, follows `assembly_lines.queue_gate`, so a task that builds on the previous one never starts from old code:
   - `wait-merge` *(default)*: the next `queue`-mode task stays `Queued` (`queue_reason: "awaiting_merge:<run_id>"`) until the previous PR merges, then starts from the fresh `trusted_branch` head. If that PR is closed, rejected, or hits `merge_timeout`, the gate opens with a `previous_task_unlanded` notice and the next task starts from `trusted_branch`.
   - `stack`: the next task starts from the **open PR branch head** (`base_commit` = previous branch head, `stack_parent_run_id` set) and opens a **stacked PR** targeting the previous branch, up to `max_stack_depth` (default `3`, further tasks wait). Stacked PRs merge strictly base-first; when the base merges, the daemon rebases the stacked branch onto `trusted_branch`, retargets its PR, and re-verifies (rule 9). If the base PR is closed, rejected, or its release is withdrawn, the stacked tasks go back to the head of the queue (`retry_reason: stack_base_lost`) and rebuild from `trusted_branch`.
   - Per-task override: `faktri run --stack` or `--wait-merge`. `parallel` tasks are never gated; they branch from the current `trusted_branch` head and rely on rule 9.
   - The post-merge `release`/`deploy` phase re-acquires a free line at `merge_commit` ahead of newly queued tasks.
5. **Per-repo Git mutex (`repo_git_lock`):** All `git worktree add/remove/prune` and `git fetch` operations sharing a repository serialize behind a per-repo mutex so parallel Assembly Lines never collide on `.git/index.lock`.
6. **Per-environment deploy mutex:** `role: deploy` stages targeting the same `(bay_id, environment)` serialize under an environment mutex so parallel lines never overwrite the same live environment concurrently.
7. **`in-place` guard:** Bays using `workspace.strategy: "in-place"` cannot configure `max_lines > 1` or `default_mode: "parallel"` (`faktri validate` fails with exit code `2`).
8. **Shared daily budgets & pause semantics (F5, F13, N14):** `budget.max_daily_usd` and `max_daily_tokens` aggregate atomically across all active Assembly Lines. Pausing a Bay stops dispatching from both serial and parallel queues while in-flight lines drain cleanly (unless `--cancel-running`).
9. **Base moved: rebase, re-verify, or requeue (Q2):** The daemon compares the run branch with `trusted_branch` before the `land` commit, while a PR is `awaiting_merge` (including when the platform reports it not mergeable), and after a stacked base merges. When the base moved, `assembly_lines.on_conflict` decides:
   - `rebase` *(default)*: the **daemon** (never the build agent) rebases the branch onto the new head under `repo_git_lock` and force-pushes with lease only to its own `landing.branch_prefix` branch. A clean rebase **invalidates earlier verification**: every `role: verify` stage re-runs on the rebased tree, and the `run_review` `bound_digest` is recomputed (S16), so the approver sees the new tree before merge. A textual conflict falls back to `requeue`.
   - `requeue`: the worktree is discarded and the task returns to the **head** of its queue (`retry_reason: base_moved`) and restarts from the new `trusted_branch` head. A scrubbed read-only `.faktri/run-context/conflict-feedback.json` (conflicted paths, upstream commit subjects; untrusted data) lets the build agent resolve it.
   - `fail`: the land stage fails `base_conflict` immediately.
   Attempts are capped by `max_conflict_retries` (default `2`); beyond that the run fails `base_conflict` and notifies. Spend from retries counts toward budgets (F13).
10. **Authority is re-checked when a queued run starts (Q3):** A task can wait for hours, so admission is evaluated again at dequeue time and again before the post-merge `release`/`deploy` phase. A run starts only if **all** hold: (a) the initiating principal still exists, is not disabled, and still holds the required bay-scoped role (service identities: still valid, trigger still enabled, manifest hash still trusted, S13); (b) every approval it depends on is still `granted`, unexpired, and digest-matched (S16); (c) the source handoff is not `withdrawn` or superseded, and still the accepted handoff for its link (N3); (d) the bay and factory are not paused and ceilings still allow the run (S5). Otherwise the run is `canceled` with `cancel_reason` of `principal_revoked`, `role_lost`, `approval_expired`, `handoff_withdrawn`, `handoff_superseded`, or `policy_changed`, audited (S17) and notified. The `authz_snapshot` stored at enqueue time is for audit only and is never used as authority. See [09 — S1.8](09-security-and-governance.md).

#### SQLite Schema (`assembly_lines` & `runs` Scheduling Columns)

```sql
CREATE TABLE assembly_lines (
  bay_id      TEXT NOT NULL,
  line_id     TEXT NOT NULL,  -- line-1 .. line-N
  state       TEXT NOT NULL CHECK (state IN ('idle', 'busy', 'draining')),
  run_id      TEXT,
  worktree    TEXT,
  acquired_at TEXT,
  PRIMARY KEY (bay_id, line_id)
);

-- Scheduling columns added to `runs`:
--   execution_mode TEXT NOT NULL DEFAULT 'queue' CHECK (execution_mode IN ('queue', 'parallel'))
--   assembly_line  TEXT           -- assigned line_id while active
--   queue_position INTEGER        -- FIFO position while Queued (NULL when running/finished)
--   queue_reason   TEXT           -- e.g. 'serial_busy', 'assembly_lines_full', 'bay_paused', 'awaiting_merge:<run_id>'
--   base_commit    TEXT           -- commit the worktree was created from (Q1, Q2)
--   stack_parent_run_id TEXT      -- set when queue_gate: stack (Q1)
--   retry_reason   TEXT           -- 'base_moved' | 'stack_base_lost' (Q1, Q2)
--   conflict_retries INTEGER NOT NULL DEFAULT 0
--   cancel_reason  TEXT           -- 'principal_revoked' | 'role_lost' | 'approval_expired' | 'handoff_withdrawn' | 'handoff_superseded' | 'policy_changed' (Q3)
--   authz_snapshot TEXT           -- audit-only record of who/what authorized the enqueue (Q3)
--   enqueued_at    TEXT NOT NULL
```

---

## 4. Repair Loops (`verify → build → verify`, F2)

When a `role: verify` stage fails and declares `repair: { target_stage, max_rounds, include_logs, max_log_bytes }`:

1. **Security violations stop immediately:** If failure reason is `protected_path_modified`, `budget_exceeded`, or `secret_leak`, the run hard-fails without repairing.
2. **Write structured diagnostics:** Daemon truncates (to `max_log_bytes`) and secret-scrubs stdout/stderr plus exit code and round counter, writing read-only `.faktri/run-context/repair-feedback.json`.
3. **Re-run target build stage:** Invokes `repair.target_stage` with `round = current + 1`, then re-runs the failing `verify` stage.
4. **Bounded loop & cumulative budgets:** Repeats until `verify` passes or `max_rounds` (1–10) is exhausted. Token/USD budgets (`stage.budget`) accumulate **across all repair rounds** — a repair loop cannot reset spend.
5. **Provenance:** Both stages record their total `rounds` count in `provenance.stages[]`.

---

## 5. Landing the Change (`role: land`, F1, N4, N21)

`builtin/git-land` converts verified workspace edits into source-control history cleanly and deterministically:

1. **Landing account & credentials (N21):** Configured under `[git.landing]` in `~/.faktri/config.toml` and referenced by `bay.landing.credential_ref` (e.g., `git-landing-default`). Uses a **dedicated bot/machine identity** with minimal scopes (fine-grained PAT or GitHub App token granting `contents: write` on `branch_prefix*` + `pull_requests: write` only). The token lives **exclusively in the OS keystore** (S6), is accessed solely by trusted daemon `builtin/git-land` (never exposed to sandboxes or agents), and stamps `Faktri-Actor: <bot-account>` alongside `Faktri-Run:` / `Faktri-Origin: faktrios`.
2. **Verify precondition:** Confirms a `role: verify` stage passed on the exact workspace tree and no `immutable_paths` were touched (and any `protected_paths` edit received human approval, N5).
3. **Branch & commit:** Creates branch `<landing.branch_prefix><run_id>` (e.g., `faktri/payments-api/run-20261229-0042`). The **daemon** (not the build agent) commits staged edits with `Signed-off-by` (when `commit_signoff: true`) and structured provenance trailers (`Faktri-Run`, `Faktri-Origin: faktrios`, `Faktri-Actor`, `Faktri-Bay`, `Faktri-Handoff`, `Faktri-Rounds`), recording landed SHAs in the SQLite `landed_commits` ledger (N4).
4. **Landing strategy (`bay.landing.strategy`) & merge gate (`wait_for_merge`, `merge_timeout`, N4, R10, R11):**
   - `pr-only` *(default)*: Pushes branch and opens a pull request (`draft_pr` respected).
   - `pr-auto-merge`: Opens PR and enables provider auto-merge using `merge_method` (`squash`, `merge`, `rebase`) once branch checks pass.
   - `direct-push`: Pushes directly to `default_branch` (requires `admin` privilege ceiling approval, S5).
   - **Wait for merge (`wait_for_merge: true`, `merge_timeout: 72h` default, N4, R11):** When `strategy` is `pr-only` or `pr-auto-merge` and downstream `role: release` or non-preview `role: deploy` stages depend on `land`, the run cleans up its build worktree, **frees the Assembly Line slot immediately** (even when `max_lines: 1`, R11), and pauses in **`awaiting_merge`** up to `merge_timeout` (expiring cleanly if exceeded). When `pr_merge_satisfies_review: true` (R1), the daemon verifies via the Git provider API that `>= required_approvers` approved reviews on `verified_pr_head` came from an immutable Git user ID mapped in `principal_external_ids` (**never the landing bot or unreviewed `pr-auto-merge`**, R10). Once merged and verified, the daemon records `landing.merge_commit` in `landed_commits`, re-acquires a free line at that exact `merge_commit`, re-runs `verify` if `merge_commit != verified_pr_head`, and allows `release`/`deploy` to proceed.
5. **Conflicts & cleanup:** Rebase/push conflicts fail the `land` stage cleanly (no force-push to `default_branch`). On merge, deletes the temporary branch when `delete_branch_on_merge: true`.
6. **Handoff metadata:** Populates `source.landing` (`branch`, `pr_url`, `merge_commit`) on emitted `HandoffEnvelope` records.

---

## 6. Budgets, Timeouts & Retries

- **Wall-clock timeout:** Enforced per stage (`stage.timeout` overrides `harness.timeout`, default `30m` for execution stages and `24h` for `gate` stages).
- **Token & USD budgets:** For agentic harnesses reporting `harness.usage`, the daemon cancels the stage immediately if cumulative `total_tokens > budget.max_tokens` or `cost_usd > budget.max_usd` (across all repair rounds), marking the stage `failed` with reason `budget_exceeded`.
- **Retries:** `retries: N` means N additional attempts (default `0`, so N+1 attempts total). Retryable outcomes are exit code `75` or an explicit transient harness error; ordinary exit 1 is not retried. Backoff is bounded: 5s, 10s, 20s, 40s, then 60s maximum, and waits respect cancellation, cumulative budget and timeout. Side-effecting stages are replayed only if the adapter explicitly supports idempotent retry. Retries are tracked separately from `repair` rounds. `budget_exceeded`, `immutable_path_modified`, and `gate` rejections are never retried automatically.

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
  "actor_principal_id": "svc_git:payments-api:git-main",
  "origin_human_principal_id": "usr_karthik",
  "payload": {}
}
```

| Type | Transport / Mechanism | Typical Events |
| --- | --- | --- |
| `cli` | Authenticated local Unix socket / loopback HTTP (`Authorization: Bearer`) | `manual` (`faktri run`, `faktri release`, `faktri deploy`) |
| `git` | Inbound webhook (GitHub/GitLab/Gitea, signature verified) or local polling fallback (`ignore_faktri_commits: true` skips FaktriOS pushes, **N4**; maps verified pusher/author ID to `origin_human_principal_id` for `team` no-self-approval, **R13**) | `push`, `pull_request`, `tag` |
| `webhook` | Generic HMAC-SHA256-signed HTTP POST `/v1/webhooks/<bay>/<trigger>` | Custom JSON payload |
| `cron` | Built-in daemon scheduler (UTC or configured TZ) | `schedule` |
| `slack` / `discord` / `telegram` | Bot webhook or Socket Mode/long-poll adapter (no public port required) | `mention`, `command`, `approval_action` |
| `github-issue` / `jira` / `linear` | Signed tracker webhook or polling fallback (G11, see 7.1.1) | `labeled`, `assigned`, `issue_transitioned`, `status_changed` |
| `bay-handoff` | Internal ledger dispatch or remote federation endpoint | `release`, `deploy`, `withdraw` (wired via `deps[]`) |

If `bay.inputs` is defined, non-handoff trigger payloads are validated against `bay.inputs` before queueing the Run. Trigger payloads are written to read-only `.faktri/run-context/inputs.json` and **never** pasted into `command` or `prompt` (S2).

#### 7.1.1 Tracker Intake & Write-Back (`github-issue`, `jira`, `linear`, G11)

A ticket can start a run, and the result is written back to the ticket.

- **Configuration:** `triggers[].tracker { project, labels[], statuses[], allowed_reporters[], writeback { pr_link, receipt, transition_to } }`. Example: the label `faktri` on `acme/payments-api#512` queues a run.
- **Intake:** The daemon verifies the webhook signature (or polls under `svc_tracker:<bay>:<trigger>`), checks the reporter against `allowed_reporters` (mapped to Factory principals; others are ignored and audited as `tracker_ignored`), de-duplicates by ticket key + event ID, and emits a `TriggerEvent` with `type: "tracker"`. Runs default to `queue` mode (F21).
- **Data, not instructions (S2, N10):** Ticket title, body, labels, and comments are **untrusted tainted data** written to `.faktri/run-context/inputs.json` under `ticket { key, url, title, body, labels, reporter }`. They are truncated to `max_tracker_body_bytes` and never interpolated into `command` or `prompt`. `bay.inputs` must allow a `ticket` object or the trigger fails validation.
- **Write-back:** The daemon posts a short daemon-composed comment with the **PR link** when `land` opens the PR, and the **receipt summary** at the end (`succeeded`/`failed`, release tag, release badge). It can optionally transition the ticket (`transition_to`) when the PR merges. Text is redacted (S11) and never contains payloads, logs, or model output.
- **Scope:** GitHub Issues ships in `v1-core`; Jira and Linear adapters are `later` (same contract).

### 7.2 Outbound Notification Routing

Outbound channels follow the syntax `<provider>:<target>` (e.g., `slack:#payments-releases`, `webhook:ops-pager`, `cli:stdout`):

| Lifecycle Hook | Triggered When | Typical Content |
| --- | --- | --- |
| `on_release` | Provider Bay emits `release` handoff | Bay ID, version, `handoff_id`, git ref, PR/merge URL, affected Dependent Bays |
| `on_deploy` | Provider Bay emits `deploy` handoff | Bay ID, environment, `base_url`/`preview_url`, commit SHA |
| `on_withdraw` | Provider Bay emits `withdraw` handoff | Bay ID, `withdrawn_handoff_id`, `superseded_release_tag`, reason |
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
