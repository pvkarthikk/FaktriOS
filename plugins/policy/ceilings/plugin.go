// Package policyceilings implements the Sealed policy.gate Cordis plugin
// enforcing [security.ceilings], Safe Defaults registration (N8), complete
// escalation diffing (N9), provider allowlist (S11), and egress ceiling (N16).
package policyceilings

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin is a SealedPlugin providing policy.gate.
var Plugin cordis.SealedPlugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "policy/ceilings" }
func (plugin) Sealed() bool { return true }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, err := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	if err != nil {
		return err
	}
	aud, err := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	if err != nil {
		return err
	}
	svc := &service{ctx: ctx, store: st, audit: aud}
	if _, err := ctx.Provide(policyseam.ServiceKey, svc); err != nil {
		return err
	}
	_, err = ctx.Waterfall(policyseam.EventEvaluate, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		return next(payload)
	}, cordis.ListenerOptions{Prepend: true})
	return err
}

type configFile struct {
	Security struct {
		Profile  string              `toml:"profile"`
		Ceilings policyseam.Ceilings `toml:"ceilings"`
		Limits   struct {
			MaxTotalAssemblyLines int `toml:"max_total_assembly_lines"`
			MaxQueueDepthPerBay   int `toml:"max_queue_depth_per_bay"`
		} `toml:"limits"`
	} `toml:"security"`
}

func defaultCeilings() policyseam.Ceilings {
	return policyseam.Ceilings{
		Profile:                  "solo",
		MaxManagerAutonomy:       "supervised",
		MaxDepMode:               "auto",
		RequireGateBeforeRelease: true,
		AllowSelfApproval:        true,
		AllowedHarnessTypes:      append([]string(nil), hseam.DefaultAllowedHarnessTypes...),
		AllowedModelProviders:    []string{"anthropic", "openai", "github", "local"},
		AllowedEgressHosts: []string{
			"api.anthropic.com", "api.openai.com", "api.vercel.com",
			"registry.npmjs.org", "proxy.golang.org", "sum.golang.org",
			"crates.io", "static.crates.io", "pypi.org", "files.pythonhosted.org",
		},
		MaxDailyUSD:            100.0,
		MaxManagerDailyUSD:     20.0,
		MaxAssemblyLinesPerBay: 4,
		MaxTotalAssemblyLines:  16,
		MaxQueueDepthPerBay:    50,
	}
}

type service struct {
	ctx   *cordis.Context
	store storeseam.Store
	audit auditseam.Service
}

func (s *service) Ceilings() policyseam.Ceilings {
	c := defaultCeilings()
	cfgPath := filepath.Join(s.store.HomeDir(), "config.toml")
	if raw, err := os.ReadFile(cfgPath); err == nil {
		var parsed configFile
		if _, err := toml.Decode(string(raw), &parsed); err == nil {
			if parsed.Security.Profile != "" {
				c.Profile = parsed.Security.Profile
			}
			pc := parsed.Security.Ceilings
			if pc.MaxManagerAutonomy != "" {
				c.MaxManagerAutonomy = pc.MaxManagerAutonomy
			}
			if pc.MaxDepMode != "" {
				c.MaxDepMode = pc.MaxDepMode
			}
			if len(pc.AllowedHarnessTypes) > 0 {
				c.AllowedHarnessTypes = pc.AllowedHarnessTypes
			}
			if len(pc.AllowedModelProviders) > 0 {
				c.AllowedModelProviders = pc.AllowedModelProviders
			}
			if len(pc.AllowedEgressHosts) > 0 {
				c.AllowedEgressHosts = pc.AllowedEgressHosts
			}
			if pc.MaxDailyUSD > 0 {
				c.MaxDailyUSD = pc.MaxDailyUSD
			}
			if pc.MaxAssemblyLinesPerBay > 0 {
				c.MaxAssemblyLinesPerBay = pc.MaxAssemblyLinesPerBay
			}
			if parsed.Security.Limits.MaxTotalAssemblyLines > 0 {
				c.MaxTotalAssemblyLines = parsed.Security.Limits.MaxTotalAssemblyLines
			} else if pc.MaxTotalAssemblyLines > 0 {
				c.MaxTotalAssemblyLines = pc.MaxTotalAssemblyLines
			}
			if parsed.Security.Limits.MaxQueueDepthPerBay > 0 {
				c.MaxQueueDepthPerBay = parsed.Security.Limits.MaxQueueDepthPerBay
			} else if pc.MaxQueueDepthPerBay > 0 {
				c.MaxQueueDepthPerBay = pc.MaxQueueDepthPerBay
			}
			c.AllowRemoteTrigger = pc.AllowRemoteTrigger
			c.AllowRemoteConfig = pc.AllowRemoteConfig
			c.AllowUnsandboxedAgents = pc.AllowUnsandboxedAgents
			c.AllowAgentSecrets = pc.AllowAgentSecrets
			c.AllowUnpinnedImages = pc.AllowUnpinnedImages
		}
	}
	return c
}

