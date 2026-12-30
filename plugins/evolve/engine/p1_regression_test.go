package evolveengine_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func registerEvolveBay(t *testing.T, ctx *cordis.Context, yml string) {
	t.Helper()
	dir := t.TempDir()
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
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	tr, _ := cordis.MustUse[trustseam.Service](ctx, trustseam.ServiceKey)
	lm, err := ldr.LoadFile(mp)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	rec, pend, err := pol.RegisterBay("usr_admin", lm)
	if err != nil {
		t.Fatalf("RegisterBay: %v", err)
	}
	if pend != nil {
		_, _ = pol.DecidePending("usr_admin", rec.ID, true, "ok")
	}
	_, _ = tr.Pin("usr_admin", rec.ID)
}

func TestP1_21_EvolutionTrialOverlayMeasuredEvalAndVerifiedAdopt(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctx, err := profiles.NewContext("full")
	if err != nil {
		t.Fatalf("mount full: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_, _ = au.InitAdmin("usr_admin", "solo")
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	mem, _ := cordis.MustUse[memseam.Store](ctx, memseam.ServiceKey)
	ev, _ := cordis.MustUse[evseam.Engine](ctx, evseam.ServiceKey)

	registerEvolveBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: ev-bay
  name: Evolve Bay
  repo: { url: https://github.com/acme/ev-bay, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  review: { mode: none }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - id: build
    role: build
    harness: ci-shell
    command: "`+testutil.CmdTrue()+`"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "`+testutil.CmdTrue()+`"
`)

	// Item 11 (R8): Default factory cap is 10 and evolution is disabled by default.
	if en, capN := ev.Config(); en || capN != 10 {
		t.Fatalf("item 11 expected default enabled=false maxOpenFactory=10, got enabled=%v cap=%d", en, capN)
	}
	if err := ev.Enable(true, 0, "usr_admin"); err != nil {
		t.Fatalf("Enable evolve: %v", err)
	}
	if en, capN := ev.Config(); !en || capN != 10 {
		t.Fatalf("item 11 expected enabled=true maxOpenFactory=10 after Enable(true,0), got enabled=%v cap=%d", en, capN)
	}

	var epIDs []string
	for i := 0; i < 5; i++ {
		ep, _ := mem.Record(memseam.RecordRequest{BayID: "ev-bay", Tier: "episodic", Key: "base-" + string(rune('a'+i)), Content: "baseline"})
		epIDs = append(epIDs, ep.ID)
	}

	// Item 11: Fewer than min_episodes (5) must be rejected (both 1 and 4).
	if _, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-bay", Title: "Too few 1", Summary: "Reject",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: `{}`, EpisodeIDs: epIDs[:1],
	}); err == nil {
		t.Fatal("item 11 expected proposal with 1 episode rejected")
	}
	if _, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-bay", Title: "Too few 4", Summary: "Reject",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: `{}`, EpisodeIDs: epIDs[:4],
	}); err == nil {
		t.Fatal("item 11 expected proposal with 4 episodes rejected")
	}

	// 1. Failing trial overlay -> stays pending/trial during runs 1..4 -> run 5 auto-reverts, deletes overlay, and logs negative episode!
	failPatch := `{"stage_commands":{"verify":"` + testutil.CmdFalse() + `"}}`
	pBad, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-bay", Title: "Bad verify cmd", Summary: "Regresses",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: failPatch, EpisodeIDs: epIDs,
	})
	if err != nil {
		t.Fatalf("Propose pBad: %v", err)
	}
	trBad, err := ev.StartTrial(pBad.ID, "usr_admin")
	if err != nil {
		t.Fatalf("StartTrial pBad: %v", err)
	}
	for i := 1; i <= 4; i++ {
		runBad, _ := eng.Enqueue(engseam.EnqueueRequest{BayID: "ev-bay", TriggerType: "cli", InitiatorID: "usr_admin"})
		if runBad.Status != "failed" {
			t.Fatalf("run %d expected trial overlay verify fail, got %s", i, runBad.Status)
		}
		mid, _ := ev.Get(pBad.ID)
		if mid.Status != "trial" || mid.Verdict != "pending" {
			t.Fatalf("item 11 run %d/5 must stay status=trial verdict=pending, got %+v", i, mid)
		}
		if _, err := os.Stat(trBad.TrialOverlayPath); err != nil {
			t.Fatalf("item 11 overlay must remain present during eval window (run %d/5): %v", i, err)
		}
	}
	_, _ = eng.Enqueue(engseam.EnqueueRequest{BayID: "ev-bay", TriggerType: "cli", InitiatorID: "usr_admin"})
	pBadAfter, _ := ev.Get(pBad.ID)
	if pBadAfter.Status != "reverted" || pBadAfter.Verdict != "regressed" {
		t.Fatalf("item 11 expected auto-revert on run 5/5, got %+v", pBadAfter)
	}
	if _, err := os.Stat(trBad.TrialOverlayPath); !os.IsNotExist(err) {
		t.Fatalf("item 11 expected trial overlay deleted on auto-revert: %s", trBad.TrialOverlayPath)
	}
	eps, _ := mem.Query(memseam.QueryOptions{BayID: "ev-bay", Tier: "episodic"})
	foundNeg := false
	for _, e := range eps {
		if e.Key == "evolve-reverted-"+pBad.ID && strings.Contains(e.Content, "regression") {
			foundNeg = true
			break
		}
	}
	if !foundNeg {
		t.Fatalf("item 11 expected negative episodic record evolve-reverted-%s in memory", pBad.ID)
	}

	// 2. Passing trial overlay -> cannot adopt at 0 or 4 runs -> after 5th passing run, verdict=improved -> Adopt records real trust ref!
	passPatch := `{"stage_commands":{"verify":"` + testutil.CmdTrue() + `"}}`
	pGood, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-bay", Title: "Good verify cmd", Summary: "Improves",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: passPatch, EpisodeIDs: epIDs,
	})
	if err != nil {
		t.Fatalf("Propose pGood: %v", err)
	}
	if _, err := ev.StartTrial(pGood.ID, "usr_admin"); err != nil {
		t.Fatalf("StartTrial pGood: %v", err)
	}
	if _, err := ev.Adopt(pGood.ID, "usr_admin", true, true); err == nil {
		t.Fatal("item 11 must refuse adopting trial proposal with 0 measured runs")
	}
	for i := 1; i <= 4; i++ {
		runGood, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "ev-bay", TriggerType: "cli", InitiatorID: "usr_admin"})
		if err != nil || runGood.Status != "completed" {
			t.Fatalf("expected passing trial run %d, got %+v (%v)", i, runGood, err)
		}
	}
	if _, err := ev.Adopt(pGood.ID, "usr_admin", true, true); err == nil {
		t.Fatal("item 11 must refuse adopting trial proposal before 5-run eval window completes")
	}
	runGood5, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "ev-bay", TriggerType: "cli", InitiatorID: "usr_admin"})
	if err != nil || runGood5.Status != "completed" {
		t.Fatalf("expected passing trial run 5, got %+v (%v)", runGood5, err)
	}
	pGoodAfter, _ := ev.Get(pGood.ID)
	if pGoodAfter.Verdict != "improved" {
		t.Fatalf("item 11 expected auto-measured verdict=improved after 5 runs, got %+v", pGoodAfter)
	}
	adopted, err := ev.Adopt(pGood.ID, "usr_admin", true, true)
	if err != nil || adopted.Status != "adopted" {
		t.Fatalf("item 11 Adopt failed: %+v (%v)", adopted, err)
	}
	if adopted.PRURL == "" || !strings.HasPrefix(adopted.PRURL, "git-trusted://") {
		t.Fatalf("P1.21 expected real git-trusted:// ref instead of synthetic URL, got %q", adopted.PRURL)
	}

	// 3. SPEC-24: auto_revert_on_regression: false -> after 5 failing runs, verdict=regressed, status stays trial, negative episode logged, Adopt rejected, manual Revert works!
	registerEvolveBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: ev-manual
  name: Evolve Manual Revert Bay
  repo: { url: https://github.com/acme/ev-manual, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  review: { mode: none }
evolve:
  auto_revert_on_regression: false
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - id: verify
    role: verify
    harness: ci-shell
    command: "`+testutil.CmdTrue()+`"
`)
	pMan, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-manual", Title: "Manual revert test", Summary: "Regresses",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: failPatch, EpisodeIDs: epIDs,
	})
	if err != nil {
		t.Fatalf("Propose pMan: %v", err)
	}
	trMan, err := ev.StartTrial(pMan.ID, "usr_admin")
	if err != nil {
		t.Fatalf("StartTrial pMan: %v", err)
	}
	for i := 1; i <= 5; i++ {
		_, _ = eng.Enqueue(engseam.EnqueueRequest{BayID: "ev-manual", TriggerType: "cli", InitiatorID: "usr_admin"})
	}
	pManAfter, _ := ev.Get(pMan.ID)
	if pManAfter.Verdict != "regressed" || pManAfter.Status != "trial" {
		t.Fatalf("SPEC-24 auto_revert_on_regression=false must keep status=trial verdict=regressed, got %+v", pManAfter)
	}
	if _, err := os.Stat(trMan.TrialOverlayPath); err != nil {
		t.Fatalf("SPEC-24 overlay should remain until manual revert: %v", err)
	}
	if _, err := ev.Adopt(pMan.ID, "usr_admin", true, true); err == nil {
		t.Fatal("SPEC-24 regressed proposal must not be adoptable")
	}
	revMan, err := ev.Revert(pMan.ID, "usr_admin", "manual rollback")
	if err != nil || revMan.Status != "reverted" {
		t.Fatalf("SPEC-24 manual Revert failed: %+v (%v)", revMan, err)
	}
	if _, err := os.Stat(trMan.TrialOverlayPath); !os.IsNotExist(err) {
		t.Fatalf("SPEC-24 expected overlay deleted on manual revert: %s", trMan.TrialOverlayPath)
	}
}
