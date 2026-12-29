# Phase 8 — Embedded Web UI, Linked Change Sets, Template Catalog & Governed Evolution

| Field | Value |
| --- | --- |
| **Phase** | 8 of 8 |
| **Release Tag** | `v1.3.0` |
| **Spec Milestone** | **M4 Exit — Full Spec Parity** |
| **Tier** | `later` |
| **Prerequisite** | [Phase 7 — `v1.2.0`](phase-07-federation-provenance.md) |
| **Spec References** | [06 — Web UI](../spec/06-cli-and-web-ui.md) (§2) · [03 — Change Sets](../spec/03-typed-handoff-protocol.md) (§15) · [09 — Security](../spec/09-security-and-governance.md) (S18) · [11 — Templates](../spec/11-bay-templates-and-onboarding.md) · [12 — Memory & Evolution](../spec/12-memory-and-evolution.md) |
| **Spec IDs Covered** | `B6`, `S18`, `F19`, `F20`, `G6`, `N15`, `N16` (templates), `N18`, `N19`, `R3`, `R4`, `R6`, `R7`, `R8` |

---

## 1. Goal & Testable Software Deliverable

Complete the **M4 Exit Milestone** and achieve full specification parity: embed the authenticated TypeScript + React (Vite) Web UI directly inside the single static Go binary (`go:embed`, zero external Node runtime required), add linked multi-bay PR change sets (`G6`), ship the curated 8-combo composable template catalog with admin-pinned Git packs and 3-way upgrades (`F19`), and implement 3-tier scoped memory + daemon-graded self-evolution (`F20`).

Both showcase reference manifests ([`examples/payments-api/faktri.yml`](../../examples/payments-api/faktri.yml) and [`examples/web-app/faktri.yml`](../../examples/web-app/faktri.yml)) validate and execute end-to-end against the full platform.

---

## 2. Go Packages & Frontend Components

