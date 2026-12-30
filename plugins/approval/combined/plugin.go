// Package approvalcombined implements the Sealed approval.service Cordis plugin (R1, R13, S16, N7).
package approvalcombined

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin provides the Sealed approval.service managing digest-bound combined reviews.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "approval/combined" }
func (plugin) Sealed() bool { return true }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, err := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	if err != nil {
		return err
	}
	authSvc, err := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	if err != nil {
		return err
	}
	aud, err := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	if err != nil {
		return err
	}
	_, err = ctx.Provide(appseam.ServiceKey, &service{store: st, auth: authSvc, audit: aud})
	return err
}

type service struct {
	store storeseam.Store
	auth  authseam.Service
	audit auditseam.Service
}

func newID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func (s *service) CreateCombined(req appseam.CreateRequest) (appseam.Approval, error) {
	db, err := s.store.DB()
	if err != nil {
		return appseam.Approval{}, err
	}
	if req.Kind == "" {
		req.Kind = appseam.SubjectRunReview
	}
	if !appseam.IsValidSubjectKind(req.Kind) {
		return appseam.Approval{}, exitcode.Wrap(exitcode.Manifest, fmt.Errorf("invalid approval subject kind %q", req.Kind))
	}
	ttl := req.TTL
	if ttl <= 0 {
		ttl = 72 * time.Hour
	}
	now := time.Now().UTC()
	exp := now.Add(ttl)
	id := newID("apr")
	ppJSON, _ := json.Marshal(req.ProtectedPaths)
	initJSON, _ := json.Marshal(req.InitiatorIDs)
	arJSON, _ := json.Marshal(req.AuthorizedRoles)
	mbJSON, _ := json.Marshal(req.MemberBays)

	_, err = db.Exec(`INSERT INTO approvals
		(id, run_id, bay_id, environment, kind, status, bound_digest, protected_paths_json, initiator_ids_json, authorized_roles_json, member_bays_json, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, 'pending', ?, ?, ?, ?, ?, ?, ?)`,
		id, req.RunID, req.BayID, req.Environment, req.Kind, req.BoundDigest,
		string(ppJSON), string(initJSON), string(arJSON), string(mbJSON), exp.Format(time.RFC3339), now.Format(time.RFC3339))
	if err != nil {
		return appseam.Approval{}, err
	}
	_, _ = s.audit.Append("svc_engine", "service", "approval_created", id, map[string]any{
		"run_id":           req.RunID,
		"bay_id":           req.BayID,
		"kind":             req.Kind,
		"bound_digest":     req.BoundDigest,
		"authorized_roles": req.AuthorizedRoles,
		"member_bays":      req.MemberBays,
	})
	return appseam.Approval{
		ID:              id,
		RunID:           req.RunID,
		BayID:           req.BayID,
		Environment:     req.Environment,
		Kind:            req.Kind,
		Status:          "pending",
		BoundDigest:     req.BoundDigest,
		ProtectedPaths:  req.ProtectedPaths,
		InitiatorIDs:    req.InitiatorIDs,
		AuthorizedRoles: req.AuthorizedRoles,
		MemberBays:      req.MemberBays,
		ExpiresAt:       exp.Format(time.RFC3339),
		CreatedAt:       now.Format(time.RFC3339),
	}, nil
}

const approvalSelectCols = `id, run_id, bay_id, environment, kind, status, bound_digest, protected_paths_json, initiator_ids_json, authorized_roles_json, member_bays_json, decided_by, approver_role, auth_method, self_approved, note, expires_at, created_at, decided_at`

func (s *service) Get(approvalID string) (*appseam.Approval, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	return scanApproval(db.QueryRow(`SELECT `+approvalSelectCols+`
		FROM approvals WHERE id = ? OR run_id = ? ORDER BY created_at DESC LIMIT 1`, approvalID, approvalID))
}

func (s *service) GetForRun(runID string) (*appseam.Approval, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	return scanApproval(db.QueryRow(`SELECT `+approvalSelectCols+`
		FROM approvals WHERE run_id = ? ORDER BY created_at DESC LIMIT 1`, runID))
}

func scanApproval(row *sql.Row) (*appseam.Approval, error) {
	var a appseam.Approval
	var ppJSON, initJSON, arJSON, mbJSON string
	var selfI int
	err := row.Scan(&a.ID, &a.RunID, &a.BayID, &a.Environment, &a.Kind, &a.Status,
		&a.BoundDigest, &ppJSON, &initJSON, &arJSON, &mbJSON,
		&a.DecidedBy, &a.ApproverRole, &a.AuthMethod, &selfI, &a.Note, &a.ExpiresAt, &a.CreatedAt, &a.DecidedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(ppJSON), &a.ProtectedPaths)
	_ = json.Unmarshal([]byte(initJSON), &a.InitiatorIDs)
	_ = json.Unmarshal([]byte(arJSON), &a.AuthorizedRoles)
	_ = json.Unmarshal([]byte(mbJSON), &a.MemberBays)
	a.SelfApproved = selfI == 1
	return &a, nil
}

