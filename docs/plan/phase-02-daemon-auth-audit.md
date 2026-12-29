# Phase 2 — SQLite State Store, Daemon IPC, Auth/RBAC, Policy & Audit Log

| Field | Value |
| --- | --- |
| **Phase** | 2 of 8 |
| **Release Tag** | `v0.2.0` |
| **Spec Milestone** | M1 Part B |
| **Tier** | `v1-core` |
| **Prerequisite** | [Phase 1 — `v0.1.0`](phase-01-foundation-ci.md) |
| **Spec References** | [06 — CLI & API](../spec/06-cli-and-web-ui.md) · [09 — Security & Governance](../spec/09-security-and-governance.md) (S1, S5, S11, S12, S13, S17) · [04 — Harnesses](../spec/04-harnesses-and-channels.md) |
| **Spec IDs Covered** | `B1` (`register`, `trust`), `B14`, `S1`, `S5`, `S11`, `S12` (`0700`/`0600` ACLs), `S13`, `S17` (local chain), `N6` (model), `N7`, `N8`, `N9`, `N16` (ceilings), `N21` (keystore), `R1` (profiles), `R13` (mapping), `R14` |

---

## 1. Goal & Testable Software Deliverable

Introduce the persistent local FaktriOS daemon (`faktri daemon`), pure-Go SQLite ledger, OS-keystore credentials, authentication/RBAC with `solo` and `team` governance profiles, policy ceiling & Safe Defaults registration gates, trusted-branch manifest pinning, universal secret redaction, and the tamper-evident hash-chained audit log.

At the end of Phase 2, users can run a real authenticated daemon on Linux, macOS, and Windows, initialize an admin with an offline break-glass recovery key, register bays with enforced Safe Defaults / escalation approval, pin trusted manifests, and verify cryptographic integrity of the audit log.

---

## 2. Go Packages & Key Components

| Package | Files | Responsibilities |
| --- | --- | --- |
| `internal/store` | `db.go`, `migrations/0001_init.sql`, `migrations/0002_auth_policy.sql`, `migrations/0003_audit.sql` | Pure-Go SQLite (`modernc.org/sqlite`), WAL mode, foreign keys, `0700` home dir / `0600` DB permissions (S12), embedded forward migrations, transactional repository helpers. |
| `internal/audit` | `chain.go`, `checkpoint.go`, `verify.go` | Append-only `audit_events` table with SHA-256 hash chain (`prev_hash -> hash`), periodic Ed25519-signed checkpoints, query filters, and `Verify()` detecting any modified/deleted/reordered row (S17). |
| `internal/redact` | `redact.go`, `patterns.go` | Universal pre-log / pre-send secret scrubber (known secret values, bearer/API tokens, AWS/GitHub/npm/OpenAI/Anthropic key patterns, PEM blocks) with entropy + exact-value redaction (S11). |
| `internal/keystore` | `keystore.go`, `file_fallback.go` | OS keystore wrapper (`go-keyring`) storing session tokens, factory Ed25519 signing key, and bot landing credential refs (`N21`), plus explicit CI-only encrypted file fallback. |
| `internal/auth` | `principals.go`, `rbac.go`, `profiles.go`, `recovery.go`, `service_ids.go` | Users, hashed session tokens, `solo` vs `team` profiles (`R1`), bay/env-scoped roles (`viewer`, `operator`, `approver`, `admin`, `N7`), `principal_external_ids` mapping for chat & git authors (`R13`), fixed-scope service identities (`N6`), one-time offline recovery key (`R14`). |
| `internal/policy` | `ceilings.go`, `defaults.go`, `baseline.go`, `diff.go` | Loads `[security.ceilings]` config, computes Safe Defaults comparison (`N8`), stores immutable `bay_privilege_baselines` + tombstones on bay removal, computes complete escalation diff list (`N9`: `redact_secrets: false`, `allowed_hosts` additions, new secrets, image/plugin changes, trigger additions/widening, removed protected paths, disabled `wait_for_merge`/`ignore_faktri_commits`), enforces `allowed_model_providers` (S11) and no blind `allowed_hosts` set union (`N16`). |
| `internal/trust` | `pin.go` | Reads `faktri.yml` exclusively from `bay.repo.trusted_branch` via git show/object lookup, records SHA-256 pin, flags drift, and marks fork PR policy (S13). |
| `internal/api` | `server.go`, `transport_unix.go`, `transport_windows.go`, `middleware.go`, `handlers_auth.go`, `handlers_bays.go`, `handlers_policy.go`, `handlers_audit.go` | HTTP/1.1 REST API over Unix domain socket (`~/.faktri/faktri.sock`, `0600`) and Windows Named Pipe (`\\.\pipe\faktri-<user-sid>` via `go-winio`), mandatory Bearer auth (except `/api/v1/auth/login`), RBAC middleware, redacted error responses. |
| `internal/daemon` | `daemon.go`, `lock.go` | Start/stop/status lifecycle, PID/lockfile, graceful shutdown, IPC readiness probe. |

