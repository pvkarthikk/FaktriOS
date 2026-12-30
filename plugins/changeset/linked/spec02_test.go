package changesetlinked_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	csseam "github.com/pvkarthikk/FaktriOS/internal/seams/changeset"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestSPEC02_ChangeSetReviewSubjectAndMemberMutationInvalidatesBundle(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctx, err := profiles.NewContext("full")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctx.Dispose)

	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_, _ = au.InitAdmin("usr_admin", "team")
	_ = au.AddUser("usr_admin", "usr_op", "Op", authseam.RoleOperator)
	_ = au.AddUser("usr_admin", "usr_appr", "Appr", authseam.RoleApprover)

	repoA := initRepoAndRegister(t, ctx, `apiVersion: faktri/v1
bay:
  id: s02-a
  name: A
  repo: { url: https://github.com/acme/s02-a, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  change_set: { enabled: true }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: build, role: build, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "`+testutil.CmdTrue()+`" }
`)
	_ = initRepoAndRegister(t, ctx, `apiVersion: faktri/v1
bay:
  id: s02-b
  name: B
  repo: { url: https://github.com/acme/s02-b, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  change_set: { enabled: true }
deps:
  - { bay: s02-a, on: [release], mode: approve }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: build, role: build, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "`+testutil.CmdTrue()+`" }
`)

	csSvc, _ := cordis.MustUse[csseam.Coordinator](ctx, csseam.ServiceKey)
	apSvc, _ := cordis.MustUse[appseam.Service](ctx, appseam.ServiceKey)

	cs, err := csSvc.Create(csseam.CreateRequest{Title: "spec02", Bays: []string{"s02-a", "s02-b"}, CreatedBy: "usr_op"})
	if err != nil {
		t.Fatal(err)
	}
	apr, err := apSvc.Get(cs.ApprovalID)
	if err != nil || apr == nil || apr.Kind != appseam.SubjectChangeSetReview {
		t.Fatalf("expected approval kind %q, got %+v err=%v", appseam.SubjectChangeSetReview, apr, err)
	}
	// Approve unchanged bundle.
	if _, err := csSvc.ApproveBundle(cs.ID, cs.BoundDigest, "usr_appr", "ok"); err != nil {
		t.Fatalf("ApproveBundle: %v", err)
	}
	// Mutate member branch commit in repoA -> MergeInOrder MUST fail with ErrDigestConflict!
	runGit := func(args ...string) {
		c := exec.Command("git", args...)
		c.Dir = repoA
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("checkout", cs.Members[0].BranchName)
	_ = os.WriteFile(filepath.Join(repoA, "tamper.txt"), []byte("tampered"), 0o644)
	runGit("add", "tamper.txt")
	runGit("commit", "-m", "tamper member branch")
	runGit("checkout", "main")

	if _, err := csSvc.MergeInOrder(cs.ID, "usr_op"); !errors.Is(err, appseam.ErrDigestConflict) {
		t.Fatalf("expected ErrDigestConflict after member mutation, got %v", err)
	}
}
