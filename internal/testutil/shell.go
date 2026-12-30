// Package testutil provides cross-platform shell command helpers (PowerShell on Windows, /bin/sh on Unix)
// so unit and acceptance tests run natively on Windows without Git Bash (K4).
package testutil

import (
	"fmt"
	"runtime"
	"strings"
)

// ShellHarnessYAML returns a shell harness block using the OS default shell (PowerShell on Windows, /bin/sh on Unix).
func ShellHarnessYAML() string {
	return "  ci-shell:\n    type: shell\n"
}

// CmdNoop returns a command that succeeds with no side effects.
func CmdNoop(msg string) string {
	if runtime.GOOS == "windows" {
		if msg == "" {
			return "exit 0"
		}
		return fmt.Sprintf("Write-Output '%s'", escapePS(msg))
	}
	if msg == "" {
		return "true"
	}
	return fmt.Sprintf("echo '%s'", escapeSH(msg))
}

// CmdWriteFile writes content (plus trailing newline) to file.
func CmdWriteFile(file, content string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("Set-Content -Path '%s' -Value '%s'", escapePS(file), escapePS(content))
	}
	return fmt.Sprintf("printf '%%s\\n' '%s' > '%s'", escapeSH(content), escapeSH(file))
}

// CmdAppendFile appends content to file.
func CmdAppendFile(file, content string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("Add-Content -Path '%s' -Value '%s'", escapePS(file), escapePS(content))
	}
	return fmt.Sprintf("printf '%%s\\n' '%s' >> '%s'", escapeSH(content), escapeSH(file))
}

// CmdCheckFileExists exits 0 iff file exists.
func CmdCheckFileExists(file string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("if (Test-Path -Path '%s') { exit 0 } else { exit 1 }", escapePS(file))
	}
	return fmt.Sprintf("test -f '%s'", escapeSH(file))
}

// CmdCheckFileContains exits 0 iff file contains substr.
func CmdCheckFileContains(file, substr string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("if (Select-String -Path '%s' -SimpleMatch -Pattern '%s' -Quiet) { exit 0 } else { exit 1 }", escapePS(file), escapePS(substr))
	}
	return fmt.Sprintf("grep -qF '%s' '%s'", escapeSH(substr), escapeSH(file))
}

// CmdRepairBuild writes goodVal when feedbackRel exists, otherwise badVal.
func CmdRepairBuild(feedbackRel, outFile, badVal, goodVal string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("if (Test-Path -Path '%s') { Set-Content -Path '%s' -Value '%s' } else { Set-Content -Path '%s' -Value '%s' }",
			escapePS(feedbackRel), escapePS(outFile), escapePS(goodVal), escapePS(outFile), escapePS(badVal))
	}
	return fmt.Sprintf("if [ -f '%s' ]; then printf '%%s\\n' '%s' > '%s'; else printf '%%s\\n' '%s' > '%s'; fi",
		escapeSH(feedbackRel), escapeSH(goodVal), escapeSH(outFile), escapeSH(badVal), escapeSH(outFile))
}

// CmdWriteOutputsJSON ensures relDir exists and writes jsonContent to relFile.
func CmdWriteOutputsJSON(relDir, relFile, jsonContent string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("New-Item -ItemType Directory -Force -Path '%s' | Out-Null; Set-Content -Path '%s' -Value '%s'",
			escapePS(relDir), escapePS(relFile), escapePS(jsonContent))
	}
	return fmt.Sprintf("mkdir -p '%s' && printf '%%s\\n' '%s' > '%s'",
		escapeSH(relDir), escapeSH(jsonContent), escapeSH(relFile))
}

// CmdCheckInputsAndBrief verifies inputs.json exists and prints BRIEF_OK if migration-brief.json exists.
func CmdCheckInputsAndBrief() string {
	if runtime.GOOS == "windows" {
		return "if (-not (Test-Path -Path '.faktri/run-context/inputs.json')) { exit 1 }; if (Test-Path -Path '.faktri/run-context/migration-brief.json') { Write-Output 'BRIEF_OK' }"
	}
	return "test -f .faktri/run-context/inputs.json && if [ -f .faktri/run-context/migration-brief.json ]; then echo BRIEF_OK; fi"
}

// CmdSleep sleeps for secs seconds.
func CmdSleep(secs int) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("Start-Sleep -Seconds %d", secs)
	}
	return fmt.Sprintf("sleep %d", secs)
}

// CmdTrue exits 0.
func CmdTrue() string {
	if runtime.GOOS == "windows" {
		return "exit 0"
	}
	return "true"
}

// CmdFalse exits 1.
func CmdFalse() string {
	if runtime.GOOS == "windows" {
		return "exit 1"
	}
	return "false"
}

func escapePS(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

func escapeSH(s string) string {
	return strings.ReplaceAll(s, "'", "'\"'\"'")
}
