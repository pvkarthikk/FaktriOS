//go:build !windows

package keystoreos

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/crypto/argon2"
)

const (
	unixKeyFile    = "keystore.key"
	unixEncKeyFile = "keystore.key.enc"
)

func keystoreBackendName() string {
	if os.Getenv("FAKTRI_KEYSTORE_PASSPHRASE") != "" {
		return "argon2id-aes256gcm"
	}
	return "file-aes256gcm-0600"
}

func derivePassphraseKey(passphrase string, salt []byte) []byte {
	return argon2.IDKey([]byte(passphrase), salt, 1, 32*1024, 2, 32)
}

func protectMasterKey(homeDir string, key []byte) error {
	if pass := os.Getenv("FAKTRI_KEYSTORE_PASSPHRASE"); pass != "" {
		salt := make([]byte, 16)
		if _, err := io.ReadFull(rand.Reader, salt); err != nil {
			return err
		}
		wrapKey := derivePassphraseKey(pass, salt)
		block, err := aes.NewCipher(wrapKey)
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
		out := append(salt, gcm.Seal(nonce, nonce, key, nil)...)
		p := filepath.Join(homeDir, unixEncKeyFile)
		if err := os.WriteFile(p, out, 0o600); err != nil {
			return fmt.Errorf("write encrypted keystore master key: %w", err)
		}
		_ = os.Chmod(p, 0o600)
		// Remove legacy plaintext key if present.
		_ = os.Remove(filepath.Join(homeDir, unixKeyFile))
		return nil
	}

	p := filepath.Join(homeDir, unixKeyFile)
	if err := os.WriteFile(p, key, 0o600); err != nil {
		return fmt.Errorf("write keystore master key: %w", err)
	}
	_ = os.Chmod(p, 0o600)
	return nil
}

func unprotectMasterKey(homeDir string) ([]byte, error) {
	if pass := os.Getenv("FAKTRI_KEYSTORE_PASSPHRASE"); pass != "" {
		p := filepath.Join(homeDir, unixEncKeyFile)
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		if len(raw) < 16+12 {
			return nil, errors.New("corrupt encrypted keystore master key")
		}
		salt := raw[:16]
		rest := raw[16:]
		wrapKey := derivePassphraseKey(pass, salt)
		block, err := aes.NewCipher(wrapKey)
		if err != nil {
			return nil, err
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		ns := gcm.NonceSize()
		if len(rest) < ns {
			return nil, errors.New("corrupt encrypted keystore nonce")
		}
		plain, err := gcm.Open(nil, rest[:ns], rest[ns:], nil)
		if err != nil {
			return nil, fmt.Errorf("decrypt keystore master key (wrong FAKTRI_KEYSTORE_PASSPHRASE?): %w", err)
		}
		if len(plain) != 32 {
			return nil, fmt.Errorf("decrypted keystore master key has invalid length %d", len(plain))
		}
		return plain, nil
	}

	p := filepath.Join(homeDir, unixKeyFile)
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	if len(raw) != 32 {
		return nil, fmt.Errorf("keystore master key has invalid length %d", len(raw))
	}
	return raw, nil
}
