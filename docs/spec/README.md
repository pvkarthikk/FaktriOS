# FaktriOS Specification Suite

**Version:** `0.1.0-draft`  
**Status:** Draft for review and iteration  
**Updated:** 2026-12-29

FaktriOS is a decentralized, federated **Software Factory-as-a-Service** framework. Teams define independent project assembly lines (**Bays**) in `faktri.yml`, staff each Factory and Bay with dedicated **Manager Agents**, plug in any execution **Harness** (AI coding agents or deterministic tools) and inbound/outbound **Channel**, and wire **typed JSON Schema output-to-input handoffs** across dependent repositories — locally on a single machine or across federated remote factories.

---

## Guiding Design Principles

1. **Decentralized by default.** Each Bay owns its own `faktri.yml`, flow, harness choice, triggers, and local secrets. There is no monolithic central pipeline file.
2. **Typed contracts between Bays.** Cross-bay handoffs are validated against JSON Schema Draft 2020-12 on both the producer side (before emission) and consumer side (before execution).
3. **Explicit builder vs. verifier separation.** Probabilistic coding agents belong in `build` stages; `verify` stages must be deterministic, loaded from a trusted base branch, and can never allow failure. No agent approves its own release.
4. **Defense in depth by default (`S1–S21`).** Every action binds to an authenticated principal/role (S1), external data is never code (S2), agents run sandboxed with minimum capability (S3), privilege escalations require admin approval within ceilings (S5), keys live in the OS keystore with rotation/revocation (S6), tools are pinned (S14), approvals bind to frozen digests (S16), and audit logs are hash-chained (S17).
5. **Clear manager chain of command.** Each Factory has a **Factory Manager** (talking only to users, local Bay Managers, and external Factory Managers) and each Bay has a **Bay Manager** (owning its Bay and talking to users and its Factory Manager).
6. **Configurable autonomy per dependency link.** Each dependent Bay decides whether an upstream release triggers `notify`, `approve` (human gate), or `auto` execution — clamped by factory ceilings.
7. **CLI-first, Web-ready.** Every workflow — including direct chat with every manager and pause/resume controls — works from the CLI and local daemon first; the local Web UI is an observability and control layer over the exact same authenticated HTTP/WebSocket API.
8. **Federated, never leaky.** Host factories can pair with, configure (opt-in), and collect reports from remote factories over HTTPS/WebSocket with signed tokens or mTLS — secrets never cross factory boundaries.

---

## Canonical Glossary

