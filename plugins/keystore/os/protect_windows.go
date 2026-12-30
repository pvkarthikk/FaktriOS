//go:build windows

package keystoreos

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

const cryptProtectUIForbidden = 0x1

type dataBlob struct {
	cbData uint32
	pbData *byte
}

var (
	crypt32              = syscall.NewLazyDLL("crypt32.dll")
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procCryptProtectData = crypt32.NewProc("CryptProtectData")
	procCryptUnprotect   = crypt32.NewProc("CryptUnprotectData")
	procLocalFree        = kernel32.NewProc("LocalFree")
)

func keystoreBackendName() string {
	return "windows-dpapi-aes256gcm"
}

func dpapiBlobPath(homeDir string) string {
	return filepath.Join(homeDir, "keystore.dpapi")
}

func bytesToBlob(b []byte) dataBlob {
	if len(b) == 0 {
		return dataBlob{}
	}
	return dataBlob{
		cbData: uint32(len(b)),
		pbData: &b[0],
	}
}

func blobToBytes(b dataBlob) []byte {
	if b.cbData == 0 || b.pbData == nil {
		return nil
	}
	out := make([]byte, b.cbData)
	copy(out, unsafe.Slice(b.pbData, b.cbData))
	return out
}

func dpapiProtect(plain []byte) ([]byte, error) {
	in := bytesToBlob(plain)
	var out dataBlob
	r, _, err := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&in)),
		0, // szDataDescr
		0, // pOptionalEntropy
		0, // pvReserved
		0, // pPromptStruct
		cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&out)),
	)
	if r == 0 {
		return nil, fmt.Errorf("CryptProtectData failed: %w", err)
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.pbData)))
	return blobToBytes(out), nil
}

func dpapiUnprotect(cipherBytes []byte) ([]byte, error) {
	in := bytesToBlob(cipherBytes)
	var out dataBlob
	r, _, err := procCryptUnprotect.Call(
		uintptr(unsafe.Pointer(&in)),
		0, // ppszDataDescr
		0, // pOptionalEntropy
		0, // pvReserved
		0, // pPromptStruct
		cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&out)),
	)
	if r == 0 {
		return nil, fmt.Errorf("CryptUnprotectData failed: %w", err)
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.pbData)))
	return blobToBytes(out), nil
}

func protectMasterKey(homeDir string, key []byte) error {
	protected, err := dpapiProtect(key)
	if err != nil {
		return fmt.Errorf("DPAPI protect keystore master key: %w", err)
	}
	return os.WriteFile(dpapiBlobPath(homeDir), protected, 0o600)
}

func unprotectMasterKey(homeDir string) ([]byte, error) {
	blob, err := os.ReadFile(dpapiBlobPath(homeDir))
	if err != nil {
		return nil, err
	}
	plain, err := dpapiUnprotect(blob)
	if err != nil {
		return nil, fmt.Errorf("DPAPI unprotect keystore master key: %w", err)
	}
	if len(plain) != 32 {
		return nil, fmt.Errorf("DPAPI keystore master key has unexpected length %d", len(plain))
	}
	return plain, nil
}
