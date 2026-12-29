// Package authrbac implements the Sealed auth.rbac Cordis plugin (S1, R1, N6, N7, R13, R14).
// It attaches to api/request with Prepend: true so every non-public endpoint requires
// a verified Bearer session and sufficient scoped RBAC role.
package authrbac

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	ipcseam "github.com/pvkarthikk/FaktriOS/internal/seams/ipc"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	"golang.org/x/crypto/argon2"
)

// Plugin is a SealedPlugin providing auth.rbac and prepending api/request auth middleware.
var Plugin cordis.SealedPlugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "auth/rbac" }
func (plugin) Sealed() bool { return true }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, err := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	if err != nil {
		return err
	}
	ks, err := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	if err != nil {
		return err
	}
	aud, err := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	if err != nil {
		return err
	}
	svc := &service{store: st, ks: ks, audit: aud}
	if _, err := ctx.Provide(authseam.ServiceKey, svc); err != nil {
		return err
	}

	// Prepend mandatory Bearer authentication & RBAC check on api/request (S1).
	_, err = ctx.Waterfall(ipcseam.EventAPIRequest, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		rc, ok := payload.(*ipcseam.RequestContext)
		if !ok || rc == nil {
			return next(payload)
		}
		if rc.Policy.Public {
			return next(rc)
		}
		hdr := rc.Request.Header.Get("Authorization")
		if !strings.HasPrefix(hdr, "Bearer ") {
			http.Error(rc.Response, `{"error":"unauthorized: missing bearer token"}`, http.StatusUnauthorized)
			rc.Handled = true
			return rc, nil
		}
		token := strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
		sess, err := svc.VerifyToken(token)
		if err != nil {
			http.Error(rc.Response, `{"error":"unauthorized: invalid or expired session"}`, http.StatusUnauthorized)
			rc.Handled = true
			return rc, nil
		}
		rc.Session = &sess
		if rc.Policy.MinRole != "" {
			scopeType := rc.Policy.ScopeType
			if scopeType == "" {
				scopeType = "factory"
			}
			scopeID := "*"
			if scopeType == "bay" {
				if id := rc.Request.PathValue("id"); id != "" {
					scopeID = id
				}
			}
			allowed, err := svc.CheckRole(sess.PrincipalID, rc.Policy.MinRole, scopeType, scopeID)
			if err != nil || !allowed {
				http.Error(rc.Response, `{"error":"forbidden: insufficient role"}`, http.StatusForbidden)
				rc.Handled = true
				return rc, nil
			}
		}
		return next(rc)
	}, cordis.ListenerOptions{Prepend: true})
	return err
}