func (s *service) EvaluateRegistration(lm *mseam.LoadedManifest) policyseam.EvaluationResult {
	m := &lm.Manifest
	c := s.Ceilings()
	var res policyseam.EvaluationResult

	// SPEC-17: Enforce factory [security.ceilings].allowed_harness_types on declared harnesses.
	if len(c.AllowedHarnessTypes) > 0 {
		allowedHarnesses := toSet(c.AllowedHarnessTypes)
		for name, h := range m.Harnesses {
			if h.Type != "" && !allowedHarnesses[h.Type] {
				res.CeilingViolations = append(res.CeilingViolations, policyseam.EscalationItem{
					Rule:    "S14",
					Field:   "harnesses." + name + ".type",
					After:   h.Type,
					Message: fmt.Sprintf("harness type %q is not permitted by factory [security.ceilings].allowed_harness_types", h.Type),
				})
			}
		}
	}

	// SPEC-16: Reject isolation: none unless admin enabled allow_unsandboxed_agents.
	if m.Bay.Workspace != nil && m.Bay.Workspace.Sandbox != nil && m.Bay.Workspace.Sandbox.Isolation == "none" && !c.AllowUnsandboxedAgents {
		res.CeilingViolations = append(res.CeilingViolations, policyseam.EscalationItem{
			Rule:    "S3",
			Field:   "bay.workspace.sandbox.isolation",
			After:   "none",
			Message: "isolation: none is forbidden by default; requires [security.ceilings].allow_unsandboxed_agents = true",
		})
	}

	allowedProviders := toSet(c.AllowedModelProviders)
	allowedEgress := toSet(c.AllowedEgressHosts)

	// S11: check model providers against both bay policy and factory ceiling.
	bayProviders := map[string]bool{}
	if m.Policy != nil && len(m.Policy.AllowedModelProviders) > 0 {
		bayProviders = toSet(m.Policy.AllowedModelProviders)
	}
	checkProvider := func(field, prov string) {
		if prov == "" {
			return
		}
		if !allowedProviders[prov] {
			res.CeilingViolations = append(res.CeilingViolations, policyseam.EscalationItem{
				Rule: "S11", Field: field, After: prov,
				Message: fmt.Sprintf("model provider %q exceeds factory allowed_model_providers ceiling", prov),
			})
		}
		if len(bayProviders) > 0 && !bayProviders[prov] {
			res.CeilingViolations = append(res.CeilingViolations, policyseam.EscalationItem{
				Rule: "S11", Field: field, After: prov,
				Message: fmt.Sprintf("model provider %q is not in bay policy.allowed_model_providers", prov),
			})
		}
	}
	for name, h := range m.Harnesses {
		checkProvider("harnesses."+name+".provider", h.Provider)
	}
	if m.Manager != nil {
		checkProvider("manager.provider", m.Manager.Provider)
	}

	// N8 / N9: compare against Safe Defaults (new bay starts from Safe Defaults).
	if m.Policy != nil && m.Policy.RedactSecrets != nil && !*m.Policy.RedactSecrets {
		res.Escalations = append(res.Escalations, policyseam.EscalationItem{
			Rule: "N9", Field: "policy.redact_secrets", Before: "true", After: "false",
			Message: "disabling policy.redact_secrets requires admin approval",
		})
	}
	if m.Policy != nil && m.Policy.AllowRemoteTrigger != nil && *m.Policy.AllowRemoteTrigger {
		res.Escalations = append(res.Escalations, policyseam.EscalationItem{
			Rule: "S5", Field: "policy.allow_remote_trigger", Before: "false", After: "true",
			Message: "enabling remote triggers requires admin approval",
		})
	}
	if m.Policy != nil && m.Policy.AllowRemoteConfig != nil && *m.Policy.AllowRemoteConfig {
		res.Escalations = append(res.Escalations, policyseam.EscalationItem{
			Rule: "S5", Field: "policy.allow_remote_config", Before: "false", After: "true",
			Message: "enabling remote config requires admin approval",
		})
	}
	if m.Manager != nil && m.Manager.Autonomy == "autonomous" {
		res.Escalations = append(res.Escalations, policyseam.EscalationItem{
			Rule: "S5", Field: "manager.autonomy", Before: "supervised", After: "autonomous",
			Message: "autonomous manager mode exceeds Safe Defaults",
		})
	}
	if m.Bay.AssemblyLines != nil && m.Bay.AssemblyLines.MaxLines > 1 {
		res.Escalations = append(res.Escalations, policyseam.EscalationItem{
			Rule: "N8", Field: "bay.assembly_lines.max_lines", Before: "1", After: fmt.Sprintf("%d", m.Bay.AssemblyLines.MaxLines),
			Message: "parallel assembly lines (>1) exceed Safe Defaults",
		})
	}
	if m.Bay.Landing != nil && m.Bay.Landing.WaitForMerge != nil && !*m.Bay.Landing.WaitForMerge {
		res.Escalations = append(res.Escalations, policyseam.EscalationItem{
			Rule: "N4", Field: "bay.landing.wait_for_merge", Before: "true", After: "false",
			Message: "disabling wait_for_merge requires admin approval",
		})
	}
	if m.Bay.Workspace != nil && m.Bay.Workspace.Sandbox != nil {
		sb := m.Bay.Workspace.Sandbox
		for _, host := range collectEgressHosts(sb) {
			if !allowedEgress[host] {
				res.CeilingViolations = append(res.CeilingViolations, policyseam.EscalationItem{
					Rule: "N16", Field: "bay.workspace.sandbox.allowed_hosts", After: host,
					Message: fmt.Sprintf("egress host %q is outside factory allowed_egress_hosts ceiling", host),
				})
			}
			res.Escalations = append(res.Escalations, policyseam.EscalationItem{
				Rule: "N9", Field: "bay.workspace.sandbox.allowed_hosts", Before: "none", After: host,
				Message: fmt.Sprintf("network egress host %q exceeds Safe Defaults (network: none)", host),
			})
		}
	}
	for _, st := range m.Flow {
		for _, sec := range st.Secrets {
			res.Escalations = append(res.Escalations, policyseam.EscalationItem{
				Rule: "N9", Field: "flow." + st.ID + ".secrets", Before: "[]", After: sec,
				Message: fmt.Sprintf("declaring stage secret %q requires admin approval", sec),
			})
		}
	}
	for _, env := range m.Environments {
		for _, sec := range env.Secrets {
			res.Escalations = append(res.Escalations, policyseam.EscalationItem{
				Rule: "N9", Field: "environments." + env.Name + ".secrets", Before: "[]", After: sec,
				Message: fmt.Sprintf("declaring environment secret %q requires admin approval", sec),
			})
		}
	}
	for _, tr := range m.Triggers {
		if tr.Type != "cli" && (tr.Enabled == nil || *tr.Enabled) {
			res.Escalations = append(res.Escalations, policyseam.EscalationItem{
				Rule: "N9", Field: "triggers." + tr.ID, Before: "cli-only", After: tr.Type,
				Message: fmt.Sprintf("enabling non-CLI trigger %q (%s) requires admin approval", tr.ID, tr.Type),
			})
		}
	}
	for _, dep := range m.Deps {
		if dep.Mode == "auto" {
			res.Escalations = append(res.Escalations, policyseam.EscalationItem{
				Rule: "S5", Field: "deps." + dep.Alias + ".mode", Before: "approve", After: "auto",
				Message: "auto dependency reaction exceeds Safe Defaults",
			})
		}
	}

	res.RequiresAdmin = len(res.Escalations) > 0
	return res
}

