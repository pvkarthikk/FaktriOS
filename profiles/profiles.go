// Package profiles defines FaktriOS's composable Cordis plugin profiles.
// Consumers are intentionally listed before providers to exercise declarative
// Inject activation rather than manual boot sequencing.
package profiles

import (
	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	apihttp "github.com/pvkarthikk/FaktriOS/plugins/api/http"
	approvalcombined "github.com/pvkarthikk/FaktriOS/plugins/approval/combined"
	auditchain "github.com/pvkarthikk/FaktriOS/plugins/audit/chain"
	authrbac "github.com/pvkarthikk/FaktriOS/plugins/auth/rbac"
	channelcore "github.com/pvkarthikk/FaktriOS/plugins/channel/core"
	cmdadmin "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-admin"
	cmdapprove "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-approve"
	cmdaudit "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-audit"
	cmdauth "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-auth"
	cmdbadge "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-badge"
	cmdbaycreate "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-bay-create"
	cmdchat "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-chat"
	cmdcontracts "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-contracts"
	cmddaemon "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-daemon"
	cmddiscover "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-discover"
	cmdgraph "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-graph"
	cmdimpact "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-impact"
	cmdinit "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-init"
	cmdlogs "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-logs"
	cmdmetrics "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-metrics"
	cmdpause "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-pause"
	cmdplan "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-plan"
	cmdplugins "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-plugins"
	cmdpolicy "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-policy"
	cmdpreflight "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-preflight"
	cmdqueue "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-queue"
	cmdregister "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-register"
	cmdreplay "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-replay"
	cmdrun "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-run"
	cmdsimulate "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-simulate"
	cmdstatus "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-status"
	cmdtrace "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-trace"
	cmdtrust "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-trust"
	cmdusers "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-users"
	cmdvalidate "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-validate"
	cmdversion "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-version"
	cliroot "github.com/pvkarthikk/FaktriOS/plugins/cli/root"
	cgraphql "github.com/pvkarthikk/FaktriOS/plugins/contract/graphql"
	"github.com/pvkarthikk/FaktriOS/plugins/contract/openapi"
	cprotobuf "github.com/pvkarthikk/FaktriOS/plugins/contract/protobuf"
	contractreg "github.com/pvkarthikk/FaktriOS/plugins/contract/registry"
	ctstypes "github.com/pvkarthikk/FaktriOS/plugins/contract/tstypes"
	"github.com/pvkarthikk/FaktriOS/plugins/core/schemas"
	daemoncore "github.com/pvkarthikk/FaktriOS/plugins/daemon/core"
	discoverparsers "github.com/pvkarthikk/FaktriOS/plugins/discover/parsers"
	engineartifacts "github.com/pvkarthikk/FaktriOS/plugins/engine/artifacts"
	enginequeue "github.com/pvkarthikk/FaktriOS/plugins/engine/queue"
	enginerepair "github.com/pvkarthikk/FaktriOS/plugins/engine/repair"
	enginerunner "github.com/pvkarthikk/FaktriOS/plugins/engine/runner"
	graphcore "github.com/pvkarthikk/FaktriOS/plugins/graph/core"
	handofflocal "github.com/pvkarthikk/FaktriOS/plugins/handoff/local"
	harnessacp "github.com/pvkarthikk/FaktriOS/plugins/harness/acp"
	harnessclaudecode "github.com/pvkarthikk/FaktriOS/plugins/harness/claudecode"
	harnesscodex "github.com/pvkarthikk/FaktriOS/plugins/harness/codex"
	harnessdocker "github.com/pvkarthikk/FaktriOS/plugins/harness/docker"
	harnessgitland "github.com/pvkarthikk/FaktriOS/plugins/harness/gitland"
	harnesshumangate "github.com/pvkarthikk/FaktriOS/plugins/harness/humangate"
	harnessreg "github.com/pvkarthikk/FaktriOS/plugins/harness/registry"
	harnessshell "github.com/pvkarthikk/FaktriOS/plugins/harness/shell"
	impactfmt "github.com/pvkarthikk/FaktriOS/plugins/impact/formatter"
	interviewstarters "github.com/pvkarthikk/FaktriOS/plugins/interview/starters"
	keystoreos "github.com/pvkarthikk/FaktriOS/plugins/keystore/os"
	managerbay "github.com/pvkarthikk/FaktriOS/plugins/manager/bay"
	managerfactory "github.com/pvkarthikk/FaktriOS/plugins/manager/factory"
	managertaint "github.com/pvkarthikk/FaktriOS/plugins/manager/taint"
	mloader "github.com/pvkarthikk/FaktriOS/plugins/manifest/loader"
	rulessecurity "github.com/pvkarthikk/FaktriOS/plugins/manifest/rules-security"
	rulestier "github.com/pvkarthikk/FaktriOS/plugins/manifest/rules-tier"
	mscaffold "github.com/pvkarthikk/FaktriOS/plugins/manifest/scaffold"
	mvalidator "github.com/pvkarthikk/FaktriOS/plugins/manifest/validator"
	metricssqlite "github.com/pvkarthikk/FaktriOS/plugins/metrics/sqlite"
	pausescopes "github.com/pvkarthikk/FaktriOS/plugins/pause/scopes"
	policyceilings "github.com/pvkarthikk/FaktriOS/plugins/policy/ceilings"
	preflightlocal "github.com/pvkarthikk/FaktriOS/plugins/preflight/local"
	receiptrollup "github.com/pvkarthikk/FaktriOS/plugins/receipt/rollup"
	redactdefault "github.com/pvkarthikk/FaktriOS/plugins/redact/default"
	sandboxcontainer "github.com/pvkarthikk/FaktriOS/plugins/sandbox/container"
	storesqlite "github.com/pvkarthikk/FaktriOS/plugins/store/sqlite"
	tracelocal "github.com/pvkarthikk/FaktriOS/plugins/trace/local"
	trackergithub "github.com/pvkarthikk/FaktriOS/plugins/tracker/github"
	trustgit "github.com/pvkarthikk/FaktriOS/plugins/trust/git"
	watcherreg "github.com/pvkarthikk/FaktriOS/plugins/watcher/registry"
	worktreegit "github.com/pvkarthikk/FaktriOS/plugins/worktree/git"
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

	// Phase 2–5: Complete v1-core GA product (local-daemon).
	l.Register(cordis.Profile{
		Name:    "local-daemon",
		Extends: []string{"ci"},
		Entries: []cordis.ProfileEntry{
			// Phase 5 CLI consumers
			{Plugin: cmddiscover.Plugin},
			{Plugin: cmdbaycreate.Plugin},
			{Plugin: cmdchat.Plugin},

			// Phase 4 CLI consumers
			{Plugin: cmdbadge.Plugin},
			{Plugin: cmdtrace.Plugin},
			{Plugin: cmdmetrics.Plugin},
			{Plugin: cmdreplay.Plugin},
			{Plugin: cmdpause.Plugin},
			{Plugin: cmdsimulate.Plugin},
			{Plugin: cmdpreflight.Plugin},

			// Phase 3 CLI consumers
			{Plugin: cmdapprove.Plugin},
			{Plugin: cmdlogs.Plugin},
			{Plugin: cmdstatus.Plugin},
			{Plugin: cmdqueue.Plugin},
			{Plugin: cmdrun.Plugin},

			// Phase 2 CLI consumers
			{Plugin: cmdaudit.Plugin},
			{Plugin: cmdpolicy.Plugin},
			{Plugin: cmdtrust.Plugin},
			{Plugin: cmdregister.Plugin},
			{Plugin: cmdusers.Plugin},
			{Plugin: cmdauth.Plugin},
			{Plugin: cmdadmin.Plugin},
			{Plugin: cmddaemon.Plugin},

			// Phase 5 managers, Sealed taint lock, guided interview, ACP harness, GitHub tracker, discover
			{Plugin: discoverparsers.Plugin},
			{Plugin: trackergithub.Plugin},
			{Plugin: harnessacp.Plugin},
			{Plugin: interviewstarters.Plugin},
			{Plugin: managerbay.Plugin},
			{Plugin: managerfactory.Plugin},
			{Plugin: managertaint.Plugin},

			// Phase 4 adapters, handoffs, receipts, preflight, watchers, pause, metrics, trace, channels
			{Plugin: ctstypes.Plugin},
			{Plugin: cgraphql.Plugin},
			{Plugin: cprotobuf.Plugin},
			{Plugin: channelcore.Plugin},
			{Plugin: watcherreg.GitHubPlugin},
			{Plugin: watcherreg.RegistryPlugin},
			{Plugin: watcherreg.Plugin},
			{Plugin: tracelocal.Plugin},
			{Plugin: metricssqlite.Plugin},
			{Plugin: preflightlocal.Plugin},
			{Plugin: receiptrollup.Plugin},
			{Plugin: handofflocal.Plugin},
			{Plugin: pausescopes.Plugin},

			// Phase 3 execution engine, harnesses, sandbox, worktree, Sealed combined approval
			{Plugin: enginequeue.Plugin},
			{Plugin: enginerunner.Plugin},
			{Plugin: engineartifacts.Plugin},
			{Plugin: enginerepair.Plugin},
			{Plugin: harnessclaudecode.Plugin},
			{Plugin: harnesscodex.Plugin},
			{Plugin: harnesshumangate.Plugin},
			{Plugin: harnessgitland.Plugin},
			{Plugin: harnessdocker.Plugin},
			{Plugin: harnessshell.Plugin},
			{Plugin: harnessreg.Plugin},
			{Plugin: approvalcombined.Plugin},
			{Plugin: sandboxcontainer.Plugin},
			{Plugin: worktreegit.Plugin},

			// Phase 2 daemon, IPC, domain services, and Sealed security interceptors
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
