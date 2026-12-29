// Package sandboxcontainer implements the default container sandbox.runner Cordis plugin (R2, S3, S10, S14, N1).
package sandboxcontainer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	sbseam "github.com/pvkarthikk/FaktriOS/internal/seams/sandbox"
	sandboxos "github.com/pvkarthikk/FaktriOS/plugins/sandbox/os"
)

// Plugin provides the default sandbox.runner enforcing digest-pinned container images & per-role network rules.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "sandbox/container" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(policyseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	pol, err := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	if err != nil {
		return err
	}
	_, err = ctx.Provide(sbseam.ServiceKey, &containerRunner{
		policy: pol,
		osRun:  sandboxos.NewRunner(),
	})
	return err
}

type containerRunner struct {
	policy policyseam.Service
	osRun  sbseam.Runner
}

func (*containerRunner) Name() string { return "container" }

func (c *containerRunner) Prepare(spec sbseam.Spec) (sbseam.Instance, error) {
	ceilings := c.policy.Ceilings()
	if spec.Isolation == "" {
		spec.Isolation = "container"
	}
	if spec.Isolation == "container" && !ceilings.AllowUnpinnedImages {
		if spec.Image != "" && !strings.Contains(spec.Image, "@sha256:") {
			return nil, fmt.Errorf("sandbox policy (R2/S14): container image %q must be digest-pinned (@sha256:...)", spec.Image)
		}
	}
	if len(spec.BlockedPorts) == 0 {
		spec.BlockedPorts = []int{7421, 7422}
	}
	// Verify allowed_hosts stay inside factory egress ceiling (N16).
	if len(ceilings.AllowedEgressHosts) > 0 && spec.Network == "allowlist" {
		allowed := map[string]bool{}
		for _, h := range ceilings.AllowedEgressHosts {
			allowed[strings.ToLower(strings.TrimSpace(h))] = true
		}
		for _, h := range spec.AllowedHosts {
			if !allowed[strings.ToLower(strings.TrimSpace(h))] {
				return nil, fmt.Errorf("sandbox policy (N16): host %q exceeds factory egress ceiling", h)
			}
		}
	}

	osInst, err := c.osRun.Prepare(spec)
	if err != nil {
		return nil, err
	}
	useDocker := os.Getenv("FAKTRI_USE_DOCKER") == "1" && spec.Isolation == "container" && spec.Image != ""
	if useDocker {
		if _, err := exec.LookPath("docker"); err != nil {
			useDocker = false
		}
	}
	return &containerInstance{
		spec:      osInst.Spec(),
		inner:     osInst,
		useDocker: useDocker,
	}, nil
}

type containerInstance struct {
	spec      sbseam.Spec
	inner     sbseam.Instance
	useDocker bool
}

func (c *containerInstance) Spec() sbseam.Spec { return c.spec }

func (c *containerInstance) CheckHostAllowed(host string, port int) error {
	return c.inner.CheckHostAllowed(host, port)
}

func (c *containerInstance) Exec(ctx context.Context, argv []string, stdin string) (sbseam.ExecResult, error) {
	if c.useDocker {
		dockerArgs := []string{"docker", "run", "--rm", "--network", "none", "-v", c.spec.Workdir + ":/work", "-w", "/work"}
		if c.spec.StageRole != "build" {
			for k, v := range c.spec.Secrets {
				dockerArgs = append(dockerArgs, "-e", k+"="+v)
			}
		}
		dockerArgs = append(dockerArgs, c.spec.Image)
		dockerArgs = append(dockerArgs, argv...)
		return c.inner.Exec(ctx, dockerArgs, stdin)
	}
	return c.inner.Exec(ctx, argv, stdin)
}

func (c *containerInstance) Cleanup() error {
	return c.inner.Cleanup()
}
