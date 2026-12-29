# Phase 3 — Single-Bay Engine, Universal Sandbox, Assembly Lines & Landing

| Field | Value |
| --- | --- |
| **Phase** | 3 of 8 |
| **Release Tag** | `v0.3.0` |
| **Spec Milestone** | **M1 Exit Milestone** |
| **Tier** | `v1-core` |
| **Prerequisite** | [Phase 2 — `v0.2.0`](phase-02-daemon-auth-audit.md) |
| **Spec References** | [01 — Domain Model](../spec/01-overview-and-domain-model.md) · [04 — Harnesses & Channels](../spec/04-harnesses-and-channels.md) (§1–§6, §8) · [09 — Security](../spec/09-security-and-governance.md) (S2–S4, S10, S16, §1.8) |
| **Spec IDs Covered** | `B2`, `B7`, `B9` (`cli`), `S2` (runtime), `S3`, `S4` (runtime), `S10`, `S16`, `S19` (basic stage budget & `max_queue_depth`), `F1`, `F2`, `F10`, `F21`, `N1`, `N4`, `N5`, `N21` (`git-land`), `R1` (`run_review`), `R2` (runtime), `R10`, `R11`, `R13` (check), `Q1`, `Q2`, `Q3` (role/expiry), `Q4` (formula) |

---

## 1. Goal & Testable Software Deliverable

Deliver the complete **M1 Exit Milestone**: a single-bay runner that executes flows end-to-end inside isolated `git-worktree` Assembly Lines and universal sandboxes, enforces two-tier protected files, runs bounded `verify → build` repair loops, bundles approvals into a single combined `run_review`, lands verified changes via `git-land`, and manages queued vs. parallel tasks with `queue_gate`, `on_conflict`, and start-time authority re-checks.

At the end of Phase 3, a developer can point `faktri` at a real local Git repository and execute:
`build → verify (fail round 1, repair round 2, pass) → combined run_review → land PR → wait_for_merge → release`
plus submit multiple queued or parallel tasks cleanly.

---

## 2. Go Packages & Key Components

| Package | Files | Responsibilities |
| --- | --- | --- |
| `internal/worktree` | `manager.go`, `mutex.go`, `stack.go`, `rebase.go` | Creates/cleans `git-worktree` slots (`line-1..line-N`), enforces per-repo Git mutex, implements `queue_gate: stack` branching & base-lost detection (`Q1`), implements `on_conflict: rebase` with conflict-file reporting (`Q2`). |
| `internal/sandbox` | `sandbox.go`, `container.go`, `ossandbox.go`, `egress.go`, `context.go` | Universal sandbox for **all** workspace-executing stages (`N1`). Container mode uses digest-pinned `sandbox.image` (`R2`), per-role egress via `network_by_role` (`R2`), hard-blocks loopback daemon port `7421` and MCP port `7422`, mounts read-only `.faktri/run-context/inputs.json` (S2) and feedback files, and strips secrets from agent stages (S10). |
| `internal/harness` | `registry.go`, `shell.go`, `docker.go`, `gitland.go`, `humangate.go`, `claudecode.go`, `codex.go` | Unified `Harness` interface (`Prepare`, `Run`, `Cancel`). `git-land` creates deterministic branch, signed commit with provenance trailers, PR creation via OS-keystore landing credential (`N21`), `wait_for_merge` with `merge_timeout` (`R11`), human-approval merge verification (`R10`), and `ignore_faktri_commits` (`N4`). `claude-code` and `codex` adapters wrap CLI execution with structured budget/token tracking and mockable driver interface for tests. |
| `internal/approval` | `service.go`, `digest.go`, `combined.go` | Single combined `run_review` bundling `protected_paths` diff + PR/merge + `release`/`deploy` secrets (`R1`). Computes frozen `bound_digest` (SHA-256 of commit tree, inputs, diffs, secret names), enforces `expires_at`, returns HTTP `409 Conflict` on mismatch/stale digest (`S16`), enforces `solo` (`self_approved: true`) vs `team` (no self-approval including mapped git author, `N7`, `R13`). |
| `internal/engine` | `scheduler.go`, `queue.go`, `runner.go`, `repair.go`, `artifacts.go`, `protected.go`, `budget.go`, `logs.go` | FIFO bay task queue (`default_mode: queue`), parallel Assembly Line limit `min(max_lines, ceiling)` + global cap (`Q4`), `queue_gate` (`wait-merge` \| `stack`, `max_stack_depth`, `Q1`), `on_conflict` (`rebase` \| `requeue` \| `fail`, `max_conflict_retries`, `Q2`), start-time authority re-check (`principal_unauthorized`, `approval_expired`, `Q3`), `verify` overlaid from `trusted_branch`, two-tier `immutable_paths` vs `protected_paths` (`N5`), bounded repair loop writing `repair-feedback.json` (`F2`), `produces`/`consumes` artifact store (`F10`), per-stage timeout & USD/token budget caps (exit code `5`), redacted streaming logs. |

