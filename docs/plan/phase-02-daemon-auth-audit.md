# Phase 2 — SQLite State Store, Daemon IPC, Auth/RBAC, Policy & Audit Log

| Field | Value |
| --- | --- |
| **Phase** | 2 of 8 |
| **Release Tag** | `v0.2.0` |
| **Spec Milestone** | M1 Part B |
| **Profile** | `local-daemon` (extends `ci`) |
| **Tier** | `v1-core` |
| **Prerequisite** | [Phase 1 — `v0.1.1`](phase-01-foundation-ci.md) |
| **Spec References** | [06 — CLI & API](../spec/06-cli-and-web-ui.md) · [09 — Security & Governance](../spec/09-security-and-governance.md) (S1, S5, S11, S12, S13, S17) · [04 — Harnesses](../spec/04-harnesses-and-channels.md) |
| **Spec IDs Covered** | `B1` (`register`, `trust`), `B14`, `S1`, `S5`, `S11`, `S12` (`0700`/`0600` ACLs), `S13`, `S17` (local chain), `N6` (model), `N7`, `N8`, `N9`, `N16` (ceilings), `N21` (keystore), `R1` (profiles), `R13` (mapping), `R14` |

---

## 1. Goal & Testable Software Deliverable

Extend the `ci` profile into **`local-daemon`** by mounting the persistent SQLite ledger, OS keystore, universal secret redactor, authentication/RBAC (`solo` and `team` profiles), policy ceilings & Safe Defaults gate, trusted-branch manifest pinning, hash-chained audit log, and local IPC HTTP daemon — every component registered as a swappable Cordis plugin with `Sealed` security interceptors.

---

## 2. Capability Seams & Event Contracts Introduced

| Seam Package | Service Key | Interface Summary | Events (`@mode`) |
| --- | --- | --- | --- |
| `internal/seams/store` | `store.db` | `DB()`, `Tx()`, `Migrate(fs)` | — |
| `internal/seams/audit` | `audit.log` | `Append(ev)`, `List(filter)`, `Verify()`, `Checkpoint()` | `audit/append` (`waterfall`) |
| `internal/seams/redact` | `redact.scrubber` | `Scrub(s)`, `ScrubBytes(b)`, `RegisterSecret(val)` | — |
| `internal/seams/keystore` | `keystore.store` | `Get(key)`, `Set(key, val)`, `Delete(key)` | — |
| `internal/seams/auth` | `auth.rbac` | `InitAdmin`, `RecoverAdmin`, `Login`, `Logout`, `Verify`, `CheckRole`, `Users` | — |
| `internal/seams/policy` | `policy.gate` | `Ceilings()`, `EvaluateRegistration(lm)`, `DiffEscalation(old, new)`, `Approve(bay)` | `policy/evaluate` (`waterfall`) |
| `internal/seams/trust` | `trust.pin` | `Pin(bay)`, `Status(bay)`, `Diff(bay)` | — |
| `internal/seams/ipc` | `ipc.server` | `RegisterRoute(method, pattern, role, handler) Disposer`, `Serve()`, `Client()` | `api/request` (`waterfall`) |
| `internal/seams/daemon` | `daemon.lifecycle` | `Start()`, `Stop()`, `Status()` | — |

---

## 3. Plugins Introduced (`profiles`: `local-daemon` extends `ci`)

| Plugin Package | `Inject` (Required) | Provides / Hooks | Sealed | Reversible Effect |
| --- | --- | --- | :---: | --- |
| `plugins/store/sqlite` | — | `store.db` (`modernc.org/sqlite`, WAL, `0700`/`0600` ACLs, migrations `0001–0003`) | No | Closes DB cleanly |
| `plugins/redact/default` | — | `redact.scrubber`; hooks `audit/append` (`Prepend: true`, `S11`) | **Yes** | Removes listener + service |
| `plugins/keystore/os` | — | `keystore.store` (`go-keyring` + `0600` encrypted CI fallback, `N21`) | No | Unregisters service |
| `plugins/audit/chain` | `store.db`, `keystore.store`, `redact.scrubber` | `audit.log` (SHA-256 chain + Ed25519 checkpoints, `S17`) | No | Unregisters service |
| `plugins/auth/rbac` | `store.db`, `keystore.store`, `audit.log` | `auth.rbac`; hooks `api/request` (`Prepend: true`, Bearer + RBAC, `S1`, `R1`, `N6`, `N7`, `R13`, `R14`) | **Yes** | Removes middleware + service |
| `plugins/policy/ceilings` | `store.db`, `audit.log` | `policy.gate`; hooks `policy/evaluate` (`Prepend: true`, Safe Defaults + `N8`/`N9`/`N16`) | **Yes** | Removes hook + service |
| `plugins/trust/git` | `store.db`, `audit.log` | `trust.pin` (`trusted_branch` SHA-256 pinning, `S13`) | No | Unregisters service |
| `plugins/api/http` | `auth.rbac`, `policy.gate`, `trust.pin`, `audit.log` | `ipc.server` (Unix socket `0600` / Windows Named Pipe `go-winio`, dispatches `api/request`) | No | Stops listener + removes routes |
| `plugins/daemon/core` | `ipc.server`, `store.db` | `daemon.lifecycle` (PID/lockfile, graceful Cordis `ctx.Dispose()`) | No | Stops daemon + cleans lock |
| `plugins/cli/cmd-{daemon,admin,auth,users,register,trust,policy,audit}` | `cli.commands` + domain seam | Registers Phase 2 CLI subcommands (`exit 4` on auth/policy denial) | No | Removes subcommands |

