//go:build acceptance

package acceptance

import (
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestPhase02_Daemon_Auth_Policy_Trust_Audit(t *testing.T) {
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

	// AC-2.1: admin init --user usr_admin --profile solo -> recovery key printed; re-run exits 4.
	out, code := run("admin", "init", "--user", "usr_admin", "--profile", "solo", "--json")
	if code != 0 {
		t.Fatalf("AC-2.1 admin init failed (code %d):\n%s", code, out)
	}
	var initRes struct {
		PrincipalID string `json:"principal_id"`
		Profile     string `json:"profile"`
		RecoveryKey string `json:"recovery_key"`
	}
	if err := json.Unmarshal([]byte(out), &initRes); err != nil {
		t.Fatalf("parse admin init JSON: %v\n%s", err, out)
	}
	if initRes.PrincipalID != "usr_admin" || initRes.Profile != "solo" || initRes.RecoveryKey == "" {
		t.Fatalf("unexpected initRes: %+v", initRes)
	}
	if out2, code2 := run("admin", "init", "--user", "usr_admin", "--profile", "solo"); code2 != 4 {
		t.Fatalf("AC-2.1 re-run admin init want exit 4, got %d:\n%s", code2, out2)
	}

	// AC-2.2: daemon start, status (0), 0700/0600 perms (Unix), stop.
	out, code = run("daemon", "start")
	if code != 0 {
		t.Fatalf("AC-2.2 daemon start failed (code %d):\n%s", code, out)
	}
	t.Cleanup(func() {
		_, _, _ = runCLI(t, bin, root, "--home", home, "daemon", "stop")
	})

	out, code = run("daemon", "status")
	if code != 0 || !strings.Contains(out, "Daemon running") {
		t.Fatalf("AC-2.2 daemon status failed (code %d):\n%s", code, out)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(home); err == nil && fi.Mode().Perm()&0o077 != 0 {
			t.Fatalf("AC-2.2 expected 0700 home dir, got %o", fi.Mode().Perm())
		}
		if fi, err := os.Stat(filepath.Join(home, "daemon.sock")); err == nil && fi.Mode().Perm()&0o077 != 0 {
			t.Fatalf("AC-2.2 expected 0600 socket, got %o", fi.Mode().Perm())
		}
	}

	// AC-2.9 (R14): admin recover fails while daemon is running.
	if out, code := run("admin", "recover", "--user", "usr_admin", "--recovery-key", initRes.RecoveryKey); code == 0 {
		t.Fatalf("AC-2.9 expected admin recover to fail while daemon running:\n%s", out)
	}

	// Stop daemon and verify clean PID removal + offline recovery succeeds.
	if out, code := run("daemon", "stop"); code != 0 {
		t.Fatalf("AC-2.2 daemon stop failed (code %d):\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(home, "daemon.pid")); !os.IsNotExist(err) {
		t.Fatalf("AC-2.2 expected daemon.pid removed after stop")
	}

	out, code = run("admin", "recover", "--user", "usr_admin", "--recovery-key", initRes.RecoveryKey, "--json")
	if code != 0 {
		t.Fatalf("AC-2.9 admin recover stopped failed (code %d):\n%s", code, out)
	}
	var recRes struct {
		NewRecoveryKey string `json:"new_recovery_key"`
	}
	if err := json.Unmarshal([]byte(out), &recRes); err != nil || recRes.NewRecoveryKey == "" || recRes.NewRecoveryKey == initRes.RecoveryKey {
		t.Fatalf("AC-2.9 expected rotated key, got: %s", out)
	}

	// AC-2.3: login, whoami, logout.
	if out, code := run("login", "--user", "usr_admin"); code != 0 {
		t.Fatalf("AC-2.3 login failed (code %d):\n%s", code, out)
	}
	if out, code := run("whoami"); code != 0 || !strings.Contains(out, "usr_admin") {
		t.Fatalf("AC-2.3 whoami failed (code %d):\n%s", code, out)
	}
	if out, code := run("logout"); code != 0 {
		t.Fatalf("AC-2.3 logout failed (code %d):\n%s", code, out)
	}
	if out, code := run("whoami"); code != 4 {
		t.Fatalf("AC-2.3 whoami after logout want exit 4, got %d:\n%s", code, out)
	}
	// Log back in as admin.
	if out, code := run("login", "--user", "usr_admin"); code != 0 {
		t.Fatalf("re-login failed (code %d):\n%s", code, out)
	}

	// AC-2.4: users add + grant scoped to api-service; AC-2.8 viewer denied register (exit 4).
	if out, code := run("users", "add", "usr_dev", "--role", "viewer"); code != 0 {
		t.Fatalf("AC-2.4 users add failed (code %d):\n%s", code, out)
	}
	if out, code := run("users", "grant", "usr_dev", "--role", "approver", "--bay", "api-service"); code != 0 {
		t.Fatalf("AC-2.4 users grant failed (code %d):\n%s", code, out)
	}
	if out, code := run("login", "--user", "usr_dev"); code != 0 {
		t.Fatalf("login usr_dev failed: %s", out)
	}
	if out, code := run("register", filepath.Join(root, "examples", "core-only", "api-service", "faktri.yml")); code != 4 {
		t.Fatalf("AC-2.8 viewer register want exit 4, got %d:\n%s", code, out)
	}
	if out, code := run("login", "--user", "usr_admin"); code != 0 {
		t.Fatalf("login usr_admin failed: %s", out)
	}

	// AC-2.5: Register api-service -> pending_admin_approval -> policy approve -> active.
	out, code = run("register", filepath.Join(root, "examples", "core-only", "api-service", "faktri.yml"))
	if code != 0 || !strings.Contains(out, "pending_admin_approval") {
		t.Fatalf("AC-2.5 expected pending_admin_approval for api-service (code %d):\n%s", code, out)
	}
	out, code = run("policy", "approve", "api-service")
	if code != 0 || !strings.Contains(out, "status=active") {
		t.Fatalf("AC-2.5 policy approve failed (code %d):\n%s", code, out)
	}

	// AC-2.6 & AC-2.13: git repo bay -> trust pin -> edit trusted_branch -> trust --diff shows drifted.
	gitRepo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = gitRepo
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=CI", "GIT_AUTHOR_EMAIL=ci@example.com", "GIT_COMMITTER_NAME=CI", "GIT_COMMITTER_EMAIL=ci@example.com")
		if o, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, o)
		}
	}
	runGit("init", "-b", "main")
	mFile := filepath.Join(gitRepo, "faktri.yml")
	m1 := `apiVersion: faktri/v1
bay:
  id: demo-git
  name: Demo Git
  repo:
    url: https://github.com/acme/demo-git
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
harnesses:
  ci-shell:
    type: shell
    command: /bin/sh
flow:
  - id: build
    role: build
    harness: ci-shell
    command: echo one
  - id: verify
    role: verify
    harness: ci-shell
    needs:
      - build
    command: echo ok
`
	_ = os.WriteFile(mFile, []byte(m1), 0o644)
	runGit("add", "faktri.yml")
	runGit("commit", "-m", "init")

	if out, code := run("register", mFile); code != 0 || !strings.Contains(out, "status=active") {
		t.Fatalf("AC-2.5 Safe Defaults bay should be active immediately (code %d):\n%s", code, out)
	}
	if out, code := run("trust", "demo-git"); code != 0 || !strings.Contains(out, "Trusted demo-git") {
		t.Fatalf("AC-2.6 trust pin failed (code %d):\n%s", code, out)
	}
	m2 := strings.ReplaceAll(m1, "echo one", "echo two")
	_ = os.WriteFile(mFile, []byte(m2), 0o644)
	runGit("add", "faktri.yml")
	runGit("commit", "-m", "edit")
	if out, code := run("trust", "demo-git", "--diff"); code != 0 || !strings.Contains(out, "drifted") || !strings.Contains(out, "echo two") {
		t.Fatalf("AC-2.6/AC-2.13 trust --diff expected drifted + echo two (code %d):\n%s", code, out)
	}

	// AC-2.7: audit list + audit verify (exit 0).
	if out, code := run("audit", "list"); code != 0 || !strings.Contains(out, "admin_break_glass_recovery") {
		t.Fatalf("AC-2.7 audit list failed (code %d):\n%s", code, out)
	}
	if out, code := run("audit", "verify"); code != 0 || !strings.Contains(out, "AUDIT OK") {
		t.Fatalf("AC-2.7 audit verify failed (code %d):\n%s", code, out)
	}

	// AC-2.14: Tampering with audit_events makes audit verify fail naming broken seq.
	db, err := sql.Open("sqlite", filepath.Join(home, "faktri.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	_, _ = db.Exec(`DROP TRIGGER IF EXISTS audit_events_no_update`)
	_, _ = db.Exec(`UPDATE audit_events SET action = 'forged' WHERE seq = 1`)
	_ = db.Close()

	if out, code := run("audit", "verify"); code == 0 || !strings.Contains(out, "seq 1") {
		t.Fatalf("AC-2.14 tampered audit verify should fail naming seq 1, got code=%d:\n%s", code, out)
	}
}
