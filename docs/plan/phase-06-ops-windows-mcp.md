# Phase 6 — Operations, Withdraw, Environments, Windows Parity & MCP Server

| Field | Value |
| --- | --- |
| **Phase** | 6 of 8 |
| **Release Tag** | `v1.1.0` |
| **Spec Milestone** | M3 Part A |
| **Profile** | `federated` (base ops plugins extending `local-daemon`) |
| **Tier** | `later` |
| **Prerequisite** | [Phase 5 — `v1.0.0`](phase-05-managers-acp-v1core.md) |
| **Spec References** | [03 — Handoffs](../spec/03-typed-handoff-protocol.md) (§9, §16, §19) · [04 — Harnesses & Channels](../spec/04-harnesses-and-channels.md) (§7, §9, §10) · [10 — Operations, Platform & MCP](../spec/10-operations-platform-and-mcp.md) |
| **Spec IDs Covered** | `B8`, `B10`, `B11` (Slack/Discord/Telegram), `S12` (purge + backup), `S14` (`plugin_sha256`), `F7`, `F11`, `F12`, `F14`, `F15`, `F17`, `F18`, `G7`, `G10` (OTLP), `G11` (Jira/Linear), `N2`, `N11`, `N13` (rollback), `N20`, `R16` (epoch bump) |

---

## 1. Goal & Testable Software Deliverable

Add production operations, release safety, Windows parity, chat-ops channels, Jira/Linear trackers, OTLP telemetry, `custom`/`openhands` harnesses, and the `Sealed` `operator`-capped MCP server — each mounted as independent Cordis plugins. `faktri doctor` dispatches the `doctor/check` event in **`parallel`**, so every loaded plugin can contribute its own health check automatically.

---

## 2. Capability Seams & Event Contracts Introduced

| Seam Package | Service Key | Interface Summary | Events (`@mode`) |
| --- | --- | --- | --- |
| `internal/seams/withdraw` | `withdraw.service` | `Withdraw(bay, handoffID, reason)` | — |
| `internal/seams/rollout` | `rollout.engine` | `Start`, `Continue`, `Pause`, `Withdraw`, `Status` | — |
| `internal/seams/env` | `env.promoter` | `Promote(bay, runOrCommit, env)` | — |
| `internal/seams/doctor` | `doctor.checks` | `Run(fix bool) []Finding` | `doctor/check` (`parallel`) |
| `internal/seams/backup` | `backup.archive` | `Create(out, pass)`, `Restore(file, pass, opts)` | — |
| `internal/seams/mcp` | `mcp.server` | `ServeStdio()`, `ServeHTTP(addr)` | — |
| `internal/seams/platform` | `platform.os` | `IPCListener`, `ProtectDir`, `Keystore`, `SandboxCaps` | — |

---

## 3. Plugins Introduced (mounted into `federated`)

| Plugin Package | `Inject` (Required) | Provides / Hooks | Sealed | Reversible Effect |
| --- | --- | --- | :---: | --- |
| `plugins/withdraw/core` | `handoff.bus`, `engine.scheduler`, `store.db` | `withdraw.service` (`N11` origin check, `Q3` cancel, `N13` rollback) | No | Unregisters service |
| `plugins/rollout/staged` | `handoff.bus`, `receipt.ledger`, `withdraw.service` | `rollout.engine` (waves + auto-withdraw, `G7`) | No | Stops wave timers |
| `plugins/env/promote` | `store.db`, `auth.rbac`, `engine.scheduler` | `env.promoter` (`staging → production`, `F12`) | No | Unregisters service |
| `plugins/monorepo/scanner` | `manifest.loader`, `manifest.validator` | `faktri register --scan` & path filter hook (`F11`) | No | Unregisters hook |
| `plugins/reminder/digest` | `approval.service`, `channel.registry` | Reminders, escalations, daily digest (`F14`) | No | Stops cron timers |
| `plugins/doctor/core` | `store.db`, `audit.log`, `platform.os` | `doctor.checks`; fans out `doctor/check` (`parallel`, `F15`) | No | Unregisters service |
| `plugins/backup/aesgcm` | `store.db`, `auth.rbac`, `audit.log` | `backup.archive` (Argon2id + AES-256-GCM, rollback diff, `epoch` bump, `N20`, `R16`) | No | Unregisters service |
| `plugins/purge/sqlite` | `store.db`, `audit.log` | `faktri data purge` (`secure_delete` + `VACUUM`, `S12`) | No | Unregisters service |
| `plugins/mcp/server` | `auth.rbac`, `engine.scheduler`, `ipc.server` | `mcp.server` (hard-capped at `operator`, zero approval tools, `F18`, `N2`) | **Yes** | Closes listener |
| `plugins/telemetry/otlp` | `trace.recorder` | Hooks `run/event` & `handoff/emit` → OTLP export (`G10`) | No | Flushes & closes exporter |
| `plugins/harness/{custom,openhands}` | `harness.registry`, `sandbox.runner` | `custom` stdio JSON-RPC (`plugin_sha256` before spawn, `S14`) + `openhands` (`B8`) | No | Unregisters harness |
| `plugins/channel/{webhookin,slack,discord,telegram}` | `channel.registry`, `engine.scheduler` | Signed inbound webhooks & Slack/Discord/Telegram (`B10`, `B11`) | No | Stops listeners |
| `plugins/tracker/{jira,linear}` | `tracker.registry`, `engine.scheduler` | Jira & Linear adapters (`G11`) | No | Unregisters tracker |
| `plugins/platform/{unix,windows}` | — | `platform.os` (Windows Named Pipe user-SID DACL, DPAPI, AppContainer probe, `F17`) | No | Unregisters service |
| `plugins/cli/cmd-{withdraw,rollout,promote,doctor,backup,purge,mcp}` | `cli.commands` + domain seam | Registers Phase 6 CLI commands | No | Removes subcommands |

