# Phase 3 — Single-Bay Engine, Universal Sandbox, Assembly Lines & Landing

| Field | Value |
| --- | --- |
| **Phase** | 3 of 8 |
| **Release Tag** | `v0.3.0` |
| **Spec Milestone** | **M1 Exit Milestone** |
| **Profile** | `local-daemon` |
| **Tier** | `v1-core` |
| **Prerequisite** | [Phase 2 — `v0.2.0`](phase-02-daemon-auth-audit.md) |
| **Spec References** | [01 — Domain Model](../spec/01-overview-and-domain-model.md) · [04 — Harnesses & Channels](../spec/04-harnesses-and-channels.md) (§1–§6, §8) · [09 — Security](../spec/09-security-and-governance.md) (S2–S4, S10, S16, §1.8) |
| **Spec IDs Covered** | `B2`, `B7`, `B9` (`cli`), `S2` (runtime), `S3`, `S4` (runtime), `S10`, `S16`, `S19` (basic caps), `F1`, `F2`, `F10`, `F21`, `N1`, `N4`, `N5`, `N21`, `R1` (`run_review`), `R2`, `R10`, `R11`, `R13`, `Q1`, `Q2`, `Q3` (role/expiry), `Q4` |

---

## 1. Goal & Testable Software Deliverable

Deliver the **M1 Exit Milestone** using swappable Cordis seams for worktrees, sandboxes, harnesses, approvals, and scheduling. Following DeepSeek Harness's execution-world seam design, **swapping `sandbox.runner` moves every harness together with zero forks**. At the end of Phase 3, a real single-bay Git repo runs `build → verify (repair) → combined run_review → land → release`, plus queued and parallel `git-worktree` Assembly Lines with `queue_gate`, `on_conflict`, and start-time authority re-checks.

---

## 2. Capability Seams & Event Contracts Introduced

| Seam Package | Service Key | Interface Summary | Events (`@mode`) |
| --- | --- | --- | --- |
| `internal/seams/worktree` | `worktree.pool` | `Acquire(bay, run, base)`, `Release`, `StackBranch`, `Rebase` | — |
| `internal/seams/sandbox` | `sandbox.runner` | `Prepare(spec)`, `Exec(ctx, argv, env)`, `Cleanup()` | — |
| `internal/seams/harness` | `harness.registry` | `Register(adapter) Disposer`, `Get(type)`, `Types()` | — |
| `internal/seams/approval` | `approval.service` | `CreateCombined`, `Decide(id, digest, actor)`, `VerifyBound` | — |
| `internal/seams/engine` | `engine.scheduler` | `Enqueue`, `Cancel`, `QueueStatus`, `RunDetail`, `Logs` | `run/pre-stage` (`waterfall`), `run/post-stage` (`waterfall`), `run/event` (`emit`) |

---

## 3. Plugins Introduced (mounted into `local-daemon`)

| Plugin Package | `Inject` (Required) | Provides / Hooks | Sealed | Reversible Effect |
| --- | --- | --- | :---: | --- |
| `plugins/worktree/git` | `store.db` | `worktree.pool` (`line-1..line-N`, per-repo mutex, `stack` `Q1`, `rebase` `Q2`) | No | Releases locks |
| `plugins/sandbox/container` | `policy.gate` | `sandbox.runner` (digest-pinned `sandbox.image`, `network_by_role` `R2`, blocks `7421`/`7422`, strips agent secrets `S10`) | No | Stops containers |
| `plugins/sandbox/os` | `policy.gate` | Alternate `sandbox.runner` (host/os-sandbox for tests & `isolation: os-sandbox`) | No | Cleans temp dirs |
| `plugins/harness/{shell,docker,gitland,humangate,claudecode,codex}` | `harness.registry`, `sandbox.runner`, `keystore.store` | Registers all 6 `v1-core` harnesses (`git-land` uses `N21`/`N4`/`R10`/`R11`) | No | Unregisters harness |
| `plugins/approval/combined` | `store.db`, `auth.rbac`, `audit.log` | `approval.service` (`bound_digest`, `expires_at`, `409 Conflict`, `R1`, `R13`) | **Yes** | Unregisters service |
| `plugins/engine/{queue,runner,repair,artifacts}` | `store.db`, `worktree.pool`, `sandbox.runner`, `harness.registry`, `approval.service`, `auth.rbac` | `engine.scheduler`; FIFO queue (`Q4`), `Q1–Q3`, two-tier `N5` paths, `repair-feedback.json` (`F2`), `produces`/`consumes` (`F10`), exit code `5` budget cap | No | Cancels active runs |
| `plugins/cli/cmd-{run,queue,status,logs,approve}` | `cli.commands`, `engine.scheduler`, `approval.service` | Registers `run`, `release`, `deploy`, `queue`, `status`, `logs`, `approve`, `reject` | No | Removes subcommands |

