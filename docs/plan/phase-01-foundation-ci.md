# Phase 1 — Foundation, Manifest Validator & Stateless CI Mode

| Field | Value |
| --- | --- |
| **Phase** | 1 of 8 |
| **Release Tag** | `v0.1.0` |
| **Spec Milestone** | M1 Part A |
| **Tier** | `v1-core` |
| **Prerequisite** | Phase 0 (current spec & schemas on `main`) |
| **Spec References** | [02 — `faktri.yml` Spec](../spec/02-faktri-yml-spec.md) · [03 — Typed Handoff Protocol](../spec/03-typed-handoff-protocol.md) (§5, §10, §17) · [06 — CLI](../spec/06-cli-and-web-ui.md) · [07 — Roadmap](../spec/07-roadmap-and-tech-stack.md) · [09 — Security](../spec/09-security-and-governance.md) (S2, S4, S14, S15) |
| **Spec IDs Covered** | `B1` (`validate`), `S2` (static), `S4` (static), `S14` (validation), `S15`, `F8` (`--ci`), `G1`, `G2` (`openapi`), `G8` (comment format, `T5`), `R2` (schema), `R5`, `Q4` (reject), `Q5` (`--tier v1-core`), `T2` (multi-repo CI checkout note), `P1–P5` |

---

## 1. Goal & Testable Software Deliverable

Bootstrap the Go `1.24` repository (`github.com/pvkarthikk/FaktriOS`) and ship the first standalone, single-binary CLI (`faktri` / `faktri-windows-amd64.exe`). At the end of Phase 1, any developer or CI pipeline (GitHub Actions / GitLab CI) can run `faktri` with **zero daemon and zero agents** to:

- Scaffold a valid `faktri.yml` (`faktri init`).
- Validate single or multi-bay manifests against embedded offline Draft 2020-12 JSON Schemas plus security and tier rules (`faktri validate --tier v1-core --ci`).
- Render cross-bay dependency graphs and detect cycles (`faktri graph`).
- Check OpenAPI-backed provider/consumer contract compatibility using `github.com/getkin/kin-openapi` offline (`faktri check-contracts --ci`).
- Preview downstream cascade impact and format deterministic PR comments (`faktri plan --ci`, `faktri impact`), including `--counts-only` for public repos (`T5`).

> **Multi-repo CI note (T2):** `--ci` mode only sees manifests present in the checked-out workspace. In multi-repo setups, the CI job must also check out dependent repositories (e.g., sibling folders matched by `--manifests`) or pass a fetched manifests directory. When zero dependent bays are found, `--ci` prints an explicit reminder instead of silently reporting "no impact".

---

## 2. Go Packages & Key Components

| Package | Files | Responsibilities |
| --- | --- | --- |
| `cmd/faktri` | `main.go`, `root.go`, `cmd_version.go`, `cmd_init.go`, `cmd_validate.go`, `cmd_graph.go`, `cmd_contracts.go`, `cmd_plan.go`, `cmd_impact.go` | Cobra CLI root, global flags (`--home`, `--json`, `--verbose`, `--no-color`), deterministic exit codes (`0`, `1`, `2`, `3`). |
| `internal/version` | `version.go` | Exports `Version`, `Commit`, `BuildDate` populated via `-ldflags`. |
| `internal/exitcode` | `exitcode.go` | Typed exit code wrapper (`0, 1, 2, 3, 4, 5`). |
| `schemas` | `embed.go` | `//go:embed *.json` embedding all 5 Draft 2020-12 schemas offline (no network fetches, S15). |
| `internal/manifest` | `types.go`, `loader.go`, `schema.go`, `security_rules.go`, `scaffold.go` | YAML parsing (`gopkg.in/yaml.v3` via `yaml.Node`, keeping unquoted `on:` as string `"on"` — `P5`), Draft 2020-12 schema check (`santhosh-tekuri/jsonschema/v6`), S2 interpolation ban, S4 `allow_failure: false` on `verify` & transitive verify check, S14 `@sha256:` image & `plugin_sha256` checks, S15 path containment / symlink escape / offline `$ref` checks, Q4 rejection of `policy.max_concurrent_runs`, Q5 `--tier v1-core` field detector. |
| `internal/graph` | `glob.go`, `builder.go`, `cycle.go`, `render.go`, `cascade.go` | Cross-platform recursive globber, cross-bay DAG builder, Kahn cycle detection, topological ordering, ASCII/DOT/Mermaid/JSON renderers, read-only cascade planner (`when` evaluation using `run.event` / `trigger.type`). |
| `internal/contract/openapi` | `loader.go`, `diff.go`, `consumer.go` | Offline OpenAPI 3.0/3.1 loader via `github.com/getkin/kin-openapi/openapi3` (`IsExternalRefsAllowed: false`, S15), breaking/additive diff (subset below), and provider-to-consumer `input_schema`/`map` checker (`P2`). |
| `internal/impact` | `report.go`, `format.go` | Deterministic formatter producing `text`, `github-pr-comment`, `gitlab-mr`, `json`, and `sarif` reports listing impacted downstream bays and breaking changes, with `--counts-only` hiding private dependent bay names (`T5`). |
| `tests/acceptance` | `phase01_test.go` | End-to-end CLI binary tests (`//go:build acceptance`) against `examples/` and `tests/testdata/openapi/`. |