| Term | Meaning |
| --- | --- |
| **Factory** | A running FaktriOS host node (laptop, dev box, CI runner, or server) that registers local Bays, runs the daemon/scheduler, stores the durable ledger, and optionally federates with remote Factories. |
| **Factory Manager** | The single manager agent per Factory that configures Bays, wires cross-bay handoffs, and talks **only** to users, local Bay Managers, and paired external Factory Managers. |
| **Bay** | An autonomous project/repository assembly line defined by a `faktri.yml` manifest. |
| **Assembly Line** | An isolated execution slot (`line-1` .. `line-N`) inside a Bay, each backed by its own `git-worktree` and sandbox so parallel tasks never collide (F21). |
| **Bay Task Queue** | Per-Bay FIFO queue storing incoming tasks. Defaults to `execution_mode: queue` (one task at a time, continuous assignment) while `parallel` tasks allocate extra Assembly Lines up to `bay.assembly_lines.max_lines` (F21). |
| **Bay Manager** | The dedicated owner agent for a single Bay. Knows live status, inputs, outputs, and handoff triggers; talks directly to users and its Factory Manager. |
| **Principal / RBAC** | An authenticated human or mapped external identity holding one role (`viewer`, `operator`, `approver`, or `admin`). Required for every mutating API/CLI/chat action. |
| **Governance Profile** | Factory-wide `[security].profile` preset (`solo` default allowing self-approval with `self_approved: true`, or `team` enforcing two-person rule; MCP always capped at `operator`, R1). |
| **Combined Run Review** | Single bound human approval per run (`bay.review.mode: combined`) bundling `protected_paths`, PR merge (`pr_merge_satisfies_review`), and `release`/`deploy` secret authorization (R1, S16). |
| **Trusted Manifest** | SHA-256-pinned `faktri.yml` loaded solely from `bay.repo.trusted_branch`; changes require explicit `faktri trust` approval (S13). |
| **Approval Binding** | Immutable `bound_digest` (SHA-256) and `expires_at` tying each approval decision to the exact payload/commit shown to the approver (S16). |
| **Tamper-Evident Audit Log** | Append-only SHA-256 hash-chained `audit_events` table with Ed25519-signed checkpoints verified by `faktri audit verify` (S17). |
| **Manager Chat** | The unified chat experience (CLI `faktri chat` and Web UI workspace) providing persistent threads to talk to the local Factory Manager, every Bay Manager, and paired external Factory Managers. |
| **Provider Bay** *(Upstream Bay)* | A Bay that emits a typed `release` or `deploy` handoff envelope. Example: `payments-api`. |
| **Dependent Bay** *(Parent Bay)* | A Bay that declares another Bay in `deps:` and is notified when that Provider Bay releases or deploys. Example: `web-app` depends on `payments-api`. |
| **Flow** | The DAG of stages inside a Bay (`build`, `verify`, `gate`, `land`, `release`, `deploy`). |
| **Stage** | One execution unit in a Flow, bound to a single Harness and optional `needs`, `when`, `repair`, `timeout`, `retries`, and `budget`. |
| **Repair Loop** | A bounded `verify → build → verify` feedback loop (`stage.repair`) that writes scrubbed failure diagnostics to read-only `.faktri/run-context/repair-feedback.json` up to `max_rounds`. |
| **Landing** | The `role: land` stage (`builtin/git-land`) turning verified build edits into a deterministic branch, signed commit with provenance trailers, pull request, and optional merge. |
| **Pause Scope** | An operator/admin pause placed on a `factory`, a `bay`, or a single `dep` link (`faktri pause`), queuing incoming handoffs safely as `paused_queued` until resumed. |
| **Result Receipt** | Immutable `faktri.receipt/v1` message sent by a Dependent Bay back to its Provider Bay reporting pass/fail outcome (`"2 of 3 dependents green"`, F6). |
| **Withdrawal** | Third handoff event (`withdraw`) pulling an earlier release and letting dependents cancel queued deliveries or run `role: rollback` stages (F7). |
| **Cascade Preview** | Read-only dry-run (`faktri plan <bay>`) predicting downstream bays, conditions, pauses, and approvals triggered by a release (F8). |
| **Environment Promotion** | Ordered staging-to-production progression with per-environment approval gates and secrets (`environments`, `faktri promote`, F12). |
| **MCP Server** | Authenticated `faktri mcp serve` exposing daemon read/write actions as Model Context Protocol tools and resources (F18). |
| **Bay Template** | Declarative `faktri.template/v1` blueprint (composable `language`, `framework`, `app-type`, and `combo` layers) shipped built-in or supplied by users (F19). |
| **Guided Interview** | Adaptive step-by-step Q&A led by the Factory Manager (create & wire a bay) or Bay Manager (configure/evolve a bay) producing a validated `faktri.yml` diff (F19). |
| **Episodic / Semantic / Procedural Memory** | Scoped 3-tier memory per Bay and per Factory storing concrete run episodes, confidence-weighted facts, and reusable read-only playbooks (F20). |
| **Evolution Proposal** | Threshold-gated, evidence-backed `faktri.evolve/v1` optimization diff reported upward (`Bay Manager → Factory Manager → User`) and evaluated in a trial window (F20). |
| **CI-Only Mode** | Stateless single-binary execution (`--ci`) for `validate`, `check-contracts`, and `plan` in GitHub Actions / GitLab CI with zero daemon or agents (G1). |
| **Contract Adapter** | Offline static parser building output contracts from OpenAPI, Protobuf, GraphQL, or TypeScript `.d.ts` files instead of hand-written JSON Schema (G2). |
| **Downstream Pre-Flight** | Zero-secret pre-release check (`faktri preflight`) running dependents' build/verify against a release candidate so the gate shows `"3 of 3 dependents pass"` (G3). |
| **One-Sided Adoption** | Watching unmanaged external repos/packages (`deps[].external`) via tags, releases, or registries and synthesizing tainted handoff envelopes (G4). |
| **Migration Brief** | Structured `migration_brief` attached to a handoff with what changed, `before`/`after` examples, and schema diff (treated as untrusted data, G5). |
| **Linked Change Set** | One change across several bays that lands as linked PRs merged in dependency order; no release is emitted unless all merged (G6). |
| **Staged Rollout** | Release delivered wave by wave, continuing on green receipts and auto-withdrawing past a failure threshold (G7). |
| **Impact Comment** | Provider PR comment/check listing which dependents would break before merge (G8). |
| **Attestation Export** | in-toto/SLSA (DSSE) and CloudEvents forms of a sealed handoff envelope (G9). |
| **Cascade Trace** | One OpenTelemetry trace from first trigger to last receipt, keyed from `root_run_id` (G10). |
| **Tracker Intake** | Runs started from GitHub Issues, Jira, or Linear tickets with PR-link and receipt write-back (G11). |
| **Dependency Discovery** | `faktri discover` proposals for `deps[]` from `package.json`, `go.mod`, `Cargo.toml` (G12). |
| **ACP Harness** | `type: acp` harness driving any Agent Client Protocol agent through a sandboxed stdio session (G13). |
| **Release Badge** | Daemon-computed line such as `v2.4.0 · 3 of 3 dependents green` (G14). |
| **Harness** | A pluggable runner adapter executing a stage (e.g., `shell`, `docker`, `git-land`, `claude-code`, `codex`, `openhands`, or `custom` JSON-RPC plugin). |
| **Trigger / Channel** | An inbound event source that starts a Bay run (`cli`, `git`, `webhook`, `cron`, `slack`, `discord`, `telegram`, or `bay-handoff`) or an outbound notification target. |
| **Handoff Envelope** | The immutable, JSON-Schema-validated, optionally Ed25519-signed message (`faktri.handoff/v1`) transmitted from a Provider Bay to Dependent Bays. |
| **Run** | A single execution instance of a Bay's Flow, identified by `run_id`, with sandboxed workspace state, logs, provenance, and emitted outputs. |
| **Federation** | The authenticated peer-to-peer or hub-spoke relationship allowing a host Factory to register, trigger, configure (with consent), and aggregate reports from remote Factories. |