func (s *service) List(bayID, status string) ([]appseam.Approval, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	q := `SELECT ` + approvalSelectCols + ` FROM approvals WHERE 1=1`
	var args []any
	if bayID != "" {
		q += ` AND bay_id = ?`
		args = append(args, bayID)
	}
	if status != "" {
		q += ` AND status = ?`
		args = append(args, status)
	}
	q += ` ORDER BY created_at DESC`
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []appseam.Approval
	for rows.Next() {
		var a appseam.Approval
		var ppJSON, initJSON, arJSON, mbJSON string
		var selfI int
		if err := rows.Scan(&a.ID, &a.RunID, &a.BayID, &a.Environment, &a.Kind, &a.Status,
			&a.BoundDigest, &ppJSON, &initJSON, &arJSON, &mbJSON,
			&a.DecidedBy, &a.ApproverRole, &a.AuthMethod, &selfI, &a.Note, &a.ExpiresAt, &a.CreatedAt, &a.DecidedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(ppJSON), &a.ProtectedPaths)
		_ = json.Unmarshal([]byte(initJSON), &a.InitiatorIDs)
		_ = json.Unmarshal([]byte(arJSON), &a.AuthorizedRoles)
		_ = json.Unmarshal([]byte(mbJSON), &a.MemberBays)
		a.SelfApproved = selfI == 1
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *service) memberBaysForChangeSet(db *sql.DB, a *appseam.Approval) []string {
	if len(a.MemberBays) > 0 {
		return a.MemberBays
	}
	var bays []string
	rows, err := db.Query(`SELECT bay_id FROM changeset_members WHERE changeset_id = ? ORDER BY order_index ASC`, a.RunID)
	if err == nil {
		for rows.Next() {
			var b string
			if rows.Scan(&b) == nil && b != "" {
				bays = append(bays, b)
			}
		}
		_ = rows.Close()
	}
	if len(bays) == 0 && a.BayID != "" {
		bays = []string{a.BayID}
	}
	return bays
}

func (s *service) Decide(approvalID, boundDigest, actorID string, approve bool, note string) (appseam.Approval, error) {
	db, err := s.store.DB()
	if err != nil {
		return appseam.Approval{}, err
	}
	a, err := s.Get(approvalID)
	if err != nil {
		return appseam.Approval{}, err
	}
	if a == nil {
		return appseam.Approval{}, fmt.Errorf("approval %q not found", approvalID)
	}
	if s.auth.IsServiceID(actorID) {
		return appseam.Approval{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("service identity %q cannot decide approvals (N6)", actorID))
	}

	// Check scoped RBAC (N7): linked change sets require approver role on EVERY member bay;
	// ordinary reviews check environment scope if set, else bay scope.
	if appseam.IsChangeSetKind(a.Kind) {
		for _, bayID := range s.memberBaysForChangeSet(db, a) {
			ok, err := s.auth.CheckRole(actorID, authseam.RoleApprover, "bay", bayID)
			if err != nil || !ok {
				return appseam.Approval{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("principal %q lacks approver role on changeset member bay:%s (N7/G6)", actorID, bayID))
			}
		}
	} else {
		scopeType, scopeID := "bay", a.BayID
		if a.Environment != "" {
			scopeType = "environment"
			scopeID = a.BayID + "/" + a.Environment
		}
		ok, err := s.auth.CheckRole(actorID, authseam.RoleApprover, scopeType, scopeID)
		if err != nil || !ok {
			return appseam.Approval{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("principal %q lacks approver role on %s:%s (N7)", actorID, scopeType, scopeID))
		}
	}

	approverRole := "approver"
	if ok, _ := s.auth.CheckRole(actorID, authseam.RoleAdmin, "bay", a.BayID); ok {
		approverRole = "admin"
	}

	// Check expiry (S16, Q3).
	if exp, err := time.Parse(time.RFC3339, a.ExpiresAt); err == nil && time.Now().UTC().After(exp) {
		_, _ = db.Exec(`UPDATE approvals SET status = 'expired' WHERE id = ?`, a.ID)
		return appseam.Approval{}, exitcode.Wrap(exitcode.Auth, appseam.ErrExpired)
	}
	if a.Status != "pending" {
		return appseam.Approval{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("approval %s is already %s", a.ID, a.Status))
	}

	// Check bound_digest match (S16 -> 409 Conflict / exit 4).
	if boundDigest != "" && boundDigest != a.BoundDigest {
		return appseam.Approval{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("%w: supplied %s != expected %s", appseam.ErrDigestConflict, boundDigest, a.BoundDigest))
	}

	// Check self-approval:
	// - SPEC-12 / G6 / S21: linked change-set members require independent non-self approval in BOTH solo and team profiles.
	// - Ordinary work: allowed in solo with audit flag; forbidden in team profile.
	selfApproved := false
	if approve {
		if appseam.IsChangeSetKind(a.Kind) {
			for _, initID := range a.InitiatorIDs {
				if initID != "" && initID == actorID {
					return appseam.Approval{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("403 self_approval_forbidden: linked change set requires independent review in both solo and team profiles (SPEC-12/G6)"))
				}
			}
		} else {
			allowed, isSelf, err := s.auth.CanApprove(actorID, a.InitiatorIDs...)
			if err != nil {
				return appseam.Approval{}, err
			}
			if !allowed {
				return appseam.Approval{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("403 self_approval_forbidden: self-approval denied for %q under team profile (R1/R13)", actorID))
			}
			if isSelf {
				selfApproved = true
				note = stringsTrimNote(note, "self_approved=true")
			}
		}
	}

	status := "rejected"
	if approve {
		status = "approved"
	}
	selfI := 0
	if selfApproved {
		selfI = 1
	}
	authMethod := "cli-session"
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`UPDATE approvals SET status = ?, decided_by = ?, approver_role = ?, auth_method = ?, self_approved = ?, note = ?, decided_at = ? WHERE id = ?`,
		status, actorID, approverRole, authMethod, selfI, note, now, a.ID); err != nil {
		return appseam.Approval{}, err
	}
	a.Status = status
	a.DecidedBy = actorID
	a.ApproverRole = approverRole
	a.AuthMethod = authMethod
	a.SelfApproved = selfApproved
	a.Note = note
	a.DecidedAt = now

	_, _ = s.audit.Append(actorID, approverRole, "approval_"+status, a.ID, map[string]any{
		"run_id":        a.RunID,
		"bay_id":        a.BayID,
		"kind":          a.Kind,
		"bound_digest":  a.BoundDigest,
		"self_approved": selfApproved,
		"auth_method":   authMethod,
		"note":          note,
	})
	return *a, nil
}

