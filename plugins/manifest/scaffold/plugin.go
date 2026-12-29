// Package scaffold implements the manifest.scaffold plugin for `faktri init`.
package scaffold

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	m "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
)

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]$`)

// Plugin provides manifest.scaffold.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string             { return "manifest/scaffold" }
func (plugin) Inject() []cordis.Dependency { return nil }
func (plugin) Apply(ctx *cordis.Context, _ any) error {
	_, err := ctx.Provide(m.ScaffoldKey, service{})
	return err
}

type service struct{}

func (service) InitBay(dir, bayID, templateName string) (string, error) {
	if dir == "" {
		dir = "."
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve directory %q: %w", dir, err)
	}
	if bayID == "" {
		bayID = sanitizeSlug(filepath.Base(absDir))
	}
	if !slugRe.MatchString(bayID) {
		return "", fmt.Errorf("invalid bay id %q: must match %s", bayID, slugRe.String())
	}
	target := filepath.Join(absDir, "faktri.yml")
	if _, err := os.Stat(target); err == nil {
		return "", fmt.Errorf("%s already exists", target)
	}
	if err := os.MkdirAll(filepath.Join(absDir, ".faktri", "outputs"), 0o755); err != nil {
		return "", fmt.Errorf("create .faktri/outputs: %w", err)
	}

	verifyCmd := "echo 'replace with your test command'"
	switch strings.ToLower(strings.TrimSpace(templateName)) {
	case "go":
		verifyCmd = "go test ./..."
	case "node", "ts":
		verifyCmd = "npm test"
	case "python", "py":
		verifyCmd = "pytest"
	}

	content := fmt.Sprintf(`# Scaffolded by faktri init (v1-core compliant)
apiVersion: faktri/v1

bay:
  id: %s
  name: %s
  description: Autonomous FaktriOS bay scaffolded by faktri init.
  repo:
    default_branch: main
    trusted_branch: main
    root: .
    manifest_path: faktri.yml
  workspace:
    strategy: git-worktree
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/toolchain-node22@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
  landing:
    strategy: pr-only
    wait_for_merge: true
    merge_timeout: 72h
    branch_prefix: faktri/%s/
    merge_method: squash
  review:
    mode: combined
    pr_merge_satisfies_review: true
  assembly_lines:
    max_lines: 1
    default_mode: queue
    queue_gate: wait-merge
    on_conflict: rebase

harnesses:
  ci-shell:
    type: shell
    command: /bin/bash
    timeout: 10m

triggers:
  - id: cli-manual
    type: cli
    enabled: true

flow:
  - id: verify
    name: Run deterministic verification
    role: verify
    harness: ci-shell
    command: %s
    allow_failure: false
    timeout: 10m
  - id: land-pr
    name: Commit verified edits and open pull request
    role: land
    harness: git-land
    needs:
      - verify
    timeout: 5m

notifications:
  on_failure:
    - cli:stdout

policy:
  redact_secrets: true
  immutable_paths:
    - faktri.yml
`, bayID, bayID, bayID, verifyCmd)

	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		return "", fmt.Errorf("write %s: %w", target, err)
	}
	return target, nil
}

func sanitizeSlug(raw string) string {
	s := strings.ToLower(raw)
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	res := strings.Trim(b.String(), "-")
	if len(res) < 3 {
		return "my-bay"
	}
	if len(res) > 64 {
		res = strings.Trim(res[:64], "-")
	}
	return res
}