### SQLite Tables Introduced (`0001`–`0003`)

- `schema_migrations`, `factory_config` (`profile`, `initialized_at`, `epoch`)
- `principals`, `role_bindings` (`principal_id`, `role`, `scope_type`, `scope_id`), `principal_external_ids` (`provider`, `external_id`), `sessions`, `recovery_key_meta`
- `bays`, `bay_privilege_baselines`, `bay_privilege_tombstones`, `bay_trust_pins`, `pending_policy_approvals`
- `audit_events` (`seq`, `ts`, `actor_id`, `actor_role`, `action`, `target`, `payload_json`, `prev_hash`, `hash`), `audit_checkpoints`

### CLI Commands Added

- `faktri daemon start | stop | status`
- `faktri admin init [--user <id>] [--profile solo|team]`
- `faktri admin recover --user <id>`
- `faktri login [--user <id>]` · `faktri logout` · `faktri whoami`
- `faktri users list | add <id> --role <r> | grant|revoke <id> --role <r> [--bay <id> | --env <bay>/<env>] | link-chat <id> <provider>:<uid> | rm <id>`
- `faktri register [path]`
- `faktri trust <bay-id> [--diff]`
- `faktri policy approve <bay-id> [--diff]`
- `faktri audit list [--actor <id>] [--action <t>] [--since <d>] | verify`

### HTTP API Endpoints Added

- `POST /api/v1/auth/login`, `POST /api/v1/auth/logout`, `GET /api/v1/auth/me`
- `GET /api/v1/bays`, `POST /api/v1/bays`, `POST /api/v1/bays/{id}/trust`
- `GET /api/v1/policy/approvals`, `POST /api/v1/policy/approvals/{id}/decision`
- `GET /api/v1/audit`, `GET /api/v1/audit/verify`

---

## 3. Implementation Tasks

1. Implement `internal/store` with pure-Go SQLite, WAL mode, strict `0700`/`0600` file permissions, and forward migrations `0001`–`0003`.
2. Implement `internal/redact` with comprehensive regex + dynamic known-secret scrubbing and zero-allocation fast path for clean lines.
3. Implement `internal/audit` with append-only hash-chaining, Ed25519 checkpoint signing, and full-chain `Verify()`.
4. Implement `internal/keystore` supporting macOS/Linux/Windows OS keystores plus a documented headless CI fallback encrypted with an ephemeral key file (`0600`).
5. Implement `internal/auth` covering `solo` (`allow_self_approval: true`) and `team` (`allow_self_approval: false`) profiles, bay/env-scoped RBAC bindings, `principal_external_ids` (chat + git author mapping), service identities (`svc_cron`, `svc_git`, `svc_handoff`, `svc_manager:*`), and offline `admin recover` key generation/rotation.
6. Implement `internal/policy` comparing manifests against Safe Defaults, `[security.ceilings]`, and tombstoned baselines for complete `N9` escalation diffing.
7. Implement `internal/trust` reading `faktri.yml` exclusively from `trusted_branch` and verifying SHA-256 pins.
8. Implement `internal/api` + `internal/daemon` with Unix socket (`0600`) and Windows Named Pipe (`go-winio`) support.
9. Add Cobra CLI commands with exit code `4` for all auth/RBAC/policy denials.
10. Write unit tests + `tests/acceptance/phase02_test.go` covering positive flows and every negative security assertion.

---

## 4. Detailed Acceptance Criteria

### Functional & CLI