type service struct {
	store storeseam.Store
	ks    ksseam.Store
	audit auditseam.Service
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func hashRecoveryKey(key string, salt []byte) []byte {
	return argon2.IDKey([]byte(key), salt, 1, 16*1024, 1, 32)
}

func (s *service) IsServiceID(id string) bool {
	return strings.HasPrefix(id, "svc_")
}

func (s *service) IsInitialized() (bool, error) {
	db, err := s.store.DB()
	if err != nil {
		return false, err
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(1) FROM factory_config WHERE id = 1`).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func (s *service) InitAdmin(userID, profile string) (authseam.InitResult, error) {
	if userID == "" {
		userID = "usr_admin"
	}
	if s.IsServiceID(userID) {
		return authseam.InitResult{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("service identity %q cannot hold admin role (N6)", userID))
	}
	if profile == "" {
		profile = "solo"
	}
	if profile != "solo" && profile != "team" {
		return authseam.InitResult{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("invalid profile %q (expected solo or team)", profile))
	}

	initDone, err := s.IsInitialized()
	if err != nil {
		return authseam.InitResult{}, err
	}
	if initDone {
		return authseam.InitResult{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("factory already initialized (409 Conflict); use 'faktri admin recover' for break-glass recovery"))
	}

	db, err := s.store.DB()
	if err != nil {
		return authseam.InitResult{}, err
	}

	rkRaw, err := randomHex(32)
	if err != nil {
		return authseam.InitResult{}, err
	}
	recoveryKey := "faktri-rk-" + rkRaw
	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return authseam.InitResult{}, err
	}
	rkHash := hashRecoveryKey(recoveryKey, salt)

	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := db.Begin()
	if err != nil {
		return authseam.InitResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`INSERT INTO factory_config(id, profile, initialized_at, epoch) VALUES(1, ?, ?, 1)`, profile, now); err != nil {
		return authseam.InitResult{}, err
	}
	if _, err := tx.Exec(`INSERT INTO principals(id, display_name, kind, enabled, created_at) VALUES(?, ?, 'human', 1, ?)`, userID, userID, now); err != nil {
		return authseam.InitResult{}, err
	}
	if _, err := tx.Exec(`INSERT INTO role_bindings(principal_id, role, scope_type, scope_id, created_at) VALUES(?, 'admin', 'factory', '*', ?)`, userID, now); err != nil {
		return authseam.InitResult{}, err
	}
	if _, err := tx.Exec(`INSERT INTO recovery_key_meta(id, salt_hex, hash_hex, rotated_at) VALUES(1, ?, ?, ?)`, hex.EncodeToString(salt), hex.EncodeToString(rkHash), now); err != nil {
		return authseam.InitResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return authseam.InitResult{}, err
	}

	if _, err := s.audit.Append(userID, "admin", "factory_init", "factory", map[string]any{"profile": profile}); err != nil {
		return authseam.InitResult{}, err
	}
	cp, err := s.audit.CreateCheckpoint()
	if err != nil {
		return authseam.InitResult{}, err
	}
	_, _ = db.Exec(`UPDATE factory_config SET active_key_id = ? WHERE id = 1`, cp.KeyID)

	return authseam.InitResult{
		PrincipalID: userID,
		Profile:     profile,
		RecoveryKey: recoveryKey,
		KeyID:       cp.KeyID,
	}, nil
}

func (s *service) RecoverAdmin(userID, recoveryKey string, daemonRunning bool) (authseam.RecoverResult, error) {
	if daemonRunning {
		return authseam.RecoverResult{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("admin recover requires the daemon to be stopped first (R14)"))
	}
	if userID == "" || s.IsServiceID(userID) {
		return authseam.RecoverResult{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("invalid human user id %q", userID))
	}
	db, err := s.store.DB()
	if err != nil {
		return authseam.RecoverResult{}, err
	}
	var saltHex, hashHex string
	if err := db.QueryRow(`SELECT salt_hex, hash_hex FROM recovery_key_meta WHERE id = 1`).Scan(&saltHex, &hashHex); err != nil {
		return authseam.RecoverResult{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("factory not initialized: %w", err))
	}
	salt, _ := hex.DecodeString(saltHex)
	wantHash, _ := hex.DecodeString(hashHex)
	gotHash := hashRecoveryKey(strings.TrimSpace(recoveryKey), salt)
	if subtle.ConstantTimeCompare(gotHash, wantHash) != 1 {
		_, _ = s.audit.Append(userID, "unknown", "admin_break_glass_failed", userID, map[string]any{"reason": "invalid_recovery_key"})
		return authseam.RecoverResult{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("invalid offline recovery key"))
	}

	// Rotate recovery key immediately (R14).
	newRaw, err := randomHex(32)
	if err != nil {
		return authseam.RecoverResult{}, err
	}
	newKey := "faktri-rk-" + newRaw
	newSalt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, newSalt); err != nil {
		return authseam.RecoverResult{}, err
	}
	newHash := hashRecoveryKey(newKey, newSalt)
	now := time.Now().UTC().Format(time.RFC3339Nano)

	tx, err := db.Begin()
	if err != nil {
		return authseam.RecoverResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`INSERT INTO principals(id, display_name, kind, enabled, created_at) VALUES(?, ?, 'human', 1, ?) ON CONFLICT(id) DO UPDATE SET enabled = 1`, userID, userID, now); err != nil {
		return authseam.RecoverResult{}, err
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO role_bindings(principal_id, role, scope_type, scope_id, created_at) VALUES(?, 'admin', 'factory', '*', ?)`, userID, now); err != nil {
		return authseam.RecoverResult{}, err
	}
	if _, err := tx.Exec(`UPDATE recovery_key_meta SET salt_hex = ?, hash_hex = ?, rotated_at = ? WHERE id = 1`, hex.EncodeToString(newSalt), hex.EncodeToString(newHash), now); err != nil {
		return authseam.RecoverResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return authseam.RecoverResult{}, err
	}

	_, _ = s.audit.Append(userID, "admin", "admin_break_glass_recovery", userID, map[string]any{"key_rotated": true})
	_, _ = s.audit.CreateCheckpoint()
	return authseam.RecoverResult{PrincipalID: userID, NewRecoveryKey: newKey}, nil
}

func (s *service) Profile() (string, error) {
	db, err := s.store.DB()
	if err != nil {
		return "", err
	}
	var p string
	err = db.QueryRow(`SELECT profile FROM factory_config WHERE id = 1`).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return "solo", nil
	}
	return p, err
}