### SQLite Tables (`0001`–`0003`) & API Endpoints

- Tables: `schema_migrations`, `factory_config`, `principals`, `role_bindings`, `principal_external_ids`, `sessions`, `recovery_key_meta`, `bays`, `bay_privilege_baselines`, `bay_privilege_tombstones`, `bay_trust_pins`, `pending_policy_approvals`, `audit_events`, `audit_checkpoints`.
- REST: `POST /api/v1/auth/{login,logout}`, `GET /api/v1/auth/me`, `GET/POST /api/v1/bays`, `POST /api/v1/bays/{id}/trust`, `GET /api/v1/policy/approvals`, `POST /api/v1/policy/approvals/{id}/decision`, `GET /api/v1/audit`, `GET /api/v1/audit/verify`.

---

## 4. Implementation Tasks

1. Define seam packages under `internal/seams/{store,audit,redact,keystore,auth,policy,trust,ipc,daemon}`.
2. Implement `plugins/store/sqlite` with embedded forward migrations `0001–0003` and `0700`/`0600` file permissions.
3. Implement `Sealed` plugins `plugins/redact/default`, `plugins/auth/rbac`, and `plugins/policy/ceilings` using `Prepend: true` waterfall hooks.
4. Implement `plugins/keystore/os`, `plugins/audit/chain`, `plugins/trust/git`, `plugins/api/http` (Unix + `go-winio`), and `plugins/daemon/core`.
5. Implement Phase 2 CLI command plugins and register `local-daemon` profile (`Extends: ["ci"]`) in `profiles/profiles.go`.
6. Write unit tests and `tests/acceptance/phase02_test.go`.

---

## 5. Detailed Acceptance Criteria

### Functional & CLI

- [ ] **AC-2.1:** `faktri admin init --user usr_admin --profile solo` initializes SQLite, prints a one-time offline recovery key, creates the initial `admin` principal, and persists profile `solo`; re-running exits `4`.
- [ ] **AC-2.2:** `faktri daemon start`, `status` (exit `0`), `0600` socket / `0700` dir, and clean `stop` removing PID/lock files.
- [ ] **AC-2.3:** `faktri login`, `whoami`, `logout` manage OS-keystore session tokens.
- [ ] **AC-2.4:** `faktri users grant usr_dev --role approver --bay api-service` scopes access strictly to `api-service`.
- [ ] **AC-2.5:** `faktri register` activates Safe-Defaults bays immediately; `examples/core-only/api-service/faktri.yml` enters `pending_admin_approval` until `faktri policy approve`.
- [ ] **AC-2.6:** `faktri trust api-service` pins `trusted_branch` SHA-256; `--diff` previews branch changes.
- [ ] **AC-2.7:** `faktri audit list` shows redacted events; `faktri audit verify` exits `0`.

### Security & Governance (Negative Tests)

- [ ] **AC-2.8 (S1):** Unauthenticated API calls return `401`; `viewer` calling `POST /api/v1/bays` returns `403` (CLI exit `4`).
- [ ] **AC-2.9 (R14):** `admin recover` fails while daemon runs, succeeds stopped with valid key, rotates key, and logs `admin_break_glass_recovery`.
- [ ] **AC-2.10 (N8/N9):** Re-registering a removed bay keeps tombstoned audit history and re-evaluates Safe Defaults; every `N9` escalation requires `admin`.
- [ ] **AC-2.11 (N6):** Service identities (`svc_cron`, `svc_git`, `svc_handoff`, `svc_manager:*`) are rejected from `approver`/`admin`.
- [ ] **AC-2.12 (S11):** `redact/default` scrubs known secrets, PATs, API keys, and PEM blocks from logs and audit payloads; disallowed providers are rejected.
- [ ] **AC-2.13 (S13):** Editing `faktri.yml` on `trusted_branch` after pinning sets status `drifted`.
- [ ] **AC-2.14 (S17):** Tampering or deleting a row in `audit_events` makes `faktri audit verify` exit non-zero naming the broken `seq`.

### Cross-Platform, Build & Cordis Plugin Architecture

- [ ] **AC-2.15:** Production binaries are static (`CGO_ENABLED=0`, pure-Go SQLite); `CGO_ENABLED=1 go test -race ./...` passes separately on supported Ubuntu (the race detector requires cgo), and CI requires both jobs.
- [ ] **AC-2.16:** `windows-latest` CI runs `faktri-windows-amd64.exe` daemon init/start/status/audit-verify/stop over Named Pipe.
- [ ] **AC-2.17 (Cordis Seam Swap & Sealed Hooks):** Swapping `keystore.store` in an `Isolate` realm (e.g., in-memory test keystore) requires zero changes to `audit/chain` or `auth/rbac`; attempting to disable `Sealed` plugins `auth/rbac`, `redact/default`, or `policy/ceilings` via profile override is rejected; `api/http` unregisters every plugin-contributed route cleanly on `Dispose()`.

---

## 6. Automated Verification Commands & Tagging Checklist

```bash
go vet ./...
CGO_ENABLED=1 go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

git tag -a v0.2.0 -m "Phase 2: Cordis daemon, SQLite store, auth/RBAC, policy gates, trust, and audit log"
git push origin main --tags
```
