// Package profiles defines FaktriOS's composable Cordis plugin profiles.
// Consumers are intentionally listed before providers to exercise declarative
// Inject activation rather than manual boot sequencing.
package profiles

import (
	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	apihttp "github.com/pvkarthikk/FaktriOS/plugins/api/http"
	approvalcombined "github.com/pvkarthikk/FaktriOS/plugins/approval/combined"
	attestcloudevents "github.com/pvkarthikk/FaktriOS/plugins/attest/cloudevents"
	attestintoto "github.com/pvkarthikk/FaktriOS/plugins/attest/intoto"
	auditanchor "github.com/pvkarthikk/FaktriOS/plugins/audit/anchor"
	auditchain "github.com/pvkarthikk/FaktriOS/plugins/audit/chain"
	authrbac "github.com/pvkarthikk/FaktriOS/plugins/auth/rbac"
	backupaesgcm "github.com/pvkarthikk/FaktriOS/plugins/backup/aesgcm"
	channelcore "github.com/pvkarthikk/FaktriOS/plugins/channel/core"
	channelextra "github.com/pvkarthikk/FaktriOS/plugins/channel/extra"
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
	cmdfederation "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-federation"
	cmdgraph "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-graph"
	cmdimpact "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-impact"
	cmdinit "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-init"
	cmdlogs "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-logs"
	cmdmetrics "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-metrics"
	cmdops "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-ops"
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
	doctorcore "github.com/pvkarthikk/FaktriOS/plugins/doctor/core"
	engineartifacts "github.com/pvkarthikk/FaktriOS/plugins/engine/artifacts"
	enginequeue "github.com/pvkarthikk/FaktriOS/plugins/engine/queue"
	enginerepair "github.com/pvkarthikk/FaktriOS/plugins/engine/repair"
	enginerunner "github.com/pvkarthikk/FaktriOS/plugins/engine/runner"
	envpromote "github.com/pvkarthikk/FaktriOS/plugins/env/promote"
	fedtransport "github.com/pvkarthikk/FaktriOS/plugins/federation/transport"
	graphcore "github.com/pvkarthikk/FaktriOS/plugins/graph/core"
	handofflocal "github.com/pvkarthikk/FaktriOS/plugins/handoff/local"
	harnessacp "github.com/pvkarthikk/FaktriOS/plugins/harness/acp"
	harnessclaudecode "github.com/pvkarthikk/FaktriOS/plugins/harness/claudecode"
	harnesscodex "github.com/pvkarthikk/FaktriOS/plugins/harness/codex"
	harnesscopilot "github.com/pvkarthikk/FaktriOS/plugins/harness/copilot"
	harnessdocker "github.com/pvkarthikk/FaktriOS/plugins/harness/docker"
	harnessextra "github.com/pvkarthikk/FaktriOS/plugins/harness/extra"
	harnessgitland "github.com/pvkarthikk/FaktriOS/plugins/harness/gitland"
	harnesshumangate "github.com/pvkarthikk/FaktriOS/plugins/harness/humangate"
	harnessreg "github.com/pvkarthikk/FaktriOS/plugins/harness/registry"
	harnessshell "github.com/pvkarthikk/FaktriOS/plugins/harness/shell"
	impactfmt "github.com/pvkarthikk/FaktriOS/plugins/impact/formatter"
	interviewstarters "github.com/pvkarthikk/FaktriOS/plugins/interview/starters"
	keysed25519 "github.com/pvkarthikk/FaktriOS/plugins/keys/ed25519"
	keystoreos "github.com/pvkarthikk/FaktriOS/plugins/keystore/os"
	managerbay "github.com/pvkarthikk/FaktriOS/plugins/manager/bay"
	managerfactory "github.com/pvkarthikk/FaktriOS/plugins/manager/factory"
	managertaint "github.com/pvkarthikk/FaktriOS/plugins/manager/taint"
	mloader "github.com/pvkarthikk/FaktriOS/plugins/manifest/loader"
	rulessecurity "github.com/pvkarthikk/FaktriOS/plugins/manifest/rules-security"
	rulestier "github.com/pvkarthikk/FaktriOS/plugins/manifest/rules-tier"
	mscaffold "github.com/pvkarthikk/FaktriOS/plugins/manifest/scaffold"
	mvalidator "github.com/pvkarthikk/FaktriOS/plugins/manifest/validator"
	mcpserver "github.com/pvkarthikk/FaktriOS/plugins/mcp/server"
	metricssqlite "github.com/pvkarthikk/FaktriOS/plugins/metrics/sqlite"
	monoreposcanner "github.com/pvkarthikk/FaktriOS/plugins/monorepo/scanner"
	pausescopes "github.com/pvkarthikk/FaktriOS/plugins/pause/scopes"
	platformos "github.com/pvkarthikk/FaktriOS/plugins/platform/os"
	policyceilings "github.com/pvkarthikk/FaktriOS/plugins/policy/ceilings"
	preflightlocal "github.com/pvkarthikk/FaktriOS/plugins/preflight/local"
	ratelimitguard "github.com/pvkarthikk/FaktriOS/plugins/ratelimit/guard"
	receiptrollup "github.com/pvkarthikk/FaktriOS/plugins/receipt/rollup"
	redactdefault "github.com/pvkarthikk/FaktriOS/plugins/redact/default"
	reminderdigest "github.com/pvkarthikk/FaktriOS/plugins/reminder/digest"
	rolloutstaged "github.com/pvkarthikk/FaktriOS/plugins/rollout/staged"
	sandboxcontainer "github.com/pvkarthikk/FaktriOS/plugins/sandbox/container"
	storesqlite "github.com/pvkarthikk/FaktriOS/plugins/store/sqlite"
	telemetryotlp "github.com/pvkarthikk/FaktriOS/plugins/telemetry/otlp"
	tracelocal "github.com/pvkarthikk/FaktriOS/plugins/trace/local"
	trackerextra "github.com/pvkarthikk/FaktriOS/plugins/tracker/extra"
	trackergithub "github.com/pvkarthikk/FaktriOS/plugins/tracker/github"
	trustgit "github.com/pvkarthikk/FaktriOS/plugins/trust/git"
	changesetlinked "github.com/pvkarthikk/FaktriOS/plugins/changeset/linked"
	cmdfull "github.com/pvkarthikk/FaktriOS/plugins/cli/cmd-full"
	evolveengine "github.com/pvkarthikk/FaktriOS/plugins/evolve/engine"
	memorystore "github.com/pvkarthikk/FaktriOS/plugins/memory/store"
	schedulercron "github.com/pvkarthikk/FaktriOS/plugins/scheduler/cron"
	templatecatalog "github.com/pvkarthikk/FaktriOS/plugins/template/catalog"
	watcherreg "github.com/pvkarthikk/FaktriOS/plugins/watcher/registry"
	webuispa "github.com/pvkarthikk/FaktriOS/plugins/webui/spa"
	withdrawcore "github.com/pvkarthikk/FaktriOS/plugins/withdraw/core"
	worktreegit "github.com/pvkarthikk/FaktriOS/plugins/worktree/git"
)