func (s *service) AllowSelfApproval() (bool, error) {
	p, err := s.Profile()
	if err != nil {
		return false, err
	}
	return p == "solo", nil
}

func (s *service) Login(userID string) (string, authseam.Session, error) {
	p, err := s.GetPrincipal(userID)
	if err != nil {
		return "", authseam.Session{}, err
	}
	if p == nil || !p.Enabled {
		_, _ = s.audit.Append(userID, "unknown", "login_failed", userID, map[string]any{"reason": "unknown_or_disabled"})
		return "", authseam.Session{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("unknown or disabled principal %q", userID))
	}

	raw := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, raw); err != nil {
		return "", authseam.Session{}, err
	}
	token := "faktri-tok-" + base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	tokenHash := hex.EncodeToString(sum[:])
	tokenID, _ := randomHex(8)
	now := time.Now().UTC()
	exp := now.Add(12 * time.Hour)

	db, err := s.store.DB()
	if err != nil {
		return "", authseam.Session{}, err
	}
	if _, err := db.Exec(`INSERT INTO sessions(token_id, token_hash, principal_id, expires_at, revoked, created_at) VALUES(?, ?, ?, ?, 0, ?)`,
		"ses_"+tokenID, tokenHash, userID, exp.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
		return "", authseam.Session{}, err
	}

	sess, err := s.VerifyToken(token)
	if err != nil {
		return "", authseam.Session{}, err
	}
	_, _ = s.audit.Append(userID, string(sess.Role), "login", userID, map[string]any{"token_id": sess.TokenID})
	return token, sess, nil
}

func (s *service) Logout(token string) error {
	if token == "" {
		return nil
	}
	sess, _ := s.VerifyToken(token)
	sum := sha256.Sum256([]byte(token))
	tokenHash := hex.EncodeToString(sum[:])
	db, err := s.store.DB()
	if err != nil {
		return err
	}
	if _, err := db.Exec(`UPDATE sessions SET revoked = 1 WHERE token_hash = ?`, tokenHash); err != nil {
		return err
	}
	if sess.PrincipalID != "" {
		_, _ = s.audit.Append(sess.PrincipalID, string(sess.Role), "logout", sess.PrincipalID, map[string]any{"token_id": sess.TokenID})
	}
	return nil
}

func (s *service) VerifyToken(token string) (authseam.Session, error) {
	if token == "" {
		return authseam.Session{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("empty session token"))
	}
	sum := sha256.Sum256([]byte(token))
	tokenHash := hex.EncodeToString(sum[:])
	db, err := s.store.DB()
	if err != nil {
		return authseam.Session{}, err
	}
	var tokenID, principalID, expStr string
	var revoked int
	err = db.QueryRow(`SELECT token_id, principal_id, expires_at, revoked FROM sessions WHERE token_hash = ?`, tokenHash).
		Scan(&tokenID, &principalID, &expStr, &revoked)
	if err != nil || revoked != 0 {
		return authseam.Session{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("invalid or revoked session"))
	}
	exp, err := time.Parse(time.RFC3339Nano, expStr)
	if err != nil || time.Now().UTC().After(exp) {
		return authseam.Session{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("session expired"))
	}
	p, err := s.GetPrincipal(principalID)
	if err != nil || p == nil || !p.Enabled {
		return authseam.Session{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("principal disabled or removed"))
	}
	prof, _ := s.Profile()
	topRole := authseam.RoleViewer
	for _, b := range p.Bindings {
		if authseam.RoleRank(b.Role) > authseam.RoleRank(topRole) {
			topRole = b.Role
		}
	}
	return authseam.Session{
		TokenID:     tokenID,
		PrincipalID: principalID,
		Profile:     prof,
		Role:        topRole,
		Bindings:    p.Bindings,
		ExpiresAt:   expStr,
	}, nil
}

