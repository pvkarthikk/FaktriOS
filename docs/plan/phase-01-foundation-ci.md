# Phase 1 — Cordis Plugin Kernel, Manifest Validator & Stateless CI Mode

| Field | Value |
| --- | --- |
| **Phase** | 1 of 8 |
| **Release Tag** | `v0.1.1` *(re-implements `v0.1.0` baseline on Cordis plugin architecture)* |
| **Spec Milestone** | M1 Part A |
| **Profile** | `ci` (root profile; zero daemon, zero network) |
| **Tier** | `v1-core` |
| **Prerequisite** | Phase 0 (spec & schemas on `main`) |
| **Spec References** | [02 — `faktri.yml` Spec](../spec/02-faktri-yml-spec.md) · [03 — Typed Handoff Protocol](../spec/03-typed-handoff-protocol.md) (§5, §10, §17) · [06 — CLI](../spec/06-cli-and-web-ui.md) · [07 — Roadmap](../spec/07-roadmap-and-tech-stack.md) · [09 — Security](../spec/09-security-and-governance.md) (S2, S4, S14, S15) |
| **Spec IDs Covered** | `B1` (`validate`), `S2` (static), `S4` (static), `S14` (validation), `S15`, `F8` (`--ci`), `G1`, `G2` (`openapi`), `G8` (comment format, `T5`), `R2` (schema), `R5`, `Q4` (reject), `Q5` (`--tier v1-core`), `T2`, `P1–P5` |

---

## 1. Goal & Testable Software Deliverable

Build the domain-free **Go Cordis plugin kernel (`internal/cordis`)** modeled on **Cordis** and **DeepSeek Harness (`dsh`)**, define the Phase 1 capability seams (`internal/seams/*`), and implement every Phase 1 capability — schema validation, manifest loading, security rules, tier checks, DAG graph, OpenAPI contract diffing (`kin-openapi`), PR impact formatting, and every CLI subcommand — as swappable **plugins** mounted by the `ci` profile.

`cmd/faktri/main.go` becomes a thin ~35-line bootstrap that creates a root `cordis.Context`, mounts the `ci` profile, executes `cli.commands`, and unwinds all reversible effects via `defer ctx.Dispose()`.

> **Multi-repo CI note (T2):** `--ci` mode only sees manifests present in the checked-out workspace. Multi-repo CI pipelines must check out dependent repositories (e.g., sibling folders matched by `--manifests`). When zero dependent bays match, `--ci` emits an explicit reminder.

---

## 2. Capability Seams & Event Contracts Introduced

| Seam Package | Service Key(s) | Interface Summary | Events (`@mode`) |
| --- | --- | --- | --- |
| `internal/seams/cli` | `cli.commands` | `RegisterCommand(cmd) Disposer`, `Root()`, `Flags()`, `Execute()` | — |
| `internal/seams/schema` | `schema.registry` | `ValidateFaktriV1(raw)`, `CheckOfflineRefs(root, v)`, `ReadSchema(name)` | — |
| `internal/seams/manifest` | `manifest.loader`, `manifest.validator`, `manifest.scaffold` | `LoadFile`/`LoadBytes`, `Validate(lm, opts)`, `InitBay(dir, id, tpl)` | `manifest/validate` (`waterfall`) |
| `internal/seams/graph` | `graph.service` | `ExpandGlob`, `Build`, `TopoSort`, `Render{ASCII,DOT,Mermaid,JSON}`, `PlanCascade` | — |
| `internal/seams/contract` | `contract.registry` | `Register(adapter) Disposer`, `Get(kind)`, `Kinds()`, `CheckConsumer(...)` | — |
| `internal/seams/impact` | `impact.formatter` | `RegisterFormat(name, fn) Disposer`, `Format(rep, format)`, `Formats()` | — |

---

## 3. Plugins Introduced (`profiles`: `ci`)