### SQLite Migration (`0007_ops_rollout_env.sql`)

- `environments_state`, `rollouts`, `rollout_waves`, `reminder_schedules`, `backup_history`, `retention_policies`.

---

## 4. Implementation Tasks

1. Define seam packages under `internal/seams/{withdraw,rollout,env,doctor,backup,mcp,platform}`.
2. Add migration `0007_ops_rollout_env.sql`.
3. Implement `plugins/withdraw/core`, `plugins/rollout/staged`, `plugins/env/promote`, `plugins/monorepo/scanner`, `plugins/reminder/digest`, `plugins/doctor/core`, `plugins/backup/aesgcm`, and `plugins/purge/sqlite`.
4. Implement `Sealed` `plugins/mcp/server` (`operator` cap, zero approval tools).
5. Implement `plugins/telemetry/otlp`, `plugins/harness/{custom,openhands}`, `plugins/channel/{webhookin,slack,discord,telegram}`, `plugins/tracker/{jira,linear}`, and `plugins/platform/{unix,windows}`.
6. Implement Phase 6 CLI plugins and `tests/acceptance/phase06_test.go` (+ `phase06_windows_test.go`).

---

## 5. Detailed Acceptance Criteria

### Functional & CLI

- [ ] **AC-6.1 (`F7`, `N11`, `Q3`):** `withdraw` emits envelope, cancels queued runs (`handoff_withdrawn`), halts in-flight before `land`/`release`/`deploy`, and runs `role: rollback`.
- [ ] **AC-6.2 (`G7`):** Staged rollout advances Wave 1 → Wave 2 on green receipt; auto-withdraws past failure threshold.
- [ ] **AC-6.3 (`F12`):** `promote --to production` requires `staging` passed + env-scoped `approver`.
- [ ] **AC-6.4 (`F11`):** `register --scan` finds nested `faktri.yml`; path filters ignore outside edits.
- [ ] **AC-6.5 (`F15`, `S12`):** `doctor --fix` cleans orphaned worktrees; `data purge` runs `secure_delete` + `VACUUM`.
- [ ] **AC-6.6 (`N20`, `R16`):** Encrypted AES-256-GCM backup; `restore --dry-run` shows role/baseline diff; requires `--confirm-state-rollback`, audits event, bumps `epoch`.
- [ ] **AC-6.7 (`F14`, `B10`, `B11`, `G11`):** Reminders/digest, signed webhooks, Slack/Discord/Telegram, and Jira/Linear round-trip tests pass.
- [ ] **AC-6.8 (`G10`):** OTLP exports one trace per cascade keyed by `root_run_id`.

### Security & Governance (Negative Tests)

- [ ] **AC-6.9 (`N11`):** `withdraw` from a non-origin bay is rejected.
- [ ] **AC-6.10 (`F18`, `N2`):** `mcp/server` omits approval tools and caps callers at `operator`.
- [ ] **AC-6.11 (`N20`):** Non-admin backup/restore exits `4`; wrong passphrase leaves live DB untouched.
- [ ] **AC-6.12 (`S14`):** `custom` plugin with mismatched `plugin_sha256` fails before `exec.Command`.

### Cross-Platform, Build & Cordis Plugin Architecture

- [ ] **AC-6.13 (`F17`):** Native `windows-latest` CI passes Named Pipe SID DACL, DPAPI, `doctor`, and `backup create/restore`.
- [ ] **AC-6.14 (Cordis Parallel `doctor/check`):** Plugins register health checks on `doctor/check` (`parallel`); `faktri doctor` runs all checks concurrently via Cordis and includes findings from every active plugin without hardcoding plugin lists. `mcp/server` cannot be disabled/replaced to bypass `operator` cap (`Sealed`).

---

## 6. Automated Verification Commands & Tagging Checklist

```bash
go vet ./...
CGO_ENABLED=1 go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

git tag -a v1.1.0 -m "Phase 6: Cordis ops plugins, withdraw, rollout, envs, Windows parity, MCP"
git push origin main --tags
```
