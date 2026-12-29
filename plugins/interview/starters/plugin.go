// Package interviewstarters implements interview.engine with daemon-only repo detection (N17)
// and 3 v1-core starter templates (node-api, go-service, rust-cli, B13).
package interviewstarters

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	intseam "github.com/pvkarthikk/FaktriOS/internal/seams/interview"
	ipcseam "github.com/pvkarthikk/FaktriOS/internal/seams/ipc"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin provides interview.engine and mounts daemon-only GET /api/v1/repo/detect (N17).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "interview/starters" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(mseam.LoaderKey),
		cordis.Require(mseam.ValidatorKey),
		cordis.Optional(ipcseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	val, _ := cordis.MustUse[mseam.Validator](ctx, mseam.ValidatorKey)
	eng := &engine{store: st, loader: ldr, validator: val}
	if _, err := ctx.Provide(intseam.ServiceKey, eng); err != nil {
		return err
	}
	if srv, ok := cordis.Use[ipcseam.Server](ctx, ipcseam.ServiceKey); ok {
		ctx.Effect(srv.RegisterRoute("GET /api/v1/repo/detect", ipcseam.RoutePolicy{MinRole: authseam.RoleOperator}, func(w http.ResponseWriter, r *http.Request) {
			dir := r.URL.Query().Get("dir")
			det, err := eng.DetectRepo(dir)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(det)
		}))
	}
	return nil
}

type engine struct {
	store     storeseam.Store
	loader    mseam.Loader
	validator mseam.Validator
}

func (*engine) Starters() []string { return []string{"node-api", "go-service", "rust-cli"} }

// DetectRepo inspects the repo directory strictly inside the daemon (N17: managers have zero FS access).
func (*engine) DetectRepo(dir string) (intseam.RepoDetection, error) {
	if dir == "" {
		dir = "."
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return intseam.RepoDetection{}, err
	}
	det := intseam.RepoDetection{Dir: abs, SuggestedStack: "node-api"}
	checks := []struct {
		file  string
		lang  string
		stack string
	}{
		{"package.json", "node", "node-api"},
		{"go.mod", "go", "go-service"},
		{"Cargo.toml", "rust", "rust-cli"},
	}
	for _, c := range checks {
		if _, err := os.Stat(filepath.Join(abs, c.file)); err == nil {
			det.FilesFound = append(det.FilesFound, c.file)
			det.Languages = append(det.Languages, c.lang)
			det.SuggestedStack = c.stack
		}
	}
	for _, oa := range []string{"api/openapi.yaml", "openapi.yaml", "openapi.yml"} {
		if _, err := os.Stat(filepath.Join(abs, filepath.FromSlash(oa))); err == nil {
			det.HasOpenAPI = true
			det.OpenAPIPath = oa
			det.FilesFound = append(det.FilesFound, oa)
			break
		}
	}
	return det, nil
}

