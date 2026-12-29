# Phase 4 — Typed Handoffs, Multi-Bay Orchestration, Pre-Flight & Receipts

| Field | Value |
| --- | --- |
| **Phase** | 4 of 8 |
| **Release Tag** | `v0.4.0` |
| **Spec Milestone** | M2 Part A |
| **Tier** | `v1-core` |
| **Prerequisite** | [Phase 3 — `v0.3.0`](phase-03-single-bay-engine.md) |
| **Spec References** | [03 — Typed Handoff Protocol](../spec/03-typed-handoff-protocol.md) (§1–§14, §17, §19, §21) · [04 — Channels](../spec/04-harnesses-and-channels.md) (§7) · [10 — Operations](../spec/10-operations-platform-and-mcp.md) (§1) |
| **Spec IDs Covered** | `B3`, `B9` (`cron`, `git` polling), `B11` (`cli:stdout`, generic webhook), `F3`, `F4`, `F5`, `F6`, `F8` (daemon), `F9`, `F13`, `G2` (`protobuf`, `graphql`, `ts-types`), `G3` (local), `G4`, `G5`, `G8` (check run), `G10` (local trace), `G14`, `N3`, `N11` (per-event), `N12`, `N13` (skip propagation), `N14`, `Q3` (withdrawn check) |

---

## 1. Goal & Testable Software Deliverable

Enable reliable, typed multi-bay delivery on a local Factory: producer bays emit JCS-hashed, Ed25519-signed `faktri.handoff/v1` envelopes with structured `migration_brief` diffs, test dependents *before* release via zero-secret `faktri preflight`, receive `faktri.receipt/v1` rollups (`"X of Y dependents green"`), watch unmanaged external repos/registries (`deps[].external`), and support all 4 contract adapters, pause scopes, simulations, daily budgets, cascade traces, and release badges.

---

## 2. Go Packages & Key Components

| Package | Files | Responsibilities |
| --- | --- | --- |
| `internal/handoff` | `jcs.go`, `envelope.go`, `signer.go`, `scanner.go`, `consumer.go`, `ledger.go`, `replay.go` | RFC 8785 JSON Canonicalization Scheme (JCS) + SHA-256 payload digest, Ed25519 signing using OS-keystore factory key, secret scanner blocking leaky emissions (S11), producer/consumer Draft 2020-12 validation, per-event `input_schema`/`map`/`mode` (`N11`), `deps_sync: any|all` (`F3`), safe `when` expression evaluator (`F4`, `run.event` / `trigger.type`) with skipped-stage propagation (`N13`), `latest_handoffs` accepting approved non-withdrawn only (`N3`), immutable ledger & replay. |
| `internal/receipt` | `receipt.go`, `rollup.go`, `badge.go` | Builds/validates `faktri.receipt/v1` against `schemas/handoff-receipt.v1.schema.json`, computes `"X of Y dependents green"` rollups (`F6`), renders release badge (`G14`). |
| `internal/contract` | `adapter.go`, `protobuf/`, `graphql/`, `tstypes/` | Extends `openapi` (P1) with offline `protobuf`, `graphql`, and `ts-types` (`.d.ts`) parsers and breaking-change detectors (`G2`), plus structured `migration_brief` generator (`G5`). |
| `internal/preflight` | `runner.go` | Runs dependent bays' `build`/`verify` against a release candidate commit/payload with **zero secrets**, stops before `land`/`release`/`deploy`, and returns gate scorecard (`"3 of 3 dependents pass"`, `G3`, `N12`). |
| `internal/watcher` | `watcher.go`, `git_tags.go`, `github_release.go`, `registry.go` | One-sided adoption polling (`deps[].external`) for Git tags, GitHub/GitLab releases, and npm/PyPI/crates.io/Go proxy, synthesizing `tainted: true` handoff envelopes (`G4`). |
| `internal/metrics` | `store.go`, `budget.go`, `report.go` | Aggregates spend per bay/day, lead time, failure rate, first-pass vs. repair recovery, and triggers `budget.on_exceed: pause-bay` (`F13`). |
| `internal/trace` | `tree.go` | Builds local trigger-to-receipt cascade tree keyed by `root_run_id` (`G10`). |
| `internal/channel` | `cron.go`, `gitpoll.go`, `stdout.go`, `webhook_out.go`, `pause.go` | Local `cron` scheduler, `git` polling trigger (`ignore_faktri_commits`), `cli:stdout` and generic signed outbound webhook notifications, and pause-scope state machine (`factory`/`bay`/`link`, admin pause lock, `F5`, `N14`). |
| `internal/impact` | `checkrun.go` | Extends PR impact comment (P1) with GitHub check-run payload and optional pre-flight summary (`G8`). |

