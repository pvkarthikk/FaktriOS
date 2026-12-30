package schedulercron_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	schedseam "github.com/pvkarthikk/FaktriOS/internal/seams/scheduler"
	trustseam "github.com/pvkarthikk/FaktriOS/internal/seams/trust"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestK14_CronMatcherAndTickEnqueuesRunAndDigest(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctx, err := profiles.NewContext("federated")
	if err != nil {
		t.Fatalf("mount federated: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	authSvc, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_, _ = authSvc.InitAdmin("usr_admin", "solo")

	repo := t.TempDir()
	runGit := func(args ...string) {
		c := exec.Command("git", args...)
		c.Dir = repo
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@e.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@e.com")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	bayYML := `apiVersion: faktri/v1
bay:
  id: cron-bay
  name: Cron Bay
  repo:
    url: https://github.com/acme/cron-bay
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
triggers:
  - id: every-15m
    type: cron
    schedule: "*/15 * * * *"
    enabled: true
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - id: build
    role: build
    harness: ci-shell
    command: "` + testutil.CmdNoop("cron_ok") + `"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "` + testutil.CmdTrue() + `"
`
	_ = os.WriteFile(filepath.Join(repo, "faktri.yml"), []byte(bayYML), 0o644)
	runGit("add", "-A")
	runGit("commit", "-m", "init")

	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	tr, _ := cordis.MustUse[trustseam.Service](ctx, trustseam.ServiceKey)
	lm, err := ldr.LoadFile(filepath.Join(repo, "faktri.yml"))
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

	sched, _ := cordis.MustUse[schedseam.Service](ctx, schedseam.ServiceKey)
	ok, err := sched.MatchesCron("*/15 9 * * *", time.Date(2026, 12, 30, 9, 30, 0, 0, time.UTC))
	if err != nil || !ok {
		t.Fatalf("MatchesCron expected true, got %v (%v)", ok, err)
	}
	miss, _ := sched.MatchesCron("*/15 9 * * *", time.Date(2026, 12, 30, 9, 17, 0, 0, time.UTC))
	if miss {
		t.Fatal("MatchesCron expected false for minute 17")
	}

	// Start/Stop timer cleanly (no goroutine leaks under -race).
	sched.Start(50 * time.Millisecond)
	if !sched.Running() {
		t.Fatal("expected scheduler running")
	}
	sum := sched.TickNow(time.Date(2026, 12, 30, 9, 30, 0, 0, time.UTC))
	if sum.CronRunsEnqueued != 1 || !sum.DigestSent {
		t.Fatalf("K14 expected 1 cron run and digest sent, got %+v", sum)
	}
	// Duplicate tick in same minute must NOT enqueue a second run.
	sum2 := sched.TickNow(time.Date(2026, 12, 30, 9, 30, 10, 0, time.UTC))
	if sum2.CronRunsEnqueued != 0 || sum2.DigestSent {
		t.Fatalf("K14 expected deduped cron & digest, got %+v", sum2)
	}
	sched.Stop()

	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	runs, _ := eng.ListRuns("cron-bay", 5)
	if len(runs) != 1 || runs[0].InitiatorID != "svc_cron" {
		t.Fatalf("K14 expected 1 svc_cron run, got %+v", runs)
	}
}
