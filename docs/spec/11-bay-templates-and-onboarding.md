# 11 — Bay Templates & Guided Onboarding (F19)

FaktriOS lets users author `faktri.yml` **by hand**, **from composable templates**, or **through a conversational interview** with either the **Factory Manager** (to create and wire a new Bay) or a **Bay Manager** (to configure or evolve an existing Bay).

The authoritative machine-readable template schema is [schemas/template.v1.schema.json](../../schemas/template.v1.schema.json), with a complete example in [examples/templates/rust-tauri-desktop.template.json](../../examples/templates/rust-tauri-desktop.template.json).

---

## 1. Three Configuration Paths

```mermaid
flowchart LR
    User["User / Operator"]
    Manual["Manual Edit (faktri.yml / faktri init --template)"]
    FMInt["Factory Manager Interview (create & wire bay)"]
    BMInt["Bay Manager Interview (configure / evolve bay)"]
    Tpl["Template Resolver (bay > factory > builtin)"]
    Val["Schema + S1-S5 Validator & Diff Preview"]
    Bay["Registered Bay (faktri.yml + Bay Manager)"]

    User --> Manual
    User <--> FMInt
    User <--> BMInt
    FMInt --> Tpl
    BMInt --> Tpl
    Manual --> Val
    Tpl --> Val
    Val -- "Confirmed by user (S1/S5)" --> Bay
```

| Path | Who Drives It | When to Use |
| --- | --- | --- |
| **Manual `faktri.yml`** | User writes YAML directly or runs `faktri init --template <id>` | Full manual control, copy/paste, Git-driven edits. |
| **Factory Manager Interview** | `faktri bay create --guided`, `faktri chat`, or Web UI Manager Chat | Creating a new Bay, choosing a language/framework/app-type combo, wiring upstream `deps[]` and typed handoffs, and spawning its Bay Manager (`create_bay` / `configure_bay`). |
| **Bay Manager Interview** | `faktri chat <bay-id>` or Web UI Bay Manager Chat | Configuring or updating an existing Bay: adding framework checks, adjusting triggers/outputs, adding environments/budgets, or switching verify/repair templates. |

In both manager interviews, the manager **never** silently overwrites `faktri.yml`. It validates the composed manifest against [schemas/faktri.v1.schema.json](../../schemas/faktri.v1.schema.json), displays a clean **Config Diff Card** (CLI `[y/N]` or Web UI **Apply / Cancel**), and applies changes only after authenticated user confirmation (S1, S5).

---

## 2. Structured Interview Protocol

Templates declare optional `questions[]` that drive adaptive, step-by-step interviews:

- **Daemon auto-detection first (N17):** Before asking, the **trusted daemon** (never the Manager Agent, preserving **S3** zero filesystem access) performs a bounded, read-only scan (`POST /api/v1/repo/detect`) for marker files — e.g., `go.mod`, `Cargo.toml`, `package.json` (`dependencies`, `engines.vscode`), `pyproject.toml`, `CMakeLists.txt`, `src-tauri/tauri.conf.json` — and passes a structured `RepoDetectionResult` JSON object to the Manager so it can pre-fill answers.
- **Skip already-answered questions:** If the user says *"create a Rust Tauri desktop app that depends on payments-api"*, the interview skips `lang`, `framework`, `app_type`, and `upstream-api`, asking only remaining required settings.
- **Supported question types (`$defs.interviewQuestion.type`):**
  - `text` — free-form string (e.g., display name, branch prefix)
  - `select` — single choice from `options[]` (e.g., `pr-only` vs. `pr-auto-merge`)
  - `multi-select` — multiple choices (e.g., target OSes: `linux`, `macos`, `windows`)
  - `boolean` — yes/no toggle (e.g., enable code-signing approval gate)
  - `bay-ref` — picker populated from registered local & remote Bays (`deps[]` wiring)
  - `path` — forward-slash relative path inside the repository/monorepo
- **Conditional questions:** Optional `when:` skips follow-up questions that do not apply.
- **Dual rendering:** Plain interactive prompts in CLI (`faktri bay create --guided`, `faktri chat`) and structured inline form cards inside the Web UI Manager Chat workspace.

---