> **Terminology note:** In conversation, teams often call a downstream consumer bay the **"parent bay"** (e.g., an application assembly bay notified when a component bay releases). Throughout this specification, **Dependent (Parent) Bay** always means the bay declaring `deps:` and receiving the notification, while **Provider (Upstream) Bay** emits the `release`/`deploy`/`withdraw` event.

---

## Specification Index

| Document | Scope |
| --- | --- |
| [01 — Overview & Domain Model](01-overview-and-domain-model.md) | Vision, problem statement, core entities, dependency graph semantics, run/handoff state machines, v1 non-goals |
| [02 — `faktri.yml` Manifest Specification](02-faktri-yml-spec.md) | Field-by-field reference matching `faktri/v1`, `bay.assembly_lines`, `bay.review`, `bay.template`, `environments`, `budget`, `memory`, `evolve`, walkthrough |
| [03 — Typed Handoff Protocol](03-typed-handoff-protocol.md) | Producer/consumer contracts, CI-only mode (G1), adapters (G2), pre-flight (G3), one-sided adoption (G4), migration briefs (G5), receipts (F6), withdraw (F7), plan (F8), simulate (F9), change sets (G6), staged rollout (G7), impact comment (G8), attestations (G9), tracing (G10), discovery (G12), badge (G14) |
| [04 — Harnesses & Channels](04-harnesses-and-channels.md) | Harness contract, sandboxing, assembly lines & task queueing (F21), trusted verify, repair loops, landing, stage artifacts (F10), monorepo (F11), environments (F12) |
| [05 — Federation & Remote Factories](05-federation-and-remote-factories.md) | Enrollment, key lifecycle (S6), version handshake (F16), HTTPS/WS protocol, S7–S9 controls, offline queue, pause states |
| [06 — CLI & Local Web UI](06-cli-and-web-ui.md) | Phase 1 CLI (auth, keys, trust, audit, data purge, bay create, memory, evolve, plan, doctor, mcp), Phase 4 (M4) Web UI (S18), local API |
| [07 — Roadmap & Tech Stack ADR](07-roadmap-and-tech-stack.md) | Go + embedded React/TS ADR, repo layout, S1–S21 threat model table, `v1-core` vs. `later` scope tier matrix (R5), milestones M0–M4 |
| [08 — Manager Agents & Chat UI](08-manager-agents-and-chat.md) | Factory Manager & Bay Manager hierarchy, guided interviews, evolution reporting, daily digest, CLI & Web Manager Chat UI |
| [09 — Security & Governance](09-security-and-governance.md) | Complete **S1–S21** security controls: auth/RBAC, injection, sandboxing, trusted verify, ceilings, keys, ordering, secrets, redaction, supply chain, bound approvals, audit log, UI safety, limits, threat table |
| [10 — Operations, Platform & MCP](10-operations-platform-and-mcp.md) | F13 cost/delivery metrics & daily budgets, F14 reminders/digest, F15 doctor/backup, F16 handshake, F17 Windows, F18 MCP server |
| [11 — Bay Templates & Guided Onboarding](11-bay-templates-and-onboarding.md) | F19 manual vs. manager-interviewed setup, 3-axis composable templates (`lang × framework × app_type`), built-in & user template precedence |
| [12 — Memory & Governed Self-Evolution](12-memory-and-evolution.md) | F20 3-tier per-bay & per-factory memory, threshold-gated evolution proposals, trial windows, regression revert |

