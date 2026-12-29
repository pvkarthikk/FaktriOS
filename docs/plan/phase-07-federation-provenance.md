# Phase 7 — Multi-Factory Federation, Security Hardening & Standards Provenance

| Field | Value |
| --- | --- |
| **Phase** | 7 of 8 |
| **Release Tag** | `v1.2.0` |
| **Spec Milestone** | **M3 Exit Milestone** |
| **Tier** | `later` |
| **Prerequisite** | [Phase 6 — `v1.1.0`](phase-06-ops-windows-mcp.md) |
| **Spec References** | [05 — Federation & Remote Factories](../spec/05-federation-and-remote-factories.md) · [03 — Handoffs](../spec/03-typed-handoff-protocol.md) (§12, §18) · [09 — Security](../spec/09-security-and-governance.md) (S6–S9, S17, S19, S20) · [10 — Handshake](../spec/10-operations-platform-and-mcp.md) (§4) |
| **Spec IDs Covered** | `B12`, `S6`, `S7`, `S8`, `S9`, `S17` (external anchor), `S19`, `S20`, `F16`, `G3` (remote pre-flight), `G9`, `R12`, `R15`, `R16` (ordering check) |

---

## 1. Goal & Testable Software Deliverable

Deliver the complete **M3 Exit Milestone**: encrypted, authenticated multi-factory federation across laptops, build boxes, and cloud servers with offline store-and-forward resilience, full federation security (`S6–S9`), DoS/rate/cascade limits (`S19`), remote federated pre-flight (`G3`), standards provenance export (`G9`: in-toto/SLSA DSSE & CloudEvents 1.0), and external audit checkpoint anchoring (`R15`).

At the end of Phase 7, two live `faktri` daemons can pair over TLS 1.3 / mTLS, negotiate protocol versions, exchange signed releases/withdrawals/receipts/pre-flight checks across simulated network outages, reject replays and unauthorized remote mutations, and export verifiable SLSA attestations.

---

## 2. Go Packages & Key Components

| Package | Files | Responsibilities |
| --- | --- | --- |
| `internal/federation` | `pairing.go`, `handshake.go`, `keys.go`, `transport.go`, `outbox.go`, `inbox.go`, `config_overlay.go`, `chat_relay.go`, `preflight.go` | Pairing invite URI + admin approval (`remote init/add/approve`), TLS 1.3 + bearer/mTLS transport, protocol version negotiation (`F16`), Ed25519 key rotation with grace window & immediate revocation (`S6`), strict sender/target/expiry/`(epoch, sequence)` ordering producing `stale_ignored` (`S7`, `R16`), remote `chat` scope + `remote_untrusted` taint (`S8`), strict remote config allowlist allowing peers to **disable** triggers only (`S9`, `R12`), durable store-and-forward outbox/inbox, remote federated pre-flight (`G3`). |
| `internal/ratelimit` | `limiter.go`, `caps.go` | Per-client/peer API, federation, and webhook rate limiters (`429 Too Many Requests`), payload/log/artifact/chat byte caps (`413 Payload Too Large`), `max_cascade_depth` enforcement, and Manager token/USD budgets (`S19`). |
| `internal/attest` | `intoto.go`, `dsse.go`, `cloudevents.go`, `verify.go` | Exports any sealed `HandoffEnvelope` as an in-toto/SLSA v1 DSSE attestation or CloudEvents 1.0 JSON and verifies signatures/hashes offline (`G9`). |
| `internal/audit` | `anchor.go` | Adds external checkpoint export & verification (`faktri audit verify --anchor <url|file>`, `R15`). |

### SQLite Migration (`0008_federation.sql`)

- `factory_keys` (`key_id`, `public_key`, `status` [`active`|`retiring`|`revoked`], `not_after`)
- `remote_peers` (`peer_id`, `name`, `endpoint`, `scopes_json`, `protocol_version`, `status`, `last_heartbeat`)
- `remote_config_overlays` (`factory_bay`, `key`, `value_json`, `updated_by_peer`)
- `federation_outbox`, `federation_inbox` (with idempotency key & retry backoff)
- `peer_sequences` (`source_factory_id`, `source_bay_id`, `last_epoch`, `last_sequence`)

### CLI Commands & API Endpoints Added

- `faktri keys list | rotate | revoke <key-id>`
- `faktri remote init --id <factory-id> [--listen <addr>] [--scopes <list>]`
- `faktri remote add <name> <invite-uri>`
- `faktri remote approve <peer-id> [--scopes <list>]`
- `faktri remote list [--json]`
- `faktri remote config show|set|reset <factory/bay> [key=val]`
- `faktri remote rotate-token <peer-id>`
- `faktri remote revoke|rm <name>`
- `faktri attest export <handoff-id> --format in-toto-slsa-v1|cloudevents-1.0 [--out <file>] | verify <file>`
- `faktri audit verify [--anchor <url|file>]`
- REST: `GET/POST /api/v1/keys`, `POST /api/v1/keys/rotate`, `POST /api/v1/keys/{id}/revoke`, `GET/POST /api/v1/remotes`, `GET /api/v1/handoffs/{id}/attestation`, plus federation TLS endpoints (`/fed/v1/handshake`, `/fed/v1/envelopes`, `/fed/v1/receipts`, `/fed/v1/preflight`, `/fed/v1/config`, `/fed/v1/chat`, `/fed/v1/ws`).

