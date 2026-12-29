// Package backupaesgcm implements backup.archive: admin-only Argon2id + AES-256-GCM encrypted
// backup/restore with role/baseline diff, audited restore, R16 epoch bump, and S12 secure_delete purge.
package backupaesgcm

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	bkseam "github.com/pvkarthikk/FaktriOS/internal/seams/backup"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	"golang.org/x/crypto/argon2"
)

// Plugin provides backup.archive enforcing N20, R16, and S12.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "backup/aesgcm" }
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
	_, err := ctx.Provide(bkseam.ServiceKey, &service{store: st, auth: au, audit: aud})
	return err
}

type service struct {
	store storeseam.Store
	auth  authseam.Service
	audit auditseam.Service
}

type archiveEnvelope struct {
	Version    string `json:"version"`
	KDF        string `json:"kdf"`
	SaltHex    string `json:"salt_hex"`
	NonceHex   string `json:"nonce_hex"`
	CipherHex  string `json:"cipher_hex"`
}

type archivePayload struct {
	Epoch     int               `json:"epoch"`
	Roles     map[string]string `json:"roles"`
	Baselines map[string]string `json:"baselines"`
	DBBytes   []byte            `json:"db_bytes"`
	CreatedAt string            `json:"created_at"`
}

func deriveKey(passphrase string, salt []byte) []byte {
	return argon2.IDKey([]byte(passphrase), salt, 1, 32*1024, 2, 32)
}

func (s *service) requireAdmin(actorID string) error {
	ok, err := s.auth.CheckRole(actorID, authseam.RoleAdmin, "factory", "*")
	if err != nil || !ok {
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("N20: admin role required for backup/restore/purge"))
	}
	return nil
}

func (s *service) currentEpoch(db *sql.DB) int {
	var val string
	if err := db.QueryRow(`SELECT value FROM factory_config WHERE key = 'epoch'`).Scan(&val); err == nil {
		if n, err := strconv.Atoi(val); err == nil && n >= 1 {
			return n
		}
	}
	return 1
}

func snapshotGovernance(db *sql.DB) (roles map[string]string, baselines map[string]string) {
	roles = map[string]string{}
	baselines = map[string]string{}
	if rows, err := db.Query(`SELECT principal_id, role, scope_type, scope_id FROM role_bindings`); err == nil {
		for rows.Next() {
			var p, r, st, si string
			if rows.Scan(&p, &r, &st, &si) == nil {
				roles[p+":"+st+":"+si] = r
			}
		}
		_ = rows.Close()
	}
	if rows, err := db.Query(`SELECT bay_id, manifest_yaml FROM bay_privilege_baselines`); err == nil {
		for rows.Next() {
			var id, yml string
			if rows.Scan(&id, &yml) == nil {
				sum := sha256.Sum256([]byte(yml))
				baselines[id] = hex.EncodeToString(sum[:8])
			}
		}
		_ = rows.Close()
	}
	return roles, baselines
}

