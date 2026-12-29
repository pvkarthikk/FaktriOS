# Phase 8 — Embedded Web UI, Linked Change Sets, Template Catalog & Governed Evolution

| Field | Value |
| --- | --- |
| **Phase** | 8 of 8 |
| **Release Tag** | `v1.3.0` |
| **Spec Milestone** | **M4 Exit — Full Spec Parity** |
| **Profile** | `full` (extends `federated`) |
| **Tier** | `later` |
| **Prerequisite** | [Phase 7 — `v1.2.0`](phase-07-federation-provenance.md) |
| **Spec References** | [06 — Web UI](../spec/06-cli-and-web-ui.md) (§2) · [03 — Change Sets](../spec/03-typed-handoff-protocol.md) (§15) · [09 — Security](../spec/09-security-and-governance.md) (S18) · [11 — Templates](../spec/11-bay-templates-and-onboarding.md) · [12 — Memory & Evolution](../spec/12-memory-and-evolution.md) |
| **Spec IDs Covered** | `B6`, `S18`, `F19`, `F20`, `G6`, `N15`, `N16` (templates), `N18`, `N19`, `R3`, `R4`, `R6`, `R7`, `R8` |

---

## 1. Goal & Testable Software Deliverable

Complete the **M4 Exit Milestone** in the `full` Cordis profile: embed the TypeScript + React (Vite) Web UI directly inside the single static Go binary (`go:embed`), add linked change sets (`G6`), curated 8-combo composable templates with admin-pinned Git packs (`F19`), and 3-tier scoped memory + daemon-graded self-evolution (`F20`). Both showcase manifests ([`examples/payments-api/faktri.yml`](../../examples/payments-api/faktri.yml) and [`examples/web-app/faktri.yml`](../../examples/web-app/faktri.yml)) execute end-to-end.

---

## 2. Capability Seams & Event Contracts Introduced

| Seam Package | Service Key | Interface Summary | Events (`@mode`) |
| --- | --- | --- | --- |
| `internal/seams/webui` | `webui.host` | `RegisterPanel(panel) Disposer`, `Handler()` | `webui/panel` (registry) |
| `internal/seams/changeset` | `changeset.coordinator` | `Create`, `Status`, `List`, `Abort` | — |
| `internal/seams/template` | `template.catalog` | `List`, `Show`, `AddPack`, `UpdatePack`, `Diff`, `Upgrade` | — |
| `internal/seams/memory` | `memory.store` | `Record`, `Query`, `Pin`, `ApprovePlaybook`, `Forget`, `Purge` | — |
| `internal/seams/evolve` | `evolve.engine` | `Propose`, `Grade`, `StartTrial`, `Adopt`, `Revert` | — |

---

## 3. Plugins Introduced (`profiles`: `full` extends `federated`)

| Plugin Package | `Inject` (Required) | Provides / Hooks | Sealed | Reversible Effect |
| --- | --- | --- | :---: | --- |
| `plugins/webui/spa` | `ipc.server`, `auth.rbac` | `webui.host` (embeds `web/dist/`, mandatory login, CSRF, `Host`/`Origin` check, strict CSP, HTML sanitizer, daemon-only Action Cards, TLS 1.3 beyond loopback, `S18`) | **Yes** | Unmounts HTTP handler |
| `plugins/changeset/linked` | `store.db`, `graph.service`, `approval.service`, `engine.scheduler` | `changeset.coordinator` (linked PRs, bundle approval, dep-order merge, `G6`) | No | Unregisters service |
| `plugins/template/{catalog,gitpack,upgrade}` | `store.db`, `manifest.validator`, `auth.rbac` | `template.catalog` (8 combos `N18`, admin-pinned Git packs `N15`, no `allowed_hosts` union `N16`, 3-way diff/upgrade `N19`) | No | Unregisters service |
| `plugins/memory/{episodic,semantic,procedural,taint}` | `store.db`, `redact.scrubber`, `purge.sqlite` | `memory.store` (sharing off by default, `episode → fact → playbook` taint `R6`, max `365d` pin, purge scope `R7`) | No | Unregisters service |
| `plugins/evolve/{grader,trial,adopt}` | `store.db`, `metrics.collector`, `policy.gate`, `trust.pin` | `evolve.engine` (off by default + factory cap `R8`, daemon-computed confidence/verdict/`requires_admin` `R3`, local trial overlay → `git-land` PR + `faktri trust` `R4`, auto-revert) | No | Unregisters service |
| `plugins/cli/cmd-{ui,changeset,template,memory,evolve}` | `cli.commands` + domain seam | Registers `ui`, `changeset`, `template`, `memory`, `evolve` | No | Removes subcommands |

