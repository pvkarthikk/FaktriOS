package backupaesgcm

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	bkseam "github.com/pvkarthikk/FaktriOS/internal/seams/backup"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	auditchain "github.com/pvkarthikk/FaktriOS/plugins/audit/chain"
	authrbac "github.com/pvkarthikk/FaktriOS/plugins/auth/rbac"
	keystoreos "github.com/pvkarthikk/FaktriOS/plugins/keystore/os"
	redactdef "github.com/pvkarthikk/FaktriOS/plugins/redact/default"
	storesqlite "github.com/pvkarthikk/FaktriOS/plugins/store/sqlite"
)

func TestP0_13_CorruptStagedRestoreLeavesLiveDBUntouched(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FAKTRI_HOME", home)
	ctx := cordis.New()
	t.Cleanup(ctx.Dispose)
	for _, p := range []cordis.Plugin{
		storesqlite.Plugin,
		keystoreos.Plugin,
		redactdef.Plugin,
		auditchain.Plugin,
		authrbac.Plugin,
		Plugin,
	} {
		if _, err := ctx.Plugin(p, nil); err != nil {
			t.Fatalf("mount %s: %v", p.Name(), err)
		}
	}
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	bk, _ := cordis.MustUse[bkseam.Service](ctx, bkseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	_, _ = au.InitAdmin("usr_admin", "solo")
	_, _ = aud.Append("usr_admin", "admin", "sentinel_event", "live", map[string]any{"keep": true})

	// Build a legitimately encrypted archive whose DBBytes are corrupted non-SQLite garbage.
	pass := "strong-passphrase"
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	key := deriveKey(pass, salt)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, gcm.NonceSize())
	_, _ = rand.Read(nonce)
	plain, _ := json.Marshal(archivePayload{
		Epoch:   1,
		DBBytes: []byte("corrupted-not-sqlite"),
	})
	ct := gcm.Seal(nil, nonce, plain, nil)
	envBytes, _ := json.Marshal(archiveEnvelope{
		Version:   "faktri.backup/v1",
		KDF:       "argon2id-aes256gcm",
		SaltHex:   hex.EncodeToString(salt),
		NonceHex:  hex.EncodeToString(nonce),
		CipherHex: hex.EncodeToString(ct),
	})
	badArchive := filepath.Join(t.TempDir(), "corrupt.enc")
	if err := os.WriteFile(badArchive, envBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := bk.Restore(badArchive, pass, "usr_admin", bkseam.RestoreOptions{ConfirmStateRollback: true})
	if err == nil || !strings.Contains(err.Error(), "staged restore validation failed") {
		t.Fatalf("P0.13 expected staged restore validation failure, got %v", err)
	}
	// Live DB must still be intact and contain sentinel_event!
	db, err := st.DB()
	if err != nil {
		t.Fatalf("live DB unreadable after rejected restore: %v", err)
	}
	var cnt int
	if err := db.QueryRow(`SELECT COUNT(1) FROM audit_events WHERE action = 'sentinel_event'`).Scan(&cnt); err != nil || cnt != 1 {
		t.Fatalf("P0.13 live DB corrupted/lost sentinel event: cnt=%d err=%v", cnt, err)
	}
}
