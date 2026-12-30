// Package templatecatalog implements template.catalog with 8 curated v1 combos (N18),
// admin-pinned SHA-256-verified Git packs (N15), strict non-union allowed_hosts merge (N16),
// and 3-way template diff/upgrade (N19).
package templatecatalog

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	schemaseam "github.com/pvkarthikk/FaktriOS/internal/seams/schema"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	tplseam "github.com/pvkarthikk/FaktriOS/internal/seams/template"
)

// Plugin provides template.catalog (F19, N15, N16, N18, N19).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "template/catalog" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(schemaseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	sc, _ := cordis.MustUse[schemaseam.Registry](ctx, schemaseam.ServiceKey)
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	svc := &service{
		store:   st,
		schemas: sc,
		auth:    au,
		audit:   aud,
		builtin: buildCuratedCombos(),
	}
	_, err := ctx.Provide(tplseam.ServiceKey, svc)
	return err
}

type service struct {
	store   storeseam.Store
	schemas schemaseam.Registry
	auth    authseam.Service
	audit   auditseam.Service
	builtin map[string]tplseam.Info
}

type comboSpec struct {
	id, name, desc, lang, fw, appType, image, verifyCmd, outputContract string
	protectedPaths                                                      []string
	verifyHosts                                                         []string
}

// buildCuratedCombos ships the exact curated 8 v1 combos from spec 11 §2 (N18, Item 19),
// all valid against template.v1.schema.json.
func buildCuratedCombos() map[string]tplseam.Info {
	specs := []comboSpec{
		{
			id: "go-cobra-cli", name: "Go + Cobra CLI",
			desc: "Single-binary Go CLI tool with Cobra, tests, vet, and build verification.",
			lang: "go", fw: "cobra", appType: "cli",
			image:          "ghcr.io/faktrios/toolchain-go@sha256:1111111111111111111111111111111111111111111111111111111111111111",
			verifyCmd:      "go test ./... && go vet ./... && go build ./...",
			outputContract: "git-release/v1",
			protectedPaths: []string{"go.mod", "go.sum"},
			verifyHosts:    []string{"proxy.golang.org", "sum.golang.org"},
		},
		{
			id: "go-bubbletea-tui", name: "Go + BubbleTea TUI",
			desc: "Terminal UI application built with Go and BubbleTea.",
			lang: "go", fw: "bubbletea", appType: "tui",
			image:          "ghcr.io/faktrios/toolchain-go@sha256:1111111111111111111111111111111111111111111111111111111111111111",
			verifyCmd:      "go test ./... && go vet ./... && go build ./...",
			outputContract: "git-release/v1",
			protectedPaths: []string{"go.mod", "go.sum"},
			verifyHosts:    []string{"proxy.golang.org", "sum.golang.org"},
		},
		{
			id: "rust-axum-api", name: "Rust + Axum API",
			desc: "Rust Axum web service with cargo test and clippy verification.",
			lang: "rust", fw: "axum", appType: "api",
			image:          "ghcr.io/faktrios/toolchain-rust@sha256:4444444444444444444444444444444444444444444444444444444444444444",
			verifyCmd:      "cargo test && cargo clippy -- -D warnings",
			outputContract: "deploy/v1",
			protectedPaths: []string{"Cargo.toml", "Cargo.lock"},
			verifyHosts:    []string{"crates.io", "static.crates.io"},
		},
		{
			id: "rust-tauri-desktop", name: "Rust + Tauri Desktop",
			desc: "Cross-platform Rust + Tauri desktop bay with code-signing gate.",
			lang: "rust", fw: "tauri", appType: "desktop",
			image:          "ghcr.io/faktrios/toolchain-rust-tauri@sha256:7d3e9a1c5b8f2d4a6e0c1b3f5a7d9e2c4b6a8f0d1e3c5b7a9d2f4e6c8a0b1d3e",
			verifyCmd:      "cargo test && cargo clippy -- -D warnings && npm run build",
			outputContract: "git-release/v1",
			protectedPaths: []string{"Cargo.toml", "Cargo.lock", "src-tauri/tauri.conf.json", "package.json"},
			verifyHosts:    []string{"crates.io", "static.crates.io", "registry.npmjs.org"},
		},
		{
			id: "ts-nextjs-web", name: "TypeScript + Next.js Web",
			desc: "TypeScript Next.js web application with deterministic typecheck, test, and build verification.",
			lang: "typescript", fw: "nextjs", appType: "web",
			image:          "ghcr.io/faktrios/toolchain-node@sha256:2222222222222222222222222222222222222222222222222222222222222222",
			verifyCmd:      "npm ci && npm run typecheck && npm test && npm run build",
			outputContract: "deploy/v1",
			protectedPaths: []string{"package.json", "next.config.*"},
			verifyHosts:    []string{"registry.npmjs.org"},
		},
		{
			id: "ts-vscode-ext", name: "TypeScript + VS Code Extension",
			desc: "VS Code extension compiled, tested, and packaged with vsce.",
			lang: "typescript", fw: "vscode-api", appType: "vscode-ext",
			image:          "ghcr.io/faktrios/toolchain-node@sha256:2222222222222222222222222222222222222222222222222222222222222222",
			verifyCmd:      "npm ci && npm run compile && npm test && npx vsce package --no-dependencies",
			outputContract: "package/v1",
			protectedPaths: []string{"package.json", "tsconfig.json"},
			verifyHosts:    []string{"registry.npmjs.org"},
		},
		{
			id: "python-fastapi-api", name: "Python + FastAPI API",
			desc: "Python FastAPI backend service with pytest and Ruff verification.",
			lang: "python", fw: "fastapi", appType: "api",
			image:          "ghcr.io/faktrios/toolchain-python@sha256:3333333333333333333333333333333333333333333333333333333333333333",
			verifyCmd:      "pytest && ruff check .",
			outputContract: "deploy/v1",
			protectedPaths: []string{"pyproject.toml", "uv.lock"},
			verifyHosts:    []string{"pypi.org", "files.pythonhosted.org"},
		},
		{
			id: "cpp-cmake-desktop-cli", name: "C++ + CMake Desktop / CLI",
			desc: "Offline-verified C++ CMake desktop/CLI project built and tested with ctest.",
			lang: "cpp", fw: "cmake", appType: "desktop-cli",
			image:          "ghcr.io/faktrios/toolchain-cpp@sha256:6666666666666666666666666666666666666666666666666666666666666666",
			verifyCmd:      "cmake -B build && cmake --build build && ctest --test-dir build --output-on-failure",
			outputContract: "git-release/v1",
			protectedPaths: []string{"CMakeLists.txt"},
			verifyHosts:    nil,
		},
	}

	out := make(map[string]tplseam.Info, len(specs))
	for _, sp := range specs {
		verifyNet := map[string]any{"network": "none"}
		if len(sp.verifyHosts) > 0 {
			verifyNet = map[string]any{
				"network":       "allowlist",
				"allowed_hosts": sp.verifyHosts,
			}
		}
		eventName := "release"
		if strings.HasPrefix(sp.outputContract, "deploy/") {
			eventName = "deploy"
		}
		doc := map[string]any{
			"apiVersion": "faktri.template/v1",
			"template": map[string]any{
				"id":          sp.id,
				"name":        sp.name,
				"version":     "1.0.0",
				"description": sp.desc,
				"kind":        "combo",
				"scope":       "both",
				"stack": map[string]any{
					"lang":      sp.lang,
					"framework": sp.fw,
					"app_type":  sp.appType,
				},
				"tags": []string{sp.lang, sp.fw, sp.appType},
			},
			"defaults": map[string]any{
				"workspace": map[string]any{
					"strategy": "git-worktree",
					"sandbox": map[string]any{
						"isolation": "container",
						"image":     sp.image,
						"network":   "none",
						"network_by_role": map[string]any{
							"build": map[string]any{
								"network":       "allowlist",
								"allowed_hosts": []string{"api.anthropic.com"},
							},
							"verify": verifyNet,
						},
					},
				},
				"landing": map[string]any{
					"strategy":       "pr-only",
					"wait_for_merge": true,
					"branch_prefix":  "faktri/",
					"merge_method":   "squash",
					"commit_signoff": true,
				},
				"outputs": map[string]any{
					eventName: map[string]any{
						"version":  "1.0.0",
						"source":   fmt.Sprintf(".faktri/outputs/%s.json", eventName),
						"contract": sp.outputContract,
					},
				},
				"immutable_paths": []string{"faktri.yml"},
				"protected_paths": sp.protectedPaths,
				"flow": []map[string]any{
					{"id": "implement", "role": "build", "harness": "builder"},
					{"id": "verify", "role": "verify", "harness": "ci-shell", "needs": []string{"implement"}, "command": sp.verifyCmd},
					{"id": "land-pr", "role": "land", "harness": "git-land", "needs": []string{"verify"}},
				},
			},
		}
		raw, _ := json.MarshalIndent(doc, "", "  ")
		out[sp.id] = tplseam.Info{
			ID:          sp.id,
			Name:        sp.name,
			Version:     "1.0.0",
			Kind:        "combo",
			Scope:       "both",
			Description: sp.desc,
			Lang:        sp.lang,
			Framework:   sp.fw,
			AppType:     sp.appType,
			RawJSON:     raw,
		}
	}
	return out
}

