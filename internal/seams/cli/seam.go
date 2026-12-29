// Package cli defines the cli.commands capability seam (service definition).
package cli

import (
	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/spf13/cobra"
)

// ServiceKey names the CLI command registry inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "cli.commands"

// GlobalFlags carries root persistent flags shared across CLI command plugins.
type GlobalFlags struct {
	Home    string
	Profile string
	JSONOut bool
	Verbose bool
	NoColor bool
}

// Registry is implemented by plugins/cli/root and consumed by plugins/cli/cmd-*.
type Registry interface {
	Root() *cobra.Command
	Flags() *GlobalFlags
	RegisterCommand(cmd *cobra.Command) cordis.Disposer
	Execute() error
}
