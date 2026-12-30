# FaktriOS

**Run multi-repo software delivery like a real factory — staffed by Manager Agents and wired by typed contracts.**

FaktriOS is an open framework for turning disconnected repositories, coding agents, and CI pipelines into coordinated assembly lines. Each project runs as an autonomous **Bay**, every Factory and Bay has its own **Manager Agent** you can chat with directly, and every release passes a verified handoff to the projects that depend on it.

---

## The Problem

Shipping software rarely happens inside one repository. Modern teams build across APIs, SDKs, frontends, shared design systems, and multiple machines — and today that coordination breaks down in predictable ways:

- **AI agents speed up one repo, not the whole system.** A coding agent can open a PR in minutes, but someone still has to manually track which dependent repos need updating.
- **Cross-repo handoffs are fragile.** Webhooks pass bare commit SHAs or untyped blobs, turning upstream releases into guesswork, broken builds, and Slack triage.
- **Tooling locks you in.** Every repo has different needs — Claude Code for one, Codex for another, plain Docker or shell scripts for a third — with no clean layer tying them together.
- **Everything is scattered across machines.** Laptops, LAN build boxes, and cloud servers run isolated loops with no shared visibility, accountability, or clear chain of command.

---

## The Solution

FaktriOS brings structure, ownership, and conversation to multi-repo delivery:

- **Factory Manager** — One coordinator per factory. It configures bays, wires cross-bay handoffs, talks with you and external Factory Managers, and delegates exclusively to Bay Managers.
- **Bay Managers** — One dedicated owner per repository ("Bay"). Each Bay Manager owns its project, knows its live status, inputs, outputs, and handoff triggers, and talks directly with both you and the Factory Manager.
- **Typed Handoffs & Pause Controls** — When a bay releases or deploys, it passes a schema-verified contract to dependent bays with conditional filtering and multi-upstream sync. Each link chooses to **notify**, **wait for approval**, or **run automatically** — and you can pause a factory, bay, or single link anytime while handoffs queue safely.
- **10-Minute CI-Only Mode & Native Contract Adapters (`G1–G2`)** — Run `faktri check-contracts --ci` and `faktri plan <provider-bay-id> --ci` inside GitHub Actions or GitLab CI with zero daemon and zero agents, generating contracts directly from OpenAPI, Protobuf, GraphQL, or TypeScript `.d.ts` files.
- **Pre-Release Downstream Pre-Flight & Migration Briefs (`G3, G5`)** — Test every dependent bay against the release candidate *before* releasing (`"3 of 3 dependents pass"` right on the gate), and ship breaking changes with a structured diff and before/after migration brief.
- **One-Sided Adoption (`G4`)** — Depend on repos and packages that don't have `faktri.yml` yet by watching their Git tags, GitHub/GitLab releases, or npm/PyPI/crates/Go registries.
- **Linked Changes, Staged Rollouts & PR Impact (`G6–G8`)** — One change across several repos lands as linked PRs merged in dependency order. Release to one dependent first, continue on a green receipt, and withdraw automatically past a failure threshold. Every provider PR shows which dependents would break *before* merge.
- **Standards & Observability (`G9–G10`, `G14`)** — Export each release as an in-toto / SLSA attestation or CloudEvents, follow one OpenTelemetry trace from the first trigger to the last receipt, and share a one-line status like `v2.4.0, 3 of 3 dependents green`.
- **Meets You Where You Work (`G11–G13`)** — Start runs from GitHub issues (Jira and Linear next), let `faktri discover` propose your dependency links, and bring any coding agent that speaks the Agent Client Protocol.
- **Guided Setup & Composable Templates** — Write `faktri.yml` by hand or let your Factory/Bay Manager interview you step-by-step using built-in or custom templates across languages (Go, Rust, TS/JS, Python, C++, and more), frameworks, and app types (web, API, desktop, CLI, TUI, VS Code extensions, and more).
- **Self-Repairing & PR-Ready Flows** — Mix AI coding agents and deterministic build/test tools inside the same flow, with bounded verify-to-build repair loops and clean branch/PR landing built in.
- **Queued Tasks & Parallel Assembly Lines** — Assign tasks continuously to any bay. By default they queue and run one-by-one in FIFO order; mark a task `parallel` and the bay spins up another isolated `git-worktree` assembly line up to your configured maximum.
- **Memory & Self-Evolution** — Every Bay and Factory keeps its own episodic, semantic, and procedural memory. Once real run evidence crosses your thresholds, Bay Managers report concrete optimizations to the Factory Manager, which presents them to you with evidence, projected impact, and an exact diff — never silently changing rules on its own.
- **Security by Default (`S1–S21`)** — Pick a **`solo`** or **`team`** governance profile with one combined review per run, role-based logins, pinned container toolchains with per-stage-role network rules, OS-keystore credentials, bound approvals, universal secret redaction, a hash-chained audit log, and admin approval for any privilege increase.
- **Federated Across Machines** — Pair factories running on laptops, team build boxes, and cloud servers over encrypted connections, with offline queueing and strict secret isolation so credentials never leave home.

---

## How It Works

```mermaid
flowchart TB
    User["You (CLI / Web Chat UI)"]
    ExtFM["External Factory Manager (Remote PC / Server)"]

    subgraph Factory["Your Factory"]
        FM["Factory Manager"]
        BM1["Bay Manager (payments-api)"]
        BM2["Bay Manager (web-app)"]
        Bay1["Bay: payments-api"]
        Bay2["Bay: web-app"]
    end

    User <-->|"Chat"| FM
    User <-->|"Direct Chat"| BM1
    User <-->|"Direct Chat"| BM2
    FM <-->|"Federation"| ExtFM
    FM <-->|"Configure & Coordinate"| BM1
    FM <-->|"Configure & Coordinate"| BM2
    BM1 --> Bay1
    BM2 --> Bay2
    Bay1 -. "Verified release handoff" .-> BM2
```

