# Phase 5 — Manager Agents, CLI Chat, ACP Harness, Tracker Intake & `v1-core` GA

| Field | Value |
| --- | --- |
| **Phase** | 5 of 8 |
| **Release Tag** | `v1.0.0` |
| **Spec Milestone** | **M2 Exit / `v1-core` General Availability** |
| **Profile** | `local-daemon` (complete `v1-core` composition) |
| **Tier** | `v1-core` |
| **Prerequisite** | [Phase 4 — `v0.4.0`](phase-04-handoffs-multibay.md) |
| **Spec References** | [08 — Manager Agents & Chat UI](../spec/08-manager-agents-and-chat.md) · [04 — Harnesses](../spec/04-harnesses-and-channels.md) (ACP) · [03 — Handoffs](../spec/03-typed-handoff-protocol.md) (§20) · [09 — Security](../spec/09-security-and-governance.md) (§2.3, S21) · [11 — Onboarding](../spec/11-bay-templates-and-onboarding.md) |
| **Spec IDs Covered** | `B4`, `B5`, `B13`, `S21` (`v1-core`), `G11` (GitHub Issues), `G12`, `G13`, `N6` (`svc_manager:*`), `N10`, `N17`, `R9`, `Q5` (M2 exit test) |

---

## 1. Goal & Testable Software Deliverable