// DiffEscalation computes every N9 privilege escalation between two manifests.
func (s *service) DiffEscalation(prev, next *mseam.Manifest) []policyseam.EscalationItem {
	var out []policyseam.EscalationItem
	if prev == nil || next == nil {
		return out
	}

	// redact_secrets: true -> false (N9)
	prevRedact := prev.Policy == nil || prev.Policy.RedactSecrets == nil || *prev.Policy.RedactSecrets
	nextRedact := next.Policy == nil || next.Policy.RedactSecrets == nil || *next.Policy.RedactSecrets
	if prevRedact && !nextRedact {
		out = append(out, policyseam.EscalationItem{Rule: "N9", Field: "policy.redact_secrets", Before: "true", After: "false", Message: "redact_secrets disabled"})
	}

	// Extra allowed_hosts (N9, N16)
	prevHosts := map[string]bool{}
	if prev.Bay.Workspace != nil && prev.Bay.Workspace.Sandbox != nil {
		prevHosts = toSet(collectEgressHosts(prev.Bay.Workspace.Sandbox))
	}
	if next.Bay.Workspace != nil && next.Bay.Workspace.Sandbox != nil {
		for _, h := range collectEgressHosts(next.Bay.Workspace.Sandbox) {
			if !prevHosts[h] {
				out = append(out, policyseam.EscalationItem{Rule: "N9", Field: "bay.workspace.sandbox.allowed_hosts", After: h, Message: fmt.Sprintf("added allowed_hosts entry %q", h)})
			}
		}
		// Sandbox image change (even digest bump, N9/S14)
		prevImg := ""
		if prev.Bay.Workspace != nil && prev.Bay.Workspace.Sandbox != nil {
			prevImg = prev.Bay.Workspace.Sandbox.Image
		}
		if next.Bay.Workspace.Sandbox.Image != prevImg {
			out = append(out, policyseam.EscalationItem{Rule: "N9", Field: "bay.workspace.sandbox.image", Before: prevImg, After: next.Bay.Workspace.Sandbox.Image, Message: "sandbox image changed"})
		}
	}

	// New stage secrets (N9)
	prevSec := map[string]bool{}
	for _, st := range prev.Flow {
		for _, sec := range st.Secrets {
			prevSec[sec] = true
		}
	}
	for _, st := range next.Flow {
		for _, sec := range st.Secrets {
			if !prevSec[sec] {
				out = append(out, policyseam.EscalationItem{Rule: "N9", Field: "flow." + st.ID + ".secrets", After: sec, Message: fmt.Sprintf("new stage secret %q", sec)})
			}
		}
	}

	// Changed harness image or plugin_sha256 (N9)
	for name, nh := range next.Harnesses {
		ph, ok := prev.Harnesses[name]
		if !ok || nh.Image != ph.Image || nh.PluginSHA256 != ph.PluginSHA256 {
			if nh.Image != "" || nh.PluginSHA256 != "" {
				out = append(out, policyseam.EscalationItem{Rule: "N9", Field: "harnesses." + name, After: nh.Image + nh.PluginSHA256, Message: fmt.Sprintf("harness %q image or plugin hash changed", name)})
			}
		}
	}

	// New or enabled triggers (N9)
	prevTr := map[string]bool{}
	for _, tr := range prev.Triggers {
		if tr.Enabled == nil || *tr.Enabled {
			prevTr[tr.ID] = true
		}
	}
	for _, tr := range next.Triggers {
		if (tr.Enabled == nil || *tr.Enabled) && !prevTr[tr.ID] {
			out = append(out, policyseam.EscalationItem{Rule: "N9", Field: "triggers." + tr.ID, After: tr.Type, Message: fmt.Sprintf("trigger %q added or enabled", tr.ID)})
		}
	}

	// Removed immutable_paths or protected_paths (N5)
	if prev.Policy != nil {
		nextImm := map[string]bool{}
		nextProt := map[string]bool{}
		if next.Policy != nil {
			nextImm = toSet(next.Policy.ImmutablePaths)
			nextProt = toSet(next.Policy.ProtectedPaths)
		}
		for _, p := range prev.Policy.ImmutablePaths {
			if !nextImm[p] {
				out = append(out, policyseam.EscalationItem{Rule: "N5", Field: "policy.immutable_paths", Before: p, Message: fmt.Sprintf("removed immutable_paths entry %q", p)})
			}
		}
		for _, p := range prev.Policy.ProtectedPaths {
			if !nextProt[p] {
				out = append(out, policyseam.EscalationItem{Rule: "N5", Field: "policy.protected_paths", Before: p, Message: fmt.Sprintf("removed protected_paths entry %q", p)})
			}
		}
	}

	// Disabled wait_for_merge (N4)
	prevWait := prev.Bay.Landing == nil || prev.Bay.Landing.WaitForMerge == nil || *prev.Bay.Landing.WaitForMerge
	nextWait := next.Bay.Landing == nil || next.Bay.Landing.WaitForMerge == nil || *next.Bay.Landing.WaitForMerge
	if prevWait && !nextWait {
		out = append(out, policyseam.EscalationItem{Rule: "N4", Field: "bay.landing.wait_for_merge", Before: "true", After: "false", Message: "wait_for_merge disabled"})
	}
	return out
}