func (e *engine) Start(bayID, repoDir, starter string) (intseam.Session, error) {
	db, err := e.store.DB()
	if err != nil {
		return intseam.Session{}, err
	}
	det, err := e.DetectRepo(repoDir)
	if err != nil {
		return intseam.Session{}, err
	}
	if starter == "" {
		starter = det.SuggestedStack
	}
	var idb [6]byte
	_, _ = rand.Read(idb[:])
	sess := intseam.Session{
		ID:        "intv_" + hex.EncodeToString(idb[:]),
		BayID:     bayID,
		RepoDir:   det.Dir,
		Template:  starter,
		Detection: det,
		Answers:   map[string]string{"bay_name": bayID, "trusted_branch": "main"},
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	detB, _ := json.Marshal(det)
	ansB, _ := json.Marshal(sess.Answers)
	_, err = db.Exec(`INSERT INTO interviews (id, bay_id, repo_dir, template, detection_json, answers_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.BayID, sess.RepoDir, sess.Template, string(detB), string(ansB), sess.CreatedAt)
	return sess, err
}

func (e *engine) Answer(sessionID, key, value string) (intseam.Session, error) {
	db, err := e.store.DB()
	if err != nil {
		return intseam.Session{}, err
	}
	sess, err := e.load(sessionID)
	if err != nil {
		return intseam.Session{}, err
	}
	sess.Answers[key] = value
	ansB, _ := json.Marshal(sess.Answers)
	_, err = db.Exec(`UPDATE interviews SET answers_json = ? WHERE id = ?`, string(ansB), sessionID)
	return sess, err
}

func (e *engine) load(sessionID string) (intseam.Session, error) {
	db, err := e.store.DB()
	if err != nil {
		return intseam.Session{}, err
	}
	var s intseam.Session
	var detJSON, ansJSON string
	err = db.QueryRow(`SELECT id, bay_id, repo_dir, template, detection_json, answers_json, created_at FROM interviews WHERE id = ?`, sessionID).
		Scan(&s.ID, &s.BayID, &s.RepoDir, &s.Template, &detJSON, &ansJSON, &s.CreatedAt)
	if err != nil {
		return intseam.Session{}, err
	}
	_ = json.Unmarshal([]byte(detJSON), &s.Detection)
	_ = json.Unmarshal([]byte(ansJSON), &s.Answers)
	return s, nil
}

func (e *engine) RenderManifest(sessionID string) (string, string, error) {
	s, err := e.load(sessionID)
	if err != nil {
		return "", "", err
	}
	name := s.Answers["bay_name"]
	if name == "" {
		name = s.BayID
	}
	branch := s.Answers["trusted_branch"]
	if branch == "" {
		branch = "main"
	}
	verifyCmd := "npm test"
	image := "ghcr.io/faktrios/toolchain-node22@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d"
	switch s.Template {
	case "go-service":
		verifyCmd = "go test ./..."
		image = "ghcr.io/faktrios/toolchain-go124@sha256:1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b1c2d3e4f5a6b7c8d9e0f1a2b"
	case "rust-cli":
		verifyCmd = "cargo test"
		image = "ghcr.io/faktrios/toolchain-rust@sha256:7d3e9a1c5b8f2d4a6e0c1b3f5a7d9e2c4b6a8f0d1e3c5b7a9d2f4e6c8a0b1d3e"
	}
	if customVerify := s.Answers["verify_command"]; customVerify != "" {
		verifyCmd = customVerify
	}

	yml := fmt.Sprintf(`apiVersion: faktri/v1
bay:
  id: %s
  name: %s
  repo:
    url: https://github.com/org/%s
    trusted_branch: %s
    root: .
  workspace:
    strategy: git-worktree
    sandbox:
      isolation: container
      image: %s
      network: none
  landing:
    strategy: pr-only
    wait_for_merge: true
  review:
    mode: combined
  assembly_lines:
    max_lines: 2
    default_mode: queue
    queue_gate: wait-merge
harnesses:
  ci-shell:
    type: shell
    command: /bin/sh
flow:
  - id: implement
    role: build
    harness: ci-shell
    command: echo build
  - id: verify
    role: verify
    harness: ci-shell
    needs: [implement]
    command: %s
  - id: land-pr
    role: land
    harness: git-land
    needs: [verify]
policy:
  redact_secrets: true
  immutable_paths:
    - faktri.yml
`, s.BayID, name, s.BayID, branch, image, verifyCmd)

	// Validate generated manifest strictly under v1-core tier!
	lm, err := e.loader.LoadBytes(filepath.Join(s.RepoDir, "faktri.yml"), []byte(yml))
	if err != nil {
		return "", "", err
	}
	if diags := e.validator.Validate(lm, mseam.ValidateOptions{Tier: "v1-core"}); mseam.HasErrors(diags) {
		return "", "", fmt.Errorf("rendered manifest invalid: %s", diags[0].Message)
	}
	var diff strings.Builder
	diff.WriteString("--- /dev/null\n+++ b/faktri.yml\n")
	for _, line := range strings.Split(strings.TrimSpace(yml), "\n") {
		diff.WriteString("+" + line + "\n")
	}
	return yml, diff.String(), nil
}
