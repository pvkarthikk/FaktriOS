package changesetlinked_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	csseam "github.com/pvkarthikk/FaktriOS/internal/seams/changeset"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	wtseam "github.com/pvkarthikk/FaktriOS/internal/seams/worktree"
	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func initRepoAndRegister(t *testing.T, ctx *cordis.Context, manifestYAML string) string {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	_ = os.WriteFile(filepath.Join(dir, "faktri.yml"), []byte(manifestYAML), 0o644)
	runGit("add", "-A")
	runGit("commit", "-m", "init")

	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	lm, err := ldr.LoadFile(filepath.Join(dir, "faktri.yml"))
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if _, _, err := pol.RegisterBay("usr_admin", lm); err != nil {
		t.Fatalf("RegisterBay: %v", err)
	}
	return dir
}

func TestP0_12_RealGitLinkedChangesetsAndAtomicRollback(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctx, err := profiles.NewContext("full")
	if err != nil {
		t.Fatalf("mount full: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_, _ = au.InitAdmin("usr_admin", "team")
	_ = au.AddUser("usr_admin", "usr_op", "Op", authseam.RoleOperator)
	_ = au.AddUser("usr_admin", "usr_appr", "Appr", authseam.RoleApprover)

	provRepo := initRepoAndRegister(t, ctx, `apiVersion: faktri/v1
bay:
  id: cs-prov
  name: CS Prov
  repo: { url: https://github.com/acme/cs-prov, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  change_set: { enabled: true }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: build, role: build, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "`+testutil.CmdTrue()+`" }
`)
	consRepo := initRepoAndRegister(t, ctx, `apiVersion: faktri/v1
bay:
  id: cs-cons
  name: CS Cons
  repo: { url: https://github.com/acme/cs-cons, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  change_set: { enabled: true }
deps:
  - { bay: cs-prov, alias: p, on: [release], mode: notify }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: build, role: build, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "`+testutil.CmdTrue()+`" }
`)

	csSvc, _ := cordis.MustUse[csseam.Coordinator](ctx, csseam.ServiceKey)
	wt, _ := cordis.MustUse[wtseam.Pool](ctx, wtseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)

	provBefore, _ := wt.HeadCommit(provRepo, "main")
	consBefore, _ := wt.HeadCommit(consRepo, "main")

	// 1. Atomic failure rollback: cs-prov merges then cs-cons fails -> cs-prov main MUST roll back to provBefore and emit 0 releases!
	csFail, err := csSvc.Create(csseam.CreateRequest{Title: "rollback test", CreatedBy: "usr_op", Bays: []string{"cs-cons", "cs-prov"}})
	if err != nil {
		t.Fatalf("Create csFail: %v", err)
	}
	for _, m := range csFail.Members {
		wantBranch := "faktri/" + m.BayID + "/" + csFail.ID
		if m.BranchName != wantBranch {
			t.Fatalf("item 09 expected branch %q, got %q", wantBranch, m.BranchName)
		}
		if m.RunID == "" {
			t.Fatalf("item 09 expected real scheduler RunID on member %s", m.BayID)
		}
		if r, rErr := eng.RunDetail(m.RunID); rErr != nil || r == nil {
			t.Fatalf("item 09 expected persisted run %s for %s: %v", m.RunID, m.BayID, rErr)
		}
	}
	if strings.Contains(csFail.Members[0].PRURL, "git.local") || !strings.HasPrefix(csFail.Members[0].PRURL, "local-branch://") {
		t.Fatalf("P0.12 expected real local-branch:// ref, got %q", csFail.Members[0].PRURL)
	}
	if _, err := csSvc.ApproveBundle(csFail.ID, csFail.BoundDigest, "usr_appr", "ok"); err != nil {
		t.Fatalf("ApproveBundle csFail: %v", err)
	}
	if aborted, err := csSvc.MergeInOrder(csFail.ID, "usr_op", "cs-cons"); err == nil || aborted.Status != "aborted" || aborted.ReleasesEmitted != 0 {
		t.Fatalf("P0.12 expected aborted with 0 releases, got %+v (%v)", aborted, err)
	}
	if provAfterAbort, _ := wt.HeadCommit(provRepo, "main"); provAfterAbort != provBefore {
		t.Fatalf("P0.12 expected cs-prov main rolled back to %s, got %s", provBefore, provAfterAbort)
	}

	// 2. Happy path: real Git merges advance BOTH repos' main branches in dependency order!
	csOK, err := csSvc.Create(csseam.CreateRequest{Title: "happy path", CreatedBy: "usr_op", Bays: []string{"cs-cons", "cs-prov"}})
	if err != nil {
		t.Fatalf("Create csOK: %v", err)
	}
	if _, err := csSvc.ApproveBundle(csOK.ID, csOK.BoundDigest, "usr_appr", "ok"); err != nil {
		t.Fatalf("ApproveBundle csOK: %v", err)
	}
	merged, err := csSvc.MergeInOrder(csOK.ID, "usr_op")
	if err != nil || merged.Status != "merged" || merged.ReleasesEmitted != 2 {
		t.Fatalf("P0.12 expected merged with 2 releases, got %+v (%v)", merged, err)
	}
	if provAfter, _ := wt.HeadCommit(provRepo, "main"); provAfter == provBefore {
		t.Fatal("P0.12 expected cs-prov main commit to advance after merge")
	}
	if consAfter, _ := wt.HeadCommit(consRepo, "main"); consAfter == consBefore {
		t.Fatal("P0.12 expected cs-cons main commit to advance after merge")
	}
}