### A Day in FaktriOS

1. **You ask your Factory Manager** to connect `web-app` to `payments-api` so every API release asks for approval before updating the frontend.
2. **The Factory Manager delegates** to both Bay Managers — configuring the output contract on `payments-api` and the approval-gated handoff trigger on `web-app`.
3. **When `payments-api` ships**, its Bay Manager runs deterministic tests, verifies the release contract, seals a typed handoff, and alerts `web-app`'s Bay Manager.
4. **You chat right with `web-app`'s Bay Manager**, review the exact version and breaking-change summary, hit **Approve**, and let it update, test, and deploy a preview — while keeping full history and replayability.

> **New here?** Walk through realistic commands, sample inputs, and terminal outputs in the **[FaktriOS User Guide (`USERGUIDE.md`)](USERGUIDE.md)**.

---

## Talk to Every Manager

FaktriOS is built around a **unified Chat UI for all managers** — starting in the terminal (CLI) and expanding into a self-hosted local Web Command Center:

- **Chat with your Factory Manager** to configure bays, wire handoffs, check factory-wide health, or coordinate across paired remote factories.
- **Chat directly with any Bay Manager** to inspect live runs, inputs, outputs, handoff triggers, logs, and approvals for the bay it owns.
- **Chat with External Factory Managers** through your local Factory Manager to track remote releases and coordinate cross-machine workflows.
- **Full transparency** — inspect every message between managers, review proposed config diffs and memory-backed optimizations before they apply, and stay in control with configurable autonomy (`assist`, `supervised`, or `autonomous`).

---

## Roadmap at a Glance

| Phase | Milestone | Focus |
| --- | --- | --- |
| **Phase 0** | Spec & Schemas *(Current)* | Complete design specification, schemas, and reference examples |
| **Phase 1** | CLI, Single-Bay & Bay Manager | Local runner, deterministic verification, `git-worktree` isolation, `faktri chat <bay-id>` |
| **Phase 2** | Typed Handoffs & Factory Manager | Verified cross-bay handoffs, Factory Manager coordination, coding agent harnesses |
| **Phase 3** | Channels & Remote Federation | Git/chat/cron triggers, paired remote factories, offline delivery queue |
| **Phase 4** | Local Web UI & Manager Chat | Embedded browser dashboard with multi-manager chat, live DAG, approvals, and log streaming |

---

## Technical Specification & Reference

Ready to start using FaktriOS or dive into the architecture, schemas, and protocol details?

- **[User Guide (`USERGUIDE.md`)](USERGUIDE.md)** — End-to-end hands-on walkthrough with sample inputs and outputs
- **[Phased Go Implementation Plan (`docs/plan/README.md`)](docs/plan/README.md)** — 8-phase Go **Cordis plugin architecture** plan (`v0.1.1`–`v1.3.0`, ref DeepSeek Harness) with detailed acceptance criteria and tag-triggered Windows `.exe` / cross-platform releases
- **[Specification Index (`0.1.0-draft`)](docs/spec/README.md)** — Glossary, guiding principles, and full doc map
  - [01 — Overview & Domain Model](docs/spec/01-overview-and-domain-model.md)
  - [02 — `faktri.yml` Manifest Specification](docs/spec/02-faktri-yml-spec.md)
  - [03 — Typed Handoff Protocol](docs/spec/03-typed-handoff-protocol.md)
  - [04 — Harnesses & Channels](docs/spec/04-harnesses-and-channels.md)
  - [05 — Federation & Remote Factories](docs/spec/05-federation-and-remote-factories.md)
  - [06 — CLI & Local Web UI](docs/spec/06-cli-and-web-ui.md)
  - [07 — Roadmap & Tech Stack ADR](docs/spec/07-roadmap-and-tech-stack.md)
  - [08 — Manager Agents & Chat UI](docs/spec/08-manager-agents-and-chat.md)
  - [09 — Security & Governance](docs/spec/09-security-and-governance.md)
  - [10 — Operations, Platform & MCP](docs/spec/10-operations-platform-and-mcp.md)
  - [11 — Bay Templates & Guided Onboarding](docs/spec/11-bay-templates-and-onboarding.md)
  - [12 — Memory & Governed Self-Evolution](docs/spec/12-memory-and-evolution.md)
- **JSON Schemas:** [faktri.v1.schema.json](schemas/faktri.v1.schema.json) · [handoff-envelope.v1.schema.json](schemas/handoff-envelope.v1.schema.json) · [handoff-receipt.v1.schema.json](schemas/handoff-receipt.v1.schema.json) · [template.v1.schema.json](schemas/template.v1.schema.json) · [evolution-proposal.v1.schema.json](schemas/evolution-proposal.v1.schema.json)
- **Examples:** [payments-api/faktri.yml](examples/payments-api/faktri.yml) · [web-app/faktri.yml](examples/web-app/faktri.yml) · [handoff-sample.json](examples/handoff-sample.json) · [receipt-sample.json](examples/receipt-sample.json) · [evolution-proposal-sample.json](examples/evolution-proposal-sample.json) · [rust-tauri-desktop.template.json](examples/templates/rust-tauri-desktop.template.json)