| Plugin Package | `Inject` (Required) | Provides / Hooks | Sealed | Reversible Effect |
| --- | --- | --- | :---: | --- |
| `plugins/core/schemas` | — | `schema.registry` (embedded Draft 2020-12, offline `URLLoader`, `S15`) | No | Unregisters service |
| `plugins/manifest/loader` | — | `manifest.loader` (strict `yaml.Node`, keeps `on:` as string `"on"`, `P5`) | No | Unregisters service |
| `plugins/manifest/validator` | `schema.registry` | `manifest.validator`; dispatches `manifest/validate` `waterfall` | No | Unregisters service |
| `plugins/manifest/rules-security` | — | Hooks `manifest/validate` (`Prepend: true`): `Q4`, `S2`, `S4`, `S14`, `S15`, `S11` | **Yes** | Removes listener |
| `plugins/manifest/rules-tier` | — | Hooks `manifest/validate`: `Q5` (`--tier v1-core`) | No | Removes listener |
| `plugins/manifest/scaffold` | — | `manifest.scaffold` (`InitBay`) | No | Unregisters service |
| `plugins/graph/core` | — | `graph.service` (`**` glob, Kahn cycle check, renderers, cascade plan) | No | Unregisters service |
| `plugins/contract/registry` | — | `contract.registry` (adapter registry + consumer schema/map checker) | No | Unregisters service |
| `plugins/contract/openapi` | `contract.registry` | Registers `openapi` adapter via `kin-openapi` (`IsExternalRefsAllowed: false`, `P2`) | No | Unregisters adapter |
| `plugins/impact/formatter` | — | `impact.formatter` (`text`, `github-pr-comment`, `gitlab-mr`, `json`, `sarif`, `T5`) | No | Unregisters service |
| `plugins/cli/root` | — | `cli.commands` (Cobra root + global flags) | No | Unregisters service |
| `plugins/cli/cmd-version` | `cli.commands` | Registers `faktri version` | No | Removes subcommand |
| `plugins/cli/cmd-plugins` | `cli.commands` | Registers `faktri plugins list [--graph] [--format text\|mermaid\|json] [--profile <name>]` | No | Removes subcommand |
| `plugins/cli/cmd-init` | `cli.commands`, `manifest.scaffold` | Registers `faktri init` | No | Removes subcommand |
| `plugins/cli/cmd-validate` | `cli.commands`, `manifest.loader`, `manifest.validator`, `graph.service` | Registers `faktri validate` | No | Removes subcommand |
| `plugins/cli/cmd-graph` | `cli.commands`, `manifest.loader`, `graph.service` | Registers `faktri graph` | No | Removes subcommand |
| `plugins/cli/cmd-contracts` | `cli.commands`, `manifest.loader`, `graph.service`, `contract.registry`, `impact.formatter` | Registers `faktri check-contracts` | No | Removes subcommand |
| `plugins/cli/cmd-plan` | `cli.commands`, `manifest.loader`, `graph.service`, `impact.formatter` | Registers `faktri plan` | No | Removes subcommand |
| `plugins/cli/cmd-impact` | `cli.commands`, `manifest.loader`, `graph.service`, `contract.registry`, `impact.formatter` | Registers `faktri impact` | No | Removes subcommand |

### Supported OpenAPI 3.0/3.1 Diff Subset (P2 — `kin-openapi`)

- **Paths & operations:** removed path or HTTP method.
- **Parameters:** removed parameter; added required parameter; parameter type change or removed enum value.
- **Request bodies:** optional→required; removed media type; new required property; property type change; removed enum value.
- **Responses (2xx):** removed 2xx status code; removed media type; removed property; required→optional regression; property type change; removed enum value.
- **Consumer schema & map:** checks dependent `deps[].input_schema` required fields and `map` (`$.payload.<field>`) against provider `outputs.<event>.schema`.

### OpenAPI Fixtures Retained (`P1`)

- `examples/core-only/api-service/api/openapi.yaml`
- `examples/payments-api/api/openapi.yaml`
- `tests/testdata/openapi/base.yaml`, `additive.yaml`, `breaking.yaml`

---

## 4. Implementation Tasks

1. Remove old monolithic non-plugin Phase 1 packages (`internal/{manifest,graph,contract,impact}`, `cmd/faktri/root.go`, `cmd/faktri/cmd_*.go`).
2. Implement `internal/cordis` kernel: `service.go`, `events.go` (5 dispatch modes + `Prepend`), `scope.go` (LIFO effects + reactive lifecycle), `context.go` (`Isolate`, `Provide`, `Use`, `Plugin`), `registry.go` (`Snapshot`, ASCII/Mermaid), and `loader.go` (`Profile`, `Extends`, `Sealed` protection, cycle check, `VerifyReady`).
3. Implement pure Go seam packages under `internal/seams/{cli,schema,manifest,graph,contract,impact}`.
4. Implement all 19 Phase 1 plugins under `plugins/` (ensuring zero concrete imports between sibling plugins; every collaboration goes through `internal/seams/*` and `internal/cordis`).
5. Implement `profiles/profiles.go` defining the `ci` profile (intentionally registering consumers before providers to prove reactive `Inject` resolution!).
6. Rewrite `cmd/faktri/main.go` as a thin Cordis bootstrap.
7. Write comprehensive unit tests (`internal/cordis/cordis_test.go`, plugin tests) and update `tests/acceptance/phase01_test.go` covering `AC-1.1` through `AC-1.20`.
8. Update `CHANGELOG.md` for `v0.1.1` and verify `ci.yml` and `release.yml` smoke-test `faktri plugins list`.

---

## 5. Detailed Acceptance Criteria

### Functional & CLI

