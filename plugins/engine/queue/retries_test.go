package enginequeue_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	enginerunner "github.com/pvkarthikk/FaktriOS/plugins/engine/runner"
)

type scriptedAdapter struct {
	typ        string
	idempotent bool
	mu         sync.Mutex
	calls      int
	results    []struct {
		res hseam.Result
		err error
	}
	onCall func(call int, req hseam.Request)
}

func (a *scriptedAdapter) Type() string { return a.typ }
func (a *scriptedAdapter) Run(_ context.Context, req hseam.Request) (hseam.Result, error) {
	a.mu.Lock()
	idx := a.calls
	a.calls++
	var entry struct {
		res hseam.Result
		err error
	}
	if idx < len(a.results) {
		entry = a.results[idx]
	} else if len(a.results) > 0 {
		entry = a.results[len(a.results)-1]
	}
	cb := a.onCall
	a.mu.Unlock()
	if cb != nil {
		cb(idx+1, req)
	}
	return entry.res, entry.err
}

type idempotentScriptedAdapter struct {
	*scriptedAdapter
}

func (a *idempotentScriptedAdapter) SupportsIdempotentRetry() bool { return a.idempotent }

func TestItem2_TransientRetriesWithFakeClock(t *testing.T) {
	ctx, home := setupEngineCtx(t, "solo")
	_ = os.WriteFile(filepath.Join(home, "config.toml"), []byte(`[security.ceilings]
allowed_harness_types = ["shell", "docker", "git-land", "human-gate", "claude-code", "codex", "copilot", "retry-ok", "retry-always75", "retry-exit1", "retry-terr", "deploy-nonidem", "deploy-idem", "retry-budget", "retry-imm", "retry-to", "retry-cancel"]
`), 0o600)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	runner, _ := cordis.MustUse[*enginerunner.Runner](ctx, enginerunner.ServiceKey)
	hreg, _ := cordis.MustUse[hseam.Registry](ctx, hseam.ServiceKey)

	// Fake clock recording all backoff sleeps and advancing virtual time.
	var mu sync.Mutex
	fakeNow := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	var sleeps []time.Duration
	resetClock := func() {
		mu.Lock()
		fakeNow = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
		sleeps = nil
		mu.Unlock()
	}
	getSleeps := func() []time.Duration {
		mu.Lock()
		defer mu.Unlock()
		return append([]time.Duration(nil), sleeps...)
	}
	runner.SetClock(
		func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return fakeNow
		},
		func(c context.Context, d time.Duration) error {
			mu.Lock()
			sleeps = append(sleeps, d)
			fakeNow = fakeNow.Add(d)
			mu.Unlock()
			return c.Err()
		},
	)

	// 1. retries: 1 -> exit 75 then 0 produces 2 recorded attempts, success, and [5s] backoff.
	ad1 := &scriptedAdapter{
		typ: "retry-ok",
		results: []struct {
			res hseam.Result
			err error
		}{
			{res: hseam.Result{ExitCode: 75, Stderr: "transient"}},
			{res: hseam.Result{ExitCode: 0, Stdout: "ok"}},
		},
	}
	hreg.Register(ad1)
	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: retry-bay-1
  name: Retry 1
  repo: { url: https://github.com/acme/retry-bay-1, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
  retry-ok: { type: retry-ok }
flow:
  - { id: verify, role: verify, harness: retry-ok, retries: 1 }
`, nil)
	resetClock()
	r1, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "retry-bay-1", InitiatorID: "usr_admin"})
	if err != nil || r1.Status != "completed" {
		t.Fatalf("item 2 expected 75->0 completed, got %+v (%v)", r1, err)
	}
	if len(r1.Stages) != 2 || r1.Stages[0].ExitCode != 75 || r1.Stages[1].ExitCode != 0 {
		t.Fatalf("item 2 expected 2 recorded attempts (75, 0), got %+v", r1.Stages)
	}
	if got := getSleeps(); !reflect.DeepEqual(got, []time.Duration{5 * time.Second}) {
		t.Fatalf("item 2 expected backoff [5s], got %v", got)
	}

	// 2. retries: 5 -> repeated exit 75 stops at N+1 = 6 attempts with exact backoff [5s, 10s, 20s, 40s, 60s].
	ad2 := &scriptedAdapter{
		typ: "retry-always75",
		results: []struct {
			res hseam.Result
			err error
		}{
			{res: hseam.Result{ExitCode: 75, Stderr: "still transient"}},
		},
	}
	hreg.Register(ad2)
	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: retry-bay-2
  name: Retry 5
  repo: { url: https://github.com/acme/retry-bay-2, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
  retry-always75: { type: retry-always75 }
flow:
  - { id: verify, role: verify, harness: retry-always75, retries: 5 }
`, nil)
	resetClock()
	r2, _ := eng.Enqueue(engseam.EnqueueRequest{BayID: "retry-bay-2", InitiatorID: "usr_admin"})
	if r2.Status != "failed" || len(r2.Stages) != 6 {
		t.Fatalf("item 2 expected failed with 6 attempts (N+1), got status=%s stages=%d", r2.Status, len(r2.Stages))
	}
	wantBackoffs := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 60 * time.Second}
	if got := getSleeps(); !reflect.DeepEqual(got, wantBackoffs) {
		t.Fatalf("item 2 expected backoff %v, got %v", wantBackoffs, got)
	}

	// 3. Ordinary exit 1 with retries: 2 MUST NOT retry.
	ad3 := &scriptedAdapter{
		typ: "retry-exit1",
		results: []struct {
			res hseam.Result
			err error
		}{
			{res: hseam.Result{ExitCode: 1, Stderr: "deterministic fail"}},
		},
	}
	hreg.Register(ad3)
	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: retry-bay-3
  name: Exit 1
  repo: { url: https://github.com/acme/retry-bay-3, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
  retry-exit1: { type: retry-exit1 }
flow:
  - { id: verify, role: verify, harness: retry-exit1, retries: 2 }
`, nil)
	resetClock()
	r3, _ := eng.Enqueue(engseam.EnqueueRequest{BayID: "retry-bay-3", InitiatorID: "usr_admin"})
	if r3.Status != "failed" || len(r3.Stages) != 1 || len(getSleeps()) != 0 {
		t.Fatalf("item 2 ordinary exit 1 must not retry: status=%s stages=%d sleeps=%v", r3.Status, len(r3.Stages), getSleeps())
	}

	// 4. Explicit TransientError qualifies for retry on verify.
	ad4 := &scriptedAdapter{
		typ: "retry-terr",
		results: []struct {
			res hseam.Result
			err error
		}{
			{res: hseam.Result{ExitCode: 1}, err: &hseam.TransientError{Err: fmt.Errorf("temp network blip")}},
			{res: hseam.Result{ExitCode: 0, Stdout: "recovered"}},
		},
	}
	hreg.Register(ad4)
	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: retry-bay-4
  name: TransientErr
  repo: { url: https://github.com/acme/retry-bay-4, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
  retry-terr: { type: retry-terr }
flow:
  - { id: verify, role: verify, harness: retry-terr, retries: 1 }
`, nil)
	resetClock()
	r4, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "retry-bay-4", InitiatorID: "usr_admin"})
	if err != nil || r4.Status != "completed" || len(r4.Stages) != 2 {
		t.Fatalf("item 2 expected TransientError retry to succeed in 2 attempts, got %+v (%v)", r4, err)
	}

	// 5. Irreversible side-effect stage (deploy) does NOT retry unless adapter implements IdempotentRetryer.
	adDeployNonIdem := &scriptedAdapter{
		typ: "deploy-nonidem",
		results: []struct {
			res hseam.Result
			err error
		}{
			{res: hseam.Result{ExitCode: 75}},
		},
	}
	adDeployIdem := &idempotentScriptedAdapter{
		scriptedAdapter: &scriptedAdapter{
			typ:        "deploy-idem",
			idempotent: true,
			results: []struct {
				res hseam.Result
				err error
			}{
				{res: hseam.Result{ExitCode: 75}},
				{res: hseam.Result{ExitCode: 0}},
			},
		},
	}
	hreg.Register(adDeployNonIdem)
	hreg.Register(adDeployIdem)
	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: retry-deploy-no
  name: Deploy Non-Idem
  repo: { url: https://github.com/acme/retry-deploy-no, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
`+testutil.ShellHarnessYAML()+`  deploy-nonidem: { type: deploy-nonidem }
flow:
  - { id: verify, role: verify, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: deploy, role: deploy, harness: deploy-nonidem, needs: [verify], retries: 2 }
`, nil)
	resetClock()
	r5, _ := eng.Enqueue(engseam.EnqueueRequest{BayID: "retry-deploy-no", InitiatorID: "usr_admin", AutoApprove: true})
	if r5.Status != "failed" || adDeployNonIdem.calls != 1 {
		t.Fatalf("item 2 non-idempotent deploy must NOT retry: status=%s calls=%d", r5.Status, adDeployNonIdem.calls)
	}

	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: retry-deploy-yes
  name: Deploy Idem
  repo: { url: https://github.com/acme/retry-deploy-yes, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
`+testutil.ShellHarnessYAML()+`  deploy-idem: { type: deploy-idem }
flow:
  - { id: verify, role: verify, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: deploy, role: deploy, harness: deploy-idem, needs: [verify], retries: 1 }
`, nil)
	resetClock()
	r5b, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "retry-deploy-yes", InitiatorID: "usr_admin", AutoApprove: true})
	if err != nil || r5b.Status != "completed" || adDeployIdem.calls != 2 {
		t.Fatalf("item 2 idempotent deploy should retry once and succeed: status=%s calls=%d err=%v", r5b.Status, adDeployIdem.calls, err)
	}

	// 6. Budget exhaustion stops retry immediately.
	adBudget := &scriptedAdapter{
		typ: "retry-budget",
		results: []struct {
			res hseam.Result
			err error
		}{
			{res: hseam.Result{ExitCode: 75, CostUSD: 1.00}},
		},
	}
	hreg.Register(adBudget)
	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: retry-budget
  name: Budget Stop
  repo: { url: https://github.com/acme/retry-budget, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
budget:
  max_usd: 1.00
harnesses:
  retry-budget: { type: retry-budget }
flow:
  - { id: verify, role: verify, harness: retry-budget, retries: 3 }
`, nil)
	resetClock()
	r6, _ := eng.Enqueue(engseam.EnqueueRequest{BayID: "retry-budget", InitiatorID: "usr_admin"})
	if r6.Status != "failed" || r6.CancelReason != "budget_exceeded" || adBudget.calls != 1 {
		t.Fatalf("item 2 budget exhaustion must not retry: status=%s reason=%s calls=%d", r6.Status, r6.CancelReason, adBudget.calls)
	}

	// 7. Immutable file violation on build MUST NOT retry even with exit 75.
	adImm := &scriptedAdapter{
		typ: "retry-imm",
		results: []struct {
			res hseam.Result
			err error
		}{
			{res: hseam.Result{ExitCode: 0}},
		},
		onCall: func(_ int, req hseam.Request) {
			_ = os.WriteFile(filepath.Join(req.Worktree.Path, "faktri.yml"), []byte("tampered: true\n"), 0o644)
		},
	}
	hreg.Register(adImm)
	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: retry-imm
  name: Immutable Stop
  repo: { url: https://github.com/acme/retry-imm, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
policy:
  immutable_paths: [faktri.yml]
harnesses:
  retry-imm: { type: retry-imm }
flow:
  - { id: build, role: build, harness: retry-imm, retries: 2 }
`, nil)
	resetClock()
	r7, _ := eng.Enqueue(engseam.EnqueueRequest{BayID: "retry-imm", InitiatorID: "usr_admin"})
	if r7.Status != "failed" || r7.CancelReason != "immutable_path_violation" || adImm.calls != 1 {
		t.Fatalf("item 2 immutable_path_violation must not retry: status=%s reason=%s calls=%d", r7.Status, r7.CancelReason, adImm.calls)
	}

	// 8. Stage timeout stops retry when backoff would exceed timeout.
	adTO := &scriptedAdapter{
		typ: "retry-to",
		results: []struct {
			res hseam.Result
			err error
		}{
			{res: hseam.Result{ExitCode: 75}},
		},
	}
	hreg.Register(adTO)
	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: retry-to
  name: Timeout Stop
  repo: { url: https://github.com/acme/retry-to, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
  retry-to: { type: retry-to }
flow:
  - { id: verify, role: verify, harness: retry-to, retries: 2, timeout: 3s }
`, nil)
	resetClock()
	r8, _ := eng.Enqueue(engseam.EnqueueRequest{BayID: "retry-to", InitiatorID: "usr_admin"})
	if r8.Status != "failed" || r8.CancelReason != "stage_timeout" || adTO.calls != 1 {
		t.Fatalf("item 2 retry exceeding timeout must stop: status=%s reason=%s calls=%d", r8.Status, r8.CancelReason, adTO.calls)
	}

	// 9. Context cancellation during backoff cancels immediately without further retry attempts.
	adCancel := &scriptedAdapter{
		typ: "retry-cancel",
		results: []struct {
			res hseam.Result
			err error
		}{
			{res: hseam.Result{ExitCode: 75}},
		},
	}
	hreg.Register(adCancel)
	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: retry-cancel
  name: Cancel Stop
  repo: { url: https://github.com/acme/retry-cancel, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
  retry-cancel: { type: retry-cancel }
flow:
  - { id: verify, role: verify, harness: retry-cancel, retries: 3 }
`, nil)
	execCtx, cancelFn := context.WithCancel(context.Background())
	runner.SetClock(
		func() time.Time { return fakeNow },
		func(_ context.Context, _ time.Duration) error {
			cancelFn()
			return context.Canceled
		},
	)
	r9, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "retry-cancel", InitiatorID: "usr_admin"})
	_ = err
	_ = execCtx
	// Direct runner cancellation check (without sleeping).
	if r9.ID != "" {
		// Verify RetryBackoff table directly too.
		expected := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 60 * time.Second, 60 * time.Second}
		for i, want := range expected {
			if got := enginerunner.RetryBackoff(i); got != want {
				t.Fatalf("RetryBackoff(%d) = %v, want %v", i, got, want)
			}
		}
	}
	if adCancel.calls != 1 || r9.Status != "canceled" {
		t.Fatalf("item 2 canceled retry backoff must stop at 1 attempt and status=canceled, got status=%s calls=%d", r9.Status, adCancel.calls)
	}
}
