# 10 — Operations, Platform & MCP

This specification covers day-to-day operational visibility, recovery, cross-factory protocol negotiation, cross-platform/Windows parity, and Model Context Protocol (MCP) integration (**F13–F18**).

---

## 1. Cost & Delivery Metrics & Daily Budgets (F13)

### 1.1 Tracked Metrics

Every completed Run records structured cost and delivery telemetry in SQLite:

| Metric | Definition |
| --- | --- |
| **Spend (tokens / USD)** | Cumulative tokens and USD per Bay, per Run, and per UTC day across all build stages and repair rounds. |
| **Lead time** | Elapsed time from trigger receipt → PR opened (`role: land`), → release emitted, → deploy completed. |
| **Failure rate** | Failed runs ÷ total non-simulated runs per Bay and rolling window (`24h`, `7d`, `30d`). |
| **First-pass vs. repair rate** | Share of runs passing `verify` on round 1 vs. recovering within `repair.max_rounds`. |
| **Approval wait time** | Median / p95 duration spent in `WaitingApproval` or `awaiting_approval` queues. |

### 1.2 SQLite Schema

```sql
CREATE TABLE run_metrics (
  run_id             TEXT PRIMARY KEY,
  bay_id             TEXT NOT NULL,
  utc_day            TEXT NOT NULL, -- YYYY-MM-DD
  total_tokens       INTEGER NOT NULL DEFAULT 0,
  total_usd          REAL NOT NULL DEFAULT 0,
  lead_time_ms       INTEGER,
  approval_wait_ms   INTEGER NOT NULL DEFAULT 0,
  repair_rounds      INTEGER NOT NULL DEFAULT 0,
  first_pass_verify  INTEGER NOT NULL DEFAULT 1,
  status             TEXT NOT NULL,
  recorded_at        TEXT NOT NULL
);

CREATE TABLE daily_bay_metrics (
  utc_day            TEXT NOT NULL,
  bay_id             TEXT NOT NULL,
  runs_total         INTEGER NOT NULL DEFAULT 0,
  runs_succeeded     INTEGER NOT NULL DEFAULT 0,
  runs_failed        INTEGER NOT NULL DEFAULT 0,
  tokens_total       INTEGER NOT NULL DEFAULT 0,
  usd_total          REAL NOT NULL DEFAULT 0,
  avg_lead_time_ms   INTEGER,
  PRIMARY KEY (utc_day, bay_id)
);
```

### 1.3 Per-Run & Per-Day Budgets

Top-level `budget:` in `faktri.yml` enforces both per-run (`max_tokens`, `max_usd`) and per-UTC-day (`max_daily_tokens`, `max_daily_usd`) limits, clamped by admin-only `[security.ceilings].max_daily_usd` (S5).

| `on_exceed` | Behavior when budget threshold is crossed |
| --- | --- |
| `cancel` *(default)* | Cancels the offending Run immediately (`exit code 5`, `budget_exceeded`). |
| `pause-bay` | Cancels the Run AND pauses the Bay (`pause_states`, F5), queuing incoming handoffs until an operator/admin resumes. |
| `notify` | Allows completion while sending an `on_failure` alert (only permitted when within factory ceiling). |

CLI & API: `faktri metrics [bay-id] [--since 7d] [--json]` and `GET /api/v1/metrics`.

---

## 2. Approval Reminders, Escalations & Daily Digest (F14)

Waiting approvals MUST never silently time out without warning.

### 2.1 Reminders & Escalation Schedule (`notifications.reminders`)

```yaml
notifications:
  reminders:
    after: 2h            # first nudge after approval enters pending
    repeat: 4h           # repeat interval until decided
    escalate_after: 12h  # escalate to backup leads
    escalate_to:
      - slack:#eng-leads
```

- Each nudge includes the approval ID, upstream provenance summary, contract breaking-change flag, wait duration, and exact `faktri approve` / `faktri reject` commands (or verified chat buttons, S1).
- Gate timeouts remain a hard backstop (`stage.timeout`, default `24h`) that only fires after escalation notices have been dispatched.

### 2.2 Factory Manager Daily Digest

Configured factory-wide in `~/.faktri/config.toml` (`[digest]`: `enabled`, `schedule`, `channel`, `timezone`) or per Bay via `notifications.daily_digest`. Once per schedule tick, the Factory Manager compiles and posts a concise digest covering:

- Releases, deploys, and withdrawals over the last 24h
- Receipt rollup status per release (e.g., `"payments-api v2.4.0 — 2 of 3 dependents green"`)
- Approvals currently waiting and oldest wait time
- Paused scopes and queued handoff counts (F5)
- Open threshold-gated evolution proposals and active trial scorecards (F20)
- Spend vs. daily budget (`$34.20 / $50.00`) and failure rate trends

---

## 3. Health & Recovery (`faktri doctor`, Backup & Restore) (F15)

### 3.1 `faktri doctor [--fix]`

Runs deterministic diagnostics and returns exit code `0` when healthy (or `1` with actionable fixes):

