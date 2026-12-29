# `core-only` reference example (v1-core only)

Two bays, `api-service` (provider) and `web-client` (consumer), that use **only `v1-core` capabilities** from the tier matrix in [07 — Roadmap](../../docs/spec/07-roadmap-and-tech-stack.md#4-scope-tier-matrix-v1-core-vs-later-r5). This is the example the M1/M2 exit tests run.

Included: combined review, pinned container sandbox with `network_by_role`, repair loop, `pr-only` landing with `wait_for_merge`, serial queue with `queue_gate` (`wait-merge` on the provider, `stack` on the consumer) and `on_conflict: rebase`, typed handoff with an OpenAPI adapter, `mode: approve` dependency, pre-flight, receipts, budgets, local Bay Manager, `cli` and `git` (polling) triggers, `cli:stdout` notifications.

Deliberately **not** used: environments (F12), monorepo `paths` (F11), `withdraw` (F7), reminders and digest (F14), memory and evolve (F20), Slack/Discord/Telegram, federation or remote deps, templates catalog (F19), MCP (F18), staged rollout, change sets, attestations, telemetry.

Check it: `faktri validate examples/core-only/api-service/faktri.yml --tier v1-core` (fails if a manifest uses a `later` feature).

The richer [`payments-api`](../payments-api/faktri.yml) and [`web-app`](../web-app/faktri.yml) manifests are **full-feature showcases** and are not used for v1-core exit tests.