---

## Machine-Readable Schemas & Examples

| File | Description |
| --- | --- |
| [schemas/faktri.v1.schema.json](../../schemas/faktri.v1.schema.json) | Draft 2020-12 JSON Schema for `faktri.yml` |
| [schemas/handoff-envelope.v1.schema.json](../../schemas/handoff-envelope.v1.schema.json) | Draft 2020-12 JSON Schema for `faktri.handoff/v1` envelopes |
| [schemas/handoff-receipt.v1.schema.json](../../schemas/handoff-receipt.v1.schema.json) | Draft 2020-12 JSON Schema for `faktri.receipt/v1` result receipts |
| [schemas/template.v1.schema.json](../../schemas/template.v1.schema.json) | Draft 2020-12 JSON Schema for `faktri.template/v1` composable bay templates |
| [schemas/evolution-proposal.v1.schema.json](../../schemas/evolution-proposal.v1.schema.json) | Draft 2020-12 JSON Schema for `faktri.evolve/v1` evolution proposals |
| [examples/payments-api/faktri.yml](../../examples/payments-api/faktri.yml) | Provider bay example emitting typed `release` and `deploy` outputs |
| [examples/web-app/faktri.yml](../../examples/web-app/faktri.yml) | Dependent (parent) bay depending on local `payments-api` and remote `build-box/design-tokens` |
| [examples/handoff-sample.json](../../examples/handoff-sample.json) | Sample `HandoffEnvelope` emitted by `payments-api` |
| [examples/receipt-sample.json](../../examples/receipt-sample.json) | Sample `HandoffReceipt` returned by `web-app` to `payments-api` |
| [examples/templates/rust-tauri-desktop.template.json](../../examples/templates/rust-tauri-desktop.template.json) | Sample composable `faktri.template/v1` template (`rust` + `tauri` + `desktop`) |
| [examples/evolution-proposal-sample.json](../../examples/evolution-proposal-sample.json) | Sample `faktri.evolve/v1` proposal reported by `web-app` Bay Manager |
