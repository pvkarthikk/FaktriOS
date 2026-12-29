// Package ipc defines the ipc.server capability seam and api/request waterfall (S1, F17).
package ipc

import (
	"net/http"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
)

// ServiceKey names the local IPC HTTP server inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "ipc.server"

// EventAPIRequest fires as a waterfall around every authenticated HTTP API request.
var EventAPIRequest = cordis.EventSpec{
	Name: "api/request",
	Mode: cordis.ModeWaterfall,
}

// RoutePolicy specifies RBAC requirements for a registered HTTP route.
type RoutePolicy struct {
	Public    bool          // true ONLY for POST /api/v1/auth/login
	MinRole   authseam.Role // minimum RBAC role required
	ScopeType string        // "factory", "bay", "environment"
}

// RequestContext flows through api/request waterfall middleware.
type RequestContext struct {
	Request  *http.Request
	Response http.ResponseWriter
	Policy   RoutePolicy
	Session  *authseam.Session
	Handled  bool
}

// Server serves the local daemon REST API over Unix socket (0600) or Windows Named Pipe.
type Server interface {
	RegisterRoute(pattern string, policy RoutePolicy, handler http.HandlerFunc) cordis.Disposer
	Address() string
	Serve() error
	Shutdown() error
	NewHTTPClient() *http.Client
	BaseURL() string
}
