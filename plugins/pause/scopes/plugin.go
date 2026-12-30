// Package pausescopes implements the Sealed pause.controller Cordis plugin (F5, N14).
package pausescopes

import (
	"database/sql"
	"fmt"
	"strings"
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
	_, err := ctx.Provide(pauseseam.ServiceKey, &controller{ctx: ctx, store: st, auth: au, audit: aud})
	return err
}

type controller struct {
	ctx   *cordis.Context
	store storeseam.Store
	auth  authseam.Service
	audit auditseam.Service
}

// resolveScope maps a pause scopeKey to its RBAC (scopeType, scopeID).
// "factory" -> ("factory", "*"); "bay:<id>" -> ("bay", "<id>");
// "link:<src>:<dst>" or "link:<src>-><dst>" -> ("bay", "<dst>").
func resolveScope(scopeKey string) (scopeType, scopeID string) {
	if scopeKey == "" || scopeKey == "factory" {
		return "factory", "*"
	}
	if strings.HasPrefix(scopeKey, "bay:") {
		return "bay", strings.TrimPrefix(scopeKey, "bay:")
	}
	if strings.HasPrefix(scopeKey, "link:") {
		rest := strings.TrimPrefix(scopeKey, "link:")
		if idx := strings.LastIndex(rest, "->"); idx >= 0 {
			return "bay", rest[idx+2:]
		}
		if idx := strings.LastIndexByte(rest, ':'); idx >= 0 {
			return "bay", rest[idx+1:]
		}
	}
	return "factory", "*"
}

func (c *controller) highestRole(actorID, scopeType, scopeID string) (string, bool) {
	if ok, _ := c.auth.CheckRole(actorID, authseam.RoleAdmin, scopeType, scopeID); ok {
		return "admin", true
	}
	if ok, _ := c.auth.CheckRole(actorID, authseam.RoleApprover, scopeType, scopeID); ok {
		return "approver", true
	}
	if ok, _ := c.auth.CheckRole(actorID, authseam.RoleOperator, scopeType, scopeID); ok {
		return "operator", true
	}
	return "", false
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
		scopeType, scopeID := resolveScope(scopeKey)
		r, ok := c.highestRole(actorID, scopeType, scopeID)
		if !ok {
			return pauseseam.Scope{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("operator, approver, or admin role required on %s:%s to pause %q", scopeType, scopeID, scopeKey))
		}
		role = r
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
	scopeType, scopeID := resolveScope(scopeKey)
	resumerRole := "operator"
	// N14 / SPEC-08: An admin pause can ONLY be lifted by an admin on the matching scope!
	if existing.ActorRole == "admin" {
		isAdmin, _ := c.auth.CheckRole(actorID, authseam.RoleAdmin, scopeType, scopeID)
		if !isAdmin {
			return exitcode.Wrap(exitcode.Auth, fmt.Errorf("403 admin_pause_locked: scope %q was paused by admin %s; admin role required on %s:%s to resume", scopeKey, existing.PausedBy, scopeType, scopeID))
		}
		resumerRole = "admin"
	} else {
		r, ok := c.highestRole(actorID, scopeType, scopeID)
		if !ok {
			return exitcode.Wrap(exitcode.Auth, fmt.Errorf("operator, approver, or admin role required on %s:%s to resume %q", scopeType, scopeID, scopeKey))
		}
		resumerRole = r
	}
	if _, err := db.Exec(`DELETE FROM pause_scopes WHERE scope_key = ?`, scopeKey); err != nil {
		return err
	}
	_, _ = c.audit.Append(actorID, resumerRole, "resume_scope", scopeKey, map[string]any{
		"paused_by":   existing.PausedBy,
		"paused_role": existing.ActorRole,
	})
	if c.ctx != nil {
		c.ctx.Emit(pauseseam.EventResumed, scopeKey)
	}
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
	if s, err := c.IsPaused(fmt.Sprintf("link:%s:%s", providerBay, consumerBay)); err != nil || s != nil {
		return s, err
	}
	if idx := strings.LastIndexByte(providerBay, '/'); idx >= 0 {
		bare := providerBay[idx+1:]
		if s, err := c.IsPaused(fmt.Sprintf("link:%s:%s", bare, consumerBay)); err != nil || s != nil {
			return s, err
		}
	}
	return nil, nil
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
