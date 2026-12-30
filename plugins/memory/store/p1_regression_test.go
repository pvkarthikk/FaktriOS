package memorystore_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	memseam "github.com/pvkarthikk/FaktriOS/internal/seams/memory"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestP1_21_AutoRunMemoryCaptureWithTaintPropagation(t *testing.T) {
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
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	mem, _ := cordis.MustUse[memseam.Store](ctx, memseam.ServiceKey)

	dir := t.TempDir()
	yml := `apiVersion: faktri/v1
bay:
  id: mem-bay
  name: Memory Bay
  repo: { url: https://github.com/acme/mem-bay, trusted_branch: main, root: . }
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

	// 1. Normal CLI run -> untainted episodic memory captured automatically.
	r1, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "mem-bay", TriggerType: "cli", InitiatorID: "usr_admin"})
	if err != nil || r1.Status != "completed" {
		t.Fatalf("run1 failed: %+v (%v)", r1, err)
	}
	// 2. Tracker-triggered run -> tainted episodic memory captured automatically!
	r2, err := eng.Enqueue(engseam.EnqueueRequest{
		BayID: "mem-bay", TriggerType: "tracker", InitiatorID: "svc_tracker",
		Inputs: map[string]any{"untrusted": true},
	})
	if err != nil || r2.Status != "completed" {
		t.Fatalf("run2 failed: %+v (%v)", r2, err)
	}

	entries, err := mem.Query(memseam.QueryOptions{BayID: "mem-bay", Tier: "episodic", IncludeInactive: true})
	if err != nil {
		t.Fatalf("Query memory: %v", err)
	}
	var sawClean, sawTainted bool
	for _, e := range entries {
		if strings.Contains(e.Key, r1.ID) && !e.Tainted {
			sawClean = true
		}
		if strings.Contains(e.Key, r2.ID) && e.Tainted {
			sawTainted = true
		}
	}
	if !sawClean || !sawTainted {
		t.Fatalf("P1.21 expected clean episode for %s and tainted episode for %s, got %+v", r1.ID, r2.ID, entries)
	}
}
