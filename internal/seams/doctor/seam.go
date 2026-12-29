// Package doctor defines the doctor.checks capability seam and parallel doctor/check event (F15, AC-6.14).
package doctor

import (
	"sync"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
)

// ServiceKey names the diagnostic doctor runner inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "doctor.checks"

// EventCheck is dispatched in parallel so every loaded plugin contributes health checks automatically.
var EventCheck = cordis.EventSpec{
	Name: "doctor/check",
	Mode: cordis.ModeParallel,
}

// CheckRequest is passed to every doctor/check parallel listener; listeners call Add() safely concurrently.
type CheckRequest struct {
	Fix      bool
	mu       sync.Mutex
	findings []Finding
}

// Add appends a Finding from a parallel check goroutine safely.
func (r *CheckRequest) Add(f Finding) {
	r.mu.Lock()
	r.findings = append(r.findings, f)
	r.mu.Unlock()
}

// Findings returns a copy of all collected findings.
func (r *CheckRequest) Findings() []Finding {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Finding, len(r.findings))
	copy(out, r.findings)
	return out
}

// Finding reports one diagnostic result returned by a plugin health check.
type Finding struct {
	Plugin  string `json:"plugin"`
	Check   string `json:"check"`
	Status  string `json:"status"` // "ok", "warn", "error", "fixed"
	Message string `json:"message"`
}

// Service fans out doctor/check concurrently across all active plugins.
type Service interface {
	Run(fix bool) ([]Finding, error)
}
