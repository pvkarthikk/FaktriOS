# Phase 4 — Typed Handoffs, Multi-Bay Orchestration, Pre-Flight & Receipts

| Field | Value |
| --- | --- |
| **Phase** | 4 of 8 |
| **Release Tag** | `v0.4.0` |
| **Spec Milestone** | M2 Part A |
| **Profile** | `local-daemon` |
| **Tier** | `v1-core` |
| **Prerequisite** | [Phase 3 — `v0.3.0`](phase-03-single-bay-engine.md) |
| **Spec References** | [03 — Typed Handoff Protocol](../spec/03-typed-handoff-protocol.md) (§1–§14, §17, §19, §21) · [04 — Channels](../spec/04-harnesses-and-channels.md) (§7) · [10 — Operations](../spec/10-operations-platform-and-mcp.md) (§1) |
| **Spec IDs Covered** | `B3`, `B9` (`cron`, `git` polling), `B11` (`cli:stdout`, generic webhook), `F3`, `F4`, `F5`, `F6`, `F8` (daemon), `F9`, `F13`, `G2` (`protobuf`, `graphql`, `ts-types`), `G3` (local), `G4`, `G5`, `G8` (check run), `G10` (local trace), `G14`, `N3`, `N11` (per-event), `N12`, `N13` (skip propagation), `N14`, `Q3` (withdrawn check) |

---

## 1. Goal & Testable Software Deliverable

Extend `local-daemon` with typed multi-bay delivery, zero-secret pre-flight, result receipts, external watchers, `migration_brief` diffs, pause scopes, daily budgets, cascade traces, release badges, and **3 new contract adapter plugins (`protobuf`, `graphql`, `ts-types`) that plug directly into Phase 1's `contract.registry` with zero edits to core or CLI commands**.

---

## 2. Capability Seams & Event Contracts Introduced

| Seam Package | Service Key | Interface Summary | Events (`@mode`) |
| --- | --- | --- | --- |
| `internal/seams/handoff` | `handoff.bus` | `Emit`, `Ingest`, `Replay`, `Ledger`, `Latest` | `handoff/emit` (`waterfall`), `handoff/ingest` (`waterfall`) |
| `internal/seams/receipt` | `receipt.ledger` | `Record`, `Rollup(handoffID)`, `Badge(bay, release)` | — |
| `internal/seams/preflight` | `preflight.runner` | `Run(bay, ref, payload, dependents)` | — |
| `internal/seams/watcher` | `watcher.registry` | `Register(source, w) Disposer`, `PollOnce()` | — |
| `internal/seams/metrics` | `metrics.collector` | `Record`, `Summary(bay, since)`, `CheckBudget` | — |
| `internal/seams/trace` | `trace.recorder` | `Tree(rootRunID)` | — |
| `internal/seams/channel` | `channel.registry` | `RegisterTrigger`, `RegisterNotifier`, `Notify` | — |
| `internal/seams/pause` | `pause.controller` | `Pause(scope, actor)`, `Resume(scope, actor)`, `IsPaused` | — |

---

## 3. Plugins Introduced (mounted into `local-daemon`)

| Plugin Package | `Inject` (Required) | Provides / Hooks | Sealed | Reversible Effect |
| --- | --- | --- | :---: | --- |
| `plugins/contract/{protobuf,graphql,tstypes}` | `contract.registry` | Registers `protobuf`, `graphql`, and `ts-types` adapters (`G2`) | No | Unregisters adapter |
| `plugins/handoff/local` | `store.db`, `schema.registry`, `keystore.store`, `redact.scrubber`, `engine.scheduler`, `pause.controller` | `handoff.bus` (RFC 8785 JCS, Ed25519 sign, secret scan, `F3`/`F4`/`G5`/`N3`/`N11`/`N13`/`Q3`) | No | Stops dispatchers |
| `plugins/receipt/rollup` | `store.db`, `handoff.bus` | `receipt.ledger` (`faktri.receipt/v1`, `"X of Y green"`, `G14`) | No | Unregisters service |
| `plugins/preflight/local` | `engine.scheduler`, `graph.service` | `preflight.runner` (zero-secret pre-flight, `G3`, `N12`) | No | Unregisters service |
| `plugins/watcher/{git,github,registry}` | `watcher.registry`, `handoff.bus` | One-sided adoption pollers emitting `tainted: true` envelopes (`G4`) | No | Stops poll tickers |
| `plugins/metrics/sqlite` | `store.db`, `pause.controller` | `metrics.collector`; hooks `run/event` (`F13` budgets) | No | Removes listener |
| `plugins/trace/local` | `store.db` | `trace.recorder` (cascade tree from `root_run_id`, `G10`) | No | Unregisters service |
| `plugins/channel/{cron,gitpoll,stdout,webhook}` | `channel.registry`, `engine.scheduler` | `cron`, `git` polling (`B9`), `cli:stdout`, generic webhook (`B11`) | No | Stops schedulers |
| `plugins/pause/scopes` | `store.db`, `auth.rbac`, `audit.log` | `pause.controller` (`factory`/`bay`/`link`, admin pause lock `N14`) | **Yes** | Unregisters service |
| `plugins/cli/cmd-{preflight,simulate,pause,replay,metrics,trace,badge}` | `cli.commands` + domain seam | Registers Phase 4 CLI commands | No | Removes subcommands |