### Supported OpenAPI 3.0/3.1 Diff Subset (P2 — `kin-openapi`)

`internal/contract/openapi` parses specs with `github.com/getkin/kin-openapi/openapi3` (`IsExternalRefsAllowed = false`) and checks:

- **Paths & operations:** removed path or HTTP method.
- **Parameters:** removed parameter; added required parameter; parameter type change or removed enum value.
- **Request bodies:** optional→required; removed media type; new required property; property type change; removed enum value.
- **Responses (2xx):** removed 2xx status code; removed media type; removed property; required→optional regression; property type change; removed enum value.
- **Consumer schema & map:** verifies each dependent's `deps[].input_schema` required fields and `map` (`$.payload.<field>`) references exist and are compatible with provider `outputs.<event>.schema`.

### Exit Codes Implemented in Phase 1

| Code | Meaning |
| :---: | --- |
| `0` | Success |
| `1` | General runtime or I/O failure |
| `2` | Schema error, forbidden interpolation (S2), cycle, removed field (Q4), tier violation (Q5), path escape (S15), unpinned image (S14) |
| `3` | Contract mismatch / breaking change (`check-contracts --ci`) |

### CLI Commands & Key Flags

- `faktri version [--json]`
- `faktri init [dir] [--bay <id>] [--template <name>]`
- `faktri validate [path] [--all] [--manifests <glob>] [--strict] [--tier v1-core] [--ci] [--format text|json]`
- `faktri graph [--manifests <glob>] [--format ascii|dot|mermaid|json]`
- `faktri check-contracts [bay-id] [--strict] [--against <ref|file>] [--spec <file>] [--ci] [--manifests <glob>] [--counts-only] [--format text|github-pr-comment|gitlab-mr|json|sarif]`
- `faktri plan <bay-id> [--event <e>] [--payload <file>] [--ci] [--manifests <glob>] [--counts-only] [--format text|json|github-pr-comment|gitlab-mr]`
- `faktri impact <bay> [--against <ref|file>] [--spec <file>] [--manifests <glob>] [--counts-only] [--format github-pr-comment|gitlab-mr|json]`

---

## 3. Implementation Tasks

1. **Add OpenAPI spec files & test fixtures (`P1`):**
   - `examples/core-only/api-service/api/openapi.yaml`
   - `examples/payments-api/api/openapi.yaml`
   - `tests/testdata/openapi/base.yaml`
   - `tests/testdata/openapi/additive.yaml`
   - `tests/testdata/openapi/breaking.yaml`
2. Initialize `go.mod` (`module github.com/pvkarthikk/FaktriOS`, `go 1.24`), add `.gitignore` (ignoring `/dist/`), and create `CHANGELOG.md`.
3. Add `schemas/embed.go` using `go:embed` and register an offline-only `jsonschema.Loader` rejecting any `http://` or `https://` `$ref` resolution (S15).
4. Implement `internal/version`, `internal/exitcode`, and Cobra root with global flags.
5. Implement `internal/manifest`:
   - Load YAML via `yaml.Node`, keeping unquoted `on:` keys as string `"on"` (`P5`), rejecting non-string map keys.
   - Validate against embedded `schemas/faktri.v1.schema.json`.
   - Enforce `S2`, `S4`, `S14`, `S15`, `Q4`, and `Q5` (`--tier v1-core`).
6. Implement `internal/graph` with cross-platform recursive globbing, Kahn cycle detection, multi-format rendering, and deterministic cascade preview (`faktri plan --ci`).
7. Implement `internal/contract/openapi` using `github.com/getkin/kin-openapi/openapi3` (`IsExternalRefsAllowed: false`, `P2`) covering the diff subset above plus consumer `input_schema`/`map` checks.
8. Implement `internal/impact` with deterministic `text`/`github-pr-comment`/`gitlab-mr`/`json`/`sarif` formatters, `--counts-only` / `bay.impact_comment.visibility: counts-only` (`T5`), and the zero-dependents checkout reminder (`T2`).
9. Add `faktri init` scaffolding a valid `v1-core` `faktri.yml` and `.faktri/outputs/`.
10. Write unit tests (including `on:` key regression test `P5`) and `tests/acceptance/phase01_test.go`. Ensure [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml) runs acceptance tests and a `windows-latest` job on every PR/push (`P3`).

---

## 4. Detailed Acceptance Criteria

### Functional & CLI