### SQLite Migration (`0005_handoffs_ops.sql`)

- `handoff_envelopes`, `handoff_deliveries`, `latest_handoffs`, `handoff_receipts`
- `external_watch_state` (cursor/etag/last version per `deps[].external`)
- `pause_scopes` (`scope_type`, `scope_id`, `paused_by`, `paused_by_role`, `reason`, `created_at`)
- `metrics_daily` (`bay_id`, `day`, `runs`, `failures`, `repairs`, `usd`, `tokens`, `avg_lead_ms`)

### CLI Commands & API Endpoints Added

- `faktri preflight <bay-id> [--ref <git-ref>] [--payload <file>] [--dependents <list>] [--allow-agent-build]`
- `faktri simulate-handoff <bay-id> --from <alias> --payload <file>`
- `faktri pause --factory | --bay <id> | --link <src->dst> [--cancel-running] [--reason <text>]`
- `faktri resume --factory | --bay <id> | --link <src->dst>`
- `faktri replay <handoff-id> [--bay <bay-id>]`
- `faktri metrics [bay-id] [--since 7d] [--json]`
- `faktri trace <root-run-id> [--format tree|json]`
- `faktri badge <bay> [--release <tag>] [--format text|markdown|json]`
- `faktri plan <bay-id> [--event <e>] [--payload <file>]` (daemon-aware with live pause badges)
- `faktri check-contracts` now supports `openapi`, `protobuf`, `graphql`, and `ts-types`.
- REST: `POST /api/v1/bays/{id}/plan`, `POST /api/v1/bays/{id}/preflight`, `POST /api/v1/bays/{id}/simulate-handoff`, `POST /api/v1/pause`, `POST /api/v1/resume`, `GET /api/v1/handoffs`, `GET /api/v1/handoffs/{id}/receipts`, `POST /api/v1/handoffs/{id}/replay`, `GET /api/v1/metrics`, `GET /api/v1/traces/{root_run_id}`, `GET /api/v1/bays/{id}/badge`, `GET /api/v1/graph`.

---

## 3. Implementation Tasks

1. Add migration `0005_handoffs_ops.sql` and integrate `root_run_id` propagation across runs, stages, handoffs, and receipts.
2. Implement RFC 8785 JCS canonicalizer, SHA-256 hashing, Ed25519 envelope signing, secret-scanner gate, and schema validation against embedded `handoff-envelope.v1.schema.json`.
3. Implement consumer hydration: per-event schema/map/mode (`N11`), `deps_sync: any|all` barrier (`F3`), safe `when` evaluator (`F4`) with downstream skipped-stage propagation (`N13`), and `.faktri/run-context/migration-brief.json` delivery (`G5`).
4. Update Phase 3 queue start-time re-check (`Q3`) to check `handoff_envelopes.status == withdrawn` and cancel queued dependent runs with `cancel_reason: handoff_withdrawn`.
5. Implement `internal/receipt`, rollup computation, and `faktri badge`.
6. Implement `protobuf`, `graphql`, and `ts-types` contract adapters + structured `migration_brief` diff builder.
7. Implement `internal/preflight` (zero-secret, dependent build/verify) and `faktri simulate-handoff` (hard stop before `land`/`release`/`deploy`/`rollback`, `N12`).
8. Implement `internal/watcher` with mockable HTTP/Git transports for tests.
9. Implement `pause`/`resume` scopes with admin lock (`N14`), `cron`/`git` polling triggers, `cli:stdout`/generic webhook notifications, daily budget enforcement (`F13`), and `internal/trace`.
10. Write unit tests + `tests/acceptance/phase04_test.go` validating sample JSONs (`examples/handoff-sample.json`, `examples/receipt-sample.json`) and end-to-end two-bay delivery.

