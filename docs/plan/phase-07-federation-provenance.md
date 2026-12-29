# Phase 7 — Multi-Factory Federation, Security Hardening & Standards Provenance

| Field | Value |
| --- | --- |
| **Phase** | 7 of 8 |
| **Release Tag** | `v1.2.0` |
| **Spec Milestone** | **M3 Exit Milestone** |
| **Profile** | `federated` (complete) |
| **Tier** | `later` |
| **Prerequisite** | [Phase 6 — `v1.1.0`](phase-06-ops-windows-mcp.md) |
| **Spec References** | [05 — Federation](../spec/05-federation-and-remote-factories.md) · [03 — Handoffs](../spec/03-typed-handoff-protocol.md) (§12, §18) · [09 — Security](../spec/09-security-and-governance.md) (S6–S9, S17, S19, S20) · [10 — Handshake](../spec/10-operations-platform-and-mcp.md) (§4) |
| **Spec IDs Covered** | `B12`, `S6`, `S7`, `S8`, `S9`, `S17` (external anchor), `S19`, `S20`, `F16`, `G3` (remote pre-flight), `G9`, `R12`, `R15`, `R16` (ordering check) |

---

## 1. Goal & Testable Software Deliverable

Complete the **M3 Exit Milestone** by mounting the federation transport, Ed25519 key lifecycle, `Sealed` rate-limit/cascade guard, remote pre-flight, attestation exporters (`in-toto/SLSA` DSSE & `CloudEvents 1.0`), and external audit checkpoint anchoring as composable Cordis plugins inside the `federated` profile.

---

## 2. Capability Seams & Event Contracts Introduced

| Seam Package | Service Key | Interface Summary | Events (`@mode`) |
| --- | --- | --- | --- |
| `internal/seams/federation` | `federation.transport`, `federation.keys` | `Pair`, `Approve`, `RotateKey`, `Revoke`, `Send`, `Preflight` | `federation/inbound` (`waterfall`) |
| `internal/seams/ratelimit` | `ratelimit.guard` | `Allow(bucket)`, `CheckSize(bytes)`, `CheckDepth(depth)` | — |
| `internal/seams/attest` | `attest.exporter` | `RegisterFormat(name, fn) Disposer`, `Export`, `Verify` | — |

---

## 3. Plugins Introduced (mounted into `federated`)

| Plugin Package | `Inject` (Required) | Provides / Hooks | Sealed | Reversible Effect |
| --- | --- | --- | :---: | --- |
| `plugins/keys/ed25519` | `store.db`, `keystore.store`, `audit.log` | `federation.keys` (`active → retiring → revoked`, `S6`) | No | Unregisters service |
| `plugins/ratelimit/guard` | `audit.log` | `ratelimit.guard`; hooks `api/request` & `federation/inbound` (`Prepend: true`, `429`/`413`/`max_cascade_depth`, `S19`) | **Yes** | Removes middleware |
| `plugins/federation/{pairing,handshake,outbox,config-overlay,chat-relay,preflight}` | `store.db`, `federation.keys`, `handoff.bus`, `manager.bus`, `preflight.runner` | `federation.transport` (TLS 1.3/mTLS, `F16`, `S7` `(epoch, sequence)`, `S8` taint, `S9`/`R12` disable-only triggers, store-and-forward outbox, remote pre-flight `G3`) | No | Drops WS streams |
| `plugins/attest/{intoto,cloudevents}` | `attest.exporter`, `handoff.bus`, `federation.keys` | Registers `in-toto-slsa-v1` (DSSE) & `cloudevents-1.0` (`G9`) | No | Unregisters format |
| `plugins/audit/anchor` | `audit.log`, `federation.keys` | External checkpoint export & `--anchor` verify (`R15`) | No | Stops export timer |
| `plugins/cli/cmd-{keys,remote,attest}` | `cli.commands` + domain seam | Registers `keys`, `remote`, `attest`, and `audit verify --anchor` | No | Removes subcommands |

### SQLite Migration (`0008_federation.sql`)

- `factory_keys`, `remote_peers`, `remote_config_overlays`, `federation_outbox`, `federation_inbox`, `peer_sequences`.

---

## 4. Implementation Tasks

1. Define seam packages under `internal/seams/{federation,ratelimit,attest}`.
2. Add migration `0008_federation.sql`.
3. Implement `plugins/keys/ed25519` and `Sealed` `plugins/ratelimit/guard`.
4. Implement `plugins/federation/*` enforcing `F16`, `S6–S9`, `R12`, `R16`, and remote `G3`.
5. Implement `plugins/attest/{intoto,cloudevents}` and `plugins/audit/anchor`.
6. Implement Phase 7 CLI plugins and the official two-daemon **M3 Exit Test** (`tests/acceptance/phase07_m3_exit_test.go`).

---

## 5. Detailed Acceptance Criteria

### Official M3 Exit Test (Two Paired Daemons)

- [ ] **AC-7.1 (`B12`, `F16`):** `factory-a` and `factory-b` pair, negotiate version, show `online`; incompatible major rejected.
- [ ] **AC-7.2:** Outage simulation drains signed release + withdrawal in order upon reconnect with receipts returned.
- [ ] **AC-7.3 (`G3`):** Remote pre-flight passes zero-secret across factories.
- [ ] **AC-7.4 (`G9`):** `attest export`/`verify` passes for `in-toto-slsa-v1` and `cloudevents-1.0`, fails if tampered.
- [ ] **AC-7.5 (`R15`):** `audit verify --anchor` verifies external checkpoint and catches rewritten local chain.

### Security & Governance (Negative Tests)

- [ ] **AC-7.6 (`S6`):** Key rotation grace window accepts active + retiring; revoking immediately drops live WS and returns `401`.
- [ ] **AC-7.7 (`S7`, `R16`):** Older `(epoch, sequence)` becomes `stale_ignored`; post-restore `(2, 1)` supersedes `(1, 50)`.
- [ ] **AC-7.8 (`S8`):** Unscoped remote chat rejected; scoped enters `remote_untrusted` and triggers taint lock.
- [ ] **AC-7.9 (`S9`, `R12`):** Peer can set `triggers[].enabled = false` only; `enabled = true` returns `403`.
- [ ] **AC-7.10 (`S19`):** Flood hits `429`, oversized hits `413`, deep cascade halts cleanly.
- [ ] **AC-7.11 (`S20`):** Threat-table matrix maps every `S20` row to a passing test.

### Cross-Platform, Build & Cordis Plugin Architecture

- [ ] **AC-7.12:** Suite passes on Linux and `windows-latest` CI for `dist/faktri-windows-amd64.exe`.
- [ ] **AC-7.13 (Cordis Federation Interceptors):** `ratelimit/guard` (`Sealed`, `Prepend`) wraps both `api/request` and `federation/inbound`; unloading `attest/cloudevents` removes only `cloudevents-1.0` while `in-toto-slsa-v1` stays active; `federation/outbox` disposal closes WS streams cleanly with zero goroutine leaks (`-race`).

---

## 6. Automated Verification Commands & Tagging Checklist

```bash
go vet ./...
CGO_ENABLED=1 go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

git tag -a v1.2.0 -m "Phase 7 (M3 Exit): Cordis federation, S6-S9/S19-S20, attestations, audit anchor"
git push origin main --tags
```
