# 04 — Harnesses & Channels

FaktriOS decouples **orchestration** (DAGs, typed handoffs, gates, ledger) from **execution** (Harnesses) and **communication** (Channels/Triggers). Any Bay can mix AI coding agents, shell commands, containers, and human gates in the same flow.

---

## 1. Pluggable Harness Model

### 1.1 Built-In Harnesses

| `type` | Purpose | Invocation Pattern |
| --- | --- | --- |
| `shell` | Deterministic commands, scripts, builds, tests | Executes `command` (default `/bin/sh -c` or configured shell) inside workspace. |
| `docker` | Reproducible containerized builds/tests | Runs `image` with workspace bind-mounted read-write, resource limits, and scoped env. |
| `claude-code` | Agentic coding via Claude Code CLI | Passes rendered `prompt`, `model`, workspace path, and tool permissions; parses token/cost telemetry. |
| `codex` | Agentic coding via Codex CLI | Passes rendered `prompt`, `model`, sandbox mode, and workspace path; parses usage telemetry. |
| `openhands` | Agentic coding via OpenHands runner | Drives OpenHands CLI/API against the isolated workspace. |
| `custom` | User-supplied runner or built-in extension (e.g., `builtin/human-gate`) | Communicates over the stdio JSON-RPC Harness Adapter Protocol below. |

### 1.2 Custom Harness Adapter Protocol (stdio JSON-RPC 2.0)

Any executable implementing this newline-delimited JSON-RPC 2.0 protocol can be plugged in via `plugin: /path/to/adapter`:

| Method | Direction | Payload Summary |
| --- | --- | --- |
| `harness.describe` | Daemon → Plugin | Returns `{ name, version, capabilities: ["stream_logs", "usage_metrics", "cancel"], agentic: bool }`. |
| `harness.execute` | Daemon → Plugin | Sends `{ run_id, stage_id, workspace_dir, command, prompt, args, env, timeout_ms, budget, outputs_file }`. |
| `harness.log` | Plugin → Daemon (notification) | Streams `{ stream: "stdout" \| "stderr", line, ts }`. |
| `harness.usage` | Plugin → Daemon (notification) | Reports incremental `{ input_tokens, output_tokens, cost_usd, model }`. |
| `harness.cancel` | Daemon → Plugin | Requests graceful shutdown (`SIGTERM`, escalating to `SIGKILL` after grace period). |
| Result | Plugin → Daemon (response) | `{ status: "succeeded" \| "failed" \| "canceled", exit_code, summary, usage, artifacts: [] }`. |

Secrets referenced in `stage.secrets` are injected solely into the child process environment map (`env`), never written to disk by the daemon, and automatically scrubbed from `harness.log` lines before storage or WebSocket streaming.

---

## 2. Builder vs. Verifier Separation Rule

To prevent unreviewed agentic output from cascading across dependent Bays:

1. **Agentic harnesses** (`claude-code`, `codex`, `openhands`, or `custom` plugins declaring `agentic: true`) are permitted in `role: build` stages.
2. **`role: verify` stages MUST use a deterministic harness** (`shell`, `docker`, or a `custom` plugin declaring `agentic: false`). Using an agentic harness in `verify` fails `faktri validate` unless explicitly overridden via a documented policy flag in future versions.
3. **`role: gate` stages pause execution** using `builtin/human-gate` until approved or rejected via CLI (`faktri approve` / `faktri reject`), Web UI, or an authorized chat channel action.
4. **Release/deploy traceability:** `provenance.stages[]` records the exact `role`, `harness`, `model`, and `status` of every stage that preceded an emitted handoff.

---

## 3. Workspace Isolation

| Strategy | Behavior | When to Use |
| --- | --- | --- |
| `git-worktree` *(default)* | Creates `.faktri/worktrees/<run_id>` from the target commit/branch using `git worktree add`. Cleans up automatically on completion (configurable retain-on-failure). | Parallel runs, safe agent edits, zero corruption of developer's working tree. |
| `ephemeral-dir` | Copies or clones into a fresh temp directory under `.faktri/runs/<run_id>`. | Non-git bays or fully clean builds. |
| `in-place` | Executes directly inside the Bay's root directory (forces `max_concurrent_runs: 1`). | Local developer workflows with explicit opt-in only. |

---

## 4. Budgets, Timeouts & Retries

- **Wall-clock timeout:** Enforced per stage (`stage.timeout` overrides `harness.timeout`, default `30m` for execution stages and `24h` for `gate` stages).
- **Token & USD budgets:** For agentic harnesses reporting `harness.usage`, the daemon cancels the stage immediately if `total_tokens > budget.max_tokens` or `cost_usd > budget.max_usd`, marking the stage `failed` with reason `budget_exceeded`.
- **Retries:** Applied only to transient stage failures (`retries: N`) with short backoff (`5s * 2^attempt`, capped at `60s`). `budget_exceeded` and `gate` rejections are never retried automatically.

---

## 5. Pluggable Channels & Triggers

### 5.1 Inbound Trigger Adapters

Each trigger configured in `bay.triggers[]` emits a normalized `TriggerEvent` to the local Factory daemon:

```json
{
  "trigger_id": "git-main",
  "type": "git",
  "bay_id": "payments-api",
  "event": "push",
  "ref": "refs/heads/main",
  "commit": "4f8e9a2c1b7d3e6f0a5c8b9d2e1f4a7c3b6d9e0f",
  "actor": "karthik",
  "payload": {}
}
```

| Type | Transport / Mechanism | Typical Events |
| --- | --- | --- |
| `cli` | Local daemon Unix socket / HTTP loopback | `manual` (`faktri run`, `faktri release`, `faktri deploy`) |
| `git` | Inbound webhook (GitHub/GitLab/Gitea) or local polling fallback | `push`, `pull_request`, `tag` |
| `webhook` | Generic HMAC-SHA256-signed HTTP POST `/v1/webhooks/<bay>/<trigger>` | Custom JSON payload |
| `cron` | Built-in daemon scheduler (UTC or configured TZ) | `schedule` |
| `slack` / `discord` / `telegram` | Bot webhook or Socket Mode/long-poll adapter (no public port required) | `mention`, `command`, `approval_action` |
| `bay-handoff` | Internal ledger dispatch or remote federation endpoint | `release`, `deploy` (wired via `deps[]`) |

If `bay.inputs` is defined, non-handoff trigger payloads are validated against `bay.inputs` before queueing the Run.

### 5.2 Outbound Notification Routing

Outbound channels follow the syntax `<provider>:<target>` (e.g., `slack:#payments-releases`, `webhook:ops-pager`, `cli:stdout`):

| Lifecycle Hook | Triggered When | Typical Content |
| --- | --- | --- |
| `on_release` | Provider Bay emits `release` handoff | Bay ID, version, `handoff_id`, git ref, affected Dependent Bays |
| `on_deploy` | Provider Bay emits `deploy` handoff | Bay ID, environment, `base_url`/`preview_url`, commit SHA |
| `on_approval_needed` | Dependency `mode: approve` or `role: gate` pauses | Source event, payload summary, diff link, exact `faktri approve <id>` command |
| `on_failure` | Stage fails, contract mismatch, or remote delivery hits dead-letter | Run ID, failed stage, scrubbed error excerpt, replay command |

Chat adapters (`slack`, `discord`, `telegram`) optionally render Approve / Reject buttons that invoke the same local daemon authorization check as `faktri approve`.