## 3. Composable 3-Axis Template Catalog (`lang` × `framework` × `app_type`)

FaktriOS composes templates across three axes (`extends: [language, framework, app-type] + combo overrides`), validated by explicit `compatible_with` constraints in [schemas/template.v1.schema.json](../../schemas/template.v1.schema.json) (**N18**):

### 3.1 v1 Built-In Catalog Scope (N18)

To keep built-in defaults thoroughly tested and secure, **v1 ships the 8 curated, end-to-end verified combos** listed in Section 3.2 below (covering Go, Rust, TypeScript, Python, and C++ across CLI, TUI, API, Desktop, Web, and VS Code extension targets). Additional languages and frameworks are added via **pinned user/community template packs** (`faktri template add`, **N15**) and post-v1 built-in releases — arbitrary untested combinations are rejected unless matched by `compatible_with` rules.

### 3.2 Shipped v1 Combo Matrix (8 Curated Combos)

| Combo (`lang` + `framework` + `app_type`) | Default `verify` Check | Approval-Gated `protected_paths` *(N5)* | Default `sandbox.allowed_hosts` | Default Output Preset |
| --- | --- | --- | --- | --- |
| **Go + Cobra + CLI** | `go test ./... && go vet ./... && go build ./...` | `go.mod`, `go.sum` | `proxy.golang.org`, `sum.golang.org` | `git-release/v1` |
| **Go + BubbleTea + TUI** | `go test ./... && go vet ./... && go build ./...` | `go.mod`, `go.sum` | `proxy.golang.org`, `sum.golang.org` | `git-release/v1` |
| **Rust + Axum + API** | `cargo test && cargo clippy -- -D warnings` | `Cargo.toml`, `Cargo.lock` | `crates.io`, `static.crates.io` | `deploy/v1` |
| **Rust + Tauri + Desktop** | `cargo test && cargo clippy -- -D warnings && npm run build` | `Cargo.toml`, `Cargo.lock`, `src-tauri/tauri.conf.json`, `package.json` | `crates.io`, `static.crates.io`, `registry.npmjs.org` | `git-release/v1` |
| **TS + Next.js + Web** | `npm ci && npm run typecheck && npm test && npm run build` | `package.json`, `next.config.*` | `registry.npmjs.org` | `deploy/v1` |
| **TS + VS Code API + VS Code Ext** | `npm ci && npm run compile && npm test && npx vsce package --no-dependencies` | `package.json`, `tsconfig.json` | `registry.npmjs.org` | `package/v1` |
| **Python + FastAPI + API** | `pytest && ruff check .` | `pyproject.toml`, `uv.lock` | `pypi.org`, `files.pythonhosted.org` | `deploy/v1` |
| **C++ + CMake + Desktop / CLI** | `cmake -B build && cmake --build build && ctest --test-dir build --output-on-failure` | `CMakeLists.txt` | *(empty / offline)* | `git-release/v1` |

> **Two-tier protection (N5):** Every template keeps `faktri.yml` (and `.faktri/**` plus any declared `immutable_paths`) **hard-immutable** — agent edits fail immediately. Dependency/manifest files listed in `protected_paths` above pause **before `verify`** for human diff approval (`protected_path_change`, S16, N2) so legitimate dependency bumps succeed safely instead of failing runs.

---

## 4. Shipped Defaults vs. User-Supplied Templates, Pinning & Upgrades

Both Factory Managers and Bay Managers support custom user-supplied templates alongside the shipped catalog:

1. **Bay-level user templates** (`.faktri/templates/` inside the repository, loaded from `trusted_branch`, S13) — **highest precedence** for that Bay Manager.
2. **Factory-level user templates** (`~/.faktri/templates/` on Linux/macOS, `%LOCALAPPDATA%\FaktriOS\templates\` on Windows, or pinned Git template packs added by **`admin`** via `faktri template add <name> <git-url> --commit <sha> --sha256 <hash>`, **N15**) — used by the Factory Manager and inherited by all Bay Managers.
3. **Built-in shipped templates** (`builtin://...`) — embedded directly in the `faktri` binary.

### Composition & Deep-Merge Rules (N16)
- `extends` entries are resolved left-to-right (`language` → `framework` → `app-type` → `combo` → user overrides).
- **Scalars** (e.g., `landing.strategy`, `budget.max_usd`): later layer overrides earlier layer.
- **Protection lists (`immutable_paths`, `protected_paths`) ONLY:** **set union** — child templates can add entries but cannot silently drop baseline protections (S4, S5, N5).
- **Network egress (`sandbox.allowed_hosts`, N16):** **Never** blindly set-unioned across arbitrary template layers. Only declared stack registry hosts from built-in/approved layers pass, clamped by `[security.ceilings].allowed_egress_hosts`; any extra host is highlighted during the interview diff, and adding hosts to an existing bay requires **`admin`** approval (S5, N9).
- **Stages (`flow[]`):** Merged by stage `id`; later layers may append or refine stages while preserving mandatory `verify` → `land`/`release`/`deploy` ordering.

### 4.1 Template Pinning (N15) & Upgrade Path (N19)
- **Git template pack pinning (N15):** Adding a Git template pack is **`admin`-only**, requires an immutable 40-char `--commit <sha>` and content `--sha256 <hash>` stored in `template_packs` (S14). `faktri template update <name>` fetches the proposed commit, displays a full diff, and requires explicit **`admin`** approval before activating.
- **Template upgrades (N19):** `bay.template.version` tracks the exact version used to generate a Bay. Run `faktri template diff <bay-id>` to inspect changes in a newer template version, and `faktri template upgrade <bay-id>` to perform a **3-way merge** (`old template → new template` applied onto the current `faktri.yml`). Upgrades never run automatically: they validate S1–S21, route any privilege escalations to `admin` (S5), update `bay.template.version`, and require `faktri trust <bay-id>` (S13).

---

## 5. Security & Governance Invariants (S1–S5, N15–N19)

- **Declarative data only (S2):** Templates are strictly YAML/JSON validated against `template.v1.schema.json`. Zero arbitrary shell scripts, lifecycle hooks, or code execution occurs while loading or merging templates.
- **Mandatory verification & two-tier protection (S4, N5):** Every generated manifest MUST keep `allow_failure: false` on `role: verify`, keep `faktri.yml`/`.faktri/**` + `immutable_paths` hard-immutable, gate `protected_paths` edits via human diff approval before `verify`, and route `land`/`release`/`deploy` through passing `verify`.
- **Ceiling clamping & Safe Defaults gate (S5, N8):** Templates cannot exceed `[security.ceilings]`, and any new Bay exceeding Factory Safe Defaults (even under ceilings) requires `admin` approval via `faktri policy approve`.
- **RBAC (S1):** Creating a Bay or applying interview results requires an authenticated `operator` or `admin` session; adding/updating Git template packs requires **`admin`** (N15).

---

## 6. CLI, Web UI, API & MCP Integration

- **CLI:**
  - `faktri bay create [--guided] [--template <id>] [--lang <l>] [--framework <f>] [--app <a>] [--path <dir>]`
  - `faktri template list [--kind <k>] [--scope <s>] [--json]`
  - `faktri template show <id>` · `diff <bay-id>` · `upgrade <bay-id>` (N19)
  - `faktri template add <name> <path|git-url> [--commit <sha> --sha256 <hash>]` (`admin`, N15)
  - `faktri template update <name>` (`admin`, diff review, N15) · `rm <name>` · `validate <path>`
- **Web UI (`faktri ui`):** **Guided Bay Setup & Template Picker** wizard integrated directly with Manager Chat — filter by language, framework, app type, and source (`builtin` / `factory` / `bay`), answer interview cards, preview the merged `faktri.yml` diff (highlighting any extra `allowed_hosts`), and spawn the Bay Manager.
- **Local HTTP API:**
  - `POST /api/v1/repo/detect` (daemon-executed bounded read-only marker scan, N17)
  - `GET /api/v1/templates` · `POST /api/v1/templates` (list/register user templates, `admin` for Git packs)
  - `POST /api/v1/interviews` (start Factory Manager or Bay Manager interview)
  - `POST /api/v1/interviews/{id}/answer` (submit answer, receive next question or final validated diff card)
- **MCP (F18):** `list_templates` (`viewer`) and `start_bay_interview` (`operator`).