### SQLite Migration (`0004_runs_queue.sql`)

- `runs` (including `line_id`, `execution_mode`, `queue_reason`, `base_commit`, `stack_parent_run_id`, `retry_reason`, `conflict_retries`, `cancel_reason`, `authz_snapshot`, `tree_sha256`, `bound_digest`, `cost_usd`, `tokens_used`)
- `run_stages` (`stage_id`, `round`, `status`, `exit_code`, `log_path`, `started_at`, `ended_at`)
- `artifacts` (`run_id`, `stage_id`, `name`, `sha256`, `size_bytes`, `path`)
- `approvals` (`id`, `run_id`, `kind`, `bound_digest`, `expires_at`, `decision`, `decided_by`, `self_approved`, `note`)

### CLI Commands & API Endpoints Added

- `faktri run <bay-id> [--input <json|@file>] [--ref <git-ref>] [--mode queue|parallel | --parallel] [--stack | --wait-merge] [--dry-run] [--wait]`
- `faktri release <bay-id> [--ref <git-ref>] [--input <json|@file>] [--mode queue|parallel | --parallel] [--wait]`
- `faktri deploy <bay-id> [--ref <git-ref>] [--input <json|@file>] [--mode queue|parallel | --parallel] [--wait]`
- `faktri queue <bay-id> [list | cancel <run-id>]`
- `faktri status [bay-id] [--lines] [--queue] [--approvals]`
- `faktri logs <run-id> [--stage <id>] [--round <n>] [--follow]`
- `faktri approve <approval-id> [--expected-digest <sha>] [--note <text>]`
- `faktri reject <approval-id> [--reason <text>]`
- Exit code `5` on stage timeout or budget exceeded.
- REST/WS: `GET/POST /api/v1/bays/{id}/runs`, `GET /api/v1/bays/{id}/queue`, `DELETE /api/v1/bays/{id}/queue/{run_id}`, `GET /api/v1/runs/{id}`, `POST /api/v1/runs/{id}/cancel`, `GET /api/v1/approvals`, `POST /api/v1/approvals/{id}/decision`, `GET /api/v1/events` (WS).

---

## 3. Implementation Tasks

1. Add migration `0004_runs_queue.sql` and store methods for runs, stages, artifacts, and approvals.
2. Implement `internal/worktree` with per-repo mutex, slot pooling, `stack` branching, and `rebase` conflict detection.
3. Implement `internal/sandbox` (container driver via Docker CLI/API + `os-sandbox` fallback for tests/host mode) with read-only `.faktri/run-context/`, `network_by_role`, loopback `7421`/`7422` firewall/drop rules, and secret stripping.
4. Implement `internal/harness` for `shell`, `docker`, `human-gate`, `git-land` (with mockable Git host API for deterministic PR/merge tests), `claude-code`, and `codex`.
5. Implement `internal/approval` with frozen `bound_digest`, expiry checks, `409 Conflict` handling, `solo`/`team` enforcement, and git-author self-approval check (`R13`).
6. Implement `internal/engine`:
   - Line allocation formula `min(bay.assembly_lines.max_lines, ceiling)` + global cap (`Q4`).
   - Serial `queue_gate` (`wait-merge` setting `awaiting_merge:<run_id>`, `stack` branching up to `max_stack_depth`, base-lost requeue, CLI `--stack`/`--wait-merge` overrides, `Q1`).
   - Parallel `on_conflict` (`rebase` + full re-verify + recomputed `bound_digest`, fallback to requeue with `conflict-feedback.json` up to `max_conflict_retries`, `base_conflict` terminal state, `Q2`).
   - Start-time authority re-check when a queued run dequeues (`Q3`).
   - Two-tier `immutable_paths` (hard fail) vs `protected_paths` (paused into combined `run_review` before `verify`, `N5`).
   - Bounded `verify → build` repair loop writing scrubbed `repair-feedback.json` (`F2`).
   - `produces`/`consumes` artifact SHA-256 verification and passing (`F10`).
