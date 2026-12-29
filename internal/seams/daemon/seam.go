// Package daemon defines the daemon.lifecycle capability seam.
package daemon

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the daemon lifecycle manager inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "daemon.lifecycle"

// StatusInfo reports whether the local FaktriOS daemon is running.
type StatusInfo struct {
	Running bool   `json:"running"`
	PID     int    `json:"pid,omitempty"`
	Address string `json:"address"`
	HomeDir string `json:"home_dir"`
}

// Service manages starting, stopping, probing, and serving the local daemon.
type Service interface {
	Start() (StatusInfo, error)
	Stop() error
	Status() StatusInfo
	ServeForeground() error
}
