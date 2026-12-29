// FaktriOS entrypoint: creates a Cordis root Context, mounts the active profile
// (defaulting to profiles.DefaultProfileName or --profile / FAKTRI_PROFILE),
// executes cli.commands, and unwinds all reversible plugin effects on exit.
package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func selectProfile(args []string) string {
	for i := 1; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if a == "--profile" && i+1 < len(args) {
			return args[i+1]
		}
		if strings.HasPrefix(a, "--profile=") {
			return strings.TrimPrefix(a, "--profile=")
		}
	}
	if env := os.Getenv("FAKTRI_PROFILE"); env != "" {
		return env
	}
	return profiles.DefaultProfileName
}

func main() {
	// Skip selecting --profile if it is passed as a subcommand flag to `admin init --profile solo|team`.
	prof := profiles.DefaultProfileName
	if !isAdminInit(os.Args) {
		prof = selectProfile(os.Args)
	}
	ctx, err := profiles.NewContext(prof)
	if err != nil {
		fmt.Fprintf(os.Stderr, "boot failed: %v\n", err)
		os.Exit(exitcode.Runtime)
	}
	defer ctx.Dispose()

	reg, err := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	if err != nil {
		fmt.Fprintf(os.Stderr, "boot failed: %v\n", err)
		os.Exit(exitcode.Runtime)
	}

	if err := reg.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(exitcode.Code(err))
	}
}

func isAdminInit(args []string) bool {
	for i := 1; i+1 < len(args); i++ {
		if args[i] == "admin" && args[i+1] == "init" {
			return true
		}
	}
	return false
}
