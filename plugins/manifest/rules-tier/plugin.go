// Package rulestier enforces --tier v1-core via the manifest/validate waterfall (Q5).
package rulestier

import (
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	m "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
)

// Plugin hooks manifest/validate to reject later-tier features when Tier == "v1-core".
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string             { return "manifest/rules-tier" }
func (plugin) Inject() []cordis.Dependency { return nil }

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	_, err := ctx.Waterfall(m.EventValidate, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		req := payload.(*m.ValidateRequest)
		if req.Options.Tier == "v1-core" {
			checkV1Core(req)
		}
		return next(req)
	})
	return err
}

func checkV1Core(req *m.ValidateRequest) {
	man := &req.Manifest.Manifest
	add := func(path, feature string) {
		req.Diagnostics = append(req.Diagnostics, m.Diagnostic{
			Rule:     "Q5",
			Path:     path,
			Message:  fmt.Sprintf("%s is a 'later'-tier feature and is disallowed with --tier v1-core", feature),
			Severity: "error",
		})
	}

	if len(man.Environments) > 0 {
		add("$.environments", "environments promotion (F12)")
	}
	if man.Bay.ChangeSet != nil {
		add("$.bay.change_set", "linked change sets (G6)")
	}
	if man.Bay.Rollout != nil {
		add("$.bay.rollout", "staged rollout (G7)")
	}
	if man.Bay.Attestations != nil {
		add("$.bay.attestations", "in-toto/SLSA attestations (G9)")
	}
	if man.Bay.Telemetry != nil {
		add("$.bay.telemetry", "OpenTelemetry export (G10)")
	}
	if man.Bay.Template != nil {
		add("$.bay.template", "composable template catalog (F19)")
	}
	if man.Bay.Repo != nil && man.Bay.Repo.Root != "" && man.Bay.Repo.Root != "." {
		add("$.bay.repo.root", "monorepo subdirectory bay root (F11)")
	}
	if man.Memory != nil {
		add("$.memory", "scoped memory (F20)")
	}
	if man.Evolve != nil {
		add("$.evolve", "self-evolution (F20)")
	}
	for name, h := range man.Harnesses {
		if h.Type == "openhands" || h.Type == "custom" {
			add("$.harnesses."+name+".type", fmt.Sprintf("harness type %q (B8)", h.Type))
		}
	}
	for i, tr := range man.Triggers {
		switch tr.Type {
		case "webhook", "slack", "discord", "telegram", "jira", "linear":
			add(fmt.Sprintf("$.triggers[%d].type", i), fmt.Sprintf("trigger type %q (B10/G11)", tr.Type))
		}
		if len(tr.Paths) > 0 || len(tr.PathsIgnore) > 0 {
			add(fmt.Sprintf("$.triggers[%d].paths", i), "monorepo path filters (F11)")
		}
	}
	for i, dep := range man.Deps {
		if dep.IsRemote() {
			add(fmt.Sprintf("$.deps[%d].bay", i), fmt.Sprintf("remote federated dependency %q (B12)", dep.Bay))
		}
		for _, ev := range dep.On {
			if ev == "withdraw" {
				add(fmt.Sprintf("$.deps[%d].on", i), "withdraw event subscription (F7)")
			}
		}
		if _, ok := dep.Events["withdraw"]; ok {
			add(fmt.Sprintf("$.deps[%d].events.withdraw", i), "withdraw event handler (F7)")
		}
	}
	if _, ok := man.Outputs["withdraw"]; ok {
		add("$.outputs.withdraw", "withdraw output contract (F7)")
	}
	for i, st := range man.Flow {
		if st.Role == "rollback" {
			add(fmt.Sprintf("$.flow[%d].role", i), "rollback stage role (F7)")
		}
		if st.Environment != "" {
			add(fmt.Sprintf("$.flow[%d].environment", i), "stage environment binding (F12)")
		}
	}
	isLaterChan := func(ch string) bool {
		return strings.HasPrefix(ch, "slack:") || strings.HasPrefix(ch, "discord:") || strings.HasPrefix(ch, "telegram:")
	}
	if man.Notifications != nil {
		if len(man.Notifications.OnWithdraw) > 0 {
			add("$.notifications.on_withdraw", "withdraw notifications (F7)")
		}
		if man.Notifications.Reminders != nil {
			add("$.notifications.reminders", "approval reminders (F14)")
		}
		if man.Notifications.DailyDigest != nil {
			add("$.notifications.daily_digest", "daily digest (F14)")
		}
		for field, chans := range map[string][]string{
			"on_release":         man.Notifications.OnRelease,
			"on_deploy":          man.Notifications.OnDeploy,
			"on_withdraw":        man.Notifications.OnWithdraw,
			"on_failure":         man.Notifications.OnFailure,
			"on_approval_needed": man.Notifications.OnApprovalNeeded,
		} {
			for _, ch := range chans {
				if isLaterChan(ch) {
					add("$.notifications."+field, fmt.Sprintf("chat notification channel %q (B11)", ch))
				}
			}
		}
	}
	if man.Manager != nil {
		for _, ch := range man.Manager.ChatChannels {
			if isLaterChan(ch) {
				add("$.manager.chat_channels", fmt.Sprintf("chat channel %q (B10/B11)", ch))
			}
		}
	}
}