### SQLite Migration (`0005_handoffs_ops.sql`)

- `handoff_envelopes`, `handoff_deliveries`, `latest_handoffs`, `handoff_receipts`, `external_watch_state`, `pause_scopes`, `metrics_daily`.

---

## 4. Implementation Tasks

1. Define seam packages under `internal/seams/{handoff,receipt,preflight,watcher,metrics,trace,channel,pause}`.
2. Add migration `0005_handoffs_ops.sql` and wire `root_run_id` across run/handoff/receipt events.
3. Implement `plugins/contract/{protobuf,graphql,tstypes}` plugging into existing `contract.registry`.
4. Implement `plugins/handoff/local` (JCS, Ed25519, secret scan, `deps_sync`, `when` + `N13`, `migration_brief`, `Q3` withdrawn check hooking `run/pre-stage`).
5. Implement `plugins/receipt/rollup`, `plugins/preflight/local`, `plugins/watcher/*`, `plugins/metrics/sqlite`, `plugins/trace/local`, `plugins/channel/*`, `plugins/pause/scopes` (Sealed).
6. Implement Phase 4 CLI plugins and `tests/acceptance/phase04_test.go`.

---

## 5. Detailed Acceptance Criteria

### Functional & CLI

- [ ] **AC-4.1:** Provider emits JCS-hashed, Ed25519-signed `faktri.handoff/v1` passing schema; dependent returns valid `faktri.receipt/v1`.
- [ ] **AC-4.2 (`G3`, `G14`):** `faktri preflight` reports `"1 of 1 dependents pass"`; `faktri badge` prints `<version> · 1 of 1 dependents green`.
- [ ] **AC-4.3 (`G5`):** Breaking contract attaches `migration_brief` delivered to `.faktri/run-context/migration-brief.json`.
- [ ] **AC-4.4 (`F3`, `F4`, `N13`):** `deps_sync: all` waits for all upstreams; false `when` propagates skipped state downstream.
- [ ] **AC-4.5 (`F5`, `N14`):** `pause --link` queues as `paused_queued`; `resume` drains FIFO.
- [ ] **AC-4.6 (`G2`):** All 4 adapters (`openapi`, `protobuf`, `graphql`, `ts-types`) pass additive (`0`) and breaking (`3`) tests.
- [ ] **AC-4.7 (`G4`):** `deps[].external` watcher synthesizes `tainted: true` handoff envelope.
- [ ] **AC-4.8 (`F13`, `G10`):** Exceeding `max_daily_usd` with `on_exceed: pause-bay` (explicitly set; the default `cancel` cancels only the Run and does NOT pause the Bay, and `notify` neither cancels nor pauses) pauses the bay; `faktri trace` prints trigger→receipt tree.
- [ ] **AC-4.9 (`B9`, `B11`):** `cron`/`git` triggers fire obeying `ignore_faktri_commits`; `faktri replay` re-dispatches immutable envelope.

### Security & Governance (Negative Tests)

- [ ] **AC-4.10 (`S11`):** Secret scanner blocks leaky release payloads before envelope creation.
- [ ] **AC-4.11 (`N14`):** Operator cannot resume an `admin` pause (exit `4`).
- [ ] **AC-4.12 (`N12`):** `simulate-handoff` runs `build`/`verify` with zero secrets and stops before `land`/`release`/`deploy`/`rollback`.
- [ ] **AC-4.13 (`N3`):** Unapproved `mode: approve` handoffs never overwrite `latest_handoffs`.
- [ ] **AC-4.14 (`Q3`):** Withdrawing a handoff before a queued run starts cancels it (`handoff_withdrawn`).

### Cross-Platform, Build & Cordis Plugin Architecture

- [ ] **AC-4.15:** Unit, `-race`, acceptance tests pass on Linux and `windows-latest` smoke tests pass for `dist/faktri-windows-amd64.exe`.
- [ ] **AC-4.16 (Cordis Zero-Edit Adapter Plug-In):** `protobuf`, `graphql`, and `ts-types` register cleanly on Phase 1's `contract.registry` with zero edits to `internal/cordis`, `plugins/contract/registry`, or `cmd_contracts`. Unloading `watcher/github` stops its polling goroutine cleanly via `Effect`.

---

## 6. Automated Verification Commands & Tagging Checklist

```bash
go vet ./...
CGO_ENABLED=1 go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

git tag -a v0.4.0 -m "Phase 4: Cordis multi-bay handoffs, receipts, pre-flight, watchers, adapters"
git push origin main --tags
```
