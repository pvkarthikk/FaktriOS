// Package daemoncore implements the daemon.lifecycle Cordis plugin managing
// PID/lockfiles, background daemon spawning, probing, and graceful shutdown.
package daemoncore

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	daemonseam "github.com/pvkarthikk/FaktriOS/internal/seams/daemon"
	fedseam "github.com/pvkarthikk/FaktriOS/internal/seams/federation"
	ipcseam "github.com/pvkarthikk/FaktriOS/internal/seams/ipc"
	schedseam "github.com/pvkarthikk/FaktriOS/internal/seams/scheduler"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin provides daemon.lifecycle.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "daemon/core" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(ipcseam.ServiceKey),
		cordis.Optional(schedseam.ServiceKey),
		cordis.Optional(fedseam.TransportKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, err := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	if err != nil {
		return err
	}
	ipc, err := cordis.MustUse[ipcseam.Server](ctx, ipcseam.ServiceKey)
	if err != nil {
		return err
	}
	_, err = ctx.Provide(daemonseam.ServiceKey, &service{ctx: ctx, store: st, ipc: ipc})
	return err
}

type service struct {
	ctx   *cordis.Context
	store storeseam.Store
	ipc   ipcseam.Server
}

func (s *service) pidPath() string {
	return filepath.Join(s.store.HomeDir(), "daemon.pid")
}

func (s *service) readPID() int {
	raw, err := os.ReadFile(s.pidPath())
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	return pid
}

func (s *service) probeSocket() bool {
	client := s.ipc.NewHTTPClient()
	client.Timeout = 400 * time.Millisecond
	// Any HTTP response (including 401 Unauthorized) proves the IPC server is live.
	resp, err := client.Get(s.ipc.BaseURL() + "/api/v1/auth/me")
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusOK
}

func (s *service) Status() daemonseam.StatusInfo {
	info := daemonseam.StatusInfo{
		Address: s.ipc.Address(),
		HomeDir: s.store.HomeDir(),
	}
	pid := s.readPID()
	if s.probeSocket() {
		info.Running = true
		info.PID = pid
	}
	return info
}

func (s *service) Start() (daemonseam.StatusInfo, error) {
	if st := s.Status(); st.Running {
		return st, nil
	}
	if err := s.store.EnsureHome(); err != nil {
		return daemonseam.StatusInfo{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return daemonseam.StatusInfo{}, fmt.Errorf("locate faktri executable: %w", err)
	}
	cmd := exec.Command(exe, "--home", s.store.HomeDir(), "daemon", "serve")
	logPath := filepath.Join(s.store.HomeDir(), "daemon.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err == nil {
		cmd.Stdout = logFile
		cmd.Stderr = logFile
		defer logFile.Close()
	}
	if err := cmd.Start(); err != nil {
		return daemonseam.StatusInfo{}, fmt.Errorf("start daemon process: %w", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s.probeSocket() {
			return daemonseam.StatusInfo{
				Running: true,
				PID:     cmd.Process.Pid,
				Address: s.ipc.Address(),
				HomeDir: s.store.HomeDir(),
			}, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	return daemonseam.StatusInfo{}, fmt.Errorf("daemon did not become ready at %s within 5s", s.ipc.Address())
}

func (s *service) Stop() error {
	pid := s.readPID()
	if pid > 0 {
		if proc, err := os.FindProcess(pid); err == nil {
			_ = proc.Signal(syscall.SIGTERM)
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				if !s.probeSocket() {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if s.probeSocket() {
				_ = proc.Kill()
				time.Sleep(100 * time.Millisecond)
			}
		}
	}
	_ = os.Remove(s.pidPath())
	if addr := s.ipc.Address(); addr != "" && !strings.HasPrefix(addr, `\\`) {
		_ = os.Remove(addr)
	}
	return nil
}

func (s *service) ServeForeground() error {
	if err := s.store.EnsureHome(); err != nil {
		return err
	}
	if _, err := s.store.DB(); err != nil {
		return err
	}
	pidFile := s.pidPath()
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		return err
	}
	defer func() { _ = os.Remove(pidFile) }()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	go func() {
		<-sigCh
		_ = s.ipc.Shutdown()
	}()

	if fed, ok := cordis.Use[fedseam.Transport](s.ctx, fedseam.TransportKey); ok {
		listenAddr := strings.TrimSpace(os.Getenv("FAKTRI_FEDERATION_LISTEN"))
		if listenAddr == "" {
			if db, err := s.store.DB(); err == nil {
				_ = db.QueryRow(`SELECT value FROM factory_settings WHERE key = 'federation_listen_addr'`).Scan(&listenAddr)
				listenAddr = strings.TrimSpace(listenAddr)
			}
		}
		if listenAddr != "" {
			if _, err := fed.StartTLS(listenAddr); err != nil {
				return fmt.Errorf("start federation TLS listener on %s: %w", listenAddr, err)
			}
			defer func() { _ = fed.Stop() }()
		}
	}

	if sched, ok := cordis.Use[schedseam.Service](s.ctx, schedseam.ServiceKey); ok {
		sched.Start(30 * time.Second)
		defer sched.Stop()
	}

	return s.ipc.Serve()
}
