# Phase 5 — Manager Agents, CLI Chat, ACP Harness, Tracker Intake & `v1-core` GA

| Field | Value |
| --- | --- |
| **Phase** | 5 of 8 |
| **Release Tag** | `v1.0.0` |
| **Spec Milestone** | **M2 Exit / `v1-core` General Availability** |
| **Tier** | `v1-core` |
| **Prerequisite** | [Phase 4 — `v0.4.0`](phase-04-handoffs-multibay.md) |
| **Spec References** | [08 — Manager Agents & Chat UI](../spec/08-manager-agents-and-chat.md) · [04 — Harnesses](../spec/04-harnesses-and-channels.md) (ACP) · [03 — Typed Handoff Protocol](../spec/03-typed-handoff-protocol.md) (§20) · [09 — Security](../spec/09-security-and-governance.md) (§2.3, S21) · [11 — Onboarding](../spec/11-bay-templates-and-onboarding.md) |
| **Spec IDs Covered** | `B4`, `B5`, `B13`, `S21` (`v1-core` integrations), `G11` (GitHub Issues), `G12`, `G13`, `N6` (`svc_manager:*`), `N10`, `N17`, `R9`, `Q5` (M2 exit test) |

---

## 1. Goal & Testable Software Deliverable

Complete the entire **`v1-core` product** and tag **`v1.0.0`**. Add the **Factory Manager** and **Bay Manager** runtimes with persistent CLI chat (`faktri chat`), strict `faktri.msg/v1` delegation hierarchy, conversation-level prompt-injection taint locks (`N10`, `R9`), guided bay setup interviews with 3 built-in starter templates (`B13`) powered by daemon-only repo detection (`N17`), the Agent Client Protocol (`type: acp`) harness (`G13`), GitHub Issues tracker intake & write-back (`G11`), and `faktri discover` (`G12`).

The official release gate runs the complete M2 Exit Test on [`examples/core-only/`](../../examples/core-only/README.md) (`api-service` → `web-client`).

---

## 2. Go Packages & Key Components

| Package | Files | Responsibilities |
| --- | --- | --- |
| `internal/manager` | `factory_manager.go`, `bay_manager.go`, `bus.go`, `chat.go`, `taint.go`, `llm.go`, `tools.go` | Dedicated Factory Manager (`svc_manager:factory`) and per-Bay Manager (`svc_manager:<bay-id>`) with zero shell/FS access (`N6`). Enforces chain of command (`User ↔ FM ↔ BM ↔ Bay`), records audited `faktri.msg/v1` transcripts, wraps untrusted payloads/logs/PR text/remote messages in `role: "tool_data"`, and enforces persistent conversation-level taint lock (`chat_threads.tainted = 1`, `N10`, `R9`) disabling auto-mutations even in `autonomous` mode until `--new` or `--clear-taint`. |
| `internal/interview` | `engine.go`, `detect.go`, `starters.go` | Daemon-executed bounded read-only repo marker detection (`POST /api/v1/repo/detect`, `N17`), 3 built-in starter templates (`B13`: Go service, Node/TS web app, Python API), and adaptive Q&A producing validated `faktri.yml` diffs without ever giving managers FS access. |
| `internal/harness/acp` | `acp.go`, `session.go`, `protocol.go` | Agent Client Protocol v1 stdio adapter (`type: acp`) running inside the universal sandbox (`S3`, `S10`, `S21`), supporting session init, streaming tool logs, cancellation, and budget enforcement (`G13`). |
| `internal/tracker/github` | `intake.go`, `writeback.go`, `webhook.go` | Maps GitHub Issue events/labels to `cli`/tracker-triggered runs (with issue text treated as untrusted `inputs.json` data, `S21`) and writes PR links + receipt outcomes back as issue comments (`G11`). |
| `internal/discover` | `scanner.go`, `packagejson.go`, `gomod.go`, `cargotoml.go`, `propose.go` | Scans registered bays' `package.json`, `go.mod`, and `Cargo.toml` to propose `deps[]` (and optional `deps[].external` entries); never silently writes `faktri.yml` (`G12`). |

### SQLite Migration (`0006_managers_tracker.sql`)

- `chat_threads` (`id`, `manager_id`, `principal_id`, `tainted`, `tainted_reason`, `created_at`, `updated_at`)
- `chat_messages` (`id`, `thread_id`, `role` [`user`|`assistant`|`tool_data`|`action_card`], `content`, `origin`, `created_at`)
- `manager_transcripts` (`id`, `from_manager`, `to_manager`, `msg_type`, `payload_json`, `ts`)
- `interviews` (`id`, `manager_id`, `state`, `answers_json`, `proposed_diff`, `created_at`)
- `tracker_links` (`id`, `bay_id`, `provider`, `issue_ref`, `run_id`, `pr_url`, `last_receipt_status`)

### CLI Commands & API Endpoints Added

- `faktri chat [bay-id] [--new | --clear-taint] [--ask <prompt>]`
- `faktri bay create [--guided] [--template <id>] [--path <dir>]`
- `faktri discover [--bay <id> | --all] [--include-external] [--only <pattern>] [--apply]`
- REST/WS: `POST /api/v1/repo/detect`, `POST /api/v1/interviews`, `POST /api/v1/interviews/{id}/answer`, `GET /api/v1/chats`, `GET/POST /api/v1/chats/{manager_id}/messages`, `GET /api/v1/chats/{manager_id}/stream` (WS), `GET /api/v1/managers/transcripts`, `POST /api/v1/discover`, `POST /v1/trackers/{bay}/{trigger}`.

