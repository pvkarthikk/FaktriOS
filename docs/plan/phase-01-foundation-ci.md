# Phase 1 — Foundation, Manifest Validator & Stateless CI Mode

| Field | Value |
| --- | --- |
| **Phase** | 1 of 8 |
| **Release Tag** | `v0.1.0` |
| **Spec Milestone** | M1 Part A |
| **Tier** | `v1-core` |
| **Prerequisite** | Phase 0 (current spec & schemas on `main`) |
| **Spec References** | [02 — `faktri.yml` Spec](../spec/02-faktri-yml-spec.md) · [03 — Typed Handoff Protocol](../spec/03-typed-handoff-protocol.md) (§5, §10, §17) · [06 — CLI](../spec/06-cli-and-web-ui.md) · [07 — Roadmap](../spec/07-roadmap-and-tech-stack.md) · [09 — Security](../spec/09-security-and-governance.md) (S2, S4, S14, S15) |
| **Spec IDs Covered** | `B1` (`validate`), `S2` (static), `S4` (static), `S14` (validation), `S15`, `F8` (`--ci`), `G1`, `G2` (`openapi`), `G8` (comment format), `R2` (schema), `R5`, `Q4` (reject), `Q5` (`--tier v1-core`) |

---

## 1. Goal & Testable Software Deliverable

Bootstrap the Go `1.24` repository (`github.com/pvkarthikk/FaktriOS`) and ship the first standalone, single-binary CLI (`faktri` / `faktri-windows-amd64.exe`). At the end of Phase 1, any developer or CI pipeline (GitHub Actions / GitLab CI) can run `faktri` with **zero daemon and zero agents** to:

- Scaffold a valid `faktri.yml` (`faktri init`).
- Validate single or multi-bay manifests against embedded offline Draft 2020-12 JSON Schemas plus security and tier rules (`faktri validate --tier v1-core --ci`).
- Render cross-bay dependency graphs and detect cycles (`faktri graph`).
- Check OpenAPI-backed provider/consumer contract compatibility (`faktri check-contracts --ci`).
- Preview downstream cascade impact and format deterministic PR comments (`faktri plan --ci`, `faktri impact`).

---

## 2. Go Packages & Key Components

| Package | Files | Responsibilities |
| --- | --- | --- |
| `cmd/faktri` | `main.go`, `cmd_version.go`, `cmd_init.go`, `cmd_validate.go`, `cmd_graph.go`, `cmd_contracts.go`, `cmd_plan.go`, `cmd_impact.go` | Cobra CLI root, global flags (`--home`, `--json`, `--verbose`, `--no-color`), deterministic exit codes (`0`, `1`, `2`, `3`). |
| `internal/version` | `version.go` | Exports `Version`, `Commit`, `BuildDate` populated via `-ldflags`. |
| `schemas` | `embed.go` | `//go:embed *.json` embedding all 5 Draft 2020-12 schemas offline (no network fetches, S15). |
| `internal/manifest` | `loader.go`, `validator.go`, `security_rules.go`, `tier.go`, `scaffold.go` | YAML parsing (`gopkg.in/yaml.v3`), line/column error reporting, Draft 2020-12 schema check (`santhosh-tekuri/jsonschema/v6`), S2 interpolation ban, S4 `allow_failure: false` on `verify`, S14 `@sha256:` image & `plugin_sha256` checks, S15 path containment / symlink escape checks, Q4 rejection of `policy.max_concurrent_runs`, Q5 `--tier v1-core` field detector. |
| `internal/graph` | `builder.go`, `cycle.go`, `render.go`, `cascade.go` | Builds cross-bay DAG from manifests glob, Kahn cycle detection, topological ordering, ASCII/DOT/Mermaid/JSON renderers, read-only cascade planner (`when` evaluation using `run.event` / `trigger.type`). |
| `internal/contract/openapi` | `parser.go`, `diff.go`, `compat.go` | Offline OpenAPI 3.0/3.1 YAML/JSON parser, structural breaking-change detector (removed path/method, narrowed response, added required request field, type change), SARIF/JSON/PR-comment formatters. |
| `internal/impact` | `comment.go` | Deterministic formatter producing `github-pr-comment`, `gitlab-mr`, `json`, and `sarif` reports listing impacted downstream bays and breaking changes. |
| `tests/acceptance` | `phase01_test.go` | End-to-end CLI binary tests (`//go:build acceptance`) against `examples/` and negative fixture manifests. |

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
- `faktri validate [path] [--all] [--strict] [--tier v1-core] [--ci] [--format text|json]`
- `faktri graph [--manifests <glob>] [--format ascii|dot|mermaid|json]`
- `faktri check-contracts [bay-id] [--strict] [--against <ref>] [--ci] [--manifests <glob>] [--format text|github-pr-comment|gitlab-mr|json|sarif]`
- `faktri plan <bay-id> [--event <e>] [--payload <file>] [--ci] [--manifests <glob>] [--format text|json]`
- `faktri impact <bay> [--against <ref>] [--manifests <glob>] [--format github-pr-comment|json]`

---

## 3. Implementation Tasks

