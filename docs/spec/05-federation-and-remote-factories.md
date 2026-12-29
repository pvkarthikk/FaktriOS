# 05 — Federation & Remote Factories

FaktriOS allows one **Host Factory** (e.g., an engineer's workstation or team hub) to pair with, configure (with explicit consent), trigger, and aggregate reports from **Remote Factories** running on other PCs, LAN build boxes, Tailscale peers, or cloud VMs.

Every Factory remains sovereign: federation operates strictly **Factory Manager ↔ External Factory Manager**. Remote Factory Managers never bypass the local Factory Manager to talk directly to local Bay Managers, local secrets never leave the node, and remote actions are strictly governed by scoped capabilities and per-bay `policy`.

---

## 1. Enrollment & Pairing Flow

Pairing uses a short-lived, single-use invite token exchanged over HTTPS (or mTLS when configured with a shared CA):

```mermaid
sequenceDiagram
    participant Remote as Remote Factory (build-box)
    participant Host as Host Factory (laptop-main)

    Remote->>Remote: faktri remote init (generate Ed25519 keypair + invite token)
    Note over Remote: Invite encodes URL, TLS cert pin, token, TTL (15m)
    Host->>Remote: faktri remote add build-box <invite> (sends Host pubkey + requested scopes)
    Remote->>Remote: Operator runs: faktri remote approve laptop-main (confirms scopes)
    Remote-->>Host: Returns signed peer cert/token + Remote Bay catalog
    Host->>Remote: Open persistent WebSocket /v1/federation/stream
    Remote-->>Host: Heartbeats + run status + handoffs + scrubbed logs
```

### Pairing Commands
1. On the remote PC: `faktri remote init --id build-box --listen 0.0.0.0:7420 --scopes readonly,trigger`
2. On the host PC: `faktri remote add build-box <invite-uri>`
3. On the remote PC (if `--auto-approve` is not set): `faktri remote approve laptop-main --scopes readonly,trigger`

Non-secret peer metadata, pinned TLS fingerprints, and Ed25519 public keys (with `active`/`retiring`/`revoked` status and expiry) are stored in `~/.faktri/peers.json` / SQLite (`0600` on Unix, user-SID ACL on Windows). **All private keys and bearer tokens MUST reside in the OS keystore** (macOS Keychain, Linux Secret Service, Windows DPAPI / Credential Manager — see [09 — Security & Governance (S6)](09-security-and-governance.md#s6--key-lifecycle--os-keystore-storage)).

---

## 2. Transport & Authentication

| Layer | Specification |
| --- | --- |
| **Control & Handoff REST** | HTTPS (TLS 1.3 minimum) under `/v1/federation/*`. |
| **Live Stream & Multiplexing** | Persistent WebSocket over TLS (`/v1/federation/stream`) carrying heartbeats, run state transitions, log chunks, and fast-path handoff notifications. |
| **Auth Mode A (Default)** | **Scoped Ed25519-signed bearer tokens** (short-lived JWT/PASETO-like envelope signed by the issuing peer key) + optional TLS certificate pinning for self-signed LAN/Tailscale nodes. |
| **Auth Mode B (Optional)** | **Mutual TLS (mTLS)** using client certificates issued by the team's CA or `faktri remote ca`. |
| **Replay Protection** | Every mutating REST request includes `X-Faktri-Timestamp` (rejected if skew > 5m) and `X-Faktri-Nonce`. |

### Federation REST Endpoints

| Endpoint | Method | Required Scope | Purpose |
| --- | --- | --- | --- |
| `/v1/federation/pair` | `POST` | Invite token | Exchange public keys and create pending peer record. |
| `/v1/federation/catalog` | `GET` | `readonly` | Return registered Bays, `outputs` schemas, `deps`, and `policy` flags. |
| `/v1/federation/health` | `GET` | `readonly` | Factory version, uptime, active run count, disk/queue stats. |
| `/v1/federation/runs` | `GET` | `readonly` | List recent and active runs with status and stage summaries. |
| `/v1/federation/runs/{id}/logs` | `GET` | `readonly` | Fetch scrubbed logs for a specific run (or stream via WS). |
| `/v1/federation/messages` | `POST` | `chat` | Exchange `faktri.msg/v1` inter-manager messages and `federated_chat_relay` threads between Factory Managers (`readonly` is forbidden from posting, S8). |
| `/v1/federation/keys` | `GET` / `POST` | `readonly` / peer auth | Advertise active & retiring Ed25519 public keys and rotate peer bearer tokens before expiry (S6). |
| `/v1/federation/keys/revoke` | `POST` | peer auth | Notify peer of immediate key revocation (S6). |
| `/v1/federation/bays/{id}/trigger` | `POST` | `trigger` | Start a run on a bay where `policy.allow_remote_trigger == true`. |
| `/v1/federation/bays/{id}/config` | `PATCH` | `configure` | Push allowlisted non-secret config overrides where `policy.allow_remote_config == true` (S9). |
| `/v1/federation/handoffs` | `POST` | `handoff` | Deliver a signed `faktri.handoff/v1` envelope (`release`, `deploy`, or `withdraw`, F7) to matching Dependent Bays (S7). |
| `/v1/federation/receipts` | `POST` | `receipt` | Return a signed `faktri.receipt/v1` pass/fail receipt back to the Provider Factory (F6). |
| `/v1/federation/stream` | `GET` (WS) | `readonly` | Bidirectional stream for version handshake, heartbeats, status updates, and log tailing. |

### Version Handshake (F16)

Every federation REST request sends `X-Faktri-Protocol: faktri.fed/1` and every WebSocket session opens with `hello` / `hello_ack` negotiating common `protocol_versions`, `envelope_versions`, `receipt_versions`, and `capabilities`. Incompatible peers fail fast with HTTP `426 Upgrade Required` or WebSocket close code `4002` — see [10 — Operations, Platform & MCP](10-operations-platform-and-mcp.md#4-federation-version-handshake-f16).

---

## 3. Capabilities & Opt-In Remote Configuration

A remote peer's effective permission is the **intersection** of:
1. The **peer scopes** granted during `faktri remote approve`, AND
2. The target Bay's local `policy` block in `faktri.yml`.

| Scope | Allowed Operations | Local Consent Required |
| --- | --- | --- |
| `readonly` | Sync catalog, receive heartbeats, view runs, tail scrubbed logs, view ledger metadata | Granted at pairing |
| `chat` | Relay user chat messages to/from the remote **External Factory Manager** (`federated_chat_relay`; tagged `origin: "remote_untrusted"`, zero mutating authority, S8) | Granted at pairing |
| `handoff` | Deliver signed `HandoffEnvelope` payloads (`release`, `deploy`, `withdraw`) to Dependent Bays declaring that remote Provider Bay in `deps:` | Dependency link must exist in `deps:` |
| `receipt` | Return signed `faktri.receipt/v1` outcome receipts for handoffs sent to this peer (F6) | Matching outbound handoff must exist |
| `trigger` | Trigger manual/remote runs on a remote Bay | `policy.allow_remote_trigger: true` |
| `configure` | Patch **strictly allowlisted** overlay keys only: **`triggers[].enabled = false` (disable-only kill-switch; enabling requires local `admin`, S5/R12)**, `deps[].debounce` (`0s`–`1h`), `harnesses.<name>.model` (within `allowed_model_providers`), tightening `timeout`, and adding non-security notification channels. **Never** `triggers[].enabled = true`, `policy.*`, commands, `argv`, `prompt`, `plugin`, `image`, `secrets`, `env`, `sandbox`, `landing`, `autonomy`, `deps[].mode`, or raising `budget` (S9, R12). | `policy.allow_remote_config: true` |

Remote config overrides are **stored in an overlay layer** (`~/.faktri/overrides/<bay-id>.json`) and never silently rewrite the Bay's Git-tracked `faktri.yml`. Operators inspect active overrides via `faktri remote config show` and reset them anytime. Unknown or denied keys return `403 Forbidden` and write an entry to `audit_events` (S17).

---

## 4. Bidirectional Reporting & Heartbeats

Connected Remote Factories send periodic heartbeats (default every `15s`) over WebSocket:

```json
{
  "type": "heartbeat",
  "factory_id": "build-box",
  "ts": "2026-12-29T08:50:00Z",
  "status": "online",
  "active_runs": 1,
  "queued_handoffs": 0,
  "bays_count": 4,
  "paused_scopes": ["link:build-box/design-tokens->web-app"],
  "catalog_hash": "a3f19e..."
}
```

- **Online:** Heartbeat received within `45s`.
- **Degraded:** Missed heartbeats `45s–120s` or dead-letter queue > 0.
- **Offline:** No heartbeat for `> 120s`; Host Factory displays last-seen timestamp and switches outbound deliveries to store-and-forward mode.

Whenever `catalog_hash` changes (a Bay manifest was edited or added on the Remote Factory), the Host Factory automatically re-fetches `/v1/federation/catalog` and re-runs cross-factory graph & contract checks.

**Security & pause invariants across factories:**
- **Data only (S2):** Remote handoff payloads and trigger bodies are delivered exclusively as structured JSON data (`.faktri/run-context/inputs.json`), never interpolated into shell commands or prompts.
- **Sender, target, expiry & order (S7, R16):** `source.factory_id` and `signature.key_id` MUST match the authenticated peer; `target` MUST name the receiving Factory (and optional bay); envelopes past `expires_at` are rejected; deliveries are ordered lexicographically by `(source.epoch, source.sequence)` so post-restore `epoch` bumps advance cleanly while older deliveries become `stale_ignored`.
- **Remote text has no authority (S8):** Inbound remote manager messages carry `origin: "remote_untrusted"` and can never trigger runs, edit config, approve gates, alter pause states, or apply evolutions without an explicit local human decision (even in `autonomous` mode).
- **No remote privilege escalation (S5, S9, R12):** Remote config overlays (`PATCH /v1/federation/bays/{id}/config`) are restricted to the S9 allowlist and clamped by `[security.ceilings]` (disable-only for triggers).
- **Pause handling (F5):** When a remote `factory`, `bay`, or `dep` link is paused, incoming handoffs are acknowledged (`200 OK`) and stored durably as `paused_queued` until an `operator` or `admin` resumes that scope.

---

## 5. Offline Resilience: Store-and-Forward Outbox/Inbox

Developer laptops and remote PCs go offline frequently. FaktriOS guarantees **at-least-once delivery with idempotent execution**:

1. **Outbox (Sender):** Before attempting HTTP delivery, the Provider Factory commits a `handoff_deliveries` row with `status = 'queued'`.
2. **Exponential backoff:** Failed deliveries transition to `retrying` with jittered backoff: `5s`, `15s`, `45s`, `2m`, `10m`, `30m`, up to `24h` (configurable).
3. **Reconnect flush:** As soon as a peer heartbeat reconnects over WebSocket, the sender immediately drains all pending `queued`/`retrying` rows for that peer instead of waiting for the next timer tick.
4. **Inbox deduplication (Receiver):** The receiving Factory keys deduplication on `(target_bay_id, idempotency_key)`. Already-processed handoffs return `200 OK` without re-triggering runs.
5. **Dead-letter queue (DLQ):** After max attempts expire, delivery status becomes `dead_letter`, emitting an `on_failure` alert. Operators inspect via `faktri status --dlq` and re-queue via `faktri replay <handoff-id>`.

---

## 6. Secret Isolation Boundary

The following items **MUST NEVER** cross a Factory boundary over REST, WebSocket, catalog sync, or `HandoffEnvelope`:

- Values of any secret named in `stage.secrets`
- Local OS keychain items, `.env` files, or API keys for AI coding harnesses
- Git SSH keys or personal access tokens
- Factory Ed25519 private keys

If `policy.redact_secrets` is `true` (default), the sender applies substring + high-entropy pattern redaction to **all** streamed remote logs and status summaries, and **hard-rejects** any `HandoffEnvelope` payload containing an active secret value.
