//go:build acceptance

package acceptance

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/testutil"
)

func TestPhase03_M1Exit_SingleBayEngine(t *testing.T) {
	bin, root := buildTestBinary(t)
	home := t.TempDir()

	run := func(args ...string) (string, int) {
		t.Helper()
		full := append([]string{"--home", home}, args...)
		out, errOut, code := runCLI(t, bin, root, full...)
		if errOut != "" && out == "" {
			return errOut, code
		}
		if errOut != "" {
			return out + "\n" + errOut, code
		}
		return out, code
	}

	// Bootstrap solo factory and log in as usr_admin.
	if out, code := run("admin", "init", "--user", "usr_admin", "--profile", "solo"); code != 0 {
		t.Fatalf("admin init failed (%d): %s", code, out)
	}
	if out, code := run("login", "--user", "usr_admin"); code != 0 {
		t.Fatalf("login failed (%d): %s", code, out)
	}

	// Create real single-bay Git repository with build -> verify (repair round 1->2) -> land-pr -> release.
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = repo
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=CI", "GIT_AUTHOR_EMAIL=ci@example.com", "GIT_COMMITTER_NAME=CI", "GIT_COMMITTER_EMAIL=ci@example.com")
		if o, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, o)
		}
	}
	runGit("init", "-b", "main")
	mFile := filepath.Join(repo, "faktri.yml")
	manifest := `apiVersion: faktri/v1
bay:
  id: m1-service
  name: M1 Service
  repo:
    url: https://github.com/acme/m1-service
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
  landing:
    strategy: pr-only
    wait_for_merge: true
    merge_method: squash
  review:
    mode: combined
  assembly_lines:
    max_lines: 2
    default_mode: queue
    queue_gate: wait-merge
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - id: implement
    role: build
    harness: ci-shell
    command: "` + testutil.CmdRepairBuild(".faktri/run-context/repair-feedback.json", "status.txt", "FAIL", "PASS") + `"
  - id: verify-tests
    role: verify
    harness: ci-shell
    needs: [implement]
    command: "` + testutil.CmdCheckFileContains("status.txt", "PASS") + `"
    repair:
      target_stage: implement
      max_rounds: 2
      include_logs: true
  - id: land-pr
    role: land
    harness: git-land
    needs: [verify-tests]
  - id: publish-release
    role: release
    harness: ci-shell
    needs: [land-pr]
    command: "` + testutil.CmdNoop("released v1.0.0") + `"
`
	_ = os.WriteFile(mFile, []byte(manifest), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "status.txt"), []byte("INIT\n"), 0o644)
	runGit("add", "-A")
	runGit("commit", "-m", "initial")

	if out, code := run("register", mFile); code != 0 {
		t.Fatalf("register failed (%d): %s", code, out)
	}
	// Approve escalation (max_lines: 2) and pin trusted_branch.
	_, _ = run("policy", "approve", "m1-service")
	if out, code := run("trust", "m1-service"); code != 0 {
		t.Fatalf("trust failed (%d): %s", code, out)
	}

	// AC-3.1: Execute run -> repair round 1->2 -> pause at combined run_review!
	out, code := run("run", "m1-service", "--json")
	if code != 0 {
		t.Fatalf("AC-3.1 run failed (%d):\n%s", code, out)
	}
	var run1 struct {
		ID          string `json:"id"`
		Status      string `json:"status"`
		ApprovalID  string `json:"approval_id"`
		BoundDigest string `json:"bound_digest"`
	}
	if err := json.Unmarshal([]byte(out), &run1); err != nil {
		t.Fatalf("parse run JSON: %v\n%s", err, out)
	}
	if run1.Status != "awaiting_approval" || run1.ApprovalID == "" {
		t.Fatalf("AC-3.1 expected awaiting_approval, got %+v", run1)
	}

	// AC-3.10: Wrong digest rejected with exit 4.
	if out, code := run("approve", run1.ApprovalID, "--digest", "sha256:bad"); code != 4 {
		t.Fatalf("AC-3.10 wrong digest want exit 4, got %d:\n%s", code, out)
	}

	// Approve with bound digest -> lands PR -> awaiting_pr_merge.
	if out, code := run("approve", run1.ApprovalID, "--digest", run1.BoundDigest); code != 0 || !strings.Contains(out, "awaiting_pr_merge") {
		t.Fatalf("AC-3.1 approve failed (%d):\n%s", code, out)
	}

	// Queue check + logs check.
	if out, code := run("queue", "m1-service"); code != 0 || !strings.Contains(out, "max_lines=2") {
		t.Fatalf("AC-3.3 queue failed (%d):\n%s", code, out)
	}
	if out, code := run("logs", run1.ID); code != 0 || !strings.Contains(out, "verify-tests") {
		t.Fatalf("logs failed (%d):\n%s", code, out)
	}

	// Human PR merge -> completes release stage!
	if out, code := run("merge-pr", run1.ID); code != 0 || !strings.Contains(out, "status=completed") {
		t.Fatalf("AC-3.1 merge-pr failed (%d):\n%s", code, out)
	}

	// Status & audit verify green!
	if out, code := run("status", run1.ID); code != 0 || !strings.Contains(out, "status=completed") {
		t.Fatalf("status failed (%d):\n%s", code, out)
	}
	if out, code := run("audit", "verify"); code != 0 || !strings.Contains(out, "AUDIT OK") {
		t.Fatalf("AC-3.1 audit verify failed (%d):\n%s", code, out)
	}
}