func (s *service) RegisterBay(actorID string, lm *mseam.LoadedManifest) (policyseam.BayRecord, *policyseam.PendingApproval, error) {
	eval := s.EvaluateRegistration(lm)
	if len(eval.CeilingViolations) > 0 {
		return policyseam.BayRecord{}, nil, exitcode.Wrap(exitcode.Auth, fmt.Errorf("ceiling violation: %s", eval.CeilingViolations[0].Message))
	}

	db, err := s.store.DB()
	if err != nil {
		return policyseam.BayRecord{}, nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	bay := lm.Manifest.Bay
	trustedBranch := "main"
	if bay.Repo != nil && bay.Repo.TrustedBranch != "" {
		trustedBranch = bay.Repo.TrustedBranch
	} else if bay.Repo != nil && bay.Repo.DefaultBranch != "" {
		trustedBranch = bay.Repo.DefaultBranch
	}
	status := "active"
	if eval.RequiresAdmin {
		status = "pending_admin_approval"
	}

	rec := policyseam.BayRecord{
		ID:            bay.ID,
		Name:          bay.Name,
		RepoPath:      lm.Dir,
		ManifestPath:  lm.Path,
		TrustedBranch: trustedBranch,
		Status:        status,
		ManifestYAML:  string(lm.RawBytes),
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	tx, err := db.Begin()
	if err != nil {
		return policyseam.BayRecord{}, nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`INSERT INTO bays(id, name, repo_path, manifest_path, trusted_branch, status, manifest_yaml, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, repo_path=excluded.repo_path, manifest_path=excluded.manifest_path,
		trusted_branch=excluded.trusted_branch, status=excluded.status, manifest_yaml=excluded.manifest_yaml, updated_at=excluded.updated_at`,
		rec.ID, rec.Name, rec.RepoPath, rec.ManifestPath, rec.TrustedBranch, rec.Status, rec.ManifestYAML, rec.CreatedAt, rec.UpdatedAt,
	); err != nil {
		return policyseam.BayRecord{}, nil, err
	}

	var pending *policyseam.PendingApproval
	if eval.RequiresAdmin {
		buf := make([]byte, 6)
		_, _ = io.ReadFull(rand.Reader, buf)
		pid := "pol_" + hex.EncodeToString(buf)
		escJSON, _ := json.Marshal(eval.Escalations)
		if _, err := tx.Exec(`INSERT INTO pending_policy_approvals(id, bay_id, requested_by, status, escalations_json, manifest_yaml, created_at) VALUES(?, ?, ?, 'pending', ?, ?, ?)`,
			pid, rec.ID, actorID, string(escJSON), rec.ManifestYAML, now); err != nil {
			return policyseam.BayRecord{}, nil, err
		}
		pending = &policyseam.PendingApproval{
			ID:          pid,
			BayID:       rec.ID,
			RequestedBy: actorID,
			Status:      "pending",
			Escalations: eval.Escalations,
			CreatedAt:   now,
		}
	} else {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO bay_privilege_baselines(bay_id, manifest_yaml, approved_by, approved_at) VALUES(?, ?, ?, ?)`,
			rec.ID, rec.ManifestYAML, actorID, now); err != nil {
			return policyseam.BayRecord{}, nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return policyseam.BayRecord{}, nil, err
	}
	_, _ = s.audit.Append(actorID, "operator", "bay_register", rec.ID, map[string]any{
		"status":           rec.Status,
		"escalation_count": len(eval.Escalations),
	})
	return rec, pending, nil
}

func (s *service) RemoveBay(actorID, bayID string) error {
	db, err := s.store.DB()
	if err != nil {
		return err
	}
	var prevYAML string
	_ = db.QueryRow(`SELECT manifest_yaml FROM bays WHERE id = ?`, bayID).Scan(&prevYAML)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if prevYAML != "" {
		if _, err := tx.Exec(`INSERT INTO bay_privilege_tombstones(bay_id, removed_by, previous_manifest_yaml, removed_at) VALUES(?, ?, ?, ?)`,
			bayID, actorID, prevYAML, now); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM bays WHERE id = ?`, bayID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_, _ = s.audit.Append(actorID, "admin", "bay_removed", bayID, map[string]any{"tombstoned": prevYAML != ""})
	return nil
}

func (s *service) ListBays() ([]policyseam.BayRecord, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT id, name, repo_path, manifest_path, trusted_branch, status, manifest_yaml, created_at, updated_at FROM bays ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []policyseam.BayRecord{}
	for rows.Next() {
		var r policyseam.BayRecord
		if err := rows.Scan(&r.ID, &r.Name, &r.RepoPath, &r.ManifestPath, &r.TrustedBranch, &r.Status, &r.ManifestYAML, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *service) GetBay(bayID string) (*policyseam.BayRecord, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	var r policyseam.BayRecord
	err = db.QueryRow(`SELECT id, name, repo_path, manifest_path, trusted_branch, status, manifest_yaml, created_at, updated_at FROM bays WHERE id = ?`, bayID).
		Scan(&r.ID, &r.Name, &r.RepoPath, &r.ManifestPath, &r.TrustedBranch, &r.Status, &r.ManifestYAML, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

func (s *service) ListPending() ([]policyseam.PendingApproval, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT id, bay_id, requested_by, status, escalations_json, created_at FROM pending_policy_approvals WHERE status = 'pending' ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []policyseam.PendingApproval{}
	for rows.Next() {
		var p policyseam.PendingApproval
		var escJSON string
		if err := rows.Scan(&p.ID, &p.BayID, &p.RequestedBy, &p.Status, &escJSON, &p.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(escJSON), &p.Escalations)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *service) DecidePending(actorID, bayOrApprovalID string, approve bool, note string) (policyseam.BayRecord, error) {
	db, err := s.store.DB()
	if err != nil {
		return policyseam.BayRecord{}, err
	}
	var id, bayID, manifestYAML string
	err = db.QueryRow(`SELECT id, bay_id, manifest_yaml FROM pending_policy_approvals WHERE (id = ? OR bay_id = ?) AND status = 'pending' ORDER BY created_at DESC LIMIT 1`,
		bayOrApprovalID, bayOrApprovalID).Scan(&id, &bayID, &manifestYAML)
	if errors.Is(err, sql.ErrNoRows) {
		return policyseam.BayRecord{}, fmt.Errorf("no pending policy approval found for %q", bayOrApprovalID)
	}
	if err != nil {
		return policyseam.BayRecord{}, err
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	decision := "denied"
	if approve {
		decision = "approved"
	}

	tx, err := db.Begin()
	if err != nil {
		return policyseam.BayRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`UPDATE pending_policy_approvals SET status = ?, decided_by = ?, note = ?, decided_at = ? WHERE id = ?`,
		decision, actorID, note, now, id); err != nil {
		return policyseam.BayRecord{}, err
	}
	if approve {
		if _, err := tx.Exec(`UPDATE bays SET status = 'active', updated_at = ? WHERE id = ?`, now, bayID); err != nil {
			return policyseam.BayRecord{}, err
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO bay_privilege_baselines(bay_id, manifest_yaml, approved_by, approved_at) VALUES(?, ?, ?, ?)`,
			bayID, manifestYAML, actorID, now); err != nil {
			return policyseam.BayRecord{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return policyseam.BayRecord{}, err
	}

	_, _ = s.audit.Append(actorID, "admin", "policy_escalation_"+decision, bayID, map[string]any{"approval_id": id, "note": note})
	bay, err := s.GetBay(bayID)
	if err != nil || bay == nil {
		return policyseam.BayRecord{}, err
	}
	return *bay, nil
}

func collectEgressHosts(sb *mseam.Sandbox) []string {
	seen := map[string]bool{}
	for _, h := range sb.AllowedHosts {
		seen[h] = true
	}
	for _, nr := range sb.NetworkByRole {
		for _, h := range nr.AllowedHosts {
			seen[h] = true
		}
	}
	out := make([]string, 0, len(seen))
	for h := range seen {
		out = append(out, h)
	}
	sort.Strings(out)
	return out
}

func toSet(items []string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, item := range items {
		m[strings.TrimSpace(item)] = true
	}
	return m
}
