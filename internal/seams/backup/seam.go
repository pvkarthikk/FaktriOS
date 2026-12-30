// Package backup defines the backup.archive & data purge capability seam (N20, R16, S12).
package backup

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the encrypted backup/restore and secure purge service inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "backup.archive"

// CreateResult summarizes an AES-256-GCM encrypted backup archive.
type CreateResult struct {
	Path      string `json:"path"`
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
	Epoch     int    `json:"epoch"`
	CreatedAt string `json:"created_at"`
}

// RestoreOptions controls dry-run inspection and explicit rollback confirmation.
type RestoreOptions struct {
	DryRun               bool
	ConfirmStateRollback bool
}

// RestoreResult reports role/baseline diffs and the bumped post-restore epoch (R16).
type RestoreResult struct {
	Applied            bool     `json:"applied"`
	DryRun             bool     `json:"dry_run"`
	PreviousEpoch      int      `json:"previous_epoch"`
	NewEpoch           int      `json:"new_epoch"`
	RollbackBackupPath string   `json:"rollback_backup_path,omitempty"`
	RoleDiffs          []string `json:"role_diffs"`
	BaselineDiffs      []string `json:"baseline_diffs"`
}

// PurgeResult summarizes a secure_delete + VACUUM purge operation (S12).
type PurgeResult struct {
	Scope       string `json:"scope"` // "runs", "logs", "chat", "memory", "all"
	RowsDeleted int64  `json:"rows_deleted"`
	Vacuumed    bool   `json:"vacuumed"`
}

// Service manages encrypted admin-only backups, audited restores with epoch bumps, and secure purges.
type Service interface {
	Create(outPath, passphrase, actorID string) (CreateResult, error)
	Restore(inPath, passphrase, actorID string, opts RestoreOptions) (RestoreResult, error)
	Purge(scope, actorID string) (PurgeResult, error)
}
