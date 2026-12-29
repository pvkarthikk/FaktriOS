//go:build windows

package apihttp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os/user"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
)

func ipcAddress(homeDir string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(homeDir)))
	return `\\.\pipe\faktri-` + hex.EncodeToString(sum[:8])
}

func listenIPC(homeDir string) (net.Listener, string, error) {
	addr := ipcAddress(homeDir)
	cfg := &winio.PipeConfig{
		MessageMode:      false,
		InputBufferSize:  65536,
		OutputBufferSize: 65536,
	}
	// Restrict Named Pipe DACL to SYSTEM + owning user SID (S1, F17).
	if u, err := user.Current(); err == nil && strings.HasPrefix(u.Uid, "S-") {
		cfg.SecurityDescriptor = fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GA;;;%s)", u.Uid)
	}
	ln, err := winio.ListenPipe(addr, cfg)
	if err != nil {
		return nil, addr, fmt.Errorf("listen windows named pipe %q: %w", addr, err)
	}
	return ln, addr, nil
}

func newIPCClient(homeDir string) *http.Client {
	addr := ipcAddress(homeDir)
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return winio.DialPipeContext(ctx, addr)
			},
		},
	}
}
