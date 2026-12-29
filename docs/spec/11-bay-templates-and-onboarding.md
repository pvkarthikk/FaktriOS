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

- **Auto-detection first:** Before asking, the manager scans the target repo (read-only) for marker files — e.g., `go.mod`, `Cargo.toml`, `package.json` (`dependencies`, `engines.vscode`), `pyproject.toml`, `CMakeLists.txt`, `src-tauri/tauri.conf.json`, `pom.xml`, `build.gradle`, `*.csproj`, `Package.swift`, `pubspec.yaml`, `mix.exs`, `Gemfile`, `composer.json` — and pre-fills matching answers so users only confirm or adjust.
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

Rather than maintaining hundreds of duplicated YAML files, FaktriOS ships **composable template layers** plus curated **combo** templates:

`combo template = extends: [language layer, framework layer, app-type layer] + combo overrides`

### 3.1 Supported Axes

| Axis | Shipped Layers |
| --- | --- |
| **Languages (`kind: language`)** | `go`, `rust`, `typescript` / `javascript`, `python`, `cpp` / `c`, `java`, `kotlin`, `csharp`, `swift`, `zig`, `elixir`, `ruby`, `php`, `dart` |
| **Frameworks (`kind: framework`)** | **Web:** `react`, `nextjs`, `vite`, `vue`, `nuxt`, `svelte`, `sveltekit`, `angular`, `astro`, `solid` · **Backend / API:** `gin`, `echo`, `fiber`, `axum`, `actix-web`, `express`, `fastify`, `nestjs`, `hono`, `fastapi`, `django`, `flask`, `spring-boot`, `aspnet-core`, `rails`, `phoenix` · **Desktop / Mobile:** `tauri`, `electron`, `wails`, `qt`, `gtk`, `flutter`, `react-native`, `swiftui`, `jetpack-compose` · **CLI / TUI:** `cobra`, `clap`, `bubbletea`, `ratatui`, `click`, `typer`, `commander`, `oclif`, `textual`, `ink` · **Extensions:** `vscode-api`, `neovim-lua`, `jetbrains-sdk`, `chrome-extension` · **Systems / Infra:** `cmake`, `meson`, `bazel`, `terraform`, `helm`, `protobuf` |
| **App Types (`kind: app-type`)** | `web`, `api`, `desktop`, `mobile`, `cli`, `tui`, `vscode-ext`, `browser-ext`, `library`, `worker`, `infra` |

Users can select **any valid combination** (`--lang`, `--framework`, `--app`) even if no dedicated pre-built combo exists — FaktriOS merges the three layers cleanly and runs the combined interview questions.

### 3.2 Representative Shipped Combo Matrix

| Combo (`lang` + `framework` + `app_type`) | Default `verify` Check | Key `protected_paths` | Default `sandbox.allowed_hosts` | Default Output Preset |
| --- | --- | --- | --- | --- |
| **Go + Cobra + CLI** | `go test ./... && go vet ./... && go build ./...` | `faktri.yml`, `go.mod`, `go.sum` | `proxy.golang.org`, `sum.golang.org` | `git-release/v1` |
| **Go + BubbleTea + TUI** | `go test ./... && go vet ./... && go build ./...` | `faktri.yml`, `go.mod`, `go.sum` | `proxy.golang.org`, `sum.golang.org` | `git-release/v1` |
| **Rust + Axum + API** | `cargo test && cargo clippy -- -D warnings` | `faktri.yml`, `Cargo.toml`, `Cargo.lock` | `crates.io`, `static.crates.io` | `deploy/v1` |
| **Rust + Tauri + Desktop** | `cargo test && cargo clippy -- -D warnings && npm run build` | `faktri.yml`, `Cargo.toml`, `src-tauri/tauri.conf.json`, `package.json` | `crates.io`, `static.crates.io`, `registry.npmjs.org` | `git-release/v1` |
| **TS + Next.js + Web** | `npm ci && npm run typecheck && npm test && npm run build` | `faktri.yml`, `package.json`, `next.config.*` | `registry.npmjs.org` | `deploy/v1` |
| **TS + VS Code API + VS Code Ext** | `npm ci && npm run compile && npm test && npx vsce package --no-dependencies` | `faktri.yml`, `package.json`, `tsconfig.json` | `registry.npmjs.org` | `package/v1` |
| **Python + FastAPI + API** | `pytest && ruff check .` | `faktri.yml`, `pyproject.toml`, `uv.lock` | `pypi.org`, `files.pythonhosted.org` | `deploy/v1` |
| **C++ + CMake + Desktop / CLI** | `cmake -B build && cmake --build build && ctest --test-dir build --output-on-failure` | `faktri.yml`, `CMakeLists.txt` | *(empty / offline)* | `git-release/v1` |