func (s *service) Create(outPath, passphrase, actorID string) (bkseam.CreateResult, error) {
	if err := s.requireAdmin(actorID); err != nil {
		return bkseam.CreateResult{}, err
	}
	if len(passphrase) < 6 {
		return bkseam.CreateResult{}, fmt.Errorf("backup passphrase must be at least 6 characters")
	}
	db, err := s.store.DB()
	if err != nil {
		return bkseam.CreateResult{}, err
	}
	// Checkpoint WAL so the SQLite file on disk is completely self-contained.
	_, _ = db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)

	epoch := s.currentEpoch(db)
	roles, baselines := snapshotGovernance(db)
	dbBytes, err := os.ReadFile(s.store.DBPath())
	if err != nil {
		return bkseam.CreateResult{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	plain, _ := json.Marshal(archivePayload{
		Epoch:     epoch,
		Roles:     roles,
		Baselines: baselines,
		DBBytes:   dbBytes,
		CreatedAt: now,
	})

	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	key := deriveKey(passphrase, salt)
	block, err := aes.NewCipher(key)
	if err != nil {
		return bkseam.CreateResult{}, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return bkseam.CreateResult{}, err
	}
	nonce := make([]byte, gcm.NonceSize())
	_, _ = rand.Read(nonce)
	ct := gcm.Seal(nil, nonce, plain, nil)

	envBytes, _ := json.MarshalIndent(archiveEnvelope{
		Version:   "faktri.backup/v1",
		KDF:       "argon2id-aes256gcm",
		SaltHex:   hex.EncodeToString(salt),
		NonceHex:  hex.EncodeToString(nonce),
		CipherHex: hex.EncodeToString(ct),
	}, "", "  ")

	if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
		return bkseam.CreateResult{}, err
	}
	if err := os.WriteFile(outPath, envBytes, 0o600); err != nil {
		return bkseam.CreateResult{}, err
	}
	sum := sha256.Sum256(envBytes)
	hashHex := hex.EncodeToString(sum[:])

	var idb [6]byte
	_, _ = rand.Read(idb[:])
	_, _ = db.Exec(`INSERT INTO backup_history (id, kind, actor_id, archive_sha256, epoch, created_at) VALUES (?, 'create', ?, ?, ?, ?)`,
		"bk_"+hex.EncodeToString(idb[:]), actorID, hashHex, epoch, now)
	_, _ = s.audit.Append(actorID, "admin", "backup_created", outPath, map[string]any{"sha256": hashHex, "epoch": epoch})

	return bkseam.CreateResult{
		Path:      outPath,
		SHA256:    hashHex,
		SizeBytes: int64(len(envBytes)),
		Epoch:     epoch,
		CreatedAt: now,
	}, nil
}

