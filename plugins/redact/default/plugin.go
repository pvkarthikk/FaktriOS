// Package redactdefault implements the Sealed redact.scrubber Cordis plugin (S11).
// It hooks audit/append with Prepend: true so secrets never enter the audit log.
package redactdefault

import (
	"regexp"
	"strings"
	"sync"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	redactseam "github.com/pvkarthikk/FaktriOS/internal/seams/redact"
)

const placeholder = "[REDACTED]"

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`),
	regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_\-]{12,}\b`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{16,}\b`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{16,}\b`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}\b`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bnpm_[A-Za-z0-9]{16,}\b`),
	regexp.MustCompile(`\bfaktri-tok-[A-Za-z0-9_\-]{16,}\b`),
	regexp.MustCompile(`\bfaktri-rk-[A-Za-z0-9_\-]{16,}\b`),
	regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._\-]{16,}`),
}

// Plugin is a SealedPlugin providing redact.scrubber and prepending audit/append.
var Plugin cordis.SealedPlugin = plugin{}

type plugin struct{}

func (plugin) Name() string             { return "redact/default" }
func (plugin) Inject() []cordis.Dependency { return nil }
func (plugin) Sealed() bool             { return true }

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	sc := &scrubber{}
	if _, err := ctx.Provide(redactseam.ServiceKey, sc); err != nil {
		return err
	}
	_, err := ctx.Waterfall(auditseam.EventAppend, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		if ev, ok := payload.(*auditseam.Event); ok && ev != nil {
			ev.PayloadJSON = sc.Scrub(ev.PayloadJSON)
			ev.Target = sc.Scrub(ev.Target)
		}
		return next(payload)
	}, cordis.ListenerOptions{Prepend: true})
	return err
}

type scrubber struct {
	mu      sync.RWMutex
	secrets []string
}

func (s *scrubber) RegisterSecret(val string) {
	if len(val) < 6 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.secrets {
		if existing == val {
			return
		}
	}
	s.secrets = append(s.secrets, val)
}

func (s *scrubber) Scrub(in string) string {
	if in == "" {
		return in
	}
	out := in
	s.mu.RLock()
	for _, sec := range s.secrets {
		if strings.Contains(out, sec) {
			out = strings.ReplaceAll(out, sec, placeholder)
		}
	}
	s.mu.RUnlock()
	for _, re := range secretPatterns {
		out = re.ReplaceAllString(out, placeholder)
	}
	return out
}

func (s *scrubber) ScrubBytes(b []byte) []byte {
	return []byte(s.Scrub(string(b)))
}

func (s *scrubber) ContainsSecret(in string) bool {
	if in == "" {
		return false
	}
	return s.Scrub(in) != in
}
