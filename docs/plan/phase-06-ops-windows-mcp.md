# Phase 6 — Operations, Withdraw, Environments, Windows Parity & MCP Server

| Field | Value |
| --- | --- |
| **Phase** | 6 of 8 |
| **Release Tag** | `v1.1.0` |
| **Spec Milestone** | M3 Part A |
| **Tier** | `later` |
| **Prerequisite** | [Phase 5 — `v1.0.0`](phase-05-managers-acp-v1core.md) |
| **Spec References** | [03 — Handoffs](../spec/03-typed-handoff-protocol.md) (§9, §16, §19) · [04 — Harnesses & Channels](../spec/04-harnesses-and-channels.md) (§7, §9, §10) · [10 — Operations, Platform & MCP](../spec/10-operations-platform-and-mcp.md) |
| **Spec IDs Covered** | `B8`, `B10`, `B11` (Slack/Discord/Telegram), `S12` (purge + encrypted backup), `S14` (`plugin_sha256` runtime), `F7`, `F11`, `F12`, `F14`, `F15`, `F17`, `F18`, `G7`, `G10` (OTLP export), `G11` (Jira/Linear), `N2`, `N11` (`withdraw` origin), `N13` (rollback path), `N20`, `R16` (epoch bump) |

---

## 1. Goal & Testable Software Deliverable

Deliver production operations, release safety controls, full Windows desktop/server parity, chat-ops channels, and the `operator`-capped MCP server. At the end of Phase 6, operators can withdraw bad releases (cancelling queued runs and triggering `role: rollback`), run wave-based staged rollouts with auto-withdraw, promote builds across `staging → production`, diagnose and repair installs with `faktri doctor`, take/restore AES-256-GCM encrypted backups with post-restore sequence epoch bumps, purge expired data securely, connect AI clients via `faktri mcp serve`, and run natively on Windows with Named Pipe user-SID DACLs and DPAPI.

---

## 2. Go Packages & Key Components

| Package | Files | Responsibilities |
| --- | --- | --- |
| `internal/withdraw` | `withdraw.go` | Emits `withdraw` handoff envelopes (`F7`), enforces origin check matching the releasing bay (`N11`), cancels queued dependent runs (`cancel_reason: handoff_withdrawn`, `Q3`), stops in-flight runs before `land`/`release`/`deploy`, and triggers verified `role: rollback` stages (`N13`). |
| `internal/rollout` | `engine.go`, `waves.go` | Staged rollout waves (`G7`), advancing on green receipts, manual `continue`/`pause`/`withdraw`, and auto-withdraw past configured failure threshold. |
| `internal/env` | `promote.go` | Ordered environment progression (`staging → production`, `F12`), per-environment secrets & approval gates (`--env <bay>/<env>` RBAC), refusing skipping required upstream env. |
| `internal/monorepo` | `scan.go`, `paths.go` | `faktri register --scan` auto-discovery of nested `faktri.yml` bays and path-filter trigger scoping (`F11`). |
| `internal/reminder` | `scheduler.go`, `digest.go` | Approval reminders, escalation timers, and scheduled daily digest delivery (`F14`). |
| `internal/doctor` | `checks.go`, `fix.go` | Checks SQLite integrity, audit chain (S17), key expiry (S6), orphaned worktrees, sandbox readiness, harness CLIs, file ACLs / SID DACLs, clock skew, and stuck queues (`F15`). |
| `internal/backup` | `archive.go`, `crypto.go`, `restore.go` | Admin-only mandatory AES-256-GCM encrypted backup archives (Argon2id key derivation, `N20`). `restore --dry-run` prints role/baseline rollback diff; restore requires `--confirm-state-rollback`, writes audit event, and increments `factory_config.epoch` (`R16`). |
| `internal/purge` | `purge.go` | Retention policy execution and `faktri data purge --scope logs|chat|artifacts|worktrees` using SQLite `PRAGMA secure_delete = ON` + `VACUUM` (`S12`). |
| `internal/mcp` | `server.go`, `tools.go`, `resources.go` | Authenticated `faktri mcp serve [--stdio|--http <addr>]` exposing read/write daemon tools **hard-capped at `operator`**; `approve_gate`/`reject_gate` tools do not exist (`F18`, `N2`); HTTP port `7422` blocked inside all sandboxes. |
| `internal/telemetry` | `otlp.go` | OpenTelemetry OTLP/HTTP+JSON exporter emitting one trace per cascade keyed from `root_run_id` (`G10`). |
| `internal/harness` | `custom/jsonrpc.go`, `openhands/adapter.go` | `custom` stdio JSON-RPC plugin host verifying `plugin_sha256` before spawn (`S14`, `B8`) and `openhands` adapter (`B8`). |
| `internal/channel` | `webhookin/`, `slack/`, `discord/`, `telegram/` | Signed inbound git/generic webhooks (`B10`) and Slack/Discord/Telegram inbound trigger + outbound notification adapters (`B10`, `B11`). |
| `internal/tracker` | `jira/`, `linear/` | Jira and Linear issue webhook intake + PR/receipt write-back (`G11`). |
| `internal/platform` | `unix.go`, `windows.go`, `dpapi_windows.go`, `dpapi_other.go` | Windows user-SID Named Pipe DACL (`go-winio`), Windows DPAPI keystore wrapper, AppContainer/sandbox capability probing, cross-platform ACL verification (`F17`). |

### SQLite Migration (`0007_ops_rollout_env.sql`)

- `environments_state`, `rollouts`, `rollout_waves`
- `reminder_schedules`, `backup_history`, `retention_policies`

### CLI Commands & API Endpoints Added

