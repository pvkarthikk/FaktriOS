// Package pausescopes implements the Sealed pause.controller Cordis plugin (F5, N14).
package pausescopes

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	pauseseam "github.com/pvkarthikk/FaktriOS/internal/seams/pause"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin provides the Sealed pause.controller enforcing N14 admin pause locks.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "pause/scopes" }
func (plugin) Sealed() bool { return true }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	_, err := ctx.Provide(pauseseam.ServiceKey, &controller{store: st, auth: au, audit: aud})
	return err
}

type controller struct {
	store storeseam.Store
	auth  authseam.Service
	audit auditseam.Service
}

func (c *controller) Pause(scopeKey, actorID, reason string) (pauseseam.Scope, error) {
	db, err := c.store.DB()
	if err != nil {
		return pauseseam.Scope{}, err
	}
	role := "operator"
	if actorID == "svc_budget" || actorID == "svc_engine" {
		role = "operator"
	} else {
		isAdmin, _ := c.auth.CheckRole(actorID, authseam.RoleAdmin, "factory", "*")
		if isAdmin {
			role = "admin"
		} else {
			isOp, _ := c.auth.CheckRole(actorID, authseam.RoleOperator, "factory", "*")
			if !isOp {
				return pauseseam.Scope{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("operator or admin role required to pause %q", scopeKey))
			}
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO pause_scopes (scope_key, paused_by, actor_role, reason, paused_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(scope_key) DO UPDATE SET paused_by=excluded.paused_by, actor_role=excluded.actor_role, reason=excluded.reason, paused_at=excluded.paused_at`,
		scopeKey, actorID, role, reason, now); err != nil {
		return pauseseam.Scope{}, err
	}
	_, _ = c.audit.Append(actorID, role, "pause_scope", scopeKey, map[string]any{"reason": reason})
	return pauseseam.Scope{ScopeKey: scopeKey, PausedBy: actorID, ActorRole: role, Reason: reason, PausedAt: now}, nil
}

func (c *controller) Resume(scopeKey, actorID string) error {
	db, err := c.store.DB()
	if err != nil {
		return err
	}
	existing, err := c.IsPaused(scopeKey)
	if err != nil {
		return err
	}
	if existing == nil {
		return nil
	}
	// N14: An admin pause can ONLY be lifted by an admin!
	if existing.ActorRole == "admin" {
		isAdmin, _ := c.auth.CheckRole(actorID, authseam.RoleAdmin, "factory", "*")
		if !isAdmin {
			return exitcode.Wrap(exitcode.Auth, fmt.Errorf("N14: scope %q was paused by admin %s; admin role required to resume", scopeKey, existing.PausedBy))
		}
	} else {
		isOp, _ := c.auth.CheckRole(actorID, authseam.RoleOperator, "factory", "*")
		if !isOp {
			return exitcode.Wrap(exitcode.Auth, fmt.Errorf("operator role required to resume %q", scopeKey))
		}
	}
	if _, err := db.Exec(`DELETE FROM pause_scopes WHERE scope_key = ?`, scopeKey); err != nil {
		return err
	}
	_, _ = c.audit.Append(actorID, existing.ActorRole, "resume_scope", scopeKey, nil)
	return nil
}

func (c *controller) IsPaused(scopeKey string) (*pauseseam.Scope, error) {
	db, err := c.store.DB()
	if err != nil {
		return nil, err
	}
	var sc pauseseam.Scope
	err = db.QueryRow(`SELECT scope_key, paused_by, actor_role, reason, paused_at FROM pause_scopes WHERE scope_key = ?`, scopeKey).
		Scan(&sc.ScopeKey, &sc.PausedBy, &sc.ActorRole, &sc.Reason, &sc.PausedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sc, nil
}

func (c *controller) IsBayPaused(bayID string) (*pauseseam.Scope, error) {
	if s, err := c.IsPaused("factory"); err != nil || s != nil {
		return s, err
	}
	return c.IsPaused("bay:" + bayID)
}

func (c *controller) IsLinkPaused(providerBay, consumerBay string) (*pauseseam.Scope, error) {
	if s, err := c.IsBayPaused(consumerBay); err != nil || s != nil {
		return s, err
	}
	return c.IsPaused(fmt.Sprintf("link:%s:%s", providerBay, consumerBay))
}

func (c *controller) List() ([]pauseseam.Scope, error) {
	db, err := c.store.DB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT scope_key, paused_by, actor_role, reason, paused_at FROM pause_scopes ORDER BY paused_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []pauseseam.Scope
	for rows.Next() {
		var s pauseseam.Scope
		if err := rows.Scan(&s.ScopeKey, &s.PausedBy, &s.ActorRole, &s.Reason, &s.PausedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