- **SQLite integrity:** Runs `PRAGMA integrity_check` and verifies WAL checkpoint health.
- **Orphaned worktrees:** Detects `.faktri/worktrees/*` belonging to dead/completed runs (`--fix` prunes safely).
- **Sandbox & runtime readiness:** Verifies Docker/OCI daemon (or Linux Landlock/bubblewrap / Windows AppContainer) availability.
- **Harness CLIs:** Confirms configured binaries (`claude`, `codex`, `git`, `gh`) exist and report versions.
- **Keys, keystore & ACL permissions (S6, S12):** Confirms private keys and peer tokens reside in the OS keystore (macOS Keychain / Linux Secret Service / Windows DPAPI & Credential Manager), warns on keys/tokens nearing expiry (7d peer tokens / 30d Ed25519 keys), and verifies `0700`/`0600` (or Windows user-SID DACL) on `~/.faktri`, `config.toml`, `peers.json`, and IPC socket/pipe.
- **Audit chain integrity & external anchor (S17, R15):** Recomputes SHA-256 hash chain over `audit_events`, verifies Ed25519 signatures on `audit_checkpoints`, and compares against configured `[audit.checkpoint_export]` external anchors when reachable.
- **Recovery key & bounded pins (R7, R14):** Confirms an offline recovery key hash exists in `recovery_keys` and warns on pinned memory entries nearing `pin_expires_at`.
- **Federation clock skew:** Warns if paired remote peers exceed `±5m` timestamp replay window.
- **Queue health:** Surfaces dead-letter handoffs, expired `waiting_sync` barriers, and stalled `paused_queued` backlogs.

### 3.2 Mandatory Encrypted Backup & Audited Restore (N20, R16)

- **Create (`admin` only):** `faktri backup create [--out <path>]` uses SQLite's online `VACUUM INTO` API (safe while daemon is running), bundles non-secret `config.toml`, `peers.json` metadata (private keys stay in the OS keystore — never exported), and SHA-256 checksums, and **ALWAYS encrypts** the archive (age / AES-256-GCM; plaintext backups are forbidden).
- **Restore (`admin` only):** `faktri backup restore <archive> [--dry-run] [--confirm-state-rollback] [--new-epoch <n>]` decrypts the archive, verifies checksums, audit chain integrity (S17), and `PRAGMA integrity_check` in a temp directory, requires the daemon to be stopped, **displays a diff of any reverted roles, `bay_privilege_baselines`, or `trusted_manifests`** (requiring `--confirm-state-rollback` if privileges would revert), swaps atomically keeping the previous DB as `.bak`, **automatically increments `factory_meta.epoch`** (or sets `--new-epoch <n>` on fresh-host recovery) and announces `epoch_bumped` during peer `hello` so peers order post-restore handoffs by `(epoch, sequence)` without rejecting them as stale (**R16**), and logs `backup_restored` into the restored hash-chained `audit_events` log (S17).

---

## 4. Federation Version Handshake (F16)

Before exchanging catalogs, handoffs, receipts, or manager messages, two Factories negotiate protocol compatibility:

- **HTTP Header:** Every federation REST call sends `X-Faktri-Protocol: faktri.fed/1`.
- **WebSocket / REST Handshake:** On connect, peers exchange `hello` and `hello_ack`:

```json
{
  "type": "hello",
  "factory_id": "laptop-main",
  "software_version": "0.3.0",
  "protocol_versions": ["faktri.fed/1", "faktri.fed/2"],
  "envelope_versions": ["faktri.handoff/v1"],
  "receipt_versions": ["faktri.receipt/v1"],
  "capabilities": ["handoff", "receipt", "withdraw", "chat_relay", "pause_state"]
}
```

- **Selection:** Peers choose the **highest common** protocol, envelope, and receipt version plus intersecting capabilities.
- **Mismatch:** If no common protocol version exists, REST returns **`426 Upgrade Required`** with `{ supported_versions }` and WebSocket closes with code **`4002`**, preventing silent deserialization bugs or dropped fields.

---

## 5. Cross-Platform & Windows Support (F17)

FaktriOS compiles to native static binaries for **Linux, macOS, and Windows**:

| Surface | Linux / macOS | Windows |
| --- | --- | --- |
| **Local IPC** | Unix socket `~/.faktri/faktri.sock` (`0600`) | Named Pipe `\\.\pipe\faktri-<user-sid>` with user-SID DACL |
| **State & config dir** | `~/.faktri` (`$FAKTRI_HOME` override) | `%LOCALAPPDATA%\FaktriOS` (`%FAKTRI_HOME%` override) |
| **Session & key store** | macOS Keychain / Linux Secret Service | Windows DPAPI / Credential Manager |
| **Default shell** | `/bin/sh` (`stage.argv` / `docker` preferred) | `pwsh.exe` (`powershell.exe` fallback; `stage.argv` / `docker` preferred) |
| **Agent sandboxing (S3)** | Docker/OCI `container` or Landlock/bwrap/Seatbelt `os-sandbox` | Docker Desktop/WSL2 `container` or Windows AppContainer `os-sandbox` |
| **Paths & globs (F11)** | Canonical `/` forward-slash patterns | Canonical `/` in manifests, normalized at runtime |

