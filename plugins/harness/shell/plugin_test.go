package harnessshell

import (
	"reflect"
	"strings"
	"testing"
)

func TestBuildShellArgv_WindowsAndUnixDefaults(t *testing.T) {
	// Windows defaults to PowerShell with -NoProfile -NonInteractive -Command
	win := BuildShellArgv("windows", "", "Write-Output ok")
	if len(win) != 5 || win[1] != "-NoProfile" || win[2] != "-NonInteractive" || win[3] != "-Command" || win[4] != "Write-Output ok" {
		t.Fatalf("unexpected Windows default argv: %#v", win)
	}
	if !strings.Contains(strings.ToLower(win[0]), "pwsh") && !strings.Contains(strings.ToLower(win[0]), "powershell") {
		t.Fatalf("expected pwsh/powershell default on Windows, got %q", win[0])
	}

	// Explicit pwsh / powershell / cmd / sh
	if got := BuildShellArgv("windows", "pwsh.exe", "exit 0"); !reflect.DeepEqual(got, []string{"pwsh.exe", "-NoProfile", "-NonInteractive", "-Command", "exit 0"}) {
		t.Fatalf("unexpected pwsh argv: %#v", got)
	}
	if got := BuildShellArgv("windows", "cmd.exe", "echo ok"); !reflect.DeepEqual(got, []string{"cmd.exe", "/C", "echo ok"}) {
		t.Fatalf("unexpected cmd argv: %#v", got)
	}

	// Unix defaults to /bin/sh -c
	if got := BuildShellArgv("linux", "", "echo ok"); !reflect.DeepEqual(got, []string{"/bin/sh", "-c", "echo ok"}) {
		t.Fatalf("unexpected linux default argv: %#v", got)
	}
}