### SQLite Migration (`0004_runs_queue.sql`) & API

- Tables: `runs`, `run_stages`, `artifacts`, `approvals`.
- REST/WS: `GET/POST /api/v1/bays/{id}/runs`, `GET /api/v1/bays/{id}/queue`, `DELETE /api/v1/bays/{id}/queue/{run_id}`, `GET /api/v1/runs/{id}`, `POST /api/v1/runs/{id}/cancel`, `GET /api/v1/approvals`, `POST /api/v1/approvals/{id}/decision`, `GET /api/v1/events` (WS).

---

## 4. Implementation Tasks

1. Define seam packages under `internal/seams/{worktree,sandbox,harness,approval,engine}`.
2. Add migration `0004_runs_queue.sql` inside `plugins/store/sqlite`.
3. Implement `plugins/worktree/git`, `plugins/sandbox/{container,os}`, and `plugins/approval/combined` (Sealed).
4. Implement the 6 harness plugins registering into `harness.registry`.
5. Implement `plugins/engine/{queue,runner,repair,artifacts}` enforcing `Q1–Q4`, `N1`, `N5`, `S2`, `S10`, `S16`, `F2`, and `F10`, firing `run/pre-stage`, `run/post-stage`, and `run/event`.
6. Implement CLI command plugins (`run`, `release`, `deploy`, `queue`, `status`, `logs`, `approve`, `reject`) and `tests/acceptance/phase03_test.go`.

---

## 5. Detailed Acceptance Criteria

### Functional & CLI (M1 Exit Test)

- [ ] **AC-3.1 (M1 Exit):** Single-bay Git repo under `--profile solo` runs `build → verify (fails round 1, repairs round 2, passes) → combined run_review (1 approval) → land PR → release` with `faktri audit verify` green.
- [ ] **AC-3.2 (Artifacts, F10):** `produces`/`consumes` verifies SHA-256 and fails if tampered.
- [ ] **AC-3.3 (Queue & Parallel, F21, Q4):** Default `queue` runs sequentially; `--parallel` opens `line-1`, `line-2` capped by `min(max_lines, ceiling)`.
- [ ] **AC-3.4 (`queue_gate`, Q1):** `wait-merge` holds next task (`awaiting_merge:<run_id>`); `stack` branches from open PR up to `max_stack_depth`; `--stack`/`--wait-merge` override.
- [ ] **AC-3.5 (`on_conflict`, Q2):** Clean rebase re-verifies and recomputes `bound_digest`; conflict requeues with `conflict-feedback.json` up to `max_conflict_retries`, then fails with `base_conflict`.
- [ ] **AC-3.6 (`git-land`, F1, N4, R10, R11):** Provenance trailers, `ignore_faktri_commits`, mapped human merge approval check, and `merge_timeout`.
- [ ] **AC-3.7 (Budget & Timeout):** Exceeding timeout or USD cap exits `5`.

### Security & Governance (Negative Tests)

- [ ] **AC-3.8 (Q3):** Role revocation or approval expiry while queued cancels at start (`principal_unauthorized` / `approval_expired`).
- [ ] **AC-3.9 (R1, N7, R13):** Under `team`, initiator or mapped Git push author cannot approve (exit `4`).
- [ ] **AC-3.10 (S16):** Mismatched/stale/expired `bound_digest` returns `409 Conflict` / exit `4`.
- [ ] **AC-3.11 (N5, S4):** Editing `immutable_paths` hard-fails immediately; editing `protected_paths` pauses before `verify` inside `run_review`.
- [ ] **AC-3.12 (S3, S10, N1, R2):** `build` sandbox lacks stage secrets, cannot reach `deploy` hosts, and cannot connect to `127.0.0.1:7421` or `7422`.

### Cross-Platform, Build & Cordis Plugin Architecture

- [ ] **AC-3.13:** `go test -race ./...` and `go test -tags=acceptance` pass on Linux.
- [ ] **AC-3.14:** `dist/faktri-windows-amd64.exe` passes native Windows CI build and smoke tests.
- [ ] **AC-3.15 (Cordis Execution-World Swap):** Mounting an isolated test realm (`ctx.Isolate(sandbox.ServiceKey)`) with a mock `sandbox.runner` moves all harness plugins without modifying a single harness file; unloading a harness plugin removes it from `harness.registry` cleanly; `run/pre-stage` waterfall plugins intercept stages in registration order.

---

## 6. Automated Verification Commands & Tagging Checklist

```bash
go vet ./...
CGO_ENABLED=1 go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

git tag -a v0.3.0 -m "Phase 3 (M1 Exit): Cordis single-bay engine, sandbox, assembly lines, repair loop, landing"
git push origin main --tags
```