func (s *service) CheckRole(principalID string, minRole authseam.Role, scopeType, scopeID string) (bool, error) {
	p, err := s.GetPrincipal(principalID)
	if err != nil || p == nil || !p.Enabled {
		return false, err
	}
	// Service identities can never hold approver or admin (N6).
	if p.Kind == "service" && authseam.RoleRank(minRole) >= authseam.RoleRank(authseam.RoleApprover) {
		return false, nil
	}
	wantRank := authseam.RoleRank(minRole)
	for _, b := range p.Bindings {
		if authseam.RoleRank(b.Role) < wantRank {
			continue
		}
		if b.ScopeType == "factory" && (b.ScopeID == "*" || b.ScopeID == "") {
			return true, nil
		}
		if b.ScopeType == scopeType && (b.ScopeID == scopeID || scopeID == "*") {
			return true, nil
		}
		// Bay-scoped role covers environments inside that bay if requested? No: env roles are stricter (N7).
	}
	return false, nil
}

func (s *service) CanApprove(approverID string, initiatorIDs ...string) (bool, bool, error) {
	if s.IsServiceID(approverID) {
		return false, false, nil
	}
	isSelf := false
	for _, initID := range initiatorIDs {
		if initID != "" && initID == approverID {
			isSelf = true
			break
		}
	}
	if !isSelf {
		return true, false, nil
	}
	allowSelf, err := s.AllowSelfApproval()
	if err != nil {
		return false, true, err
	}
	return allowSelf, true, nil
}

func (s *service) AddUser(actorID, userID, displayName string, role authseam.Role) error {
	if s.IsServiceID(userID) && authseam.RoleRank(role) >= authseam.RoleRank(authseam.RoleApprover) {
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("service identity %q cannot hold role %q (N6)", userID, role))
	}
	if !authseam.ValidRole(role) {
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("invalid role %q", role))
	}
	if displayName == "" {
		displayName = userID
	}
	kind := "human"
	if s.IsServiceID(userID) {
		kind = "service"
	}
	db, err := s.store.DB()
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := db.Exec(`INSERT INTO principals(id, display_name, kind, enabled, created_at) VALUES(?, ?, ?, 1, ?)`, userID, displayName, kind, now); err != nil {
		return err
	}
	if _, err := db.Exec(`INSERT INTO role_bindings(principal_id, role, scope_type, scope_id, created_at) VALUES(?, ?, 'factory', '*', ?)`, userID, string(role), now); err != nil {
		return err
	}
	_, _ = s.audit.Append(actorID, "admin", "user_add", userID, map[string]any{"role": role, "kind": kind})
	return nil
}

func (s *service) RemoveUser(actorID, userID string) error {
	db, err := s.store.DB()
	if err != nil {
		return err
	}
	if _, err := db.Exec(`DELETE FROM principals WHERE id = ?`, userID); err != nil {
		return err
	}
	_, _ = s.audit.Append(actorID, "admin", "user_rm", userID, nil)
	return nil
}

func (s *service) ListUsers() ([]authseam.Principal, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT id, display_name, kind, enabled, created_at FROM principals ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []authseam.Principal
	for rows.Next() {
		var p authseam.Principal
		var en int
		if err := rows.Scan(&p.ID, &p.DisplayName, &p.Kind, &en, &p.CreatedAt); err != nil {
			return nil, err
		}
		p.Enabled = en != 0
		list = append(list, p)
	}
	for i := range list {
		list[i].Bindings, _ = s.loadBindings(db, list[i].ID)
	}
	return list, rows.Err()
}