7. Wire CLI commands, streaming WebSocket log viewer (`faktri logs --follow`), and `tests/acceptance/phase03_test.go`.

---

## 4. Detailed Acceptance Criteria

### Functional & CLI (M1 Exit Test)

- [ ] **AC-3.1 (M1 Exit End-to-End):** A single-bay Git repository under `--profile solo` runs `build → verify (fails round 1, repair loop writes repair-feedback.json, build fixes round 2, verify passes) → combined run_review (single approval) → land PR → release` end-to-end with `faktri audit verify` exiting `0`.
- [ ] **AC-3.2 (Artifacts, F10):** A `build` stage declaring `produces: [dist-bundle]` passes the verified SHA-256 artifact to a downstream stage declaring `consumes: [dist-bundle]`; tampering the artifact fails the consuming stage.
- [ ] **AC-3.3 (Queue & Parallel Lines, F21, Q4):** Submitting 3 tasks in default `queue` mode runs them one-by-one; submitting 2 tasks with `--parallel` on a bay with `max_lines: 2` (ceiling `>= 2`) spawns isolated `line-1` and `line-2` `git-worktree` slots visible in `faktri status --lines` and `faktri queue <bay> list`. A 3rd `--parallel` task waits in FIFO queue.
- [ ] **AC-3.4 (`queue_gate`, Q1):** With `queue_gate: wait-merge`, a 2nd queued task waits (`awaiting_merge:<run_id>`) until the 1st PR merges; with `queue_gate: stack` (`max_stack_depth: 2`), the 2nd task branches from the open PR branch, a 3rd waits at depth limit, and `--wait-merge`/`--stack` CLI flags override the bay default.
- [ ] **AC-3.5 (`on_conflict`, Q2):** When two parallel lines touch the same repo and line-1 merges first: clean rebase re-runs `verify` and recomputes `bound_digest`; conflicting rebase requeues with `.faktri/run-context/conflict-feedback.json` up to `max_conflict_retries`, then fails with `base_conflict`.
- [ ] **AC-3.6 (`git-land`, F1, N4, R10, R11):** `git-land` commits with provenance trailers, ignores its own bot commits (`ignore_faktri_commits`), verifies merge approval came from a mapped human (never bot/auto-merge), and times out cleanly after `merge_timeout`.
- [ ] **AC-3.7 (Budget & Timeout):** Exceeding `stage.timeout` or `stage.budget.max_usd` terminates the sandboxed process and exits `5`.

### Security & Governance (Negative Tests)

- [ ] **AC-3.8 (Q3):** Revoking a user's `operator` role or letting an approval expire while a run sits in the FIFO queue cancels the run right when dequeued with `cancel_reason: principal_unauthorized` or `approval_expired`.
- [ ] **AC-3.9 (R1, N7, R13):** Under `--profile team`, the principal who started a run (or whose mapped Git author pushed the triggering commit) is denied `faktri approve` with exit `4`.
- [ ] **AC-3.10 (S16):** Calling `faktri approve <id> --expected-digest <wrong>` (or approving after a repair round changed `tree_sha256` / after `expires_at`) returns HTTP `409 Conflict` / exit `4`.
- [ ] **AC-3.11 (N5, S4):** A `build` stage editing an `immutable_paths` file fails immediately without running `verify`; editing a `protected_paths` file pauses **before** `verify` inside the combined `run_review`.
- [ ] **AC-3.12 (S3, S10, N1, R2):** Inside a `build` stage sandbox, stage `secrets` env vars are absent, `deploy`-only `allowed_hosts` are unreachable, and connections to `127.0.0.1:7421` and `127.0.0.1:7422` are refused/blocked.

### Cross-Platform & Build

- [ ] **AC-3.13:** `go test -race ./...` and `go test -tags=acceptance ./tests/acceptance/...` pass.
- [ ] **AC-3.14:** Static `dist/faktri-windows-amd64.exe` passes native Windows CI build and smoke tests (`version`, `validate`, `queue`/worktree unit tests).

---

## 5. Automated Verification Commands & Tagging Checklist

```bash
go vet ./...
go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

git tag -a v0.3.0 -m "Phase 3 (M1 Exit): Single-bay engine, sandbox, assembly lines, repair loop, landing"
git push origin main --tags
```