---

## 3. Implementation Tasks

1. Add migration `0008_federation.sql`.
2. Implement `internal/keys` lifecycle (`active → retiring → revoked`) with OS-keystore storage and immediate peer token/WS teardown (`S6`).
3. Implement `internal/federation`:
   - Pairing invite URI + admin-approved peer enrollment.
   - Protocol version handshake rejecting incompatible majors cleanly (`F16`).
   - Enforced `source.factory_id`/`key_id` binding, signed `target`, `expires_at`, and lexicographic `(source.epoch, source.sequence)` check (`S7`, `R16`).
   - Store-and-forward outbox/inbox worker with exponential backoff & idempotent dedup.
   - Remote config allowlist (`S9`) enforcing disable-only triggers (`R12`).
   - Remote chat relay tagging incoming text `origin: "remote_untrusted"` and triggering Phase 5 taint lock (`S8`).
   - Remote federated pre-flight request/response (`G3`).
4. Implement `internal/ratelimit` enforcing `429`, `413`, `max_cascade_depth`, and Manager budgets (`S19`).
5. Implement `internal/attest` for in-toto/SLSA v1 DSSE and CloudEvents 1.0 export + offline verification (`G9`).
6. Extend `internal/audit` with external checkpoint anchor writer & verifier (`R15`).
7. Write unit tests + **Official M3 Exit Test** in `tests/acceptance/phase07_m3_exit_test.go` spinning up two isolated daemon instances over localhost TLS 1.3.

---

## 4. Detailed Acceptance Criteria

### Official M3 Exit Test (Two Paired Daemons)

- [ ] **AC-7.1 (Pairing & Handshake, B12, F16):** Two daemons (`factory-a`, `factory-b`) pair via `remote init`, `remote add`, and `admin` `remote approve`, negotiate protocol version, and show `online` in `faktri remote list`. Incompatible protocol major is rejected cleanly.
- [ ] **AC-7.2 (Outage Resilience):** Killing `factory-b`, emitting a signed release + withdrawal from `factory-a`, and restarting `factory-b` causes the outbox to drain in exact order with receipts returned to `factory-a`.
- [ ] **AC-7.3 (Remote Pre-Flight, G3):** `factory-a` invokes pre-flight against a dependent bay hosted on `factory-b` with zero secrets crossing the boundary and displays the remote pass/fail count on its release gate.
- [ ] **AC-7.4 (Provenance Export, G9):** `faktri attest export <id> --format in-toto-slsa-v1` and `--format cloudevents-1.0` produce valid spec-compliant files; `faktri attest verify` exits `0` and fails non-zero if a single byte is tampered.
- [ ] **AC-7.5 (External Audit Anchor, R15):** Exporting a signed checkpoint to a local file/HTTP anchor and running `faktri audit verify --anchor <path>` exits `0`, and detects a rewritten+re-signed local DB chain against the external anchor.

### Security & Governance (Negative Tests — `S6–S9`, `S19`, `S20`)

- [ ] **AC-7.6 (Key Rotation & Revocation, S6):** Rotating a factory signing key accepts signatures from both `active` and `retiring` keys during the grace window; revoking a peer token or key immediately closes its live WebSocket stream and rejects subsequent HTTP calls with `401`.
- [ ] **AC-7.7 (Ordering, Expiry & Epoch, S7, R16):** Replaying an older `(epoch, sequence)` envelope is recorded as `stale_ignored`; expired `expires_at` or wrong `target` is rejected; after a simulated backup restore bumping `epoch` (`1 → 2`), new handoffs with `(2, 1)` are accepted over `(1, 50)`.
- [ ] **AC-7.8 (Remote Chat Isolation, S8):** Messages from a paired remote factory without `chat` scope are rejected; with `chat` scope they enter marked `remote_untrusted` and lock manager auto-mutations.
- [ ] **AC-7.9 (Remote Config Allowlist, S9, R12):** A remote peer can push `triggers[].enabled = false` (kill-switch) but attempting `triggers[].enabled = true` or any non-allowlisted key returns HTTP `403`.
- [ ] **AC-7.10 (Limits, S19):** Flooded requests hit HTTP `429`; oversized payloads hit HTTP `413`; a synthetic cascade exceeding `max_cascade_depth` halts cleanly and logs an audit event.
- [ ] **AC-7.11 (Threat Table Audit, S20):** Automated acceptance matrix maps every threat row in `docs/spec/09-security-and-governance.md` (`S20`) to a passing test case.

### Cross-Platform & Build

- [ ] **AC-7.12:** Full test suite passes on Linux and `windows-latest` CI verifies `dist/faktri-windows-amd64.exe`.

---

## 5. Automated Verification Commands & Tagging Checklist

```bash
go vet ./...
go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

git tag -a v1.2.0 -m "Phase 7 (M3 Exit): Multi-factory federation, S6-S9/S19-S20, attestations, audit anchor"
git push origin main --tags
```
