// Package keystoreos implements the keystore.store Cordis plugin using AES-256-GCM
// encrypted storage protected with 0600 permissions under <home> (S6, N21).
package keystoreos

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin provides keystore.store.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "keystore/os" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(storeseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, err := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	if err != nil {
		return err
	}
	_, err = ctx.Provide(ksseam.ServiceKey, &fileKeystore{store: st})
	return err
}

type fileKeystore struct {
	mu    sync.Mutex
	store storeseam.Store
}

func (k *fileKeystore) keyFile() string  { return filepath.Join(k.store.HomeDir(), "keystore.key") }
func (k *fileKeystore) dataFile() string { return filepath.Join(k.store.HomeDir(), "keystore.enc") }

func (k *fileKeystore) loadMasterKeyLocked() ([]byte, error) {
	if err := k.store.EnsureHome(); err != nil {
		return nil, err
	}
	kf := k.keyFile()
	if raw, err := os.ReadFile(kf); err == nil && len(raw) == 32 {
		return raw, nil
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(kf, key, 0o600); err != nil {
		return nil, fmt.Errorf("write keystore master key: %w", err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(kf, 0o600)
	}
	return key, nil
}

func (k *fileKeystore) readMapLocked() (map[string]string, error) {
	df := k.dataFile()
	enc, err := os.ReadFile(df)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	key, err := k.loadMasterKeyLocked()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(enc) < ns {
		return nil, errors.New("corrupt keystore archive")
	}
	plain, err := gcm.Open(nil, enc[:ns], enc[ns:], nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt keystore: %w", err)
	}
	var m map[string]string
	if err := json.Unmarshal(plain, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]string{}
	}
	return m, nil
}

func (k *fileKeystore) writeMapLocked(m map[string]string) error {
	key, err := k.loadMasterKeyLocked()
	if err != nil {
		return err
	}
	plain, err := json.Marshal(m)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return err
	}
	out := gcm.Seal(nonce, nonce, plain, nil)
	df := k.dataFile()
	if err := os.WriteFile(df, out, 0o600); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(df, 0o600)
	}
	return nil
}

func (k *fileKeystore) Get(name string) ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	m, err := k.readMapLocked()
	if err != nil {
		return nil, err
	}
	b64, ok := m[name]
	if !ok {
		return nil, os.ErrNotExist
	}
	return base64.StdEncoding.DecodeString(b64)
}

func (k *fileKeystore) Set(name string, val []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	m, err := k.readMapLocked()
	if err != nil {
		return err
	}
	m[name] = base64.StdEncoding.EncodeToString(val)
	return k.writeMapLocked(m)
}

func (k *fileKeystore) Delete(name string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	m, err := k.readMapLocked()
	if err != nil {
		return err
	}
	delete(m, name)
	return k.writeMapLocked(m)
}

func (k *fileKeystore) Has(name string) bool {
	_, err := k.Get(name)
	return err == nil
}
