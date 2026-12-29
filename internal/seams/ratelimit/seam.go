// Package ratelimit defines the Sealed ratelimit.guard capability seam (S19, AC-7.10, AC-7.13).
package ratelimit

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the Sealed rate-limit, size-cap, and cascade-depth guard inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "ratelimit.guard"

// Guard enforces per-bucket request rates (429), payload byte limits (413), and max_cascade_depth (S19).
type Guard interface {
	Allow(bucket string) bool
	CheckSize(bytes int) error
	CheckDepth(depth int) error
	Configure(maxPerWindow int, maxBytes int, maxCascadeDepth int)
	Reset()
}