func stringsTrimNote(note, suffix string) string {
	if note == "" {
		return suffix
	}
	return note + " (" + suffix + ")"
}

func (s *service) VerifyBound(approvalID, expectedDigest string) error {
	a, err := s.Get(approvalID)
	if err != nil {
		return err
	}
	if a == nil {
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("approval %q not found", approvalID))
	}
	if exp, err := time.Parse(time.RFC3339, a.ExpiresAt); err == nil && time.Now().UTC().After(exp) {
		return exitcode.Wrap(exitcode.Auth, appseam.ErrExpired)
	}
	if a.Status != "approved" {
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("approval %s is %s, not approved", a.ID, a.Status))
	}
	if expectedDigest != "" && a.BoundDigest != expectedDigest {
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("%w: artifact digest changed since approval", appseam.ErrDigestConflict))
	}
	return nil
}

// VerifyBoundForRole verifies both the exact bound_digest and that role is authorized by the approval (SPEC-31).
func (s *service) VerifyBoundForRole(approvalID, expectedDigest, role string) error {
	if err := s.VerifyBound(approvalID, expectedDigest); err != nil {
		return err
	}
	a, err := s.Get(approvalID)
	if err != nil || a == nil {
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("approval %q not found", approvalID))
	}
	if role != "" && len(a.AuthorizedRoles) > 0 {
		ok := false
		for _, r := range a.AuthorizedRoles {
			if r == role || r == "*" {
				ok = true
				break
			}
		}
		if !ok {
			return exitcode.Wrap(exitcode.Auth, fmt.Errorf("%w: role %q not in authorized_roles %v", appseam.ErrRoleNotAuthorized, role, a.AuthorizedRoles))
		}
	}
	return nil
}

func (s *service) UpdateDigest(approvalID, newDigest string) error {
	db, err := s.store.DB()
	if err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE approvals SET bound_digest = ? WHERE id = ?`, newDigest, approvalID)
	return err
}

func (s *service) ExpireStale() (int, error) {
	db, err := s.store.DB()
	if err != nil {
		return 0, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := db.Exec(`UPDATE approvals SET status = 'expired' WHERE status = 'pending' AND expires_at < ?`, now)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