---

## 3. Implementation Tasks

1. Add migration `0006_managers_tracker.sql` and register `svc_manager:*` fixed-scope identities (blocked from approvals, admin escalations, shell, and FS access, `N6`).
2. Implement `internal/manager` with a pluggable LLM client interface (real provider HTTP clients + deterministic scriptable mock provider for offline tests/CI), audited `faktri.msg/v1` inter-manager bus, and `chat_threads.tainted` lock state machine (`N10`, `R9`).
3. Implement `internal/interview` with daemon-only read-only repo detector (`N17`) and 3 starter templates (`B13`).
4. Implement `internal/harness/acp` covering ACP v1 handshake, prompt turn, streaming events, cancel, and error handling inside the sandbox (`G13`).
5. Implement `internal/tracker/github` with HMAC signature check, untrusted issue body hydration, and PR/receipt write-back (`G11`).
6. Implement `internal/discover` parsing `package.json`, `go.mod`, and `Cargo.toml` across registered bays and opening a guided diff on `--apply` (`G12`).
7. Wire CLI commands (`chat`, `bay create --guided`, `discover`) and build the official **M2 Exit Test** in `tests/acceptance/phase05_m2_exit_test.go`.

---

## 4. Detailed Acceptance Criteria

### Official M2 / `v1-core` Exit Test (`examples/core-only/`)

- [ ] **AC-5.1 (M2 Exit):** Running strictly with `examples/core-only/` (`api-service` → `web-client`):
  1. `faktri validate --tier v1-core` exits `0` for both bays.
  2. `api-service` runs `faktri preflight api-service` reporting `"1 of 1 dependents pass"` with zero secrets.
  3. `api-service` releases a JCS-hashed, Ed25519-signed envelope carrying a `migration_brief` to `web-client`.
  4. `web-client` runs under `queue_gate: stack` (`max_stack_depth: 2`), stacking a second queued task onto its open PR branch.
  5. Receipt returns to `api-service` reporting `"1 of 1 dependents green"`, visible in `faktri status`, `faktri badge api-service`, and `faktri trace <root-run-id>`.
  6. `faktri audit verify` exits `0`.

### Functional & CLI

- [ ] **AC-5.2 (Managers & Hierarchy, B4, B5):** `faktri chat` talks to the Factory Manager and `faktri chat api-service` talks to the Bay Manager; cross-bay wiring requests from the user produce audited `faktri.msg/v1` messages between Factory Manager and both Bay Managers.
- [ ] **AC-5.3 (Guided Onboarding, B13, N17):** `faktri bay create --guided` calls daemon-side `/api/v1/repo/detect` on a sample Go/Node/Python repo, selects one of the 3 starter templates, and emits a validated `faktri.yml` diff without granting the manager FS access.
- [ ] **AC-5.4 (ACP Harness, G13):** `type: acp` passes protocol v1 conformance tests (init, turn, stream, cancel, non-zero exit) against two independent mock/reference ACP agents running inside the sandbox with zero secrets.
- [ ] **AC-5.5 (Discovery, G12):** `faktri discover --all` detects cross-bay dependencies across `package.json`, `go.mod`, and `Cargo.toml` fixtures and prints proposed `deps[]` diffs; running with `--apply` opens the diff confirmation flow and never silently overwrites `faktri.yml`.
- [ ] **AC-5.6 (GitHub Issue Tracker, G11):** A signed GitHub Issue webhook event triggers a run with the issue body stored solely in read-only `.faktri/run-context/inputs.json`; after landing and receipt arrival, the mock GitHub API receives PR link and receipt status comments.

### Security & Governance (Negative Tests)

- [ ] **AC-5.7 (Taint Lock Persistence, N10, R9):** Injecting prompt-injection text inside a handoff payload, build log, or PR description sets `chat_threads.tainted = 1`, wraps the text as `role: "tool_data"`, and **blocks automatic mutating tool calls on the very next turn and subsequent turns** even with `manager.autonomy: autonomous`. Running `faktri chat --new` or `--clear-taint` clears the lock and strips tainted messages from LLM context.
- [ ] **AC-5.8 (Zero-Priv Manager, N6):** `svc_manager:factory` and `svc_manager:<bay-id>` are denied `approve`, `policy approve`, shell execution, and direct filesystem calls.
- [ ] **AC-5.9 (S21):** Malformed or unsigned tracker webhook requests are rejected (HTTP `401`/`403`); untrusted issue bodies cannot interpolate into commands/prompts.

### Cross-Platform & Build

- [ ] **AC-5.10:** All unit, race, and acceptance suites pass on Linux and `dist/faktri-windows-amd64.exe` passes native Windows CI tests for `v1.0.0`.

---

## 5. Automated Verification Commands & Tagging Checklist

```bash
go vet ./...
go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

git tag -a v1.0.0 -m "Phase 5 (M2 Exit / v1-core GA): Managers, CLI chat, taint lock, ACP, discover, GitHub tracker"
git push origin main --tags
```