func (s *service) GetPrincipal(userID string) (*authseam.Principal, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	var p authseam.Principal
	var en int
	err = db.QueryRow(`SELECT id, display_name, kind, enabled, created_at FROM principals WHERE id = ?`, userID).
		Scan(&p.ID, &p.DisplayName, &p.Kind, &en, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.Enabled = en != 0
	p.Bindings, err = s.loadBindings(db, p.ID)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *service) loadBindings(db *sql.DB, principalID string) ([]authseam.RoleBinding, error) {
	rows, err := db.Query(`SELECT principal_id, role, scope_type, scope_id FROM role_bindings WHERE principal_id = ? ORDER BY scope_type, scope_id, role`, principalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []authseam.RoleBinding
	for rows.Next() {
		var b authseam.RoleBinding
		var r string
		if err := rows.Scan(&b.PrincipalID, &r, &b.ScopeType, &b.ScopeID); err != nil {
			return nil, err
		}
		b.Role = authseam.Role(r)
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *service) GrantRole(actorID, userID string, role authseam.Role, scopeType, scopeID string) error {
	if !authseam.ValidRole(role) {
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("invalid role %q", role))
	}
	if s.IsServiceID(userID) && authseam.RoleRank(role) >= authseam.RoleRank(authseam.RoleApprover) {
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("service identity %q cannot be granted %q (N6)", userID, role))
	}
	if scopeType == "" {
		scopeType = "factory"
	}
	if scopeID == "" {
		scopeID = "*"
	}
	db, err := s.store.DB()
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	kind := "human"
	if s.IsServiceID(userID) {
		kind = "service"
	}
	if _, err := db.Exec(`INSERT OR IGNORE INTO principals(id, display_name, kind, enabled, created_at) VALUES(?, ?, ?, 1, ?)`, userID, userID, kind, now); err != nil {
		return err
	}
	if _, err := db.Exec(`INSERT OR IGNORE INTO role_bindings(principal_id, role, scope_type, scope_id, created_at) VALUES(?, ?, ?, ?, ?)`, userID, string(role), scopeType, scopeID, now); err != nil {
		return err
	}
	_, _ = s.audit.Append(actorID, "admin", "role_grant", userID, map[string]any{"role": role, "scope_type": scopeType, "scope_id": scopeID})
	return nil
}

func (s *service) RevokeRole(actorID, userID string, role authseam.Role, scopeType, scopeID string) error {
	if scopeType == "" {
		scopeType = "factory"
	}
	if scopeID == "" {
		scopeID = "*"
	}
	db, err := s.store.DB()
	if err != nil {
		return err
	}
	if _, err := db.Exec(`DELETE FROM role_bindings WHERE principal_id = ? AND role = ? AND scope_type = ? AND scope_id = ?`, userID, string(role), scopeType, scopeID); err != nil {
		return err
	}
	_, _ = s.audit.Append(actorID, "admin", "role_revoke", userID, map[string]any{"role": role, "scope_type": scopeType, "scope_id": scopeID})
	return nil
}

func (s *service) LinkExternalID(actorID, userID, provider, externalID string) error {
	db, err := s.store.DB()
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := db.Exec(`INSERT OR REPLACE INTO principal_external_ids(principal_id, provider, external_id, created_at) VALUES(?, ?, ?, ?)`, userID, provider, externalID, now); err != nil {
		return err
	}
	_, _ = s.audit.Append(actorID, "admin", "external_id_link", userID, map[string]any{"provider": provider, "external_id": externalID})
	return nil
}

func (s *service) ResolveExternalID(provider, externalID string) (string, error) {
	db, err := s.store.DB()
	if err != nil {
		return "", err
	}
	var uid string
	err = db.QueryRow(`SELECT principal_id FROM principal_external_ids WHERE provider = ? AND external_id = ?`, provider, externalID).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return uid, err
}

func (s *service) EnsureServicePrincipal(serviceID string) error {
	if !s.IsServiceID(serviceID) {
		return fmt.Errorf("invalid service principal id %q (must start with svc_)", serviceID)
	}
	db, err := s.store.DB()
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = db.Exec(`INSERT OR IGNORE INTO principals(id, display_name, kind, enabled, created_at) VALUES(?, ?, 'service', 1, ?)`, serviceID, serviceID, now)
	return err
}