---

## 4. Shipped Defaults vs. User-Supplied Templates & Precedence

Both Factory Managers and Bay Managers support custom user-supplied templates alongside the shipped catalog:

1. **Bay-level user templates** (`.faktri/templates/` inside the repository) — **highest precedence** for that Bay Manager.
2. **Factory-level user templates** (`~/.faktri/templates/` on Linux/macOS, `%LOCALAPPDATA%\FaktriOS\templates\` on Windows, or Git template packs added via `faktri template add <name> <path|git-url>`) — used by the Factory Manager and inherited by all Bay Managers.
3. **Built-in shipped templates** (`builtin://...`) — embedded directly in the `faktri` binary.

### Composition & Deep-Merge Rules
- `extends` entries are resolved left-to-right (`language` → `framework` → `app-type` → `combo` → user overrides).
- **Scalars** (e.g., `landing.strategy`, `budget.max_usd`): later layer overrides earlier layer.
- **Security allow/protect lists** (`protected_paths`, `sandbox.allowed_hosts`): **set union** — child templates can add entries but cannot silently drop baseline protections (S4, S5).
- **Stages (`flow[]`):** Merged by stage `id`; later layers may append or refine stages while preserving mandatory `verify` → `land`/`release`/`deploy` ordering.

---

## 5. Security & Governance Invariants (S1–S5)

- **Declarative data only (S2):** Templates are strictly YAML/JSON validated against `template.v1.schema.json`. Zero arbitrary shell scripts, lifecycle hooks, or code execution occurs while loading or merging templates.
- **Mandatory verification (S4):** Every generated manifest MUST keep `allow_failure: false` on `role: verify`, protect `faktri.yml` and `.faktri/**`, and route `land`/`release`/`deploy` through passing `verify`.
- **Ceiling clamping & escalation (S5):** Templates cannot exceed `[security.ceilings]` (e.g., forcing `autonomy: autonomous`, `sandbox.isolation: none`, or `direct-push`). Any escalation requires `admin` approval via `faktri policy approve`.
- **RBAC (S1):** Creating a Bay or applying interview results requires an authenticated `operator` or `admin` session (recorded with the active `principal_id`).

---

## 6. CLI, Web UI, API & MCP Integration

- **CLI:**
  - `faktri bay create [--guided] [--template <id>] [--lang <l>] [--framework <f>] [--app <a>] [--path <dir>]`
  - `faktri template list [--kind <k>] [--scope <s>] [--json]`
  - `faktri template show <id>`
  - `faktri template add <name> <path|git-url>`
  - `faktri template rm <name>`
  - `faktri template validate <path>`
- **Web UI (`faktri ui`):** **Guided Bay Setup & Template Picker** wizard integrated directly with Manager Chat — filter by language, framework, app type, and source (`builtin` / `factory` / `bay`), answer interview cards, preview the merged `faktri.yml` diff, and spawn the Bay Manager.
- **Local HTTP API:**
  - `GET /api/v1/templates` · `POST /api/v1/templates` (list/register user templates)
  - `POST /api/v1/interviews` (start Factory Manager or Bay Manager interview)
  - `POST /api/v1/interviews/{id}/answer` (submit answer, receive next question or final validated diff card)
- **MCP (F18):** `list_templates` (`viewer`) and `start_bay_interview` (`operator`).
