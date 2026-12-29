//go:build acceptance

package acceptance

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPhase06_Doctor_BackupRestore_Purge_MCP_CrossPlatform(t *testing.T) {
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

	if out, code := run("admin", "init", "--user", "usr_admin", "--profile", "solo"); code != 0 {
		t.Fatalf("admin init (%d): %s", code, out)
	}
	if out, code := run("login", "--user", "usr_admin"); code != 0 {
		t.Fatalf("login (%d): %s", code, out)
	}

	// AC-6.5 & AC-6.13 & AC-6.14: doctor --fix runs parallel checks across plugins (incl. platform/os) and cleans orphans!
	orphan := filepath.Join(home, "worktrees", "orphan-bay", "line-1-old")
	_ = os.MkdirAll(orphan, 0o700)
	if out, code := run("doctor", "--fix"); code != 0 || !strings.Contains(out, "platform/os") || !strings.Contains(out, "cleaned 1 orphaned") {
		t.Fatalf("AC-6.5/6.14 doctor --fix failed (%d):\n%s", code, out)
	}

	// AC-6.6 & AC-6.13: AES-256-GCM backup create -> dry-run -> restore with epoch bump 1->2!
	arc := filepath.Join(t.TempDir(), "state.enc")
	if out, code := run("backup", "create", "-o", arc, "--passphrase", "test-pass-123"); code != 0 || !strings.Contains(out, "epoch=1") {
		t.Fatalf("AC-6.6 backup create failed (%d): %s", code, out)
	}
	if out, code := run("backup", "restore", arc, "--passphrase", "wrong-pass", "--confirm-state-rollback"); code != 4 {
		t.Fatalf("AC-6.11 wrong passphrase want exit 4, got %d: %s", code, out)
	}
	if out, code := run("backup", "restore", arc, "--passphrase", "test-pass-123", "--dry-run"); code != 0 || !strings.Contains(out, "epoch=1->2") {
		t.Fatalf("AC-6.6 backup dry-run failed (%d): %s", code, out)
	}
	if out, code := run("backup", "restore", arc, "--passphrase", "test-pass-123", "--confirm-state-rollback"); code != 0 || !strings.Contains(out, "applied=true") {
		t.Fatalf("AC-6.6 backup restore failed (%d): %s", code, out)
	}

	// AC-6.5 (S12): data purge
	if out, code := run("data", "purge", "--scope", "logs"); code != 0 || !strings.Contains(out, "vacuumed=true") {
		t.Fatalf("AC-6.5 data purge failed (%d): %s", code, out)
	}

	// AC-6.10: mcp tools capped at operator, no approve tools
	if out, code := run("mcp", "tools"); code != 0 || !strings.Contains(out, `"max_role": "operator"`) || strings.Contains(out, `"name": "approve`) {
		t.Fatalf("AC-6.10 mcp tools failed (%d):\n%s", code, out)
	}
}