| Component | Files | Responsibilities |
| --- | --- | --- |
| `web/` | `package.json`, `vite.config.ts`, `embed.go`, `src/App.tsx`, `src/views/*` | React + TypeScript + Vite SPA compiled into `web/dist/` and embedded via `//go:embed dist/*`. Implements all Web UI views from [06 — §2](../spec/06-cli-and-web-ui.md#core-views): Manager Chat Workspace, Guided Bay Setup & Template Picker, Memory & Evolution Center, Inter-Manager Transcript Inspector, Multi-Factory Topology DAG & Cascade Preview, Bay Flow Inspector / Assembly Lines / Task Queue, Handoff Ledger & Receipt Rollups, Cost & Delivery Dashboard, Change Sets & Rollouts, Approval & Escalation Inbox, Remote Factories Manager, and Live Run Log Streamer. |
| `internal/webui` | `handler.go`, `security.go`, `sanitize.go` | Serves embedded SPA on `127.0.0.1:7421` (`faktri ui`). Enforces mandatory login, `HttpOnly`/`SameSite=Strict` cookies, CSRF tokens, `Host`/`Origin` anti-DNS-rebinding allowlist, strict CSP, HTML sanitization of model/remote text, daemon-constructed Action Cards (models cannot emit raw Approve buttons), and refuses non-loopback bind without TLS 1.3 + `Secure` cookies + HSTS (`S18`). |
| `internal/changeset` | `service.go`, `merge_order.go` | Linked change sets (`G6`): coordinates PRs across 2+ bays, requires bundle approval, merges strictly in topological dependency order, aborts before first merge, and emits no release on partial failure. |
| `internal/template` | `catalog.go`, `pack.go`, `merge.go`, `upgrade.go`, `validate.go` | 3-axis composable catalog (`lang × framework × app_type`) with **8 curated valid v1 combos** (`N18`), admin-only Git template packs pinned to commit SHA + SHA-256 (`N15`), strict merge disallowing `allowed_hosts` set union (`protected_paths` only, `N16`), 3-way diff & bay upgrade (`N19`), schema validation against `schemas/template.v1.schema.json`. |
| `internal/memory` | `store.go`, `taint.go`, `pin.go`, `retention.go` | 3-tier scoped memory (`episodic`, `semantic`, `procedural`, per-bay & per-factory), sharing off by default, taint propagation `episode → fact → playbook` (`R6`), human `approve-playbook` required before tainted playbooks reach agents, bounded pin TTL (max `365d`), active-secret blocking, and integration with `faktri data purge --scope memory` (`R7`). |
| `internal/evolve` | `proposal.go`, `grader.go`, `trial.go`, `adopt.go`, `revert.go` | **Off by default** with factory-wide open proposal cap (`R8`). Daemon computes confidence, baseline comparison, improved/regressed verdict, and `requires_admin` (`R3`, factory-config & template changes always `admin`). Validates proposals against `schemas/evolution-proposal.v1.schema.json`. Runs trial as local overlay (never directly patching `trusted_branch`), adopts strictly via `git-land` PR + `faktri trust` (`R4`), and auto-reverts on regression. |

### SQLite Migration (`0009_templates_memory_evolve_changeset.sql`)

- `template_packs` (`name`, `source`, `commit_sha`, `sha256`, `added_by`, `updated_at`)
- `changesets`, `changeset_members` (`order_index`, `bay_id`, `pr_url`, `merged`)
- `memory_entries` (`id`, `scope`, `bay_id`, `tier`, `content`, `confidence`, `tainted`, `active`, `pinned_until`, `expires_at`)
- `evolution_proposals` (`id`, `bay_id`, `status`, `daemon_confidence`, `daemon_verdict`, `requires_admin`, `trial_overlay_json`, `metrics_before_json`, `metrics_after_json`)

### CLI Commands & API Endpoints Added

- `faktri ui [--port 7421] [--listen <addr>] [--tls-cert <f> --tls-key <f>] [--no-open]`
- `faktri changeset create --title <t> --bays <a,b> | status <id> | list | abort <id>`
- `faktri template list | show <id> | add <name> <path|git-url> [--commit <sha> --sha256 <hash>] | update <name> | diff <bay> | upgrade <bay> | rm <name> | validate <path>`
- `faktri memory list | show <id> | pin <id> | approve-playbook <id> | forget <id>`
- `faktri evolve list | show <id> | approve <id> | reject <id> | snooze <id> | revert <id>`
- `faktri data purge --scope memory`
- REST: `GET/POST /api/v1/changesets`, `GET/DELETE /api/v1/changesets/{id}`, `GET/POST /api/v1/templates`, `GET /api/v1/memory`, `POST /api/v1/memory/{id}/pin`, `DELETE /api/v1/memory/{id}`, `GET /api/v1/evolve/proposals`, `POST /api/v1/evolve/proposals/{id}/decision`, `POST /api/v1/evolve/proposals/{id}/revert`.

---

## 3. Implementation Tasks

1. Add migration `0009_templates_memory_evolve_changeset.sql`.
2. Implement `internal/changeset` with bundle approval and dependency-order merge coordinator (`G6`).
3. Implement `internal/template` with 8 curated combos (`N18`), admin-pinned Git packs (`N15`), safe merge (`N16`), 3-way upgrade (`N19`), and validation of `examples/templates/rust-tauri-desktop.template.json`.
4. Implement `internal/memory` with taint propagation (`R6`), bounded pins, sharing off by default, secret block, and purge scope (`R7`).
5. Implement `internal/evolve` off by default with factory cap (`R8`), daemon grader (`R3`), local trial overlay → `git-land` PR + `faktri trust` (`R4`), and validation of `examples/evolution-proposal-sample.json`.
6. Build React + TypeScript + Vite SPA under `web/` covering all views, live WS streaming, and daemon-only Action Cards.
7. Implement `internal/webui` embedding `web/dist/` and enforcing all `S18` HTTP/cookie/CSRF/CSP/Origin/TLS 1.3 controls.
8. Update `.github/workflows/{ci,release}.yml` (already pre-wired to auto-build `web/` when `web/package.json` exists) and write `tests/acceptance/phase08_m4_exit_test.go`.

---

## 4. Detailed Acceptance Criteria

### Official M4 Exit Test

- [ ] **AC-8.1 (Single Binary Embedded UI, B6):** Running `faktri ui --no-open` serves all Web UI views from the single `faktri` binary (including `faktri-windows-amd64.exe`) with zero Node.js runtime installed.
- [ ] **AC-8.2 (Showcase Examples End-to-End):** [`examples/payments-api/faktri.yml`](../../examples/payments-api/faktri.yml) and [`examples/web-app/faktri.yml`](../../examples/web-app/faktri.yml) pass full schema validation, registration, and simulated end-to-end orchestration (environments, monorepo paths, withdraw, reminders, memory/evolve, staged rollout, change set, attestation, trace).
- [ ] **AC-8.3 (Linked Change Sets, G6):** A change set spanning 2 dependent bays creates linked PRs, enforces bundle approval, merges strictly upstream-before-downstream, and aborts without emitting any release on partial failure.
- [ ] **AC-8.4 (Templates, F19, N15, N16, N18, N19):** All 8 curated v1 combos and `examples/templates/rust-tauri-desktop.template.json` validate against `schemas/template.v1.schema.json`; `faktri template diff`/`upgrade` produces a 3-way diff; updating a pinned Git pack requires commit SHA + SHA-256 + `admin` and displays diff.
- [ ] **AC-8.5 (Memory, F20, R6, R7):** Memory is isolated per bay (sharing off by default); an episode derived from an external handoff sets `tainted = 1`, propagates taint to distilled facts and playbooks, keeps tainted playbooks `active = 0` until `faktri memory approve-playbook`, caps pins at `365d`, and honors `faktri data purge --scope memory`.
- [ ] **AC-8.6 (Evolution, F20, R3, R4, R8):** Evolution defaults to `enabled: false` with a factory-wide open proposal cap; when enabled, `faktri evolve show` displays daemon-computed confidence, verdict, and `requires_admin` (ignoring any AI-supplied claims); trials run strictly as a local overlay; adoption opens a `git-land` PR requiring `faktri trust`; injected regressions auto-revert.

### Security & Governance (Negative Tests)

- [ ] **AC-8.7 (S18 Web UI Hardening):** Unauthenticated API/WS requests redirect or return `401`; missing/invalid CSRF token returns `403`; mismatched `Host`/`Origin` header (DNS rebinding) returns `403`; HTML/script payloads inside manager chat or PR diffs are sanitized under strict CSP; starting `faktri ui --listen 0.0.0.0:7421` without TLS 1.3 cert/key refuses to start.
- [ ] **AC-8.8 (N15, N16):** Non-admin calling `faktri template add <git-url>` exits `4`; wrong `--sha256` hash fails before extraction; child template layers cannot widen `allowed_hosts` via set union.
- [ ] **AC-8.9 (R3, R4):** A proposal attempting to self-report `requires_admin: false` on a `factory-config` or `template` patch is overridden to `true` by the daemon; direct mutation of `trusted_branch` without `git-land` PR + `faktri trust` is blocked.

### Cross-Platform & Build

- [ ] **AC-8.10:** `npm ci && npm run build` in `web/` succeeds cleanly, Go embeds `web/dist/`, and all 6 `dist/` binaries (including `faktri-windows-amd64.exe` and `faktri-windows-arm64.exe`) pass CI smoke checks and release cleanly at `v1.3.0`.

---

## 5. Automated Verification Commands & Tagging Checklist

```bash
(cd web && npm ci && npm run build)
go vet ./...
go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

git tag -a v1.3.0 -m "Phase 8 (M4 Exit): Embedded Web UI, change sets, templates, memory & daemon-graded evolution"
git push origin main --tags
```