---

## 4. Detailed Acceptance Criteria

### Functional & CLI

- [ ] **AC-4.1 (Signed Handoff & Receipt):** A provider release emits a `faktri.handoff/v1` envelope passing `schemas/handoff-envelope.v1.schema.json` with valid JCS SHA-256 digest and Ed25519 signature; the dependent bay hydrates `.faktri/run-context/inputs.json`, runs, and returns a `faktri.receipt/v1` passing `schemas/handoff-receipt.v1.schema.json`.
- [ ] **AC-4.2 (Pre-Flight & Badge, G3, G14):** `faktri preflight` runs dependents with zero secrets and prints `"1 of 1 dependents pass"`; after release receipt arrives, `faktri badge <bay>` prints `<version> · 1 of 1 dependents green`.
- [ ] **AC-4.3 (Migration Brief, G5):** Breaking a provider contract attaches `migration_brief` (what changed, before/after examples, schema diff) to the envelope and writes it to read-only `.faktri/run-context/migration-brief.json` for the consumer.
- [ ] **AC-4.4 (`deps_sync` & `when`, F3, F4, N13):** With `deps_sync: all`, a dependent waits until both upstreams deliver before running; a `when` rule evaluating `false` skips the stage and propagates skipped status cleanly to downstream stages that `needs:` it.
- [ ] **AC-4.5 (Pause Scopes, F5, N14):** `faktri pause --link a->b` queues incoming handoffs as `paused_queued` (other links keep running); `faktri resume --link a->b` drains them in FIFO order.
- [ ] **AC-4.6 (All 4 Contract Adapters, G2):** `check-contracts` detects both compatible additive changes (exit `0`) and breaking changes (exit `3`) for `openapi`, `protobuf`, `graphql`, and `ts-types`.
- [ ] **AC-4.7 (One-Sided Adoption, G4):** A bay declaring `deps[].external` watching a local/mock Git tag or npm/PyPI/crates/Go registry feed synthesizes a typed, `tainted: true` handoff envelope when a new version appears.
- [ ] **AC-4.8 (Metrics & Trace, F13, G10):** Exceeding `budget.max_daily_usd` pauses the bay automatically; `faktri trace <root-run-id>` prints the full trigger → run → handoff → dependent run → receipt tree.
- [ ] **AC-4.9 (Triggers & Replay, B9, B11):** `cron` and `git` polling triggers fire runs respecting `ignore_faktri_commits`; `faktri replay <handoff-id>` re-dispatches the immutable stored envelope without re-running the producer.

### Security & Governance (Negative Tests)

- [ ] **AC-4.10 (Secret Scanner, S11):** A release output payload containing a synthetic API key or secret value is blocked before envelope creation and never written to `handoff_envelopes`.
- [ ] **AC-4.11 (Admin Pause Lock, N14):** When an `admin` pauses a factory/bay/link, an `operator` calling `faktri resume` is denied with exit `4`.
- [ ] **AC-4.12 (Simulation Safety, N12):** `faktri simulate-handoff` executes `build`/`verify` with zero secrets and stops before `land`, `release`, `deploy`, and `rollback` stages even when the manifest defines them.
- [ ] **AC-4.13 (N3):** An unapproved `mode: approve` handoff never overwrites `latest_handoffs` until human approval completes.
- [ ] **AC-4.14 (Q3):** Marking a handoff `withdrawn` before a queued dependent run starts cancels that run with `cancel_reason: handoff_withdrawn`.

### Cross-Platform & Build

- [ ] **AC-4.15:** `go test -race ./...` and `go test -tags=acceptance ./tests/acceptance/...` pass on Linux and native `windows-latest` smoke tests pass for `dist/faktri-windows-amd64.exe`.

---

## 5. Automated Verification Commands & Tagging Checklist

```bash
go vet ./...
go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

git tag -a v0.4.0 -m "Phase 4: Typed handoffs, multi-bay orchestration, pre-flight, adapters, receipts"
git push origin main --tags
```
