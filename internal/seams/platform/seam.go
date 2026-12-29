// Package platform defines the platform.os capability seam for Unix/Windows parity (F17).
package platform

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the OS-specific platform provider inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "platform.os"

// Capabilities reports host OS security and sandboxing capabilities.
type Capabilities struct {
	OS              string `json:"os"`
	IPCTransport    string `json:"ipc_transport"`    // "unix-socket-0600" or "windows-named-pipe-sid-dacl"
	KeystoreBackend string `json:"keystore_backend"` // "aes256gcm-0600" or "windows-dpapi-aes256gcm"
	SandboxMode     string `json:"sandbox_mode"`     // "container/posix" or "container/appcontainer-probe"
	AppContainerOK  bool   `json:"appcontainer_ok,omitempty"`
}

// Provider exposes OS-specific path hardening and capability introspection.
type Provider interface {
	Capabilities() Capabilities
	ProtectDir(dir string) error
}
