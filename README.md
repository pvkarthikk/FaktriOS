# FaktriOS

Software Factory-as-a-Service framework: define multi-project assembly lines in `faktri.yml` and wire typed output-to-input handoffs across dependent repos.

## Core Concepts

- **Bays (`faktri.yml`):** Each project or repository defines its own autonomous assembly line — stages, execution harnesses, inbound triggers, typed outputs, and policies.
- **Pluggable Harnesses & Channels:** Mix AI coding agents (`claude-code`, `codex`, `openhands`), deterministic tools (`shell`, `docker`), custom JSON-RPC plugins, and triggers (`cli`, `git`, `webhook`, `cron`, `slack`, `discord`, `telegram`). Builder and verifier stages stay explicitly separated.
- **Typed Cross-Bay Handoffs:** Provider bays emit JSON Schema (Draft 2020-12) validated `release`/`deploy` envelopes (`faktri.handoff/v1`). Dependent ("parent") bays validate incoming payloads, map fields, and react per link (`notify`, `approve`, or `auto`).
- **Federated Remote Factories:** Pair a host factory with remote PCs or servers over HTTPS/WebSocket (Ed25519-signed tokens or mTLS) for cross-factory dependencies, live reporting, offline store-and-forward delivery, and opt-in remote configuration — while keeping secrets strictly local.
- **CLI-First, Local Web UI:** Start with the `faktri` CLI and local daemon, then layer an embedded local Web UI (`faktri ui`) over the same API.

## Specification (`0.1.0-draft`)

Start with the [Specification Index](docs/spec/README.md) or jump straight to a module:

- [01 — Overview & Domain Model](docs/spec/01-overview-and-domain-model.md)
- [02 — `faktri.yml` Manifest Specification](docs/spec/02-faktri-yml-spec.md)
- [03 — Typed Handoff Protocol](docs/spec/03-typed-handoff-protocol.md)
- [04 — Harnesses & Channels](docs/spec/04-harnesses-and-channels.md)
- [05 — Federation & Remote Factories](docs/spec/05-federation-and-remote-factories.md)
- [06 — CLI & Local Web UI](docs/spec/06-cli-and-web-ui.md)
- [07 — Roadmap & Tech Stack ADR](docs/spec/07-roadmap-and-tech-stack.md)

## Schemas & Examples

- [schemas/faktri.v1.schema.json](schemas/faktri.v1.schema.json) — Draft 2020-12 schema for `faktri.yml`
- [schemas/handoff-envelope.v1.schema.json](schemas/handoff-envelope.v1.schema.json) — Draft 2020-12 schema for `faktri.handoff/v1`
- [examples/payments-api/faktri.yml](examples/payments-api/faktri.yml) — Provider bay example
- [examples/web-app/faktri.yml](examples/web-app/faktri.yml) — Dependent (parent) bay example (local + remote deps)
- [examples/handoff-sample.json](examples/handoff-sample.json) — Sample `HandoffEnvelope`