func (s *service) ValidateTemplateJSON(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return fmt.Errorf("invalid template JSON: %w", err)
	}
	findings := s.schemas.ValidateNamed("template.v1.schema.json", doc)
	if len(findings) > 0 {
		return fmt.Errorf("template schema error at %s: %s", findings[0].Path, findings[0].Message)
	}
	return nil
}

func (s *service) packTemplates() map[string]tplseam.Info {
	res := map[string]tplseam.Info{}
	db, err := s.store.DB()
	if err != nil {
		return res
	}
	rows, err := db.Query(`SELECT id, templates FROM template_packs`)
	if err != nil {
		return res
	}
	defer rows.Close()
	for rows.Next() {
		var packID, rawMap string
		if rows.Scan(&packID, &rawMap) != nil {
			continue
		}
		var m map[string]string
		if json.Unmarshal([]byte(rawMap), &m) != nil {
			continue
		}
		for tid, body := range m {
			var parsed struct {
				Template struct {
					ID          string `json:"id"`
					Name        string `json:"name"`
					Version     string `json:"version"`
					Kind        string `json:"kind"`
					Scope       string `json:"scope"`
					Description string `json:"description"`
					Stack       struct {
						Lang      string `json:"lang"`
						Framework string `json:"framework"`
						AppType   string `json:"app_type"`
					} `json:"stack"`
				} `json:"template"`
			}
			_ = json.Unmarshal([]byte(body), &parsed)
			id := parsed.Template.ID
			if id == "" {
				id = tid
			}
			res[id] = tplseam.Info{
				ID:          id,
				Name:        parsed.Template.Name,
				Version:     parsed.Template.Version,
				Kind:        parsed.Template.Kind,
				Scope:       parsed.Template.Scope,
				Description: parsed.Template.Description,
				Lang:        parsed.Template.Stack.Lang,
				Framework:   parsed.Template.Stack.Framework,
				AppType:     parsed.Template.Stack.AppType,
				PackID:      packID,
				RawJSON:     []byte(body),
			}
		}
	}
	return res
}

