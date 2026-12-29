# FaktriOS Specification Suite

**Version:** `0.1.0-draft`  
**Status:** Draft for review and iteration  
**Updated:** 2026-12-29

FaktriOS is a decentralized, federated **Software Factory-as-a-Service** framework. Teams define independent project assembly lines (**Bays**) in `faktri.yml`, staff each Factory and Bay with dedicated **Manager Agents**, plug in any execution **Harness** (AI coding agents or deterministic tools) and inbound/outbound **Channel**, and wire **typed JSON Schema output-to-input handoffs** across dependent repositories — locally on a single machine or across federated remote factories.

---

## Guiding Design Principles

1. **Decentralized by default.** Each Bay owns its own `faktri.yml`, flow, harness choice, triggers, and local secrets. There is no monolithic central pipeline file.
2. **Typed contracts between Bays.** Cross-bay handoffs are validated against JSON Schema Draft 2020-12 on both the producer side (before emission) and consumer side (before execution).
3. **Explicit builder vs. verifier separation.** Probabilistic coding agents belong in `build` stages; `verify` stages must be deterministic checks or human `gate` approvals. No agent approves its own release.
4. **Clear manager chain of command.** Each Factory has a **Factory Manager** (talking only to users, local Bay Managers, and external Factory Managers) and each Bay has a **Bay Manager** (owning its Bay and talking to users and its Factory Manager).
5. **Configurable autonomy per dependency link.** Each dependent Bay decides whether an upstream release triggers `notify`, `approve` (human gate), or `auto` execution.
6. **CLI-first, Web-ready.** Every workflow — including direct chat with every manager — works from the CLI and local daemon first; the local Web UI is an observability and control layer over the exact same HTTP/WebSocket API.
7. **Federated, never leaky.** Host factories can pair with, configure (opt-in), and collect reports from remote factories over HTTPS/WebSocket with signed tokens or mTLS — secrets never cross factory boundaries.

---

## Canonical Glossary

| Term | Meaning |
| --- | --- |
| **Factory** | A running FaktriOS host node (laptop, dev box, CI runner, or server) that registers local Bays, runs the daemon/scheduler, stores the durable ledger, and optionally federates with remote Factories. |
| **Factory Manager** | The single manager agent per Factory that configures Bays, wires cross-bay handoffs, and talks **only** to users, local Bay Managers, and paired external Factory Managers. |
| **Bay** | An autonomous project/repository assembly line defined by a `faktri.yml` manifest. |
| **Bay Manager** | The dedicated owner agent for a single Bay. Knows live status, inputs, outputs, and handoff triggers; talks directly to users and its Factory Manager. |
| **Manager Chat** | The unified chat experience (CLI `faktri chat` and Web UI workspace) providing persistent threads to talk to the local Factory Manager, every Bay Manager, and paired external Factory Managers. |
| **Provider Bay** *(Upstream Bay)* | A Bay that emits a typed `release` or `deploy` handoff envelope. Example: `payments-api`. |
| **Dependent Bay** *(Parent Bay)* | A Bay that declares another Bay in `deps:` and is notified when that Provider Bay releases or deploys. Example: `web-app` depends on `payments-api`. |
| **Flow** | The DAG of stages inside a Bay (`build`, `verify`, `gate`, `release`, `deploy`). |
| **Stage** | One execution unit in a Flow, bound to a single Harness and optional `needs`, `timeout`, `retries`, and `budget`. |
| **Harness** | A pluggable runner adapter executing a stage (e.g., `shell`, `docker`, `claude-code`, `codex`, `openhands`, or `custom` JSON-RPC plugin). |
| **Trigger / Channel** | An inbound event source that starts a Bay run (`cli`, `git`, `webhook`, `cron`, `slack`, `discord`, `telegram`, or `bay-handoff`) or an outbound notification target. |
| **Handoff Envelope** | The immutable, JSON-Schema-validated, optionally Ed25519-signed message (`faktri.handoff/v1`) transmitted from a Provider Bay to Dependent Bays. |
| **Run** | A single execution instance of a Bay's Flow, identified by `run_id`, with isolated workspace state, logs, provenance, and emitted outputs. |
| **Federation** | The authenticated peer-to-peer or hub-spoke relationship allowing a host Factory to register, trigger, configure (with consent), and aggregate reports from remote Factories. |

> **Terminology note:** In conversation, teams often call a downstream consumer bay the **"parent bay"** (e.g., an application assembly bay notified when a component bay releases). Throughout this specification, **Dependent (Parent) Bay** always means the bay declaring `deps:` and receiving the notification, while **Provider (Upstream) Bay** emits the `release`/`deploy` event.

---

## Specification Index

| Document | Scope |
| --- | --- |
| [01 — Overview & Domain Model](01-overview-and-domain-model.md) | Vision, problem statement, core entities, dependency graph semantics, run/handoff state machines, v1 non-goals |
| [02 — `faktri.yml` Manifest Specification](02-faktri-yml-spec.md) | Field-by-field reference matching `faktri/v1`, expression syntax, reaction modes, debounce/concurrency, walkthrough |
| [03 — Typed Handoff Protocol](03-typed-handoff-protocol.md) | Producer emission, consumer ingestion, `HandoffEnvelope` format, static compatibility checks, presets, SQLite ledger & replay |
| [04 — Harnesses & Channels](04-harnesses-and-channels.md) | Harness JSON-RPC adapter contract, built-in harnesses, builder/verifier rule, workspace isolation, budgets, trigger/notification channels |
| [05 — Federation & Remote Factories](05-federation-and-remote-factories.md) | Enrollment/pairing, HTTPS REST + WebSocket protocol, Ed25519 tokens & mTLS, reporting, opt-in remote config, offline queue, secret isolation |
| [06 — CLI & Local Web UI](06-cli-and-web-ui.md) | Phase 1 CLI command tree, `--json` contract, exit codes, Phase 2 `faktri ui` SPA views, local HTTP/WS API |
| [07 — Roadmap & Tech Stack ADR](07-roadmap-and-tech-stack.md) | Go + embedded React/TS ADR, repo layout, threat model & governance table, milestones M0–M4 |
| [08 — Manager Agents & Chat UI](08-manager-agents-and-chat.md) | Factory Manager & Bay Manager hierarchy, `faktri.msg/v1` inter-manager protocol, autonomy levels, CLI & Web Manager Chat UI |

---

## Machine-Readable Schemas & Examples

| File | Description |
| --- | --- |
| [schemas/faktri.v1.schema.json](../../schemas/faktri.v1.schema.json) | Draft 2020-12 JSON Schema for `faktri.yml` |
| [schemas/handoff-envelope.v1.schema.json](../../schemas/handoff-envelope.v1.schema.json) | Draft 2020-12 JSON Schema for `faktri.handoff/v1` envelopes |
| [examples/payments-api/faktri.yml](../../examples/payments-api/faktri.yml) | Provider bay example emitting typed `release` and `deploy` outputs |
| [examples/web-app/faktri.yml](../../examples/web-app/faktri.yml) | Dependent (parent) bay depending on local `payments-api` and remote `build-box/design-tokens` |
| [examples/handoff-sample.json](../../examples/handoff-sample.json) | Sample `HandoffEnvelope` emitted by `payments-api` |