- [ ] **AC-1.1:** `faktri version --json` exits `0` and prints valid JSON containing `version`, `commit`, and `build_date` injected via `-ldflags`.
- [ ] **AC-1.2:** `faktri init <tmp-dir> --bay demo-api` creates a valid `faktri.yml` and `.faktri/outputs/`; running `faktri validate <tmp-dir>/faktri.yml --tier v1-core --ci` exits `0`.
- [ ] **AC-1.3:** `faktri validate examples/core-only/api-service/faktri.yml --tier v1-core --ci` and `faktri validate examples/core-only/web-client/faktri.yml --tier v1-core --ci` both exit `0`.
- [ ] **AC-1.4:** `faktri validate examples/payments-api/faktri.yml --ci` and `faktri validate examples/web-app/faktri.yml --ci` exit `0` without `--tier v1-core`, and exit `2` with `--tier v1-core`, explicitly listing the `later`-tier fields found.
- [ ] **AC-1.5:** `faktri graph --manifests "examples/core-only/*/faktri.yml" --format mermaid` (and `ascii`, `dot`, `json`) exits `0` and shows `api-service -> web-client`.
- [ ] **AC-1.6 (P1, P2):** `faktri check-contracts --ci --manifests "examples/core-only/*/faktri.yml"` passes (`0`) for `tests/testdata/openapi/base.yaml` vs `additive.yaml` and exits `3` for `base.yaml` vs `breaking.yaml` across `--format github-pr-comment`, `gitlab-mr`, `json`, and `sarif`. Both `examples/core-only/api-service/api/openapi.yaml` and `examples/payments-api/api/openapi.yaml` exist and parse offline via `kin-openapi`.
- [ ] **AC-1.7:** `faktri plan api-service --event release --ci --manifests "examples/core-only/*/faktri.yml"` exits `0` and lists `web-client` with reaction mode `approve`.
- [ ] **AC-1.8 (T5):** `faktri impact api-service --format github-pr-comment --manifests "examples/core-only/*/faktri.yml"` exits `0` and outputs deterministic markdown listing impacted dependent bays. With `--counts-only` (or `bay.impact_comment.visibility: counts-only`), the output reports only aggregate counts and contains zero dependent bay names, aliases, or repo URLs.
- [ ] **AC-1.17 (P5):** Unquoted `on:` keys under `deps[]` parse as string `"on"` (never YAML boolean `true`), preserve event lists (`["release"]`, `["release", "withdraw"]`), and pass Draft 2020-12 schema validation in both unit and acceptance tests.
- [ ] **AC-1.18 (T2):** Running `faktri plan` or `faktri check-contracts --ci` when `--manifests` resolves zero dependent bays prints a clear reminder to check out dependent repositories in CI.

### Security & Governance (Negative Tests)

- [ ] **AC-1.9 (S2):** A manifest using `${inputs.foo}`, `${deps.api.version}`, or `${trigger.branch}` inside any stage `command` or `prompt` exits `2` with the exact offending field path.
- [ ] **AC-1.10 (S4):** A `role: verify` stage with `allow_failure: true` exits `2`.
- [ ] **AC-1.11 (S14):** A `container` sandbox or `docker` harness image without `@sha256:<64-hex>` (e.g., `node:22` or `node:latest`) exits `2`.
- [ ] **AC-1.12 (S15):** A manifest referencing `../outside.yaml`, `/etc/passwd`, a symlink escaping the bay directory, or an external `http://` JSON Schema or OpenAPI `$ref` exits `2` without making any network request.
- [ ] **AC-1.13 (Q4):** A manifest setting `policy.max_concurrent_runs: 1` exits `2` and instructs using `bay.assembly_lines.max_lines`.
- [ ] **AC-1.14 (Cycle):** Two manifests forming a dependency cycle (`a -> b -> a`) fail `faktri validate --all` and `faktri graph` with exit code `2` naming the cycle path.

### Cross-Platform & Build

- [ ] **AC-1.15:** `CGO_ENABLED=0` builds clean binaries for `linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`, `windows/amd64` (`.exe`), and `windows/arm64` (`.exe`).
- [ ] **AC-1.16 (P3):** On every PR/push to `main` in [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml) (not just tags), both `ubuntu-latest` and `windows-latest` run unit tests, acceptance tests (`-tags=acceptance`), and smoke-test `faktri` / `dist\faktri-windows-amd64.exe` against `examples/core-only/*/faktri.yml --tier v1-core --ci`.

---

## 5. Automated Verification Commands & Tagging Checklist

```bash
go vet ./...
CGO_ENABLED=1 go test -v -race -count=1 ./...
go test -v -tags=acceptance -count=1 ./tests/acceptance/...

# Verify Windows .exe cross-build
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath \
  -ldflags="-s -w -X github.com/pvkarthikk/FaktriOS/internal/version.Version=v0.1.0" \
  -o dist/faktri-windows-amd64.exe ./cmd/faktri
file dist/faktri-windows-amd64.exe | grep -q "PE32+"

# Tag & trigger automated test + dist/ + GitHub Release workflow
git tag -a v0.1.0 -m "Phase 1: Foundation, manifest validator, and stateless CI mode"
git push origin main --tags
```