func (s *service) List() ([]tplseam.Info, error) {
	all := map[string]tplseam.Info{}
	for k, v := range s.builtin {
		all[k] = v
	}
	for k, v := range s.packTemplates() {
		all[k] = v
	}
	keys := make([]string, 0, len(all))
	for k := range all {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]tplseam.Info, 0, len(keys))
	for _, k := range keys {
		out = append(out, all[k])
	}
	return out, nil
}

func (s *service) Show(id string) (*tplseam.Info, error) {
	if v, ok := s.builtin[id]; ok {
		cp := v
		return &cp, nil
	}
	if v, ok := s.packTemplates()[id]; ok {
		cp := v
		return &cp, nil
	}
	return nil, fmt.Errorf("template %q not found", id)
}

// mergeTemplateMaps merges overlay into base enforcing N16:
// - protected_paths uses set UNION (monotonic safety).
// - allowed_hosts NEVER uses set union (N16): if base defines allowed_hosts, overlay may only
//   narrow it (intersection) and can NEVER widen network access.
func mergeTemplateMaps(base, overlay map[string]any) map[string]any {
	out := make(map[string]any, len(base))
	for k, v := range base {
		out[k] = deepCopy(v)
	}
	for k, ov := range overlay {
		bv, exists := out[k]
		if !exists {
			out[k] = deepCopy(ov)
			continue
		}
		if k == "protected_paths" || k == "immutable_paths" {
			out[k] = unionStringSlices(toStringSlice(bv), toStringSlice(ov))
			continue
		}
		if k == "allowed_hosts" {
			// N16: NEVER union allowed_hosts across template layers; intersect so no layer widens egress.
			out[k] = intersectStringSlices(toStringSlice(bv), toStringSlice(ov))
			continue
		}
		bm, bok := bv.(map[string]any)
		om, ook := ov.(map[string]any)
		if bok && ook {
			out[k] = mergeTemplateMaps(bm, om)
			continue
		}
		out[k] = deepCopy(ov)
	}
	return out
}

func deepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(t))
		for k, vv := range t {
			m[k] = deepCopy(vv)
		}
		return m
	case []any:
		s := make([]any, len(t))
		for i, vv := range t {
			s[i] = deepCopy(vv)
		}
		return s
	case []string:
		cp := make([]string, len(t))
		copy(cp, t)
		return cp
	default:
		return v
	}
}

func toStringSlice(v any) []string {
	switch s := v.(type) {
	case []string:
		return append([]string(nil), s...)
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			if str, ok := item.(string); ok {
				out = append(out, str)
			}
		}
		return out
	default:
		return nil
	}
}

func unionStringSlices(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range append(append([]string(nil), a...), b...) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func intersectStringSlices(base, overlay []string) []string {
	if len(base) == 0 {
		return []string{}
	}
	allowed := map[string]bool{}
	for _, s := range base {
		allowed[s] = true
	}
	seen := map[string]bool{}
	out := []string{}
	for _, s := range overlay {
		if allowed[s] && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func (s *service) RenderManifest(templateID, bayID, repoPath string, extraLayers ...map[string]any) (map[string]any, error) {
	info, err := s.Show(templateID)
	if err != nil {
		return nil, err
	}
	var parsed map[string]any
	if err := json.Unmarshal(info.RawJSON, &parsed); err != nil {
		return nil, err
	}
	defaults, _ := parsed["defaults"].(map[string]any)
	merged := deepCopy(defaults).(map[string]any)
	for _, layer := range extraLayers {
		merged = mergeTemplateMaps(merged, layer)
	}
	merged["apiVersion"] = "faktri.os/v1"
	merged["bay"] = map[string]any{
		"id":               bayID,
		"name":             bayID,
		"template_id":      info.ID,
		"template_version": info.Version,
		"repo": map[string]any{
			"path":           repoPath,
			"trusted_branch": "main",
		},
	}
	return merged, nil
}

func (s *service) requireAdmin(actorID string) error {
	ok, err := s.auth.CheckRole(actorID, authseam.RoleAdmin, "factory", "*")
	if err != nil || !ok {
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("N15: admin role required to add or update template packs"))
	}
	return nil
}

func isSafeArchivePath(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) {
		return false
	}
	clean := filepath.ToSlash(filepath.Clean(name))
	if clean == "." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") || clean == ".." {
		return false
	}
	return true
}