Complete the entire **`v1-core` product** and tag **`v1.0.0`**. Mount the Factory Manager, Bay Managers, `Sealed` taint-lock interceptor, guided setup interview with 3 starter templates (`B13`, daemon-only repo detection `N17`), ACP harness (`G13`, plugging cleanly into Phase 3's `harness.registry`), GitHub Issues tracker (`G11`), and `faktri discover` (`G12`). Run the official M2 Exit Test strictly on [`examples/core-only/`](../../examples/core-only/README.md).

---

## 2. Capability Seams & Event Contracts Introduced

| Seam Package | Service Key | Interface Summary | Events (`@mode`) |
| --- | --- | --- | --- |
| `internal/seams/manager` | `manager.bus`, `manager.llm` | `SendChat`, `ClearTaint`, `Transcripts`, `Complete(ctx, req)` | `manager/tool-call` (`waterfall`), `manager/msg` (`serial`) |
| `internal/seams/interview` | `interview.engine` | `DetectRepo(dir)`, `Start(bay)`, `Answer(id, val)` | — |
| `internal/seams/tracker` | `tracker.registry` | `Register(provider, adapter) Disposer`, `HandleWebhook`, `WriteBack` | — |
| `internal/seams/discover` | `discover.scanner` | `RegisterParser(name, p) Disposer`, `Scan(bay, opts)` | — |

---

## 3. Plugins Introduced (mounted into `local-daemon`)

| Plugin Package | `Inject` (Required) | Provides / Hooks | Sealed | Reversible Effect |
| --- | --- | --- | :---: | --- |
| `plugins/manager/taint` | `store.db` | Hooks `manager/tool-call` (`Prepend: true`): wraps `role: "tool_data"`, enforces persistent `chat_threads.tainted = 1` lock (`N10`, `R9`) | **Yes** | Removes interceptor |
| `plugins/manager/factory` | `store.db`, `manager.llm`, `graph.service`, `audit.log` | `manager.bus` Factory Manager (`svc_manager:factory`, zero shell/FS, `N6`) | No | Unregisters service |
| `plugins/manager/bay` | `store.db`, `manager.bus`, `manager.llm`, `engine.scheduler` | Per-Bay Manager (`svc_manager:<bay-id>`, `faktri.msg/v1` hierarchy) | No | Unregisters bay manager |
| `plugins/interview/starters` | `store.db`, `manifest.validator`, `manifest.scaffold` | `interview.engine` (daemon-only `/api/v1/repo/detect` `N17`, 3 starter templates `B13`) | No | Unregisters service |
| `plugins/harness/acp` | `harness.registry`, `sandbox.runner` | Registers `type: acp` v1 harness into Phase 3's `harness.registry` (`G13`) | No | Unregisters harness |
| `plugins/tracker/github` | `tracker.registry`, `engine.scheduler`, `receipt.ledger` | GitHub Issues webhook intake & PR/receipt comment write-back (`G11`, `S21`) | No | Unregisters tracker |
| `plugins/discover/{npm,gomod,cargo}` | `discover.scanner` | Parses `package.json`, `go.mod`, `Cargo.toml` to propose `deps[]` (`G12`) | No | Unregisters parser |
| `plugins/cli/cmd-{chat,bay-create,discover}` | `cli.commands` + domain seam | Registers `chat`, `bay create --guided`, `discover` | No | Removes subcommands |

### SQLite Migration (`0006_managers_tracker.sql`)

- `chat_threads`, `chat_messages`, `manager_transcripts`, `interviews`, `tracker_links`.

---

## 4. Implementation Tasks

1. Define seam packages under `internal/seams/{manager,interview,tracker,discover}`.
2. Add migration `0006_managers_tracker.sql` and register `svc_manager:*` identities (`N6`).
3. Implement `plugins/manager/taint` (Sealed, `Prepend: true` on `manager/tool-call`) plus `factory` and `bay` manager plugins.
4. Implement `plugins/interview/starters` with daemon-only repo detection (`N17`).
5. Implement `plugins/harness/acp` (plugging into Phase 3's `harness.registry`), `plugins/tracker/github`, and `plugins/discover/{npm,gomod,cargo}`.
6. Implement Phase 5 CLI plugins and `tests/acceptance/phase05_m2_exit_test.go`.

---

## 5. Detailed Acceptance Criteria

### Official M2 / `v1-core` Exit Test (`examples/core-only/`)

- [ ] **AC-5.1 (M2 Exit):** `api-service` → `web-client`: (1) `validate --tier v1-core` exits `0`; (2) `preflight` reports `"1 of 1 dependents pass"` with zero secrets; (3) envelope with `migration_brief` released; (4) `web-client` stacks its next task on its open PR (`queue_gate: stack`, `max_stack_depth: 2`); (5) receipt reports `"1 of 1 dependents green"` in `status`, `badge`, and `trace`; (6) `audit verify` exits `0`.

### Functional & CLI

- [ ] **AC-5.2 (`B4`, `B5`):** `faktri chat` and `faktri chat api-service` enforce `User ↔ FM ↔ BM ↔ Bay` with audited `faktri.msg/v1` transcripts.
- [ ] **AC-5.3 (`B13`, `N17`):** `faktri bay create --guided` uses daemon-only `/api/v1/repo/detect` + 3 starter templates to emit a validated `faktri.yml` diff.
- [ ] **AC-5.4 (`G13`):** `type: acp` passes protocol v1 conformance against two mock/reference ACP agents inside sandbox.
- [ ] **AC-5.5 (`G12`):** `faktri discover --all` proposes `deps[]` from `package.json`, `go.mod`, `Cargo.toml` without silently writing `faktri.yml`.
- [ ] **AC-5.6 (`G11`):** Signed GitHub Issue webhook triggers run with body isolated in `inputs.json`, and writes PR link + receipt comments back.

### Security & Governance (Negative Tests)

- [ ] **AC-5.7 (`N10`, `R9`):** Reading untrusted payload/log/PR text sets `chat_threads.tainted = 1` and blocks auto-mutations across subsequent turns even in `autonomous` mode until `--new` or `--clear-taint`.
- [ ] **AC-5.8 (`N6`):** `svc_manager:*` denied approvals, policy edits, shell, and FS access.
- [ ] **AC-5.9 (`S21`):** Unsigned tracker webhooks rejected (`401`/`403`); issue text never interpolated.

### Cross-Platform, Build & Cordis Plugin Architecture

- [ ] **AC-5.10:** Full suite passes on Linux and native `windows-latest` CI for `v1.0.0`.
- [ ] **AC-5.11 (Cordis Taint & Harness Plug-In):** `manager/taint` intercepts every `manager/tool-call` before any downstream listener (`Prepend: true`, `Sealed`); attempting to disable `manager/taint` via profile override fails; `harness/acp` plugs into Phase 3's `harness.registry` with zero edits to `engine/*`.

---

## 6. Automated Verification Commands & Tagging Checklist

```bash
go vet ./...
CGO_ENABLED=1 go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

git tag -a v1.0.0 -m "Phase 5 (M2 Exit / v1-core GA): Cordis managers, taint lock, ACP, discover, GitHub tracker"
git push origin main --tags
```
