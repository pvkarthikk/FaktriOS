// Package profiles defines FaktriOS's composable Cordis plugin profiles.
// Consumers are intentionally listed before providers to exercise declarative
// Inject activation rather than manual boot sequencing.
package profiles

import (
	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	apihttp "github.com/pvkarthikk/FaktriOS/plugins/api/http"
	auditchain "github.com/pvkarthikk/FaktriOS/plugins/audit/chain"
	authrbac "github.com/pvkarthikk/FaktriOS/plugins/auth/rbac"
	cmdadmin "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-admin"
	cmdaudit "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-audit"
	cmdauth "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-auth"
	cmdcontracts "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-contracts"
	cmddaemon "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-daemon"
	cmdgraph "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-graph"
	cmdimpact "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-impact"
	cmdinit "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-init"
	cmdplan "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-plan"
	cmdplugins "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-plugins"
	cmdpolicy "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-policy"
	cmdregister "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-register"
	cmdtrust "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-trust"
	cmdusers "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-users"
	cmdvalidate "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-validate"
	cmdversion "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-version"
	cliroot "github.com/pvkarthikk/FaktriOS/plugins/cli/root"
	"github.com/pvkarthikk/FaktriOS/plugins/contract/openapi"
	contractreg "github.com/pvkarthikk/FaktriOS/plugins/contract/registry"
	"github.com/pvkarthikk/FaktriOS/plugins/core/schemas"
	daemoncore "github.com/pvkarthikk/FaktriOS/plugins/daemon/core"
	graphcore "github.com/pvkarthikk/FaktriOS/plugins/graph/core"
	impactfmt "github.com/pvkarthikk/FaktriOS/plugins/impact/formatter"
	keystoreos "github.com/pvkarthikk/FaktriOS/plugins/keystore/os"
	mloader "github.com/pvkarthikk/FaktriOS/plugins/manifest/loader"
	rulessecurity "github.com/pvkarthikk/FaktriOS/plugins/manifest/rules-security"
	rulestier "github.com/pvkarthikk/FaktriOS/plugins/manifest/rules-tier"
	mscaffold "github.com/pvkarthikk/FaktriOS/plugins/manifest/scaffold"
	mvalidator "github.com/pvkarthikk/FaktriOS/plugins/manifest/validator"
	policyceilings "github.com/pvkarthikk/FaktriOS/plugins/policy/ceilings"
	redactdefault "github.com/pvkarthikk/FaktriOS/plugins/redact/default"
	storesqlite "github.com/pvkarthikk/FaktriOS/plugins/store/sqlite"
	trustgit "github.com/pvkarthikk/FaktriOS/plugins/trust/git"
)

// DefaultProfileName is the active default profile mounted by the CLI binary.
const DefaultProfileName = "local-daemon"

// DefaultLoader returns a Loader populated with FaktriOS's built-in profiles.
func DefaultLoader() *cordis.Loader {
	l := cordis.NewLoader()

	// Phase 1: stateless offline CI profile (19 plugins).
	l.Register(cordis.Profile{
		Name: "ci",
		Entries: []cordis.ProfileEntry{
			{Plugin: cmdimpact.Plugin},
			{Plugin: cmdplan.Plugin},
			{Plugin: cmdcontracts.Plugin},
			{Plugin: cmdgraph.Plugin},
			{Plugin: cmdvalidate.Plugin},
			{Plugin: cmdinit.Plugin},
			{Plugin: cmdplugins.Plugin},
			{Plugin: cmdversion.Plugin},
			{Plugin: cliroot.Plugin},
			{Plugin: openapi.Plugin},
			{Plugin: contractreg.Plugin},
			{Plugin: impactfmt.Plugin},
			{Plugin: graphcore.Plugin},
			{Plugin: mvalidator.Plugin},
			{Plugin: rulestier.Plugin},
			{Plugin: rulessecurity.Plugin},
			{Plugin: mscaffold.Plugin},
			{Plugin: mloader.Plugin},
			{Plugin: schemas.Plugin},
		},
	})

	// Phase 2+: local persistent daemon, SQLite store, auth/RBAC, policy, trust, and audit.
	l.Register(cordis.Profile{
		Name:    "local-daemon",
		Extends: []string{"ci"},
		Entries: []cordis.ProfileEntry{
			// CLI consumers listed before domain providers.
			{Plugin: cmdaudit.Plugin},
			{Plugin: cmdpolicy.Plugin},
			{Plugin: cmdtrust.Plugin},
			{Plugin: cmdregister.Plugin},
			{Plugin: cmdusers.Plugin},
			{Plugin: cmdauth.Plugin},
			{Plugin: cmdadmin.Plugin},
			{Plugin: cmddaemon.Plugin},

			// Daemon, IPC, domain services, and Sealed security interceptors.
			{Plugin: daemoncore.Plugin},
			{Plugin: apihttp.Plugin},
			{Plugin: trustgit.Plugin},
			{Plugin: policyceilings.Plugin},
			{Plugin: authrbac.Plugin},
			{Plugin: auditchain.Plugin},
			{Plugin: keystoreos.Plugin},
			{Plugin: redactdefault.Plugin},
			{Plugin: storesqlite.Plugin},
		},
	})

	return l
}

// MountProfile mounts a named built-in profile onto ctx.
func MountProfile(ctx *cordis.Context, name string, overrides ...cordis.ProfileOverride) error {
	return DefaultLoader().MountProfile(ctx, name, overrides...)
}

// NewContext creates a root Context with the requested profile mounted and verified ready.
func NewContext(profile string, overrides ...cordis.ProfileOverride) (*cordis.Context, error) {
	if profile == "" {
		profile = DefaultProfileName
	}
	ctx := cordis.New()
	if err := MountProfile(ctx, profile, overrides...); err != nil {
		ctx.Dispose()
		return nil, err
	}
	return ctx, nil
}

// NewCIContext creates a root Context with the "ci" profile mounted and verified ready.
func NewCIContext(overrides ...cordis.ProfileOverride) (*cordis.Context, error) {
	return NewContext("ci", overrides...)
}
