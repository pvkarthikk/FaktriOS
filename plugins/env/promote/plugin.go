// Package envpromote implements env.promoter enforcing promotes_from & env-scoped approver RBAC (F12, N7).
package envpromote

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	envseam "github.com/pvkarthikk/FaktriOS/internal/seams/env"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin provides env.promoter enforcing staging->production promotion prerequisites and env RBAC.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "env/promote" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(policyseam.ServiceKey),
		cordis.Require(mseam.LoaderKey),
		cordis.Require(auditseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	_, err := ctx.Provide(envseam.ServiceKey, &promoter{store: st, auth: au, policy: pol, loader: ldr, audit: aud})
	return err
}

type promoter struct {
	store  storeseam.Store
	auth   authseam.Service
	policy policyseam.Service
	loader mseam.Loader
	audit  auditseam.Service
}

func (p *promoter) RecordDeployment(bayID, environment, commitOrRun, status, actorID string) error {
	db, err := p.store.DB()
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = db.Exec(`INSERT INTO environments_state (bay_id, environment, commit_or_run, status, promoted_by, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(bay_id, environment) DO UPDATE SET commit_or_run=excluded.commit_or_run, status=excluded.status, promoted_by=excluded.promoted_by, updated_at=excluded.updated_at`,
		bayID, environment, commitOrRun, status, actorID, now)
	return err
}

func (p *promoter) Promote(bayID, commitOrRun, toEnv, actorID string) (envseam.EnvState, error) {
	bay, err := p.policy.GetBay(bayID)
	if err != nil || bay == nil {
		return envseam.EnvState{}, fmt.Errorf("bay %q not found", bayID)
	}
	lm, err := p.loader.LoadBytes(bay.ManifestPath, []byte(bay.ManifestYAML))
	if err != nil {
		return envseam.EnvState{}, err
	}

	var target *mseam.Environment
	for i := range lm.Manifest.Environments {
		if lm.Manifest.Environments[i].Name == toEnv {
			target = &lm.Manifest.Environments[i]
			break
		}
	}
	if target == nil {
		return envseam.EnvState{}, fmt.Errorf("environment %q not defined in bay %q", toEnv, bayID)
	}

	// N7 & F12: Check environment-scoped approver role when require_approval is true.
	if target.RequireApproval != nil && *target.RequireApproval {
		ok, err := p.auth.CheckRole(actorID, authseam.RoleApprover, "environment", bayID+"/"+toEnv)
		if err != nil || !ok {
			return envseam.EnvState{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("F12/N7: principal %q lacks approver role on environment %s/%s", actorID, bayID, toEnv))
		}
	}

	// F12: Enforce promotes_from prerequisite passed for this commit/run!
	if target.PromotesFrom != "" {
		db, err := p.store.DB()
		if err != nil {
			return envseam.EnvState{}, err
		}
		var prevCommit, prevStatus string
		err = db.QueryRow(`SELECT commit_or_run, status FROM environments_state WHERE bay_id = ? AND environment = ?`, bayID, target.PromotesFrom).
			Scan(&prevCommit, &prevStatus)
		if err == sql.ErrNoRows || prevStatus != "passed" || (commitOrRun != "" && prevCommit != commitOrRun) {
			return envseam.EnvState{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("F12: cannot promote %s to %s before %s passes (found %s=%s)", commitOrRun, toEnv, target.PromotesFrom, prevCommit, prevStatus))
		}
		if commitOrRun == "" {
			commitOrRun = prevCommit
		}
	}

	if err := p.RecordDeployment(bayID, toEnv, commitOrRun, "passed", actorID); err != nil {
		return envseam.EnvState{}, err
	}
	_, _ = p.audit.Append(actorID, "approver", "env_promoted", bayID+"/"+toEnv, map[string]any{"commit_or_run": commitOrRun, "from": target.PromotesFrom})
	return envseam.EnvState{
		BayID:       bayID,
		Environment: toEnv,
		CommitOrRun: commitOrRun,
		Status:      "passed",
		PromotedBy:  actorID,
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func (p *promoter) List(bayID string) ([]envseam.EnvState, error) {
	db, err := p.store.DB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT bay_id, environment, commit_or_run, status, promoted_by, updated_at FROM environments_state WHERE bay_id = ? ORDER BY environment ASC`, bayID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []envseam.EnvState
	for rows.Next() {
		var s envseam.EnvState
		if rows.Scan(&s.BayID, &s.Environment, &s.CommitOrRun, &s.Status, &s.PromotedBy, &s.UpdatedAt) == nil {
			out = append(out, s)
		}
	}
	return out, rows.Err()
}
