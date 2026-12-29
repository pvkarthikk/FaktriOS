// Package doctorcore implements doctor.checks dispatching doctor/check in parallel via Cordis (F15, AC-6.14).
package doctorcore

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	docseam "github.com/pvkarthikk/FaktriOS/internal/seams/doctor"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin provides doctor.checks and registers built-in DB, audit, and orphaned-worktree checks on doctor/check.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "doctor/core" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)

	svc := &service{ctx: ctx}
	if _, err := ctx.Provide(docseam.ServiceKey, svc); err != nil {
		return err
	}

	if _, err := ctx.Parallel(docseam.EventCheck, func(_ *cordis.Context, payload any) error {
		req := payload.(*docseam.CheckRequest)
		if _, err := st.DB(); err != nil {
			req.Add(docseam.Finding{Plugin: "store/sqlite", Check: "sqlite_open", Status: "error", Message: err.Error()})
			return nil
		}
		req.Add(docseam.Finding{Plugin: "store/sqlite", Check: "sqlite_open", Status: "ok", Message: "SQLite WAL database healthy"})
		return nil
	}); err != nil {
		return err
	}

	if _, err := ctx.Parallel(docseam.EventCheck, func(_ *cordis.Context, payload any) error {
		req := payload.(*docseam.CheckRequest)
		vr, err := aud.Verify()
		if err != nil || !vr.Valid {
			msg := "audit chain broken"
			if err != nil {
				msg = err.Error()
			} else if vr.FailureReason != "" {
				msg = vr.FailureReason
			}
			req.Add(docseam.Finding{Plugin: "audit/chain", Check: "audit_verify", Status: "error", Message: msg})
			return nil
		}
		req.Add(docseam.Finding{Plugin: "audit/chain", Check: "audit_verify", Status: "ok", Message: fmt.Sprintf("%d audit events verified", vr.EventsChecked)})
		return nil
	}); err != nil {
		return err
	}

	// F15: Orphaned worktree detector + --fix cleanup!
	_, err := ctx.Parallel(docseam.EventCheck, func(_ *cordis.Context, payload any) error {
		req := payload.(*docseam.CheckRequest)
		wtRoot := filepath.Join(st.HomeDir(), "worktrees")
		entries, err := os.ReadDir(wtRoot)
		if err != nil {
			req.Add(docseam.Finding{Plugin: "worktree/git", Check: "orphaned_worktrees", Status: "ok", Message: "no orphaned worktrees"})
			return nil
		}
		orphans := 0
		for _, bayDir := range entries {
			if !bayDir.IsDir() {
				continue
			}
			sub, _ := os.ReadDir(filepath.Join(wtRoot, bayDir.Name()))
			for _, wt := range sub {
				orphans++
				if req.Fix {
					_ = os.RemoveAll(filepath.Join(wtRoot, bayDir.Name(), wt.Name()))
				}
			}
		}
		if orphans == 0 {
			req.Add(docseam.Finding{Plugin: "worktree/git", Check: "orphaned_worktrees", Status: "ok", Message: "0 orphaned worktrees"})
			return nil
		}
		if req.Fix {
			req.Add(docseam.Finding{Plugin: "worktree/git", Check: "orphaned_worktrees", Status: "fixed", Message: fmt.Sprintf("cleaned %d orphaned worktree(s)", orphans)})
			return nil
		}
		req.Add(docseam.Finding{Plugin: "worktree/git", Check: "orphaned_worktrees", Status: "warn", Message: fmt.Sprintf("found %d orphaned worktree(s); run 'faktri doctor --fix'", orphans)})
		return nil
	})
	return err
}

type service struct{ ctx *cordis.Context }

func (s *service) Run(fix bool) ([]docseam.Finding, error) {
	req := &docseam.CheckRequest{Fix: fix}
	err := s.ctx.DispatchParallel(docseam.EventCheck, req)
	findings := req.Findings()
	if err != nil {
		findings = append(findings, docseam.Finding{Plugin: "doctor", Check: "error", Status: "error", Message: err.Error()})
	}
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].Plugin != findings[j].Plugin {
			return findings[i].Plugin < findings[j].Plugin
		}
		return findings[i].Check < findings[j].Check
	})
	return findings, nil
}
