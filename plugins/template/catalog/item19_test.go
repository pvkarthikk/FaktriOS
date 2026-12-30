package templatecatalog_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	tplseam "github.com/pvkarthikk/FaktriOS/internal/seams/template"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestItem19_EightCuratedTemplatesMatrix(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctx, err := profiles.NewContext("full")
	if err != nil {
		t.Fatalf("mount full: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	tpl, _ := cordis.MustUse[tplseam.Catalog](ctx, tplseam.ServiceKey)
	list, err := tpl.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 8 {
		t.Fatalf("item 19 expected exactly 8 curated templates, got %d", len(list))
	}

	type wantSpec struct {
		lang, fw, appType, verifyCmd, outputEvent, outputContract string
		protected                                                 []string
		verifyNet                                                 string
		verifyHosts                                               []string
	}
	want := map[string]wantSpec{
		"go-cobra-cli": {
			lang: "go", fw: "cobra", appType: "cli",
			verifyCmd:      "go test ./... && go vet ./... && go build ./...",
			outputEvent:    "release",
			outputContract: "git-release/v1",
			protected:      []string{"go.mod", "go.sum"},
			verifyNet:      "allowlist",
			verifyHosts:    []string{"proxy.golang.org", "sum.golang.org"},
		},
		"go-bubbletea-tui": {
			lang: "go", fw: "bubbletea", appType: "tui",
			verifyCmd:      "go test ./... && go vet ./... && go build ./...",
			outputEvent:    "release",
			outputContract: "git-release/v1",
			protected:      []string{"go.mod", "go.sum"},
			verifyNet:      "allowlist",
			verifyHosts:    []string{"proxy.golang.org", "sum.golang.org"},
		},
		"rust-axum-api": {
			lang: "rust", fw: "axum", appType: "api",
			verifyCmd:      "cargo test && cargo clippy -- -D warnings",
			outputEvent:    "deploy",
			outputContract: "deploy/v1",
			protected:      []string{"Cargo.toml", "Cargo.lock"},
			verifyNet:      "allowlist",
			verifyHosts:    []string{"crates.io", "static.crates.io"},
		},
		"rust-tauri-desktop": {
			lang: "rust", fw: "tauri", appType: "desktop",
			verifyCmd:      "cargo test && cargo clippy -- -D warnings && npm run build",
			outputEvent:    "release",
			outputContract: "git-release/v1",
			protected:      []string{"Cargo.toml", "Cargo.lock", "src-tauri/tauri.conf.json", "package.json"},
			verifyNet:      "allowlist",
			verifyHosts:    []string{"crates.io", "static.crates.io", "registry.npmjs.org"},
		},
		"ts-nextjs-web": {
			lang: "typescript", fw: "nextjs", appType: "web",
			verifyCmd:      "npm ci && npm run typecheck && npm test && npm run build",
			outputEvent:    "deploy",
			outputContract: "deploy/v1",
			protected:      []string{"package.json", "next.config.*"},
			verifyNet:      "allowlist",
			verifyHosts:    []string{"registry.npmjs.org"},
		},
		"ts-vscode-ext": {
			lang: "typescript", fw: "vscode-api", appType: "vscode-ext",
			verifyCmd:      "npm ci && npm run compile && npm test && npx vsce package --no-dependencies",
			outputEvent:    "release",
			outputContract: "package/v1",
			protected:      []string{"package.json", "tsconfig.json"},
			verifyNet:      "allowlist",
			verifyHosts:    []string{"registry.npmjs.org"},
		},
		"python-fastapi-api": {
			lang: "python", fw: "fastapi", appType: "api",
			verifyCmd:      "pytest && ruff check .",
			outputEvent:    "deploy",
			outputContract: "deploy/v1",
			protected:      []string{"pyproject.toml", "uv.lock"},
			verifyNet:      "allowlist",
			verifyHosts:    []string{"pypi.org", "files.pythonhosted.org"},
		},
		"cpp-cmake-desktop-cli": {
			lang: "cpp", fw: "cmake", appType: "desktop-cli",
			verifyCmd:      "cmake -B build && cmake --build build && ctest --test-dir build --output-on-failure",
			outputEvent:    "release",
			outputContract: "git-release/v1",
			protected:      []string{"CMakeLists.txt"},
			verifyNet:      "none",
			verifyHosts:    nil,
		},
	}

	seen := map[string]bool{}
	for _, info := range list {
		if err := tpl.ValidateTemplateJSON(info.RawJSON); err != nil {
			t.Fatalf("item 19 template %s failed schema validation: %v", info.ID, err)
		}
		exp, ok := want[info.ID]
		if !ok {
			t.Fatalf("item 19 unexpected template id %q", info.ID)
		}
		seen[info.ID] = true
		if info.Lang != exp.lang || info.Framework != exp.fw || info.AppType != exp.appType {
			t.Fatalf("item 19 template %s stack mismatch: got (%s,%s,%s), want (%s,%s,%s)",
				info.ID, info.Lang, info.Framework, info.AppType, exp.lang, exp.fw, exp.appType)
		}

		var doc struct {
			Defaults struct {
				ProtectedPaths []string `json:"protected_paths"`
				Workspace      struct {
					Sandbox struct {
						NetworkByRole map[string]struct {
							Network      string   `json:"network"`
							AllowedHosts []string `json:"allowed_hosts"`
						} `json:"network_by_role"`
					} `json:"sandbox"`
				} `json:"workspace"`
				Outputs map[string]struct {
					Contract string `json:"contract"`
				} `json:"outputs"`
				Flow []struct {
					ID      string `json:"id"`
					Role    string `json:"role"`
					Command string `json:"command"`
				} `json:"flow"`
			} `json:"defaults"`
		}
		if err := json.Unmarshal(info.RawJSON, &doc); err != nil {
			t.Fatalf("decode template %s: %v", info.ID, err)
		}
		verifyCmd := ""
		for _, st := range doc.Defaults.Flow {
			if st.Role == "verify" {
				verifyCmd = st.Command
				break
			}
		}
		if verifyCmd != exp.verifyCmd {
			t.Fatalf("item 19 template %s verify command mismatch: got %q, want %q", info.ID, verifyCmd, exp.verifyCmd)
		}
		if !reflect.DeepEqual(doc.Defaults.ProtectedPaths, exp.protected) {
			t.Fatalf("item 19 template %s protected_paths mismatch: got %v, want %v", info.ID, doc.Defaults.ProtectedPaths, exp.protected)
		}
		vn := doc.Defaults.Workspace.Sandbox.NetworkByRole["verify"]
		if vn.Network != exp.verifyNet || !reflect.DeepEqual(vn.AllowedHosts, exp.verifyHosts) {
			t.Fatalf("item 19 template %s verify network mismatch: got %+v, want network=%s hosts=%v", info.ID, vn, exp.verifyNet, exp.verifyHosts)
		}
		if gotContract := doc.Defaults.Outputs[exp.outputEvent].Contract; gotContract != exp.outputContract {
			t.Fatalf("item 19 template %s output contract mismatch: got %q, want %q", info.ID, gotContract, exp.outputContract)
		}
	}
	if len(seen) != len(want) {
		t.Fatalf("item 19 missing templates: seen=%v", seen)
	}
}