- [ ] **AC-1.1:** `faktri version --json` exits `0` with `-ldflags`-injected `version`, `commit`, and `build_date`.
- [ ] **AC-1.2:** `faktri init <tmp-dir> --bay demo-api` creates a valid `faktri.yml` and `.faktri/outputs/`; `faktri validate <tmp-dir>/faktri.yml --tier v1-core --ci` exits `0`.
- [ ] **AC-1.3:** Both `examples/core-only/*/faktri.yml` pass `faktri validate --tier v1-core --ci` (exit `0`).
- [ ] **AC-1.4:** `examples/payments-api/faktri.yml` and `examples/web-app/faktri.yml` pass default `validate` (exit `0`) and fail `--tier v1-core` (exit `2`) listing `Q5` diagnostics.
- [ ] **AC-1.5:** `faktri graph --manifests "examples/core-only/*/faktri.yml" --format mermaid` (and `ascii`, `dot`, `json`) exits `0` showing `api-service -> web-client`.
- [ ] **AC-1.6 (P1, P2):** `faktri check-contracts --ci` passes (`0`) for `base.yaml` vs `additive.yaml` and exits `3` for `base.yaml` vs `breaking.yaml` across `github-pr-comment`, `gitlab-mr`, `json`, and `sarif`. Both example `api/openapi.yaml` files parse offline via `kin-openapi`.
- [ ] **AC-1.7:** `faktri plan api-service --event release --ci --manifests "examples/core-only/*/faktri.yml"` exits `0` listing `web-client` (`approve`).
- [ ] **AC-1.8 (T5):** `faktri impact api-service --counts-only` (or `bay.impact_comment.visibility: counts-only`) outputs aggregate counts with zero dependent bay names, aliases, or repo URLs.
- [ ] **AC-1.17 (P5):** Unquoted `on:` under `deps[]` parses as string `"on"` (never YAML boolean `true`) and passes Draft 2020-12 validation in unit and acceptance tests.
- [ ] **AC-1.18 (T2):** Running `plan` or `check-contracts --ci` with zero matched dependent bays prints the multi-repo checkout reminder.

### Security & Governance (Negative Tests)

- [ ] **AC-1.9 (S2):** `${inputs.*}`, `${deps.*}`, `${trigger.*}` in `command`/`prompt` exit `2` (`S2`).
- [ ] **AC-1.10 (S4):** `role: verify` with `allow_failure: true` (or `land`/`release`/`deploy` without verify ancestor) exits `2` (`S4`).
- [ ] **AC-1.11 (S14):** Unpinned container/docker image without `@sha256:<64-hex>` exits `2` (`S14`).
- [ ] **AC-1.12 (S15):** `..` traversal, absolute paths, escaping symlinks, and external `http://`/`https://` JSON Schema or OpenAPI `$ref` exit `2` with zero network traffic.
- [ ] **AC-1.13 (Q4):** `policy.max_concurrent_runs` exits `2` pointing to `bay.assembly_lines.max_lines`.
- [ ] **AC-1.14 (Cycle):** Dependency cycle (`a -> b -> a`) exits `2` naming the cycle path.

### Cross-Platform & Build

- [ ] **AC-1.15:** `CGO_ENABLED=0` builds clean binaries for `linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`, `windows/amd64` (`.exe`), and `windows/arm64` (`.exe`).
- [ ] **AC-1.16 (P3):** `.github/workflows/ci.yml` runs unit and acceptance suites on both `ubuntu-latest` and `windows-latest`, cross-builds the Windows `.exe` on Ubuntu, and smoke-tests the natively built `faktri-windows-amd64.exe` on `windows-latest` on every push/PR; a `required` gate job needs all of them.

### Cordis Plugin Architecture Criteria

- [ ] **AC-1.19 (Cordis Kernel):** Unit + `-race` tests verify: (a) consumer mounted before provider activates automatically once provider mounts; (b) disposing a provider suspends dependents and re-activates them when a replacement mounts; (c) effects unwind strictly LIFO on unload and `Apply` failure; (d) all 5 event dispatch modes (`emit`, `waterfall` with `Prepend` + short-circuit, `bail`, `serial`, `parallel`) enforce mode consistency; (e) `Isolate(key)` swaps providers per realm without affecting siblings; (f) circular `Inject` deps are detected; (g) `Sealed` plugins cannot be disabled by profile overrides.
- [ ] **AC-1.20 (Live Registry Introspection):** `faktri plugins list --format json` exits `0`, reports all 19 Phase 1 plugins as `active`, marks `manifest/rules-security` as `sealed: true`, and `--graph` emits Mermaid/ASCII dependency edges. Unloading `plugins/contract/openapi` removes `"openapi"` from `contract.registry`; unloading any CLI plugin removes its Cobra subcommand cleanly.

---

## 6. Automated Verification Commands & Tagging Checklist

```bash
go mod tidy
go vet ./...
CGO_ENABLED=1 go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath \
  -ldflags="-s -w -X github.com/pvkarthikk/FaktriOS/internal/version.Version=v0.1.1" \
  -o dist/faktri-windows-amd64.exe ./cmd/faktri
file dist/faktri-windows-amd64.exe | grep -q "PE32+"

git tag -a v0.1.1 -m "Phase 1 (Cordis): Go Cordis plugin kernel, seams, plugins, validator & stateless CI mode"
git push origin main --tags
```