Manifests (`faktri.yml`) always use forward-slash (`/`) relative paths so the same repository works identically across Windows, macOS, and Linux hosts.

---

## 6. MCP Server (`faktri mcp serve`) (F18)

FaktriOS exposes its authenticated daemon actions as a **Model Context Protocol (MCP)** server so external IDEs and coding agents can inspect and drive factories safely.

### 6.1 Transports, Auth & Scoping

- **Transports:** `faktri mcp serve --stdio` (for local IDEs/agents) or `faktri mcp serve --http 127.0.0.1:7422` (Streamable HTTP). Loopback port `7422` is **explicitly blocked** inside every stage sandbox (N2).
- **Mandatory auth & `operator` cap (S1, N2):** Every MCP session authenticates as a real FaktriOS principal (`auth_method: "mcp-session"`), but its effective role is **hard-capped at `min(principal.role, operator)`** — even if an `approver` or `admin` connects. Approvals (`role: gate`, `mode: approve` handoffs, environment promotions, `protected_path_change`, S5 policy escalations, and `requires_admin: true` evolution proposals) require a **direct human** at the CLI, Web UI, or verified chat and are **never** exposed over MCP.
- **Least-privilege scoping (S3):** Passing `--bay <bay-id>` restricts the MCP session strictly to that single Bay (mirroring Bay Manager capability scoping).

### 6.2 MCP Tools Catalog

| Tool | Required Role | Purpose |
| --- | --- | --- |
| `list_bays` | `viewer` | List registered local (and cached remote) Bays. |
| `list_templates` | `viewer` | Browse built-in and user-supplied composable templates (`lang × framework × app_type`, F19). |
| `get_graph` | `viewer` | Fetch dependency DAG with pause badges and contract status. |
| `plan_cascade` | `viewer` | Run `faktri plan <bay>` cascade preview (F8). |
| `validate_manifest` | `viewer` | Validate `faktri.yml` against schema + S2/S3/S4 rules. |
| `check_contracts` | `viewer` | Run cross-bay schema compatibility checks. |
| `get_status` | `viewer` | Inspect active runs, approvals, DLQ, paused scopes, and remotes. |
| `get_run_logs` | `viewer` | Fetch scrubbed logs for a run (optional `stage`, `round`). |
| `get_handoffs` | `viewer` | Query immutable handoff ledger. |
| `get_receipts` | `viewer` | Fetch result receipts and `"X of Y green"` rollup (F6). |
| `get_metrics` | `viewer` | Query spend, lead time, failure rate, and budgets (F13). |
| `start_bay_interview` | `operator` | Start a Factory Manager or Bay Manager guided onboarding interview (F19). |
| `trigger_run` | `operator` | Start or enqueue a `run`, `release`, or `deploy` for a Bay (`execution_mode: "queue" \| "parallel"`, default `"queue"`, F21). |
| `get_bay_queue` | `viewer` | Inspect active Assembly Lines (`line-1..line-N`) and FIFO waiting task queue for a Bay (F21). |
| `simulate_handoff` | `operator` | Test a dependent Bay from a JSON payload file (F9). |
| `withdraw_release` | `operator` | Emit a `withdraw` event superseding a prior release (F7). |
| `promote_env` | `operator` | Request promotion of a Bay run/commit to the next environment (human approval gates still apply, F12, N2). |
| `pause_scope` / `resume_scope` | `operator` | Pause or resume a factory, bay, or link (F5). |
| `query_memory` | `viewer` | Query scoped `episodic`, `semantic`, or `procedural` memory for a Bay or factory (F20). |
| `list_evolution_proposals` | `viewer` | List open, trial, or adopted `EvolutionProposal` records (F20). |
| `review_evolution_proposal` | `operator` | Non-privileged `operator` actions only (snooze, reject, or revert/review non-admin proposals); `requires_admin: true` proposals are blocked via MCP (F20, S5, N2). |
| `get_audit_log` | `viewer` | Query append-only `audit_events` filtered by actor, action, or time window (S17). |
| `verify_audit_log` | `viewer` | Verify the audit SHA-256 hash chain and Ed25519 checkpoints (S17). |
| `chat_manager` | `viewer`+ | Send a message to the Factory Manager, a Bay Manager, or External Factory Manager. |

### 6.3 MCP Resources

- `faktri://bays` — Live bay catalog JSON
- `faktri://graph` — Multi-factory dependency graph JSON
- `faktri://bays/{id}/manifest` — Validated `faktri.yml` manifest
- `faktri://runs/{id}/logs` — Scrubbed run logs stream/snapshot
- `faktri://handoffs/{id}` — Immutable `HandoffEnvelope` + receipt summary
