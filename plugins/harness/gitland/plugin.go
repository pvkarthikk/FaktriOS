// Package harnessgitland implements the type: git-land harness Cordis plugin (F1, N4, N21, R10, R11).
package harnessgitland

import (
	"context"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	wtseam "github.com/pvkarthikk/FaktriOS/internal/seams/worktree"
)

// Plugin registers the "git-land" stage harness onto harness.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "harness/git-land" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(hseam.ServiceKey),
		cordis.Require(wtseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[hseam.Registry](ctx, hseam.ServiceKey)
	if err != nil {
		return err
	}
	pool, err := cordis.MustUse[wtseam.Pool](ctx, wtseam.ServiceKey)
	if err != nil {
		return err
	}
	ks, err := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	if err != nil {
		return err
	}
	ctx.Effect(reg.Register(&adapter{pool: pool, ks: ks}))
	return nil
}

type adapter struct {
	pool wtseam.Pool
	ks   ksseam.Store
}

func (*adapter) Type() string { return "git-land" }

func (a *adapter) Run(_ context.Context, req hseam.Request) (hseam.Result, error) {
	if req.Simulate {
		return hseam.Result{Stdout: "simulation: skipping git-land (N12)"}, nil
	}
	if req.Worktree == nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("git-land requires an active worktree")
	}

	// N21: Resolve landing account credential_ref if configured (without printing secret).
	credRef := "git-landing-default"
	strategy := "pr-only"
	waitForMerge := false
	mergeMethod := "squash"
	targetBranch := "main"
	if req.Manifest != nil {
		if req.Manifest.Bay.Repo != nil && req.Manifest.Bay.Repo.TrustedBranch != "" {
			targetBranch = req.Manifest.Bay.Repo.TrustedBranch
		}
		if req.Manifest.Bay.Landing != nil {
			l := req.Manifest.Bay.Landing
			if l.CredentialRef != "" {
				credRef = l.CredentialRef
			}
			if l.Strategy != "" {
				strategy = l.Strategy
			}
			if l.WaitForMerge != nil {
				waitForMerge = *l.WaitForMerge
			}
			if l.MergeMethod != "" {
				mergeMethod = l.MergeMethod
			}
		}
	}
	hasCred := a.ks.Has("landing." + credRef)

	// F1 & N4: Commit verified changes with FaktriOS provenance trailers (supports ignore_faktri_commits).
	trailers := map[string]string{
		"Faktri-Run-Id":      req.RunID,
		"Faktri-Bay":         req.BayID,
		"Faktri-Stage":       req.Stage.ID,
		"Faktri-Line":        req.Worktree.LineID,
		"Faktri-Bot-Commit":  "true",
		"Faktri-Landing-Ref": credRef,
	}
	if req.ActorID != "" {
		trailers["Faktri-Initiator"] = req.ActorID
	}
	sha, err := a.pool.CommitWithTrailers(req.Worktree, fmt.Sprintf("faktri(%s): land verified changes for %s", req.BayID, req.RunID), trailers)
	if err != nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("git-land commit failed: %w", err)
	}

	prURL := fmt.Sprintf("local-pr://%s/%s", req.BayID, req.Worktree.Branch)
	if strategy == "pr-only" && waitForMerge {
		// R10/R11: Pause waiting for mapped human PR merge (bounded by merge_timeout).
		return hseam.Result{
			ExitCode:  0,
			CommitSHA: sha,
			PRBranch:  req.Worktree.Branch,
			PRURL:     prURL,
			Paused:    true,
			PauseNote: fmt.Sprintf("PR opened on %s (%s, cred_configured=%v); awaiting mapped human merge approval (R10/R11)", req.Worktree.Branch, prURL, hasCred),
			Stdout:    fmt.Sprintf("Committed %s on %s; opened %s (awaiting_pr_merge)\n", sha[:min(12, len(sha))], req.Worktree.Branch, prURL),
		}, nil
	}

	// Direct / auto-land merge onto trusted_branch.
	mergedSHA, err := a.pool.MergeBranch(req.Worktree.RepoPath, req.Worktree.Branch, targetBranch, mergeMethod)
	if err != nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("git-land merge failed: %w", err)
	}
	return hseam.Result{
		ExitCode:  0,
		CommitSHA: mergedSHA,
		PRBranch:  req.Worktree.Branch,
		PRURL:     prURL,
		Stdout:    fmt.Sprintf("Landed %s onto %s (%s)\n", mergedSHA[:min(12, len(mergedSHA))], targetBranch, mergeMethod),
	}, nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