- [ ] **AC-2.1:** `faktri admin init --user usr_admin --profile solo` initializes SQLite, prints a one-time offline recovery key, creates the initial `admin` principal, and persists profile `solo`; running `admin init` a second time exits `4` and refuses to overwrite state.
- [ ] **AC-2.2:** `faktri daemon start` starts cleanly, `faktri daemon status` exits `0`, Unix socket `~/.faktri/faktri.sock` has mode `0600` (and `~/.faktri` has `0700`), and `faktri daemon stop` shuts down cleanly removing stale PID/lock files.
- [ ] **AC-2.3:** `faktri login`, `faktri whoami`, and `faktri logout` manage OS-keystore session tokens; `whoami` prints principal ID, profile, and scoped role bindings.
- [ ] **AC-2.4:** `faktri users grant usr_dev --role approver --bay api-service` grants scoped access ONLY to `api-service`; `usr_dev` cannot approve or mutate `web-client`.
- [ ] **AC-2.5:** `faktri register` registers a Safe-Defaults manifest immediately as `active`; registering `examples/core-only/api-service/faktri.yml` (which uses `secrets`, `allowed_hosts`, etc.) places it in `pending_admin_approval` until an `admin` runs `faktri policy approve api-service`.
- [ ] **AC-2.6:** `faktri trust api-service` pins the SHA-256 of `faktri.yml` from `bay.repo.trusted_branch`; `faktri trust api-service --diff` shows the exact diff after a branch update.
- [ ] **AC-2.7:** `faktri audit list` returns redacted structured events for init, login, user grant, register, policy approve, and trust; `faktri audit verify` exits `0`.

### Security & Governance (Negative Tests)

- [ ] **AC-2.8 (S1):** Any HTTP API call (other than `/api/v1/auth/login`) without a valid Bearer token returns HTTP `401`; a `viewer` calling `POST /api/v1/bays` returns HTTP `403` and CLI exits `4`.
- [ ] **AC-2.9 (R14):** `faktri admin recover --user usr_admin` fails while the daemon is running, succeeds only when stopped with the valid offline recovery key, rotates the recovery key (old key rejected afterwards), and records an `admin_break_glass_recovery` audit event.
- [ ] **AC-2.10 (N8/N9):** Removing a bay and re-registering it retains its tombstoned audit record and re-evaluates from Safe Defaults; every `N9` escalation (`redact_secrets: false`, extra `allowed_hosts`, new secret, image digest bump, new/enabled trigger) requires `admin` approval.
- [ ] **AC-2.11 (N6):** Service identities (`svc_cron`, `svc_git`, `svc_handoff`, `svc_manager:*`) are rejected if passed to `users grant --role approver` or `admin`.
- [ ] **AC-2.12 (S11):** `internal/redact` scrubs exact registered secrets, GitHub PATs, Anthropic/OpenAI keys, and PEM private keys from logs and audit payloads; manifests using a provider outside `policy.allowed_model_providers` are rejected.
- [ ] **AC-2.13 (S13):** Modifying `faktri.yml` on `trusted_branch` after pinning sets trust status to `drifted` (blocking privileged operations until `faktri trust`).
- [ ] **AC-2.14 (S17):** Manually altering a single byte in `audit_events.payload_json` or deleting a row in SQLite causes `faktri audit verify` to exit non-zero pinpointing the broken `seq`.

### Cross-Platform & Build

- [ ] **AC-2.15:** `go test -race ./...` passes with pure-Go SQLite (`CGO_ENABLED=0`).
- [ ] **AC-2.16:** `windows-latest` CI runs `faktri-windows-amd64.exe` daemon init/start/status/audit-verify/stop over Named Pipe cleanly.

---

## 5. Automated Verification Commands & Tagging Checklist

```bash
go vet ./...
go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

# Confirm zero-CGO cross-build for Windows .exe
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath \
  -ldflags="-s -w -X github.com/pvkarthikk/FaktriOS/internal/version.Version=v0.2.0" \
  -o dist/faktri-windows-amd64.exe ./cmd/faktri

git tag -a v0.2.0 -m "Phase 2: SQLite store, daemon IPC, auth/RBAC, policy gates, trust, and audit log"
git push origin main --tags
```