// DefaultProfileName is the active default profile mounted by the CLI binary.
const DefaultProfileName = "full"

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
			{Plugin: cprotobuf.Plugin},
			{Plugin: cgraphql.Plugin},
			{Plugin: ctstypes.Plugin},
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
			{Plugin: cmddiscover.Plugin},
			{Plugin: cmdbaycreate.Plugin},
			{Plugin: cmdchat.Plugin},
			{Plugin: cmdbadge.Plugin},
			{Plugin: cmdtrace.Plugin},
			{Plugin: cmdmetrics.Plugin},
			{Plugin: cmdreplay.Plugin},
			{Plugin: cmdpause.Plugin},
			{Plugin: cmdsimulate.Plugin},
			{Plugin: cmdpreflight.Plugin},
			{Plugin: cmdapprove.Plugin},
			{Plugin: cmdlogs.Plugin},
			{Plugin: cmdstatus.Plugin},
			{Plugin: cmdqueue.Plugin},
			{Plugin: cmdrun.Plugin},
			{Plugin: cmdaudit.Plugin},
			{Plugin: cmdpolicy.Plugin},
			{Plugin: cmdtrust.Plugin},
			{Plugin: cmdregister.Plugin},
			{Plugin: cmdusers.Plugin},
			{Plugin: cmdauth.Plugin},
			{Plugin: cmdadmin.Plugin},
			{Plugin: cmddaemon.Plugin},

			{Plugin: discoverparsers.Plugin},
			{Plugin: trackergithub.Plugin},
			{Plugin: harnessacp.Plugin},
			{Plugin: interviewstarters.Plugin},
			{Plugin: managerbay.Plugin},
			{Plugin: managerfactory.Plugin},
			{Plugin: managertaint.Plugin},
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
			{Plugin: enginequeue.Plugin},
			{Plugin: enginerunner.Plugin},
			{Plugin: engineartifacts.Plugin},
			{Plugin: enginerepair.Plugin},
			{Plugin: harnessclaudecode.Plugin},
			{Plugin: harnesscodex.Plugin},
			{Plugin: harnesscopilot.Plugin},
			{Plugin: harnesshumangate.Plugin},
			{Plugin: harnessgitland.Plugin},
			{Plugin: harnessdocker.Plugin},
			{Plugin: harnessshell.Plugin},
			{Plugin: harnessreg.Plugin},
			{Plugin: approvalcombined.Plugin},
			{Plugin: sandboxcontainer.Plugin},
			{Plugin: worktreegit.Plugin},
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

	// Phase 6–7: Production ops + Multi-Factory Federation, S6-S9/S19, Attestations, Audit Anchor (M3 Exit).
	l.Register(cordis.Profile{
		Name:    "federated",
		Extends: []string{"local-daemon"},
		Entries: []cordis.ProfileEntry{
			// Phase 7 CLI & federation/provenance plugins
			{Plugin: cmdfederation.Plugin},
			{Plugin: auditanchor.Plugin},
			{Plugin: attestcloudevents.Plugin},
			{Plugin: attestintoto.Plugin},
			{Plugin: fedtransport.Plugin},
			{Plugin: ratelimitguard.Plugin},
			{Plugin: keysed25519.Plugin},

			// Phase 6 ops plugins
			{Plugin: cmdops.Plugin},
			{Plugin: trackerextra.Plugin},
			{Plugin: channelextra.Plugin},
			{Plugin: harnessextra.Plugin},
			{Plugin: telemetryotlp.Plugin},
			{Plugin: mcpserver.Plugin},
			{Plugin: backupaesgcm.Plugin},
			{Plugin: doctorcore.Plugin},
			{Plugin: reminderdigest.Plugin},
			{Plugin: schedulercron.Plugin},
			{Plugin: monoreposcanner.Plugin},
			{Plugin: envpromote.Plugin},
			{Plugin: rolloutstaged.Plugin},
			{Plugin: withdrawcore.Plugin},
			{Plugin: platformos.Plugin},
		},
	})

	// Phase 8 (M4 Exit): Full Spec Parity — Embedded Web UI (S18), Change Sets (G6),
	// Composable Templates (F19), 3-Tier Memory & Governed Evolution (F20).
	l.Register(cordis.Profile{
		Name:    "full",
		Extends: []string{"federated"},
		Entries: []cordis.ProfileEntry{
			{Plugin: cmdfull.Plugin},
			{Plugin: webuispa.Plugin},
			{Plugin: evolveengine.Plugin},
			{Plugin: memorystore.Plugin},
			{Plugin: templatecatalog.Plugin},
			{Plugin: changesetlinked.Plugin},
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
