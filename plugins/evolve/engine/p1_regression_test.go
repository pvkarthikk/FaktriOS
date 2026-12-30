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
	mgrseam "github.com/pvkarthikk/FaktriOS/internal/seams/manager"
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

	// Item 4: Valid evidence below min_episodes (5) returns observing without error, DB row, open slot, or notification.
	obs1, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-bay", Title: "Too few 1", Summary: "Observing",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: `{}`, EpisodeIDs: epIDs[:1],
	})
	if err != nil {
		t.Fatalf("item 4 valid 1-episode candidate must return observing, got error: %v", err)
	}
	if obs1.Status != evseam.StatusObserving || obs1.ID != "" || len(obs1.ObserveReasons) == 0 {
		t.Fatalf("item 4 expected observing with empty ID and reasons for 1 episode, got %+v", obs1)
	}
	obs4, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-bay", Title: "Too few 4", Summary: "Observing",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: `{}`, EpisodeIDs: epIDs[:4],
	})
	if err != nil {
		t.Fatalf("item 4 valid 4-episode candidate must return observing, got error: %v", err)
	}
	if obs4.Status != evseam.StatusObserving || obs4.ID != "" || len(obs4.ObserveReasons) == 0 {
		t.Fatalf("item 4 expected observing with empty ID and reasons for 4 episodes, got %+v", obs4)
	}
	// At 5 verified episodes, still stay in observing if another threshold (min_impact_pct=15) fails!
	lowImpact := 5.0
	obs5, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-bay", Title: "Low impact 5", Summary: "Observing",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: `{}`, EpisodeIDs: epIDs,
		ProjectedImpactPct: &lowImpact,
	})
	if err != nil {
		t.Fatalf("item 4 valid 5-episode low-impact candidate must return observing, got error: %v", err)
	}
	if obs5.Status != evseam.StatusObserving || obs5.ID != "" {
		t.Fatalf("item 4 expected observing when min_impact_pct fails at 5 episodes, got %+v", obs5)
	}
	if list, _ := ev.List(""); len(list) != 0 {
		t.Fatalf("item 4 observing candidates must NOT persist rows or consume open slots, got %+v", list)
	}

	// Invalid evidence / malformed requests STILL return errors!
	if _, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-bay", Title: "Empty eps", Summary: "Bad",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: `{}`, EpisodeIDs: nil,
	}); err == nil {
		t.Fatal("item 4 empty episode_ids must return error")
	}
	if _, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-bay", Title: "Unknown ep", Summary: "Bad",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: `{}`, EpisodeIDs: []string{"mem_does_not_exist"},
	}); err == nil {
		t.Fatal("item 4 unknown episode_id must return error")
	}
	taintedEp, _ := mem.Record(memseam.RecordRequest{BayID: "ev-bay", Tier: "episodic", Key: "tainted-1", Content: "injected", Tainted: true})
	if _, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-bay", Title: "Tainted ep", Summary: "Bad",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: `{}`, EpisodeIDs: []string{taintedEp.ID},
	}); err == nil {
		t.Fatal("item 4 tainted episode_id must return error")
	}
	if _, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-bay", Title: "", Summary: "Missing title",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: `{}`, EpisodeIDs: epIDs,
	}); err == nil {
		t.Fatal("item 4 missing title must return error")
	}

	// Manager workflow: propose_evolve reports observing with notified=false when below threshold, then open with notified=true once met!
	if mgrBus, ok := cordis.Use[mgrseam.Bus](ctx, mgrseam.BusKey); ok {
		tcObs := &mgrseam.ToolCallPayload{
			ToolName: "propose_evolve",
			ActorID:  "svc_manager:bay",
			Args: map[string]any{
				"scope": "bay", "bay_id": "ev-bay", "title": "Mgr obs", "summary": "Low evidence",
				"target_kind": "faktri-yml", "target_path": "faktri.yml", "patch": `{}`,
				"episode_ids": epIDs[:2],
			},
		}
		if err := mgrBus.ExecuteTool(tcObs); err != nil {
			t.Fatalf("item 4 manager propose_evolve observing errored: %v", err)
		}
		if res, _ := tcObs.Result.(map[string]any); res["status"] != evseam.StatusObserving || res["notified"] != false {
			t.Fatalf("item 4 manager propose_evolve expected observing notified=false, got %+v", tcObs.Result)
		}
		if list, _ := ev.List(""); len(list) != 0 {
			t.Fatalf("item 4 manager observing must not persist proposal, got %+v", list)
		}
	}

	// 1. Failing trial overlay -> stays pending/trial during runs 1..4 -> run 5 auto-reverts, deletes overlay, and logs negative episode!
	failPatch := `{"stage_commands":{"verify":"` + testutil.CmdFalse() + `"}}`
	highImpact := 25.0
	pBad, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-bay", Title: "Bad verify cmd", Summary: "Regresses",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: failPatch, EpisodeIDs: epIDs,
		ProjectedImpactPct: &highImpact,
	})
	if err != nil {
		t.Fatalf("Propose pBad: %v", err)
	}
	// Repeating identical threshold-passing proposal deduplicates instead of creating a second open proposal.
	pBadDup, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-bay", Title: "Bad verify cmd", Summary: "Regresses",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: failPatch, EpisodeIDs: epIDs,
		ProjectedImpactPct: &highImpact,
	})
	if err != nil || pBadDup.ID != pBad.ID {
		t.Fatalf("item 4 expected single deduplicated proposal %s, got %+v (%v)", pBad.ID, pBadDup, err)
	}
	if openList, _ := ev.List(evseam.StatusOpen); len(openList) != 1 {
		t.Fatalf("item 4 expected exactly 1 open proposal, got %d", len(openList))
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
	var manEpIDs []string
	for i := 0; i < 5; i++ {
		ep, _ := mem.Record(memseam.RecordRequest{BayID: "ev-manual", Tier: "episodic", Key: "man-" + string(rune('a'+i)), Content: "baseline"})
		manEpIDs = append(manEpIDs, ep.ID)
	}
	pMan, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "ev-manual", Title: "Manual revert test", Summary: "Regresses",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: failPatch, EpisodeIDs: manEpIDs,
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