1. Initialize `go.mod` (`module github.com/pvkarthikk/FaktriOS`, `go 1.24`), add `.gitignore` (ignoring `dist/`), and create `CHANGELOG.md`.
2. Add `schemas/embed.go` using `go:embed` and register an offline-only `jsonschema.Loader` rejecting any `http://` or `https://` `$ref` resolution (S15).
3. Implement `internal/version` and Cobra root with global flags and structured error-to-exit-code mapping.
4. Implement `internal/manifest`:
   - Load YAML with strict unknown-key diagnostics and line numbers.
   - Validate against embedded `schemas/faktri.v1.schema.json`.
   - Enforce `S2`: regex/AST scan rejecting `${inputs.*}`, `${deps.*}`, and `${trigger.*}` in every stage `command` and `prompt`.
   - Enforce `S4`: `role: verify` stages MUST have `allow_failure: false` (or omitted defaulting to `false`); reject `allow_failure: true`.
   - Enforce `S14`: `bay.workspace.sandbox.image`, `stage.sandbox_image`, and `harnesses.*.image` MUST contain `@sha256:<64-hex>`; reject `:latest` or mutable tags; validate `plugin_sha256` format when present and enforce `allowed_harness_types` if set.
   - Enforce `S15`: reject absolute paths, `..` traversal, and symlinks escaping the bay root for `manifest_path`, `source`, `spec`, `outputs_file`, and `produces`/`consumes`.
   - Enforce `Q4`: explicitly reject `policy.max_concurrent_runs` with a clear migration message pointing to `bay.assembly_lines.max_lines`.
   - Enforce `Q5` (`--tier v1-core`): reject manifests containing any `later`-tier fields (`environments`, `paths` monorepo filters, `withdraw`, `reminders`/`digest`, `memory`, `evolve`, `slack`/`discord`/`telegram` triggers or notifications, remote `deps[].factory`, `change_set`, `rollout`, `attestations`, `telemetry`, `custom`/`openhands` harnesses).
5. Implement `internal/graph` with Kahn cycle detection, missing-dep diagnostics, multi-format rendering, and deterministic cascade preview (`faktri plan --ci`).
6. Implement `internal/contract/openapi` comparing base vs. candidate OpenAPI specs and verifying compatibility with consumer `deps[].input_schema` / `map`.
7. Implement `internal/impact` producing stable, reproducible PR/MR comment markdown and SARIF output.
8. Add `faktri init` scaffolding a valid `v1-core` `faktri.yml` and `.faktri/outputs/` directory.
9. Write unit tests across all packages and `tests/acceptance/phase01_test.go` running the compiled binary.

---

## 4. Detailed Acceptance Criteria

### Functional & CLI

- [ ] **AC-1.1:** `faktri version --json` exits `0` and prints valid JSON containing `version`, `commit`, and `build_date` injected via `-ldflags`.
- [ ] **AC-1.2:** `faktri init <tmp-dir> --bay demo-api` creates a valid `faktri.yml` and `.faktri/outputs/`; running `faktri validate <tmp-dir>/faktri.yml --tier v1-core --ci` exits `0`.
- [ ] **AC-1.3:** `faktri validate examples/core-only/api-service/faktri.yml --tier v1-core --ci` and `faktri validate examples/core-only/web-client/faktri.yml --tier v1-core --ci` both exit `0`.
- [ ] **AC-1.4:** `faktri validate examples/payments-api/faktri.yml --ci` and `faktri validate examples/web-app/faktri.yml --ci` exit `0` without `--tier v1-core`, and exit `2` with `--tier v1-core`, explicitly listing the `later`-tier fields found.
- [ ] **AC-1.5:** `faktri graph --manifests "examples/core-only/*/faktri.yml" --format mermaid` (and `ascii`, `dot`, `json`) exits `0` and shows `api-service -> web-client`.
- [ ] **AC-1.6:** `faktri check-contracts --ci --manifests "examples/core-only/*/faktri.yml"` passes (`0`) for identical/additive OpenAPI changes (e.g., new optional field) and exits `3` for breaking changes (e.g., removed required property or renamed endpoint) with `--format github-pr-comment`, `gitlab-mr`, `json`, and `sarif`.
- [ ] **AC-1.7:** `faktri plan api-service --event release --ci --manifests "examples/core-only/*/faktri.yml"` exits `0` and lists `web-client` with reaction mode `approve`.
- [ ] **AC-1.8:** `faktri impact api-service --format github-pr-comment --manifests "examples/core-only/*/faktri.yml"` exits `0` and outputs deterministic markdown listing impacted dependent bays (no timestamps or non-deterministic map iteration).

### Security & Governance (Negative Tests)

- [ ] **AC-1.9 (S2):** A manifest using `${inputs.foo}`, `${deps.api.version}`, or `${trigger.branch}` inside any stage `command` or `prompt` exits `2` with the exact offending field path.
- [ ] **AC-1.10 (S4):** A `role: verify` stage with `allow_failure: true` exits `2`.
- [ ] **AC-1.11 (S14):** A `container` sandbox or `docker` harness image without `@sha256:<64-hex>` (e.g., `node:22` or `node:latest`) exits `2`.
- [ ] **AC-1.12 (S15):** A manifest referencing `../outside.yaml`, `/etc/passwd`, a symlink escaping the bay directory, or an external `http://` JSON Schema `$ref` exits `2` without making any network request.
- [ ] **AC-1.13 (Q4):** A manifest setting `policy.max_concurrent_runs: 1` exits `2` and instructs using `bay.assembly_lines.max_lines`.
- [ ] **AC-1.14 (Cycle):** Two manifests forming a dependency cycle (`a -> b -> a`) fail `faktri validate --all` and `faktri graph` with exit code `2` naming the cycle path.

### Cross-Platform & Build

- [ ] **AC-1.15:** `CGO_ENABLED=0` builds clean binaries for `linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`, `windows/amd64` (`.exe`), and `windows/arm64` (`.exe`).
- [ ] **AC-1.16:** On `windows-latest` CI, `dist\faktri-windows-amd64.exe` executes `version`, `--help`, and `validate examples/core-only/*/faktri.yml --tier v1-core --ci` returning exit code `0` with identical behavior on Windows backslash paths.

---

## 5. Automated Verification Commands & Tagging Checklist

```bash
go vet ./...
go test -v -race -count=1 ./...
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
