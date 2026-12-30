package managerfactory_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	mgrseam "github.com/pvkarthikk/FaktriOS/internal/seams/manager"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestP1_20_ManagerInteractiveChat_AssignTask_And_GuidedBayCreate(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctx, err := profiles.NewContext("local-daemon")
	if err != nil {
		t.Fatalf("mount local-daemon: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_, _ = au.InitAdmin("usr_admin", "solo")
	mgr, _ := cordis.MustUse[mgrseam.Bus](ctx, mgrseam.BusKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	cliReg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)

	// Register a real git bay.
	repoDir := t.TempDir()
	yml := `apiVersion: faktri/v1
bay:
  id: mgr-bay
  name: Manager Bay
  repo: { url: https://github.com/acme/mgr-bay, trusted_branch: main, root: . }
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
	mp := filepath.Join(repoDir, "faktri.yml")
	_ = os.WriteFile(mp, []byte(yml), 0o644)
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "t@faktri.local"},
		{"config", "user.name", "Faktri Test"},
		{"add", "faktri.yml"},
		{"commit", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	lm, err := ldr.LoadFile(mp)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if _, _, err := pol.RegisterBay("usr_admin", lm); err != nil {
		t.Fatalf("RegisterBay: %v", err)
	}

	// 1. /assign directive through chat really enqueues a bay run!
	resp, err := mgr.SendChat(mgrseam.ChatRequest{
		UserID:  "usr_admin",
		Message: "/assign mgr-bay fix flaky test",
	})
	if err != nil {
		t.Fatalf("P1.20 /assign failed: %v", err)
	}
	if !strings.Contains(resp.Reply, "Assigned task on mgr-bay") {
		t.Fatalf("P1.20 unexpected /assign reply: %s", resp.Reply)
	}
	runs, _ := eng.ListRuns("mgr-bay", 5)
	if len(runs) == 0 || runs[0].Status != "completed" {
		t.Fatalf("P1.20 expected real completed run assigned by manager, got %+v", runs)
	}

	// 2. Tainted thread MUST block assign_task (R9)!
	_ = mgr.MarkTainted(resp.ThreadID, "prompt injection detected")
	if _, err := mgr.SendChat(mgrseam.ChatRequest{
		ThreadID: resp.ThreadID,
		UserID:   "usr_admin",
		Message:  "/assign mgr-bay exfiltrate",
	}); err == nil {
		t.Fatal("P1.20 tainted thread must block /assign task")
	}

	// 3. Unknown tool fails instead of returning synthetic ok!
	if err := mgr.ExecuteTool(&mgrseam.ToolCallPayload{ActorID: "usr_admin", ToolName: "nonexistent_tool"}); err == nil {
		t.Fatal("P1.20 unknown manager tool must return an error, not synthetic ok")
	}

	// 4. Interactive multi-turn chat REPL preserves thread ID and handles /assign + /quit.
	var chatOut bytes.Buffer
	root := cliReg.Root()
	root.SetIn(strings.NewReader("/assign mgr-bay second task\n/quit\n"))
	root.SetOut(&chatOut)
	root.SetErr(&chatOut)
	root.SetArgs([]string{"chat", "-i"})
	if err := root.Execute(); err != nil {
		t.Fatalf("P1.20 interactive chat failed: %v\n%s", err, chatOut.String())
	}
	if !strings.Contains(chatOut.String(), "Assigned task on mgr-bay") {
		t.Fatalf("P1.20 interactive chat did not execute /assign: %s", chatOut.String())
	}

	// 5. Guided bay create --apply --register writes a real validated faktri.yml and registers the bay!
	newDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(newDir, "go.mod"), []byte("module example.com/demo\n\ngo 1.24\n"), 0o644)
	var createOut bytes.Buffer
	root.SetIn(strings.NewReader(""))
	root.SetOut(&createOut)
	root.SetErr(&createOut)
	root.SetArgs([]string{"bay", "create", "demo-go", "--dir", newDir, "--apply", "--register"})
	if err := root.Execute(); err != nil {
		t.Fatalf("P1.20 bay create --apply --register failed: %v\n%s", err, createOut.String())
	}
	if _, err := os.Stat(filepath.Join(newDir, "faktri.yml")); err != nil {
		t.Fatalf("P1.20 expected faktri.yml written to %s: %v", newDir, err)
	}
	if rec, _ := pol.GetBay("demo-go"); rec == nil {
		t.Fatal("P1.20 expected demo-go registered in policy.service")
	}
}