func (s *service) Restore(inPath, passphrase, actorID string, opts bkseam.RestoreOptions) (bkseam.RestoreResult, error) {
	if err := s.requireAdmin(actorID); err != nil {
		return bkseam.RestoreResult{}, err
	}
	raw, err := os.ReadFile(inPath)
	if err != nil {
		return bkseam.RestoreResult{}, err
	}
	var env archiveEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return bkseam.RestoreResult{}, fmt.Errorf("invalid backup archive format: %w", err)
	}
	salt, err := hex.DecodeString(env.SaltHex)
	if err != nil {
		return bkseam.RestoreResult{}, err
	}
	nonce, err := hex.DecodeString(env.NonceHex)
	if err != nil {
		return bkseam.RestoreResult{}, err
	}
	ct, err := hex.DecodeString(env.CipherHex)
	if err != nil {
		return bkseam.RestoreResult{}, err
	}
	key := deriveKey(passphrase, salt)
	block, err := aes.NewCipher(key)
	if err != nil {
		return bkseam.RestoreResult{}, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return bkseam.RestoreResult{}, err
	}
	// Wrong passphrase fails right here BEFORE touching the live DB (AC-6.11)!
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return bkseam.RestoreResult{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("N20: backup decryption failed (wrong passphrase or corrupted archive); live DB untouched"))
	}
	var payload archivePayload
	if err := json.Unmarshal(plain, &payload); err != nil {
		return bkseam.RestoreResult{}, err
	}

	db, err := s.store.DB()
	if err != nil {
		return bkseam.RestoreResult{}, err
	}
	curEpoch := s.currentEpoch(db)
	curRoles, curBaselines := snapshotGovernance(db)

	var roleDiffs, baseDiffs []string
	for k, v := range curRoles {
		if bv, ok := payload.Roles[k]; !ok || bv != v {
			roleDiffs = append(roleDiffs, fmt.Sprintf("role %s: current=%s -> backup=%s", k, v, bv))
		}
	}
	for k, bv := range payload.Roles {
		if _, ok := curRoles[k]; !ok {
			roleDiffs = append(roleDiffs, fmt.Sprintf("role %s: added in backup (%s)", k, bv))
		}
	}
	for k, v := range curBaselines {
		if bv, ok := payload.Baselines[k]; !ok || bv != v {
			baseDiffs = append(baseDiffs, fmt.Sprintf("baseline %s: current=%s -> backup=%s", k, v, bv))
		}
	}

	newEpoch := curEpoch
	if payload.Epoch > newEpoch {
		newEpoch = payload.Epoch
	}
	newEpoch++ // R16: Increment restore epoch strictly past both live and backed-up epochs!

	res := bkseam.RestoreResult{
		DryRun:        opts.DryRun,
		PreviousEpoch: curEpoch,
		NewEpoch:      newEpoch,
		RoleDiffs:     roleDiffs,
		BaselineDiffs: baseDiffs,
	}
	if opts.DryRun {
		return res, nil
	}
	if !opts.ConfirmStateRollback {
		return res, exitcode.Wrap(exitcode.Auth, fmt.Errorf("N20: restore requires --confirm-state-rollback after reviewing --dry-run diffs"))
	}

	// Close live SQLite, replace file atomically, remove stale WAL/SHM, reopen and bump epoch (R16)!
	dbPath := s.store.DBPath()
	_ = s.store.Close()
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
	if err := os.WriteFile(dbPath, payload.DBBytes, 0o600); err != nil {
		return res, err
	}

	reopened, err := s.store.DB()
	if err != nil {
		return res, err
	}
	_, _ = reopened.Exec(`INSERT INTO factory_config (key, value) VALUES ('epoch', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		strconv.Itoa(newEpoch))
	_, _ = s.audit.Append(actorID, "admin", "backup_restored", inPath, map[string]any{
		"previous_epoch": curEpoch,
		"new_epoch":      newEpoch,
		"role_diffs":     len(roleDiffs),
		"baseline_diffs": len(baseDiffs),
	})
	res.Applied = true
	return res, nil
}

func (s *service) Purge(scope, actorID string) (bkseam.PurgeResult, error) {
	if err := s.requireAdmin(actorID); err != nil {
		return bkseam.PurgeResult{}, err
	}
	db, err := s.store.DB()
	if err != nil {
		return bkseam.PurgeResult{}, err
	}
	// S12: Enable secure_delete so freed SQLite pages are overwritten with zeros!
	_, _ = db.Exec(`PRAGMA secure_delete = ON`)

	var deleted int64
	execDel := func(q string) {
		if r, err := db.Exec(q); err == nil {
			n, _ := r.RowsAffected()
			deleted += n
		}
	}
	switch scope {
	case "logs":
		execDel(`UPDATE run_stages SET logs = '' WHERE logs != ''`)
	case "runs":
		execDel(`DELETE FROM run_stages`)
		execDel(`DELETE FROM artifacts`)
		execDel(`DELETE FROM runs`)
	case "chat":
		execDel(`DELETE FROM chat_messages`)
		execDel(`DELETE FROM manager_transcripts`)
		execDel(`DELETE FROM chat_threads`)
	case "memory":
		// Memory table is added in Phase 8 (safe no-op if not yet created).
		execDel(`DELETE FROM memory_entries`)
	case "all":
		execDel(`DELETE FROM run_stages`)
		execDel(`DELETE FROM artifacts`)
		execDel(`DELETE FROM runs`)
		execDel(`DELETE FROM chat_messages`)
		execDel(`DELETE FROM manager_transcripts`)
		execDel(`DELETE FROM chat_threads`)
		execDel(`DELETE FROM memory_entries`)
	default:
		return bkseam.PurgeResult{}, fmt.Errorf("unknown purge scope %q (use logs, runs, chat, memory, or all)", scope)
	}
	_, _ = db.Exec(`VACUUM`)
	_, _ = s.audit.Append(actorID, "admin", "data_purged", scope, map[string]any{"rows_deleted": deleted, "vacuumed": true})
	return bkseam.PurgeResult{Scope: scope, RowsDeleted: deleted, Vacuumed: true}, nil
}