- `faktri withdraw <bay-id> <handoff-id> [--reason <text>]`
- `faktri rollout <bay> [status | continue | pause | withdraw] [--release <tag>]`
- `faktri promote <bay-id> <run-id|commit> --to <env>`
- `faktri register --scan <repo-dir>`
- `faktri doctor [--fix]`
- `faktri backup create [--out <path>] | restore <file> [--dry-run] [--confirm-state-rollback]`
- `faktri data purge [--bay <id>] [--before <date>] [--scope logs|chat|artifacts|worktrees]`
- `faktri mcp serve [--stdio | --http <addr>] [--bay <id>]`
- REST: `POST /api/v1/bays/{id}/withdraw`, `GET/POST /api/v1/bays/{id}/rollout`, `POST /api/v1/bays/{id}/promote`, `GET /api/v1/doctor`, `GET/POST /api/v1/backups`, `POST /api/v1/data/purge`.

---

## 3. Implementation Tasks

1. Add migration `0007_ops_rollout_env.sql`.
2. Implement `internal/withdraw` (with `N11` origin validation, `Q3` queued run cancellation, and `N13` rollback execution).
3. Implement `internal/rollout` (wave progression + failure-threshold auto-withdraw) and `internal/env` (ordered promotion + env-scoped RBAC).
4. Implement `internal/monorepo`, `internal/reminder`, `internal/doctor`, and `internal/purge`.
5. Implement `internal/backup` with mandatory Argon2id + AES-256-GCM encryption, rollback diff preview, audited restore, and automatic `epoch` bump (`N20`, `R16`).
6. Implement `internal/mcp` with hard `operator` ceiling and zero approval tools (`N2`).
7. Implement `internal/telemetry` (OTLP exporter), `internal/harness/custom` (`plugin_sha256` verification), `internal/harness/openhands`, `webhookin`, Slack/Discord/Telegram adapters, and Jira/Linear adapters (with mock HTTP servers for tests).
8. Finalize `internal/platform` Windows DPAPI, Named Pipe user-SID DACL, and path/ACL doctor checks (`F17`).
9. Write unit tests + `tests/acceptance/phase06_test.go` (including native Windows tests in `phase06_windows_test.go`).

---

## 4. Detailed Acceptance Criteria

### Functional & CLI

- [ ] **AC-6.1 (Withdraw, F7, N11, Q3):** `faktri withdraw` emits a `withdraw` envelope, cancels any queued dependent run with `cancel_reason: handoff_withdrawn`, halts in-flight runs before `land`/`release`/`deploy`, and runs `role: rollback` when configured.
- [ ] **AC-6.2 (Staged Rollout, G7):** Wave 1 delivers to the first dependent; a green receipt advances to Wave 2; exceeding the failure threshold auto-emits `withdraw`.
- [ ] **AC-6.3 (Environments, F12):** `faktri promote <bay> <run> --to production` refuses to run unless `staging` passed first and requires an `approver` scoped to `<bay>/production`.
- [ ] **AC-6.4 (Monorepo, F11):** `faktri register --scan` discovers multiple nested `faktri.yml` bays; path-filtered triggers ignore commits outside declared `paths`.
- [ ] **AC-6.5 (Doctor & Purge, F15, S12):** `faktri doctor` reports healthy status and `--fix` cleans orphaned worktrees; `faktri data purge --scope logs --before <d>` removes expired logs with `secure_delete` + `VACUUM`.
- [ ] **AC-6.6 (Encrypted Backup & Restore, N20, R16):** `faktri backup create` outputs an AES-256-GCM encrypted file (unreadable by SQLite directly); `restore --dry-run` shows role/baseline diff; restore refuses without `--confirm-state-rollback`, writes an audit event, and increments `factory_config.epoch`.
- [ ] **AC-6.7 (Reminders, Channels & Trackers, F14, B10, B11, G11):** Overdue approvals emit reminder/escalation payloads and daily digest; signed inbound webhooks, Slack/Discord/Telegram, and Jira/Linear adapters pass mock-server round-trip tests.
- [ ] **AC-6.8 (OTLP Export, G10):** Enabling OTLP exports a valid trace linking trigger, run, handoff, and receipt spans under one `root_run_id`.

### Security & Governance (Negative Tests)

- [ ] **AC-6.9 (Withdraw Origin, N11):** A `withdraw` envelope claiming to supersede a handoff emitted by a different bay is rejected.
- [ ] **AC-6.10 (MCP Ceiling, F18, N2):** `faktri mcp serve` refuses to expose `approve_gate`/`reject_gate`, caps caller permissions at `operator` even if an `admin` token is passed, and returns HTTP `403`/error on approval attempts.
- [ ] **AC-6.11 (Backup Auth, N20):** Non-admin principals calling `faktri backup create` or `restore` exit `4`; wrong passphrase fails decryption cleanly without touching the live DB.
- [ ] **AC-6.12 (Plugin Pinning, S14):** A `custom` stdio plugin whose binary SHA-256 does not match `plugin_sha256` fails before `exec.Command` spawns it.

### Cross-Platform & Build

- [ ] **AC-6.13 (Windows Parity, F17):** On `windows-latest` CI, `dist/faktri-windows-amd64.exe` passes native tests for Named Pipe user-SID DACL, DPAPI keystore round-trip, `faktri doctor`, and `faktri backup create/restore`.

---

## 5. Automated Verification Commands & Tagging Checklist

```bash
go vet ./...
go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

git tag -a v1.1.0 -m "Phase 6: Operations, withdraw, rollout, environments, Windows parity, MCP, channels"
git push origin main --tags
```
