# FaktriOS User Guide

A practical, end-to-end guide to running multi-repo delivery with **FaktriOS** — from bootstrapping your factory and creating bays to watching typed handoffs, Manager chats, remote machines, and governed self-evolution in action.

> **Status:** FaktriOS is currently in the **`0.1.0-draft` Specification Phase**. The commands, inputs, and outputs below match the exact target CLI, manifest, handoff, evolution, and MCP contracts documented in [`docs/spec/`](docs/spec/README.md) and [`examples/`](examples/).

---

## Table of Contents

1. [Quick Start: Initialize & Log In](#1-quick-start-initialize--log-in)
2. [Create Your First Bays (Guided Interview or Manual)](#2-create-your-first-bays-guided-interview-or-manual)
3. [Inspect the Graph, Check Contracts, Preview Cascade & Simulate](#3-inspect-the-graph-check-contracts-preview-cascade--simulate)
4. [Run a Bay End-to-End (Repair Loop, Landing PR, Approval & Receipt)](#4-run-a-bay-end-to-end-repair-loop-landing-pr-approval--receipt)
5. [Talk to Your Managers](#5-talk-to-your-managers)
6. [Day-to-Day Controls (Pause, Withdraw, Promote, Metrics, Recovery)](#6-day-to-day-controls-pause-withdraw-promote-metrics-recovery)
7. [Connect a Remote Factory PC](#7-connect-a-remote-factory-pc)
8. [Memory & Self-Evolution in Practice](#8-memory--self-evolution-in-practice)
9. [Web UI & IDE MCP Integration](#9-web-ui--ide-mcp-integration)

---

## 1. Quick Start: Initialize & Log In

Every FaktriOS action is attributed to a logged-in principal with an RBAC role (`viewer`, `operator`, `approver`, or `admin`).

### Initialize the admin account & start the daemon

```bash
$ faktri admin init --user karthik --profile solo
Initialized factory "laptop-main" at ~/.faktri
Profile: solo (allow_self_approval: true, combined_review: true, max_dep_mode: auto)
Created admin principal: usr_karthik (role: admin)
Generated factory signing key: ed25519:laptop-main:2026-01
Offline break-glass recovery key (save once, never shown again): fkr_9a7c...4d2e
Stored credentials in OS keychain.

$ faktri daemon start
FaktriOS daemon running (pid 18421)
  CLI socket : ~/.faktri/faktri.sock (mode 0600)
  Web UI     : http://127.0.0.1:7421 (login required)
```

> **Shared / team factories:** Pass `--profile team` to enforce strict two-person review (`allow_self_approval: false`) while still keeping one combined review per run. MCP sessions remain capped at `operator` in both profiles.

### Log in and verify your session

```bash
$ faktri login --user karthik
Authenticated as usr_karthik (Karthik) — role: admin
Session stored in OS keychain (auth_method: cli-session).

$ faktri whoami
principal_id : usr_karthik
display_name : Karthik
role         : admin
factory_id   : laptop-main
auth_method  : cli-session
```

You can also add teammates with scoped roles:

```bash
$ faktri users add priya --role approver
Added principal usr_priya (role: approver).

$ faktri users link-chat priya slack:U07PRIYA92
Linked usr_priya <-> slack:U07PRIYA92.
```

---

## 2. Create Your First Bays (Guided Interview or Manual)

You can set up a Bay either by letting the **Factory Manager** interview you (using built-in or custom templates across languages, frameworks, and app types) or by authoring `faktri.yml` directly.

### Option A — Guided Interview (`faktri bay create --guided`)

```bash
$ faktri bay create --guided
Factory Manager: Let's set up a new Bay. Pick a combo or template:
  1. go/chi/api
  2. typescript/nextjs/web
  3. rust/tauri/desktop
  4. python/fastapi/api
  5. Browse all built-in & user templates (faktri template list)
> 3

Factory Manager: Matched template "rust-tauri-desktop" (lang: rust, framework: tauri, app: desktop).
? Bay id: desktop-companion
? Repository path or URL: ~/code/desktop-companion
? Default branch: main
? Upstream dependencies (comma-separated, or none): payments-api
? Reaction mode for payments-api (notify / approve / auto): approve
? Preferred coding agent harness (claude-code / codex / opencode / none): claude-code
? Manager autonomy (assist / supervised / autonomous): supervised

Factory Manager: Here is the proposed manifest diff for desktop-companion/faktri.yml:
  + apiVersion: faktri/v1
  + bay.id: desktop-companion
  + workspace.sandbox.isolation: container
  + deps[0]: payments-api (on: [release], mode: approve)
  + flow: [implement -> verify-cargo -> land-pr -> release-gate -> publish-release]
  + memory.enabled: true
  + evolve.enabled: true

Validation: PASS (schema valid, S2/S3/S4 checks green, no DAG cycles).
Apply and register Bay "desktop-companion"? [y/N] y
Created desktop-companion/faktri.yml and registered bay "desktop-companion".
Bay Manager "desktop-companion" is now online. Run: faktri chat desktop-companion
```

Browse or add your own team templates anytime:

```bash
$ faktri template list
ID                      LANG        FRAMEWORK  APP_TYPE   SOURCE
rust-tauri-desktop      rust        tauri      desktop    builtin
go-chi-api              go          chi        api        builtin
ts-nextjs-web           typescript  nextjs     web        builtin
py-fastapi-api          python      fastapi    api        builtin
acme-service-baseline   go          chi        api        factory
```

### Option B — Manual Registration & Validation

When you already have `faktri.yml` files (including inside a monorepo):

```bash
$ faktri register --scan ~/code/acme-monorepo
Found 2 manifests:
  - services/payments-api/faktri.yml  -> registered bay "payments-api"
  - apps/web-app/faktri.yml           -> registered bay "web-app"

$ faktri validate --all --strict
PASS  payments-api   (faktri/v1, S2/S3/S4 clean, sandbox: container)
PASS  web-app        (faktri/v1, S2/S3/S4 clean, sandbox: container)
DAG check: 2 bays, 1 local link, 1 remote link, 0 cycles.
```

> **Note on S2 Safety:** `faktri validate` rejects any `${inputs.*}`, `${deps.*}`, or `${trigger.*}` interpolation inside shell `command` or agent `prompt` fields with **exit code 2**. External values always enter stages through the read-only JSON file `.faktri/run-context/inputs.json`.

---

## 3. Inspect the Graph, Check Contracts, Preview Cascade & Simulate

Before shipping a real release, inspect dependencies, verify schemas, preview downstream impact, and simulate payloads safely.

### View the multi-factory dependency graph

```bash
$ faktri graph --include-remote
[laptop-main]
  payments-api ──(release, withdraw | mode: approve)──> web-app

[build-box] (remote: online, proto v1)
  build-box/design-tokens ──(deploy | mode: auto | when: prod)──> web-app
```

### Check cross-bay contracts

```bash
$ faktri check-contracts payments-api
Checking provider "payments-api" output "release" v1.2.0 against 1 dependent...
  OK  web-app (payments): required [api_version, openapi_url, sdk_package] satisfied.
      optional [breaking_changes] matched (boolean).
Result: 0 breaking changes.
```

### Preview the blast radius (`faktri plan`)

```bash
$ faktri plan payments-api --event release
Cascade preview for payments-api (event: release)
  1. payments-api  [run]     build -> verify -> land -> gate(approver) -> release
  2. web-app       [approve] awaits approval on link payments-api->web-app
                             stages: sync-deps -> verify-build -> land-pr -> deploy-preview
  (skipped) web-app/verify-breaking-migration (when: breaking_changes == true)

Required approvals: 2 (payments-api:release-approval, link:payments-api->web-app)
Active pauses     : none
```

### Simulate a handoff without a real upstream release

Create a sample payload file `mock-payments-release.json`:

```json
{
  "api_version": "2.5.0",
  "openapi_url": "https://releases.acme.dev/payments-api/v2.5.0/openapi.json",
  "sdk_package": "@acme/payments-sdk@2.5.0",
  "breaking_changes": true
}
```

Run a dry, isolated simulation against `web-app`:

```bash
$ faktri simulate-handoff web-app --from payments --payload mock-payments-release.json
Simulation run sim-20261229-0011 started (no real handoffs, receipts, or PR merges).
  contract check : PASS
  when filters   : sync-deps=RUN, verify-breaking-migration=RUN, rollback-payments=SKIP
  sandbox        : container (read-only .faktri/run-context/inputs.json hydrated)
  verify-build   : PASS (41s)
  verify-mig     : PASS (18s)
Simulation completed cleanly. Use faktri logs sim-20261229-0011 for full output.
```

### 10-Minute CI-Only Tryout (No Daemon, No Agents — G1, G2)

Before installing the daemon or enabling agents, validate contracts and preview cascades directly in GitHub Actions or GitLab CI using your existing OpenAPI/protobuf/GraphQL/TypeScript specs:

```bash
$ faktri check-contracts --ci --manifests "./**/faktri.yml" --format github
::notice file=examples/payments-api/faktri.yml::payments-api -> web-app contract PASS (adapter: openapi, breaking_changes: true)

$ faktri plan --ci --manifests "./**/faktri.yml" --bay payments-api --event release
Cascade preview for payments-api (event: release)
  1. payments-api  [run]      build -> verify -> land -> preflight -> release
  2. web-app       [approve]  adapter: openapi (migration brief attached)
                              (note: web-app also watches external npm dep stripe-sdk)
```

### Run Downstream Pre-Flight & Inspect Migration Brief (G3, G5)

Before publishing a breaking release, verify every dependent against the release candidate and inspect the attached migration brief:

```bash
$ faktri preflight payments-api --output release
Running downstream pre-flight for payments-api (release candidate 2.4.0)...
  [1/1] web-app  (sync-deps -> verify-build)  PASS  38.4s
Pre-flight scorecard: 1 of 1 dependents pass (attached to release gate).

Migration brief (breaking: true, adapter: openapi):
  - endpoint_changed: POST /v2/charges
    Before: header Idempotency-Key optional
    After : header Idempotency-Key required (400 on missing header)
```

### Across Repos: Linked Changes, Staged Rollout & PR Impact (G6, G7, G8)

One change that spans two repos, tracked as a **change set**:

```bash
$ faktri changeset create --title "Require Idempotency-Key" --bays payments-api,web-app
Change set cs_01JGF8Z4 created (2 bays, merge order: payments-api -> web-app)
  payments-api  run-20261229-0042  PR #418  verify PASSED   awaiting bundle review
  web-app       run-20261229-0044  PR #842  verify PASSED   awaiting bundle review
  pre-flight (set heads together): 1 of 1 dependents pass

$ faktri approve apr_9001 --note "Reviewed both PRs"
Approved change_set_review apr_9001 (bound to 2 member digests).
  merged payments-api#418 -> checks green -> merged web-app#842
  Releases were held until both merged; emitting handoffs in dependency order.
```

If `web-app#842` had failed after `payments-api#418` merged, no release would be emitted, the remaining PR would be held, and a **revert PR draft** would wait for your approval.

Release to one dependent first and let receipts decide (illustrated for a provider with three dependents):

```bash
$ faktri rollout payments-api status --release v2.4.0
Rollout v2.4.0 (staged, auto_withdraw: on, max_failed: 1)
  wave canary  [web-app]   delivered  receipt: succeeded  soak 30m done
  wave rest    [mobile-app, admin-ui]  continuing now (2 bays)
```

If a receipt in a wave fails, the rest is stopped and a `withdraw` event is sent to the bays already notified.

The provider's pull request shows the blast radius before merge:

```markdown
<!-- faktri-impact -->
### FaktriOS impact: payments-api#418
| Dependent | Result | Detail |
| --- | --- | --- |
| web-app | breaking | POST /v2/charges now requires header `Idempotency-Key` |
| admin-ui | ok | no affected symbols |
Required approvals: 2 · Release badge after merge: pending
```

### Trust & Standards: Attestation, Trace, Badge (G9, G10, G14)

```bash
$ faktri attest export 01JGF9A8M3K2Q7W9X5Z1B4C6D8 --format in-toto-slsa-v1 --out release.intoto.jsonl
Wrote DSSE-signed in-toto Statement v1 (predicateType slsa.dev/provenance/v1, key ed25519:laptop-main:2026-01)
$ faktri attest verify release.intoto.jsonl
Signature OK · subjects: 2 · builder: faktri://laptop-main (no SLSA level claimed)

$ faktri trace run-20261229-0042
cascade 4bf92f35... (3 spans per bay, 1 receipt)
  payments-api   run-20261229-0042     4m51s  $0.42
  └ handoff -> web-app approve wait      2m10s
    web-app      run-20261229-0058     3m08s  $0.19
    └ receipt: succeeded

$ faktri badge payments-api --release v2.4.0
payments-api v2.4.0 · 1 of 1 dependents green
```

### Reach: Tickets, Discovery & Any Agent (G11, G12, G13)

Label a GitHub issue `faktri` and a run starts. The PR link and the result come back as ticket comments:

```text
acme/payments-api#512  [label added: faktri by karthik]
  faktri: queued run-20261229-0061 (queue position 1)
  faktri: PR opened https://github.com/acme/payments-api/pull/431
  faktri: succeeded · release v2.4.1 · 1 of 1 dependents green
```

Let FaktriOS propose your dependency wiring:

```bash
$ faktri discover --all
Proposals (nothing written):
  1. web-app  -> payments-api  (alias payments, on: release, mode: notify)  confidence: high
       evidence: apps/web-app/package.json:23 "@acme/payments-sdk" published by payments-api
  2. admin-ui -> payments-api  (alias payments, on: release, mode: notify)  confidence: medium
       evidence: apps/admin-ui/package.json:19 (version match only)
Review a diff with: faktri discover --bay web-app --apply
```

Use any agent that speaks the Agent Client Protocol:

```yaml
harnesses:
  any-agent:
    type: acp
    command: /opt/agents/acp-agent
    plugin_sha256: 7d3f1a9c5b2e8f4a6c0d9e1b3a5c7f2e4d6b8a0c1e3f5a7b9d2c4e6f8a0b1c3d
    provider: openai
    acp:
      permission_policy: allow-workspace-edits   # answered by policy, never by a chat prompt
```

---

## 4. Run a Bay End-to-End (Repair Loop, Landing PR, Approval & Receipt)

### Sample input: `task.json`

```json
{
  "task": "Add idempotency-key validation to POST /v2/charges and bump SDK to 2.4.0",
  "breaking_changes": false
}
```

### Trigger a run on `payments-api`

```bash
$ faktri run payments-api --input @task.json --wait
Run run-20261229-0042 started for payments-api (profile: solo, sandbox: toolchain-node22@sha256:..., network_by_role)

  [1/4] implement        (claude-code)  Round 1  SUCCEEDED  51.4s  (egress: api.anthropic.com)
  [2/4] verify-tests     (ci-shell)     Round 1  FAILED     14.2s  (TestChargeIdempotency missing header check)
        -> repair loop round 2/3 dispatched to implement with scrubbed test feedback
  [1/4] implement        (claude-code)  Round 2  SUCCEEDED  42.8s
  [2/4] verify-tests     (ci-shell)     Round 2  SUCCEEDED  14.3s  (egress: registry.npmjs.org)
  [3/4] land-pr          (git-land)     Round 1  AWAITING_MERGE
        -> PR opened: https://github.com/acme/payments-api/pull/418
        -> combined review apr_8841 (pr_merge_satisfies_review: true; expires in 24h)
```

### Approve the single combined review

```bash
$ faktri approve apr_8841 --note "Reviewed PR #418 and idempotency test coverage"
Approved apr_8841 as usr_karthik (Karthik, role: admin, auth_method: cli-session, self_approved: true).
  -> merged PR #418 at commit 9a7c5e3b; clean sandboxed worktree checked out at merge commit

  [4/4] publish-release  (ci-shell)     Round 1  SUCCEEDED  19.3s  (egress: registry.npmjs.org; secrets unlocked)
Emitted handoff 01JGF9A8M3K2Q7W9X5Z1B4C6D8 (event: release, v2.4.0, Ed25519 signed).
Dispatched to dependents:
  - web-app (auto in solo profile / approve in team profile) -> started run run-20261229-0058
```

The immutable envelope stored in the ledger matches [`examples/handoff-sample.json`](examples/handoff-sample.json) — including `landing.pr_url`, `landing.merge_commit`, `contract.payload_sha256`, per-stage round counts, structured `provenance.approver` (human-only, never MCP), and Ed25519 signature.

> **One combined review on `web-app` too:** When `sync-deps` updates `package.json` (`protected_paths`), `bay.review.mode: combined` pauses **once** before `verify-build` for a bundled diff + PR + `deploy-preview` review (re-prompting only if a repair round alters the tree), then runs `deploy-preview` with `api.vercel.com` egress unlocked solely for `role: deploy`. *(In `--profile team`, a second teammate approves instead of `self_approved: true`.)*

```bash
$ faktri status payments-api
Bay: payments-api (autonomy: supervised)
Latest release: v2.4.0 (01JGF9A8M3K2Q7W9X5Z1B4C6D8)
  Receipt rollup : 1 of 1 dependents green
  - web-app      : succeeded (PR https://github.com/acme/web-app/pull/842)
```

The returned receipt matches [`examples/receipt-sample.json`](examples/receipt-sample.json).

### Continuous Task Queueing & Parallel Assembly Lines (`--parallel`)

Assign tasks continuously to a bay without waiting. By default they **queue** and execute **one-by-one** in FIFO order; pass `--parallel` to spin up another isolated `git-worktree` **Assembly Line** (up to `bay.assembly_lines.max_lines`, which is `2` on `payments-api`):

```bash
# Task 1 starts immediately on line-1 (default mode: queue)
$ faktri run payments-api --input @task-refunds.json
Enqueued run-20261229-0101 on payments-api (mode: queue) -> started on line-1
  worktree: .faktri/worktrees/payments-api/line-1-run-20261229-0101

# Task 2 defaults to queue -> waits one-by-one behind Task 1
$ faktri run payments-api --input @task-webhooks.json
Enqueued run-20261229-0102 on payments-api (mode: queue) -> queued at position #1 (serial_busy)

# Task 3 marked parallel -> allocates line-2 immediately in its own git-worktree
$ faktri run payments-api --input @task-hotfix.json --parallel
Enqueued run-20261229-0103 on payments-api (mode: parallel) -> started on line-2
  worktree: .faktri/worktrees/payments-api/line-2-run-20261229-0103

# Inspect active Assembly Lines (2/2 busy) and waiting tasks
$ faktri queue payments-api
Bay: payments-api (assembly_lines: 2/2 busy | default_mode: queue | max_queue_depth: 50)
  ACTIVE LINES:
    line-1  run-20261229-0101  queue     stage: implement      worktree: .../line-1-run-20261229-0101
    line-2  run-20261229-0103  parallel  stage: verify-tests   worktree: .../line-2-run-20261229-0103
  WAITING QUEUE:
    #1      run-20261229-0102  queue     reason: serial_busy
```

### Tasks that build on each other, and base changes (`queue_gate`, `on_conflict`)

A PR waiting for merge no longer lets the next serial task start from old code. By default the next task waits for the merge (`queue_gate: wait-merge`); `web-client` stacks it on the open PR instead (`queue_gate: stack`):

```bash
$ faktri queue api-service
  WAITING QUEUE:
    #1  run-20261229-0102  queue  reason: awaiting_merge:run-20261229-0101 (PR #418)

$ faktri run web-client --input @task-b.json --stack
Enqueued run-20261229-0110 -> started from open PR branch faktri/web-client/run-20261229-0109 (stack depth 2/2)
```

If `main` moves while a PR waits, FaktriOS rebases the branch itself, re-runs `verify`, and asks for review of the new tree. A textual conflict puts the task back at the head of the queue, rebuilt from the new `main` with a conflict report (up to `max_conflict_retries`).

A queued task is re-checked when it starts. If you lost the role, the approval expired, or the handoff was withdrawn while it waited, it is canceled instead of run:

```text
run-20261229-0102 canceled before start: cancel_reason=handoff_withdrawn (audit event #4812)
```

---

## 5. Talk to Your Managers

Every Bay has its own **Bay Manager**, and each Factory has one **Factory Manager**. Factory Managers coordinate strictly through Bay Managers, while you can chat directly with **any** of them.

### Chat with a Bay Manager

```bash
$ faktri chat web-app
[web-app Manager] Connected (autonomy: supervised, 2 upstream links, 0 paused).

you> What triggered our last run and did payments-api break anything?
web-app Manager> Run run-20261229-0058 was started by payments-api release v2.4.0
(handoff 01JGF9A8M3K2Q7W9X5Z1B4C6D8). `breaking_changes` was false, so
verify-breaking-migration was skipped. sync-deps updated @acme/payments-sdk to
2.4.0, verify-build passed on round 1, PR #842 was opened, and I sent a
`succeeded` receipt back to payments-api.

you> Show me what's waiting or queued right now.
web-app Manager> Nothing is waiting for approval. Last design-tokens deploy was
2 hours ago (production). Also, I sent evolution proposal EV-0014 to the Factory
Manager because 5 of the last 7 token deploys arrived inside 150s and canceled
in-flight builds.
```

### Chat with the Factory Manager

```bash
$ faktri chat
[Factory Manager: laptop-main] Connected (2 local bays, 1 remote factory online).

you> Give me today's status and check if anything needs my attention.
Factory Manager> Daily summary for laptop-main:
  - Releases today   : 1 (payments-api v2.4.0 — 1 of 1 dependents green)
  - Open approvals   : 0
  - Paused scopes    : 0
  - Spend today      : $4.21 / $25.00 daily budget
  - Open proposals   : 1 (EV-0014 from web-app: raise design-tokens debounce to 180s)

you> What happens if payments-api ships a breaking v3.0.0 tomorrow?
Factory Manager> Running cascade preview (read-only)...
  payments-api -> web-app [approve]
  `verify-breaking-migration` WOULD run because breaking_changes == true.
  Total approvals needed: 2 (release gate + web-app link gate).
```

---

## 6. Day-to-Day Controls (Pause, Withdraw, Promote, Metrics, Recovery)

### Pause & resume a single link (handoffs queue safely)

```bash
$ faktri pause --link build-box/design-tokens->web-app --reason "Freeze UI before launch"
Paused link build-box/design-tokens->web-app. Incoming handoffs will queue safely.

$ faktri status --paused
SCOPE                                  QUEUED  REASON
link:build-box/design-tokens->web-app  2       Freeze UI before launch

$ faktri resume --link build-box/design-tokens->web-app
Resumed link build-box/design-tokens->web-app. Draining 2 queued handoffs in order.
```

### Withdraw a faulty release

```bash
$ faktri withdraw payments-api 01JGF9A8M3K2Q7W9X5Z1B4C6D8 --reason "Latency spike in /v2/charges"
Emitted withdraw handoff 01JGFB2Q9T5W1X3Y7Z8A4C6E0 (supersedes 01JGF9A8M3K2Q7W9X5Z1B4C6D8).
  - web-app : queued delivery canceled; triggered rollback-payments (role: rollback).
```

### Promote a verified build across environments

```bash
$ faktri promote payments-api run-20261229-0042 --to staging
Promoted payments-api (commit 4f8e9a2c) to environment "staging" — PASS.

$ faktri promote payments-api run-20261229-0042 --to production
Waiting for approval apr_8892 (environment "production" requires role: approver).
```

### Cost & delivery metrics

```bash
$ faktri metrics --since 7d
BAY           RUNS  FAIL_RATE  REPAIR_SAVED  AVG_LEAD  SPEND_7D  BUDGET_DAY
payments-api  18    5.6%       4             11m 20s   $19.40    $15.00
web-app       24    8.3%       3             14m 05s   $22.85    $15.00
TOTAL         42    7.1%       7             12m 51s   $42.25    $25.00
```

### Health check & ledger backup

```bash
$ faktri doctor
[OK] SQLite WAL integrity (ledger.db)
[OK] Sandbox backend (docker container isolation ready)
[OK] Harnesses: claude-code, codex, git-land
[OK] Socket ACL (~/.faktri/faktri.sock mode 0600)
[OK] Clock skew vs build-box: +140ms
[OK] Orphaned worktrees: 0

$ faktri backup create --out ~/backups/faktri-2026-12-29.db
Created online backup (VACUUM INTO): ~/backups/faktri-2026-12-29.db (14.2 MB, verified).
```

---

## 7. Connect a Remote Factory PC

Pair another machine (like a dedicated LAN build box) over encrypted mutual TLS with strict secret isolation — credentials stay on each host.

### On the remote PC (`build-box`)

```bash
$ faktri remote init --id build-box --listen 0.0.0.0:7440 --scopes subscribe,emit
Invite URI (expires in 15m):
  faktri://pair?id=build-box&addr=192.168.1.42:7440&fp=sha256:9f2a...&tok=8c41...
```

### On your primary machine (`laptop-main`)

```bash
$ faktri remote add build-box "faktri://pair?id=build-box&addr=192.168.1.42:7440&fp=sha256:9f2a...&tok=8c41..."
Handshake complete: negotiated protocol faktri.fed/v1 (local: v1, remote: v1).
Pairing request sent. Approve on build-box with: faktri remote approve laptop-main
```

### Back on `build-box` (admin approves)

```bash
$ faktri remote approve laptop-main --scopes subscribe,emit
Paired with laptop-main. Mutual TLS pinned and heartbeat started.
```

### Verify connection from `laptop-main`

```bash
$ faktri remote list
NAME       STATUS  PROTO  RTT   BAYS  SCOPES          LAST_HEARTBEAT
build-box  online  v1     12ms  3     subscribe,emit  4s ago
```

---

## 8. Memory & Self-Evolution in Practice

Every Bay and Factory maintains three memory tiers (`episodic`, `semantic`, and `procedural`). Secrets are scrubbed before anything is stored, external payloads are taint-marked as untrusted data, and **no manager can ever silently edit your config**.

### Inspect what `web-app` has learned

```bash
$ faktri memory list --bay web-app
ID        TIER        PIN  TAINT  CONF  SUMMARY
ep-0129   episodic    no   yes    -     design-tokens deploy canceled run-0052 after 118s
ep-0124   episodic    no   yes    -     design-tokens deploy canceled run-0049 after 94s
sem-0018  semantic    no   yes    0.91  5/7 design-tokens deploys arrive in bursts <150s
pb-0006   procedural  yes  no     1.00  Run cached npm install playbook before typecheck
```

### Review an evolution proposal (`EV-0014`)

Once `web-app`'s evidence crosses its configured thresholds (`min_episodes: 5`, `min_confidence: 0.80`, `min_impact_pct: 15`), its Bay Manager reports proposal `EV-0014` to the Factory Manager, which surfaces it to you (see [`examples/evolution-proposal-sample.json`](examples/evolution-proposal-sample.json)):

```bash
$ faktri evolve list --status awaiting_user
ID       SCOPE  BAY      CATEGORY        CONF  ADMIN  TITLE
EV-0014  bay    web-app  handoff-tuning  0.91  no     Increase design-tokens debounce to 180s and enable npm cache playbook

$ faktri evolve show EV-0014
Proposal EV-0014 (faktri.evolve/v1) — status: awaiting_user
  Scope / By : bay (web-app) -> proposed by bay-manager -> reviewed by factory-manager
  Graded by  : daemon (R3 — confidence, baseline, requires_admin & verdict are daemon-computed)
  Evidence   : 7 episodes (confidence: 0.91)
  Baseline   : avg_verify=342s | burst_cancels=71.4% | avg_usd=$1.84/run
  Projected  : avg_verify=212s | burst_cancels=0.0%  | avg_usd=$1.12/run
  Admin req  : false (non-privileged link tuning; factory-config/template are always true)
  Eval trial : 5 subsequent runs (local trial overlay; auto-revert: false)

Diff (apps/web-app/faktri.yml):
--- a/apps/web-app/faktri.yml
+++ b/apps/web-app/faktri.yml
@@ -93,7 +93,7 @@ deps:
     when: "$.payload.environment == 'production'"
-    debounce: 60s
+    debounce: 180s
     concurrency: cancel-previous
```

### Approve the proposal and watch the local trial overlay

```bash
$ faktri evolve approve EV-0014
Approved EV-0014 as usr_karthik (role: admin).
Wrote local trial overlay: ~/.faktri/trial-overlays/web-app/EV-0014.json (trusted_branch untouched, S13).
Status: trial (evaluating over next 5 runs; run `faktri evolve revert EV-0014` anytime).
```

*(Note: Any proposal touching `manager.autonomy`, `deps[].mode`, `verify` rules, `immutable_paths`/`protected_paths`, `sandbox`, `environments`, `budget` ceilings, or targeting `factory-config`/`template` is **daemon-marked `requires_admin: true`** and blocks non-admin approvals.)*

After 5 runs, the daemon computes `trial_evaluation` from SQLite `run_metrics` and opens a normal adoption PR via `builtin/git-land`:

```bash
$ faktri evolve list --bay web-app
ID       STATUS       TRIAL  DAEMON VERDICT
EV-0014  adopting_pr  5/5    improved (avg_verify=218s -36%, burst_cancels=0.0%, avg_usd=$1.15/run)
  adoption PR: https://github.com/acme/web-app/pull/861 (merge + `faktri trust web-app` to finalize)
```

Once the PR merges and you run `faktri trust web-app`, the trial overlay is removed and `EV-0014` transitions to `adopted`. If metrics regress during trial, revert cleanly in one command:

```bash
$ faktri evolve revert EV-0014
Deleted trial overlay EV-0014 and recorded negative feedback episode in web-app memory.
```

---

## 9. Web UI & IDE MCP Integration

### Open the local Web Command Center

```bash
$ faktri ui
Opening http://127.0.0.1:7421 (authentication required)...
```

The embedded Web UI gives you:
- **Manager Chat Workspace** for the Factory Manager, every Bay Manager, and External Factory Managers.
- **Multi-Factory Topology DAG & Cascade Preview** with live pause/resume badges.
- **Guided Bay Setup & Template Picker** with interview cards and manifest diff previews.
- **Memory & Evolution Center** showing episodic timelines, semantic facts, playbooks, proposal diffs, and trial scorecards.
- **Approval & Escalation Inbox**, **Handoff Ledger & Receipt Rollups**, **Cost & Delivery Dashboard**, and **Live Run Log Streamer**.

### Connect an IDE or coding agent via MCP (`faktri mcp serve`)

Add FaktriOS to your MCP client configuration (authenticate as your user principal, optionally scoped to a single Bay with `--bay`):

```json
{
  "mcpServers": {
    "faktrios": {
      "command": "faktri",
      "args": ["mcp", "serve", "--stdio", "--bay", "web-app"]
    }
  }
}
```

With `--bay web-app`, the MCP session has least-privilege access only to `web-app` tools (`get_status`, `get_run_logs`, `plan_cascade`, `simulate_handoff`, `query_memory`, `list_evolution_proposals`, `review_evolution_proposal`, `chat_manager`, etc.). **Every MCP session is hard-capped at `operator`** — AI agents cannot approve gates, handoffs, protected-file diffs, or admin escalations (approvals require a direct human at the CLI, Web UI, or verified chat), and loopback port `7422` is blocked inside every stage sandbox.

---

## Next Steps

- [README.md](README.md) — High-level pitch and overview
- [Specification Index (`docs/spec/README.md`)](docs/spec/README.md) — Full architecture, schemas, security controls (S1–S21), features (F1–F21), and adoption/verification capabilities (G1–G14)
- [Reference Examples (`examples/`)](examples/) — Complete `faktri.yml` manifests, handoff envelope, receipt, template, and evolution proposal samples
