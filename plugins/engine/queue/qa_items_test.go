package enginequeue_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
)

func TestItems03_04_05_InPlace_InputsValidation_And_QueueDepth(t *testing.T) {
	ctx, _ := setupEngineCtx(t, "solo")
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)

	// Item 03: runtime in-place workspace rejects parallel mode.
	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: ip-rt
  name: InPlace Runtime
  repo: { url: https://github.com/acme/ip-rt, trusted_branch: main, root: . }
  workspace:
    strategy: in-place
    sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none }
  assembly_lines: { max_lines: 2, default_mode: parallel }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: verify, role: verify, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
`, nil)
	if _, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "ip-rt", InitiatorID: "usr_admin", Mode: "parallel"}); exitcode.Code(err) != exitcode.Manifest {
		t.Fatalf("item 03 expected manifest exit 2 on in-place parallel run, got %v", err)
	}

	// Item 04: bay.inputs validation runs BEFORE inserting into the queue.
	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: inp-bay
  name: Inputs Bay
  repo: { url: https://github.com/acme/inp-bay, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
inputs:
  type: object
  required: [version]
  properties:
    version: { type: string }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: verify, role: verify, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
`, nil)
	if _, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "inp-bay", InitiatorID: "usr_admin"}); err == nil {
		t.Fatal("item 04 expected missing required input 'version' to fail")
	}
	if runs, _ := eng.ListRuns("inp-bay", 10); len(runs) != 0 {
		t.Fatalf("item 04 invalid input must NOT persist any run, got %d runs", len(runs))
	}
	okRun, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "inp-bay", InitiatorID: "usr_admin", Inputs: map[string]any{"version": "1.2.3"}})
	if err != nil || okRun.Status != "completed" {
		t.Fatalf("item 04 expected valid input run to succeed, got %+v (%v)", okRun, err)
	}

	// Item 05: max_queue_depth=1 rejects second pending task and keeps only the first pending task.
	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: qd-bay
  name: QueueDepth Bay
  repo: { url: https://github.com/acme/qd-bay, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  assembly_lines: { max_lines: 1, max_queue_depth: 1 }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: verify, role: verify, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
`, nil)
	db, _ := st.DB()
	_, _ = db.Exec(`INSERT INTO runs (id, root_run_id, bay_id, trigger_type, initiator_id, line_id, status, created_at)
		VALUES ('run_active_qd', 'run_active_qd', 'qd-bay', 'cli', 'usr_admin', 'line-1', 'running', '2026-12-30T00:00:00Z')`)

	first, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "qd-bay", InitiatorID: "usr_admin"})
	if err != nil || first.Status != "queued" {
		t.Fatalf("item 05 expected first pending task queued, got %+v (%v)", first, err)
	}
	if _, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "qd-bay", InitiatorID: "usr_admin"}); err == nil || !strings.Contains(err.Error(), "queue_full") {
		t.Fatalf("item 05 expected second pending task rejected with queue_full, got %v", err)
	}
	var queuedCount int
	_ = db.QueryRow(`SELECT COUNT(1) FROM runs WHERE bay_id = 'qd-bay' AND status = 'queued'`).Scan(&queuedCount)
	if queuedCount != 1 {
		t.Fatalf("item 05 expected exactly 1 pending queued task retained, got %d", queuedCount)
	}
}

func TestItem06_BuildToVerify_ValuesAndArtifactMounts(t *testing.T) {
	ctx, _ := setupEngineCtx(t, "solo")
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)

	buildCmd := testutil.CmdWriteOutputsJSON(".faktri/out", ".faktri/out/values.json", `{\"ok\":true}`)
	verifyDefault := testutil.CmdCheckFileContains(".faktri/run-context/stages/build/values.json", "ok")
	verifyArtDefault := testutil.CmdCheckFileContains(".faktri/run-context/stages/build/bundle", "ok")
	verifyArtCustom := testutil.CmdCheckFileContains(".faktri/run-context/custom/my-bundle.json", "ok")

	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: art-bay
  name: Artifact Bay
  repo: { url: https://github.com/acme/art-bay, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - id: build
    role: build
    harness: ci-shell
    command: "`+buildCmd+`"
    produces:
      values_file: .faktri/out/values.json
      artifacts:
        - { name: bundle, path: .faktri/out/values.json }
  - id: verify-values
    role: verify
    harness: ci-shell
    needs: [build]
    consumes:
      - { from_stage: build }
    command: "`+verifyDefault+`"
  - id: verify-default-mount
    role: verify
    harness: ci-shell
    needs: [build]
    consumes:
      - { from_stage: build, artifact: bundle }
    command: "`+verifyArtDefault+`"
  - id: verify-custom-mount
    role: verify
    harness: ci-shell
    needs: [build]
    consumes:
      - { from_stage: build, artifact: bundle, mount_as: custom/my-bundle.json }
    command: "`+verifyArtCustom+`"
`, nil)
	run, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "art-bay", InitiatorID: "usr_admin"})
	if err != nil || run.Status != "completed" {
		t.Fatalf("item 06 expected all 3 consume paths to pass in verify, got %+v (%v)", run, err)
	}
	db, _ := st.DB()
	var valuesCount int
	_ = db.QueryRow(`SELECT COUNT(1) FROM artifacts WHERE run_id = ? AND stage_id = 'build' AND name = 'values.json'`, run.ID).Scan(&valuesCount)
	if valuesCount != 1 {
		t.Fatalf("item 06 expected values.json recorded in artifacts table, got %d", valuesCount)
	}
	_ = os.RemoveAll(filepath.Join(t.TempDir(), "unused"))
}
