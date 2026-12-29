// Package profiles defines FaktriOS's composable Cordis plugin profiles.
// Consumers are intentionally listed before providers to exercise declarative
// Inject activation rather than manual boot sequencing.
package profiles

import (
	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cmdcontracts "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-contracts"
	cmdgraph "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-graph"
	cmdimpact "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-impact"
	cmdinit "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-init"
	cmdplan "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-plan"
	cmdplugins "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-plugins"
	cmdvalidate "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-validate"
	cmdversion "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-version"
	cliroot "github.com/pvkarthikk/FaktriOS/plugins/cli/root"
	"github.com/pvkarthikk/FaktriOS/plugins/contract/openapi"
	contractreg "github.com/pvkarthikk/FaktriOS/plugins/contract/registry"
	"github.com/pvkarthikk/FaktriOS/plugins/core/schemas"
	graphcore "github.com/pvkarthikk/FaktriOS/plugins/graph/core"
	impactfmt "github.com/pvkarthikk/FaktriOS/plugins/impact/formatter"
	mloader "github.com/pvkarthikk/FaktriOS/plugins/manifest/loader"
	rulessecurity "github.com/pvkarthikk/FaktriOS/plugins/manifest/rules-security"
	rulestier "github.com/pvkarthikk/FaktriOS/plugins/manifest/rules-tier"
	mscaffold "github.com/pvkarthikk/FaktriOS/plugins/manifest/scaffold"
	mvalidator "github.com/pvkarthikk/FaktriOS/plugins/manifest/validator"
)

// DefaultLoader returns a Loader populated with FaktriOS's built-in profiles.
func DefaultLoader() *cordis.Loader {
	l := cordis.NewLoader()
	l.Register(cordis.Profile{
		Name: "ci",
		Entries: []cordis.ProfileEntry{
			// CLI consumers listed first — Cordis holds them pending until their Inject keys mount.
			{Plugin: cmdimpact.Plugin},
			{Plugin: cmdplan.Plugin},
			{Plugin: cmdcontracts.Plugin},
			{Plugin: cmdgraph.Plugin},
			{Plugin: cmdvalidate.Plugin},
			{Plugin: cmdinit.Plugin},
			{Plugin: cmdplugins.Plugin},
			{Plugin: cmdversion.Plugin},
			{Plugin: cliroot.Plugin},

			// Validation & contract plugins.
			{Plugin: openapi.Plugin},
			{Plugin: contractreg.Plugin},
			{Plugin: impactfmt.Plugin},
			{Plugin: graphcore.Plugin},

			// Manifest validator waterfall: Sealed security rules + tier rules + core schema.
			{Plugin: mvalidator.Plugin},
			{Plugin: rulestier.Plugin},
			{Plugin: rulessecurity.Plugin},
			{Plugin: mscaffold.Plugin},
			{Plugin: mloader.Plugin},
			{Plugin: schemas.Plugin},
		},
	})
	return l
}

// MountProfile mounts a named built-in profile onto ctx.
func MountProfile(ctx *cordis.Context, name string, overrides ...cordis.ProfileOverride) error {
	return DefaultLoader().MountProfile(ctx, name, overrides...)
}

// NewCIContext creates a root Context with the "ci" profile mounted and verified ready.
func NewCIContext(overrides ...cordis.ProfileOverride) (*cordis.Context, error) {
	ctx := cordis.New()
	if err := MountProfile(ctx, "ci", overrides...); err != nil {
		ctx.Dispose()
		return nil, err
	}
	return ctx, nil
}
