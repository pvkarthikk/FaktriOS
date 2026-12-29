// FaktriOS entrypoint: creates a Cordis root Context, mounts the active profile,
// executes cli.commands, and unwinds all reversible plugin effects on exit.
package main

import (
	"fmt"
	"os"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func main() {
	ctx, err := profiles.NewCIContext()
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
