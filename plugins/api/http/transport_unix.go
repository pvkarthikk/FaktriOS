//go:build !windows

package apihttp

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

func ipcAddress(homeDir string) string {
	return filepath.Join(homeDir, "faktri.sock")
}

func listenIPC(homeDir string) (net.Listener, string, error) {
	addr := ipcAddress(homeDir)
	_ = os.Remove(addr)
	ln, err := net.Listen("unix", addr)
	if err != nil {
		return nil, addr, fmt.Errorf("listen unix socket %q: %w", addr, err)
	}
	if err := os.Chmod(addr, 0o600); err != nil {
		_ = ln.Close()
		return nil, addr, fmt.Errorf("chmod 0600 socket %q: %w", addr, err)
	}
	return ln, addr, nil
}

func newIPCClient(homeDir string) *http.Client {
	addr := ipcAddress(homeDir)
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", addr)
			},
		},
	}
}
