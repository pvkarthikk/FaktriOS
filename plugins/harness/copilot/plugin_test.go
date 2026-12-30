package harnesscopilot_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	sbseam "github.com/pvkarthikk/FaktriOS/internal/seams/sandbox"
	harnessclaudecode "github.com/pvkarthikk/FaktriOS/plugins/harness/claudecode"
	harnesscodex "github.com/pvkarthikk/FaktriOS/plugins/harness/codex"
	harnesscopilot "github.com/pvkarthikk/FaktriOS/plugins/harness/copilot"
	harnessextra "github.com/pvkarthikk/FaktriOS/plugins/harness/extra"
	harnessreg "github.com/pvkarthikk/FaktriOS/plugins/harness/registry"
	sandboxos "github.com/pvkarthikk/FaktriOS/plugins/sandbox/os"
)

func buildMockAgentCLI(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	code := `package main
import (
	"fmt"
	"os"
)
func main() {
	if len(os.Args) < 3 || os.Args[1] != "-p" || os.Args[2] == "" {
		fmt.Fprintln(os.Stderr, "expected -p <prompt>")
		os.Exit(2)
	}
	fmt.Println(` + "`" + `{"result":"real-agent-ok","total_cost_usd":0.123,"usage":{"input_tokens":100,"output_tokens":50}}` + "`" + `)
}
`
	if err := os.WriteFile(src, []byte(code), 0o644); err != nil {
		t.Fatalf("write mock agent src: %v", err)
	}
	binName := "mock-copilot"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	bin := filepath.Join(dir, binName)
	cmd := exec.Command("go", "build", "-o", bin, src)
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build mock agent CLI: %v\n%s", err, out)
	}
	return bin
}

func TestK2_HarnessesFailWhenMissingAndExecuteRealSubprocess(t *testing.T) {
	ctx := cordis.New()
	t.Cleanup(ctx.Dispose)
	for _, p := range []cordis.Plugin{
		sandboxos.Plugin,
		harnessreg.Plugin,
		harnessclaudecode.Plugin,
		harnesscodex.Plugin,
		harnesscopilot.Plugin,
		harnessextra.Plugin,
	} {
		if _, err := ctx.Plugin(p, nil); err != nil {
			t.Fatalf("mount %s: %v", p.Name(), err)
		}
	}

	hr, _ := cordis.MustUse[hseam.Registry](ctx, hseam.ServiceKey)
	sb, _ := cordis.MustUse[sbseam.Runner](ctx, sbseam.ServiceKey)
	inst, err := sb.Prepare(sbseam.Spec{StageRole: "build", Network: "none", Workdir: t.TempDir()})
	if err != nil {
		t.Fatalf("Prepare sandbox: %v", err)
	}
	t.Cleanup(func() { _ = inst.Cleanup() })

	// 1. Missing binaries must return exit 127 error (NO fake success or fake cost!).
	for _, typ := range []string{"claude-code", "codex", "openhands", "copilot"} {
		ad, ok := hr.Get(typ)
		if !ok {
			t.Fatalf("harness %q not registered", typ)
		}
		hcfg := mseam.Harness{Type: typ, Command: "faktri-nonexistent-binary-xyz"}
		res, err := ad.Run(context.Background(), hseam.Request{
			RunID:         "r1",
			Stage:         mseam.Stage{ID: "build", Prompt: "hello"},
			HarnessConfig: hcfg,
			Sandbox:       inst,
		})
		if err == nil || res.ExitCode != 127 || res.CostUSD != 0 {
			t.Fatalf("K2 %s missing CLI must fail exit=127 cost=0, got res=%+v err=%v", typ, res, err)
		}
	}

	// 2. Real subprocess execution parses real costUSD (0.123) and tokens (150) cross-platform (Linux + Windows).
	mockBin := buildMockAgentCLI(t)
	cop, _ := hr.Get("copilot")
	res, err := cop.Run(context.Background(), hseam.Request{
		RunID:         "r2",
		Stage:         mseam.Stage{ID: "build", Prompt: "implement feature"},
		HarnessConfig: mseam.Harness{Type: "copilot", Command: mockBin},
		Sandbox:       inst,
	})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("K2 copilot real subprocess failed: res=%+v err=%v", res, err)
	}
	if res.CostUSD != 0.123 || res.TokensUsed != 150 {
		t.Fatalf("K2 expected real parsed cost=0.123 tokens=150, got %+v", res)
	}
}
