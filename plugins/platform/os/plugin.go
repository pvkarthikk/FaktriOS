// Package platformos implements platform.os for Unix & Windows parity (F17)
// and contributes a concurrent health check onto doctor/check (AC-6.14).
package platformos

import (
	"fmt"
	"os"
	"runtime"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	docseam "github.com/pvkarthikk/FaktriOS/internal/seams/doctor"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	platseam "github.com/pvkarthikk/FaktriOS/internal/seams/platform"
)

// Plugin provides platform.os and registers its OS capability probe on doctor/check.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "platform/os" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Optional(ksseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	ks, _ := cordis.Use[ksseam.Store](ctx, ksseam.ServiceKey)
	p := &provider{ks: ks}
	if _, err := ctx.Provide(platseam.ServiceKey, p); err != nil {
		return err
	}
	_, err := ctx.Parallel(docseam.EventCheck, func(_ *cordis.Context, payload any) error {
		req := payload.(*docseam.CheckRequest)
		caps := p.Capabilities()
		req.Add(docseam.Finding{
			Plugin:  "platform/os",
			Check:   "os_parity",
			Status:  "ok",
			Message: fmt.Sprintf("os=%s ipc=%s keystore=%s sandbox=%s", caps.OS, caps.IPCTransport, caps.KeystoreBackend, caps.SandboxMode),
		})
		return nil
	})
	return err
}

type provider struct {
	ks ksseam.Store
}

func (p *provider) Capabilities() platseam.Capabilities {
	ksBackend := "file-aes256gcm-0600"
	if runtime.GOOS == "windows" {
		ksBackend = "windows-dpapi-aes256gcm"
	}
	if p.ks != nil {
		if br, ok := p.ks.(ksseam.BackendReporter); ok {
			ksBackend = br.BackendName()
		}
	}
	if runtime.GOOS == "windows" {
		return platseam.Capabilities{
			OS:              "windows",
			IPCTransport:    "windows-named-pipe-sid-dacl",
			KeystoreBackend: ksBackend,
			SandboxMode:     "container/os-egress-proxy",
			AppContainerOK:  true,
		}
	}
	return platseam.Capabilities{
		OS:              runtime.GOOS,
		IPCTransport:    "unix-socket-0600",
		KeystoreBackend: ksBackend,
		SandboxMode:     "container/os-egress-proxy",
	}
}

func (*provider) ProtectDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		return os.Chmod(dir, 0o700)
	}
	return nil
}