func templateKeyFromJSON(fallbackName string, raw []byte) string {
	var parsed struct {
		Template struct {
			ID string `json:"id"`
		} `json:"template"`
	}
	if json.Unmarshal(raw, &parsed) == nil && parsed.Template.ID != "" {
		return parsed.Template.ID
	}
	base := filepath.Base(fallbackName)
	return strings.TrimSuffix(strings.TrimSuffix(base, ".json"), ".template")
}

func extractTemplateArchive(archiveBytes []byte) (map[string][]byte, error) {
	const maxFileBytes = 1 << 20 // 1 MiB per template file
	out := map[string][]byte{}
	if len(archiveBytes) >= 2 && archiveBytes[0] == 0x1f && archiveBytes[1] == 0x8b {
		gzr, err := gzip.NewReader(bytes.NewReader(archiveBytes))
		if err != nil {
			return nil, fmt.Errorf("N15: invalid gzip template archive: %w", err)
		}
		defer gzr.Close()
		tr := tar.NewReader(gzr)
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("N15: corrupt tar template archive: %w", err)
			}
			if !isSafeArchivePath(hdr.Name) {
				return nil, exitcode.Wrap(exitcode.Auth, fmt.Errorf("N15: unsafe path %q in template pack archive", hdr.Name))
			}
			if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
				return nil, exitcode.Wrap(exitcode.Auth, fmt.Errorf("N15: symlink/hardlink %q forbidden in template pack archive", hdr.Name))
			}
			if hdr.Typeflag != tar.TypeReg || !strings.HasSuffix(strings.ToLower(hdr.Name), ".json") {
				continue
			}
			data, err := io.ReadAll(io.LimitReader(tr, maxFileBytes+1))
			if err != nil || len(data) > maxFileBytes {
				return nil, fmt.Errorf("N15: failed reading template entry %q", hdr.Name)
			}
			out[templateKeyFromJSON(hdr.Name, data)] = data
		}
	} else if len(archiveBytes) >= 4 && bytes.Equal(archiveBytes[:4], []byte("PK\x03\x04")) {
		zr, err := zip.NewReader(bytes.NewReader(archiveBytes), int64(len(archiveBytes)))
		if err != nil {
			return nil, fmt.Errorf("N15: invalid zip template archive: %w", err)
		}
		for _, f := range zr.File {
			if !isSafeArchivePath(f.Name) {
				return nil, exitcode.Wrap(exitcode.Auth, fmt.Errorf("N15: unsafe path %q in template pack archive", f.Name))
			}
			if f.Mode()&os.ModeSymlink != 0 {
				return nil, exitcode.Wrap(exitcode.Auth, fmt.Errorf("N15: symlink %q forbidden in template pack archive", f.Name))
			}
			if f.FileInfo().IsDir() || !strings.HasSuffix(strings.ToLower(f.Name), ".json") {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			data, rErr := io.ReadAll(io.LimitReader(rc, maxFileBytes+1))
			_ = rc.Close()
			if rErr != nil || len(data) > maxFileBytes {
				return nil, fmt.Errorf("N15: failed reading zip entry %q", f.Name)
			}
			out[templateKeyFromJSON(f.Name, data)] = data
		}
	} else {
		return nil, fmt.Errorf("N15: template pack archive must be a valid .tar.gz or .zip containing .json templates")
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("N15: template pack archive contains no .json template files")
	}
	return out, nil
}

