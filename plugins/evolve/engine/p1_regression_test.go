package evolveengine_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	evseam "github.com/pvkarthikk/FaktriOS/internal/seams/evolve"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	memseam "github.com/pvkarthikk/FaktriOS/internal/seams/memory"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	trustseam "github.com/pvkarthikk/FaktriOS/internal/seams/trust"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestP1_21_EvolutionTrialOverlayMeasuredEvalAndVerifiedAdopt(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctx, err := profiles.NewContext("full")
	if err != nil {
		t.Fatalf("mount full: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_, _ = au.InitAdmin("usr_admin", "solo")
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	tr, _ := cordis.MustUse[trustseam.Service](ctx, trustseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	mem, _ := cordis.MustUse[memseam.Store](ctx, memseam.ServiceKey)
	ev, _ := cordis.MustUse[evseam.Engine](ctx, evseam.ServiceKey)

	dir := t.TempDir()
	yml := `apiVersion: faktri/v1
bay:
  id: ev-bay
  name: Evolve Bay
  repo: { url: https://github.com/acme/ev-bay, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  review: { mode: none }
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - id: build
    role: build
    harness: ci-shell
    command: "` + testutil.CmdTrue() + `"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "` + testutil.CmdTrue() + `"
`
	mp := filepath.Join(dir, "faktri.yml")
	_ = os.WriteFile(mp, []byte(yml), 0o644)
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "t@faktri.local"},
		{"config", "user.name", "Faktri Test"},
		{"add", "faktri.yml"},
		{"commit", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	lm, _ := ldr.LoadFile(mp)
	_, _, _ = pol.RegisterBay("usr_admin", lm)
	_, _ = tr.Pin("usr_admin", "ev-bay")

	ep, _ := mem.Record(memseam.RecordRequest{BayID: "ev-bay", Tier: "episodic", Key: "base", Content: "baseline"})
	if err := ev.Enable(true, 5, "usr_admin"); err != nil {
		t.Fatalf("Enable evolve: %v", err)
	}

	// 1. Failing trial overlay -> engine applies overlay in memory -> run fails -> EventRun auto-reverts & deletes overlay!
	failPatch := `{"stage_commands":{"verify":"` + testutil.CmdFalse() + `"}}`
	pBad, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-bay", Title: "Bad verify cmd", Summary: "Regresses",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: failPatch, EpisodeIDs: []string{ep.ID},
	})
	if err != nil {
		t.Fatalf("Propose pBad: %v", err)
	}
	trBad, err := ev.StartTrial(pBad.ID, "usr_admin")
	if err != nil {
		t.Fatalf("StartTrial pBad: %v", err)
	}
	runBad, _ := eng.Enqueue(engseam.EnqueueRequest{BayID: "ev-bay", TriggerType: "cli", InitiatorID: "usr_admin"})
	if runBad.Status != "failed" {
		t.Fatalf("P1.21 expected trial overlay to make verify fail in memory, got run status=%s", runBad.Status)
	}
	pBadAfter, _ := ev.Get(pBad.ID)
	if pBadAfter.Status != "reverted" || pBadAfter.Verdict != "regressed" {
		t.Fatalf("P1.21 expected auto-revert on failed measured trial run, got %+v", pBadAfter)
	}
	if _, err := os.Stat(trBad.TrialOverlayPath); !os.IsNotExist(err) {
		t.Fatalf("P1.21 expected trial overlay deleted on auto-revert: %s", trBad.TrialOverlayPath)
	}

	// 2. Passing trial overlay -> cannot adopt before any measured run -> after passing run, auto-verdict=improved -> Adopt records real trust ref!
	passPatch := `{"stage_commands":{"verify":"` + testutil.CmdTrue() + `"}}`
	pGood, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-bay", Title: "Good verify cmd", Summary: "Improves",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: passPatch, EpisodeIDs: []string{ep.ID},
	})
	if err != nil {
		t.Fatalf("Propose pGood: %v", err)
	}
	if _, err := ev.StartTrial(pGood.ID, "usr_admin"); err != nil {
		t.Fatalf("StartTrial pGood: %v", err)
	}
	if _, err := ev.Adopt(pGood.ID, "usr_admin", true, true); err == nil {
		t.Fatal("P1.21 must refuse adopting trial proposal with 0 measured runs")
	}
	runGood, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "ev-bay", TriggerType: "cli", InitiatorID: "usr_admin"})
	if err != nil || runGood.Status != "completed" {
		t.Fatalf("expected passing trial run, got %+v (%v)", runGood, err)
	}
	pGoodAfter, _ := ev.Get(pGood.ID)
	if pGoodAfter.Verdict != "improved" {
		t.Fatalf("P1.21 expected auto-measured verdict=improved, got %+v", pGoodAfter)
	}
	adopted, err := ev.Adopt(pGood.ID, "usr_admin", true, true)
	if err != nil || adopted.Status != "adopted" {
		t.Fatalf("P1.21 Adopt failed: %+v (%v)", adopted, err)
	}
	if adopted.PRURL == "" || adopted.PRURL[:14] != "git-trusted://" {
		t.Fatalf("P1.21 expected real git-trusted:// ref instead of synthetic URL, got %q", adopted.PRURL)
	}
}