### SQLite Migration (`0009_templates_memory_evolve_changeset.sql`)

- `template_packs`, `changesets`, `changeset_members`, `memory_entries`, `evolution_proposals`.

---

## 4. Implementation Tasks

1. Define seam packages under `internal/seams/{webui,changeset,template,memory,evolve}`.
2. Add migration `0009_templates_memory_evolve_changeset.sql`.
3. Implement `plugins/changeset/linked`, `plugins/template/*`, `plugins/memory/*`, and `plugins/evolve/*`.
4. Build React + TypeScript + Vite SPA under `web/` covering all 12 Web UI views, live WS streaming, and daemon-only Action Cards.
5. Implement `Sealed` `plugins/webui/spa` embedding `web/dist/` and enforcing all `S18` controls.
6. Register `full` profile (`Extends: ["federated"]`) in `profiles/profiles.go` and write `tests/acceptance/phase08_m4_exit_test.go`.

---

## 5. Detailed Acceptance Criteria

### Official M4 Exit Test

- [ ] **AC-8.1 (`B6`):** `faktri ui --no-open` serves all Web UI views from the single binary (incl. `faktri-windows-amd64.exe`) with zero Node.js runtime.
- [ ] **AC-8.2:** Showcase manifests [`examples/payments-api/faktri.yml`](../../examples/payments-api/faktri.yml) and [`examples/web-app/faktri.yml`](../../examples/web-app/faktri.yml) validate, register, and execute end-to-end.
- [ ] **AC-8.3 (`G6`):** Linked change set opens linked PRs across 2+ bays, requires bundle approval, merges strictly in dependency order, emits no release on partial failure.
- [ ] **AC-8.4 (`F19`, `N15`, `N16`, `N18`, `N19`):** All 8 combos and `examples/templates/rust-tauri-desktop.template.json` pass schema; 3-way diff/upgrade works; Git pack pin requires commit + SHA-256 + `admin`.
- [ ] **AC-8.5 (`F20`, `R6`, `R7`):** Memory isolated per bay; taint propagates `episode → fact → playbook`; tainted playbooks stay `active = 0` until `approve-playbook`; pins capped at `365d`; `data purge --scope memory` works.
- [ ] **AC-8.6 (`F20`, `R3`, `R4`, `R8`):** Off by default with factory cap; daemon computes confidence/verdict/`requires_admin`; trial runs as local overlay; adoption requires `git-land` PR + `faktri trust`; regressions auto-revert.

### Security & Governance (Negative Tests)

- [ ] **AC-8.7 (`S18`):** Unauth returns `401`; bad CSRF returns `403`; foreign `Host`/`Origin` returns `403`; XSS payloads sanitized under strict CSP; non-loopback bind without TLS 1.3 refuses startup.
- [ ] **AC-8.8 (`N15`, `N16`):** Non-admin `template add <git-url>` exits `4`; wrong SHA-256 fails before extract; templates never union `allowed_hosts`.
- [ ] **AC-8.9 (`R3`, `R4`):** AI-supplied `requires_admin: false` on factory-config/template changes is overridden to `true`; direct `trusted_branch` mutation is blocked.

### Cross-Platform, Build & Cordis Plugin Architecture

- [ ] **AC-8.10:** `web/` builds cleanly, embeds into Go, and all 6 `dist/` binaries (incl. `.exe`) pass CI and release at `v1.3.0`.
- [ ] **AC-8.11 (Cordis Full-Profile Lifecycle):** Mounting `full` activates every plugin cleanly (`faktri plugins list` shows 0 pending/failed); calling `ctx.Dispose()` unwinds all plugins in LIFO order with zero leaked listeners, timers, DB handles, or goroutines (`-race`).

---

## 6. Automated Verification Commands & Tagging Checklist

```bash
(cd web && npm ci && npm run build)
go vet ./...
CGO_ENABLED=1 go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

git tag -a v1.3.0 -m "Phase 8 (M4 Exit): Cordis full profile — Web UI, change sets, templates, memory & evolution"
git push origin main --tags
```