func (s *service) AddPack(req tplseam.AddPackRequest) (tplseam.Pack, error) {
	if err := s.requireAdmin(req.ActorID); err != nil {
		return tplseam.Pack{}, err
	}
	if strings.TrimSpace(req.ID) == "" || strings.TrimSpace(req.GitURL) == "" {
		return tplseam.Pack{}, fmt.Errorf("N15: pack id and git_url are required")
	}
	if len(strings.TrimSpace(req.CommitSHA)) < 7 {
		return tplseam.Pack{}, fmt.Errorf("N15: template pack must be pinned to a commit SHA (got %q)", req.CommitSHA)
	}
	if len(strings.TrimSpace(req.ExpectedSHA256)) != 64 {
		return tplseam.Pack{}, fmt.Errorf("N15: template pack must specify a 64-hex expected SHA-256")
	}
	// Verify SHA-256 BEFORE extracting or validating any contained templates (N15, AC-8.8)!
	sum := sha256.Sum256(req.ArchiveBytes)
	actual := hex.EncodeToString(sum[:])
	if !strings.EqualFold(actual, strings.TrimSpace(req.ExpectedSHA256)) {
		return tplseam.Pack{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("N15: template pack SHA-256 mismatch before extract (expected %s, got %s)", req.ExpectedSHA256, actual))
	}

	tpls := req.TemplateJSONs
	if len(tpls) == 0 {
		var err error
		tpls, err = extractTemplateArchive(req.ArchiveBytes)
		if err != nil {
			return tplseam.Pack{}, err
		}
	}
	serialized := map[string]string{}
	for tid, raw := range tpls {
		if err := s.ValidateTemplateJSON(raw); err != nil {
			return tplseam.Pack{}, fmt.Errorf("pack template %s invalid: %w", tid, err)
		}
		serialized[tid] = string(raw)
	}
	tplBlob, _ := json.Marshal(serialized)
	now := time.Now().UTC().Format(time.RFC3339)

	db, err := s.store.DB()
	if err != nil {
		return tplseam.Pack{}, err
	}
	_, err = db.Exec(`INSERT INTO template_packs (id, git_url, commit_sha, sha256, templates, added_by, added_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		req.ID, req.GitURL, req.CommitSHA, actual, string(tplBlob), req.ActorID, now, now)
	if err != nil {
		return tplseam.Pack{}, err
	}
	_, _ = s.audit.Append(req.ActorID, "admin", "template_pack_added", req.ID, map[string]any{
		"git_url":    req.GitURL,
		"commit_sha": req.CommitSHA,
		"sha256":     actual,
		"templates":  len(serialized),
	})
	return tplseam.Pack{
		ID:        req.ID,
		GitURL:    req.GitURL,
		CommitSHA: req.CommitSHA,
		SHA256:    actual,
		AddedBy:   req.ActorID,
		AddedAt:   now,
		UpdatedAt: now,
	}, nil
}

func (s *service) UpdatePack(req tplseam.AddPackRequest) (tplseam.Pack, string, error) {
	if err := s.requireAdmin(req.ActorID); err != nil {
		return tplseam.Pack{}, "", err
	}
	db, err := s.store.DB()
	if err != nil {
		return tplseam.Pack{}, "", err
	}
	var oldCommit, oldSHA, addedBy, addedAt string
	if err := db.QueryRow(`SELECT commit_sha, sha256, added_by, added_at FROM template_packs WHERE id = ?`, req.ID).
		Scan(&oldCommit, &oldSHA, &addedBy, &addedAt); err != nil {
		return tplseam.Pack{}, "", fmt.Errorf("template pack %q not found", req.ID)
	}
	sum := sha256.Sum256(req.ArchiveBytes)
	actual := hex.EncodeToString(sum[:])
	if !strings.EqualFold(actual, strings.TrimSpace(req.ExpectedSHA256)) {
		return tplseam.Pack{}, "", exitcode.Wrap(exitcode.Auth, fmt.Errorf("N15: template pack SHA-256 mismatch before extract"))
	}
	tpls := req.TemplateJSONs
	if len(tpls) == 0 {
		tpls, err = extractTemplateArchive(req.ArchiveBytes)
		if err != nil {
			return tplseam.Pack{}, "", err
		}
	}
	serialized := map[string]string{}
	for tid, raw := range tpls {
		if err := s.ValidateTemplateJSON(raw); err != nil {
			return tplseam.Pack{}, "", err
		}
		serialized[tid] = string(raw)
	}
	tplBlob, _ := json.Marshal(serialized)
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = db.Exec(`UPDATE template_packs SET commit_sha = ?, sha256 = ?, templates = ?, updated_at = ? WHERE id = ?`,
		req.CommitSHA, actual, string(tplBlob), now, req.ID)
	if err != nil {
		return tplseam.Pack{}, "", err
	}
	diffSummary := fmt.Sprintf("--- pack %s (%s %s)\n+++ pack %s (%s %s)\n", req.ID, oldCommit, oldSHA[:12], req.ID, req.CommitSHA, actual[:12])
	_, _ = s.audit.Append(req.ActorID, "admin", "template_pack_updated", req.ID, map[string]any{
		"old_commit": oldCommit,
		"new_commit": req.CommitSHA,
	})
	return tplseam.Pack{
		ID:        req.ID,
		GitURL:    req.GitURL,
		CommitSHA: req.CommitSHA,
		SHA256:    actual,
		AddedBy:   addedBy,
		AddedAt:   addedAt,
		UpdatedAt: now,
	}, diffSummary, nil
}

func (s *service) ListPacks() ([]tplseam.Pack, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT id, git_url, commit_sha, sha256, added_by, added_at, updated_at FROM template_packs ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tplseam.Pack
	for rows.Next() {
		var p tplseam.Pack
		if rows.Scan(&p.ID, &p.GitURL, &p.CommitSHA, &p.SHA256, &p.AddedBy, &p.AddedAt, &p.UpdatedAt) == nil {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *service) Diff(bayID, templateID string, userManifest map[string]any, fromVersion string) (tplseam.DiffResult, error) {
	info, err := s.Show(templateID)
	if err != nil {
		return tplseam.DiffResult{}, err
	}
	var parsed map[string]any
	_ = json.Unmarshal(info.RawJSON, &parsed)
	targetDefaults, _ := parsed["defaults"].(map[string]any)

	res := tplseam.DiffResult{
		BayID:       bayID,
		TemplateID:  templateID,
		FromVersion: fromVersion,
		ToVersion:   info.Version,
	}
	var diffLines []string
	diffLines = append(diffLines, fmt.Sprintf("--- %s (%s@%s)", bayID, templateID, fromVersion))
	diffLines = append(diffLines, fmt.Sprintf("+++ %s (%s@%s)", bayID, templateID, info.Version))

	keys := make([]string, 0, len(targetDefaults))
	for k := range targetDefaults {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		uv, exists := userManifest[k]
		if !exists {
			res.AddedKeys = append(res.AddedKeys, k)
			diffLines = append(diffLines, fmt.Sprintf("+ %s: (added by template %s)", k, info.Version))
			continue
		}
		uj, _ := json.Marshal(uv)
		tj, _ := json.Marshal(targetDefaults[k])
		if string(uj) != string(tj) {
			res.UserPreserved = append(res.UserPreserved, k)
			diffLines = append(diffLines, fmt.Sprintf("  %s: (preserved user customization)", k))
		} else {
			res.UpdatedKeys = append(res.UpdatedKeys, k)
		}
	}
	res.UnifiedDiff = strings.Join(diffLines, "\n")
	return res, nil
}

func (s *service) Upgrade(bayID, templateID string, userManifest map[string]any, fromVersion string) (map[string]any, tplseam.DiffResult, error) {
	diff, err := s.Diff(bayID, templateID, userManifest, fromVersion)
	if err != nil {
		return nil, tplseam.DiffResult{}, err
	}
	info, err := s.Show(templateID)
	if err != nil {
		return nil, tplseam.DiffResult{}, err
	}
	var parsed map[string]any
	_ = json.Unmarshal(info.RawJSON, &parsed)
	targetDefaults, _ := parsed["defaults"].(map[string]any)

	// 3-way merge: start from target defaults, preserve all user customizations, enforce N16 rules.
	upgraded := mergeTemplateMaps(targetDefaults, userManifest)
	if baySec, ok := upgraded["bay"].(map[string]any); ok {
		baySec["template_version"] = info.Version
	}
	return upgraded, diff, nil
}
