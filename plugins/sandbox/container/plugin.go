// Package sandboxcontainer implements the default container sandbox.runner Cordis plugin (R2, S3, S10, S14, N1, K1).
package sandboxcontainer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/egressproxy"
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

var (
	dockerProbeOnce sync.Once
	dockerProbeOK   bool
)

func dockerDaemonAvailable() bool {
	if os.Getenv("FAKTRI_USE_DOCKER") == "1" {
		if _, err := exec.LookPath("docker"); err != nil {
			return false
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, "docker", "info", "--format", "{{.ServerVersion}}").Run() == nil
	}
	dockerProbeOnce.Do(func() {
		if _, err := exec.LookPath("docker"); err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		dockerProbeOK = exec.CommandContext(ctx, "docker", "info", "--format", "{{.ServerVersion}}").Run() == nil
	})
	return dockerProbeOK
}

func dockerImagePresent(image string) bool {
	if image == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "docker", "image", "inspect", image).Run() == nil
}

func (c *containerRunner) Prepare(spec sbseam.Spec) (sbseam.Instance, error) {
	ceilings := c.policy.Ceilings()
	if spec.Isolation == "" {
		spec.Isolation = "container"
	}
	if spec.Isolation == "none" && !ceilings.AllowUnsandboxedAgents {
		return nil, fmt.Errorf("sandbox policy (S3): isolation=none is forbidden by default; requires [security.ceilings].allow_unsandboxed_agents = true")
	}
	if spec.Isolation == "container" && !ceilings.AllowUnpinnedImages {
		if spec.Image == "" {
			return nil, fmt.Errorf("sandbox policy (R2/S3/S14): container isolation requires a digest-pinned image (@sha256:...)")
		}
		if !strings.Contains(spec.Image, "@sha256:") {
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

	useDocker := false
	if spec.Isolation == "container" && spec.Image != "" {
		avail := dockerDaemonAvailable()
		if os.Getenv("FAKTRI_REQUIRE_DOCKER") == "1" && !avail {
			_ = osInst.Cleanup()
			return nil, fmt.Errorf("sandbox policy (K1): FAKTRI_REQUIRE_DOCKER=1 set but Docker daemon is unavailable")
		}
		if avail && (os.Getenv("FAKTRI_USE_DOCKER") == "1" || dockerImagePresent(spec.Image)) {
			useDocker = true
		}
	}

	inst := &containerInstance{
		spec:      osInst.Spec(),
		inner:     osInst,
		useDocker: useDocker,
	}
	// K1: When running a container with network=allowlist, start a container-reachable egress proxy
	// on 0.0.0.0:0 so the container can ONLY reach allowed_hosts via host.docker.internal:<port>.
	if useDocker && spec.Network == "allowlist" {
		p, err := egressproxy.New("0.0.0.0:0", osInst.CheckHostAllowed)
		if err != nil {
			_ = osInst.Cleanup()
			return nil, fmt.Errorf("sandbox/container start egress proxy: %w", err)
		}
		inst.containerProxy = p
	}
	return inst, nil
}

type containerInstance struct {
	spec           sbseam.Spec
	inner          sbseam.Instance
	useDocker      bool
	containerProxy *egressproxy.Server
}

func (c *containerInstance) Spec() sbseam.Spec { return c.spec }

func (c *containerInstance) CheckHostAllowed(host string, port int) error {
	return c.inner.CheckHostAllowed(host, port)
}

func (c *containerInstance) Exec(ctx context.Context, argv []string, stdin string) (sbseam.ExecResult, error) {
	if c.useDocker {
		dockerArgs := []string{
			"docker", "run", "--rm",
			"--cap-drop=ALL",
			"--security-opt=no-new-privileges",
			"--pids-limit=256",
			"-v", c.spec.Workdir + ":/work",
			"-w", "/work",
		}
		if c.spec.Network == "allowlist" && c.containerProxy != nil {
			proxyAddr := "http://host.docker.internal:" + strconv.Itoa(c.containerProxy.Port())
			dockerArgs = append(dockerArgs,
				"--add-host=host.docker.internal:host-gateway",
				"-e", "HTTP_PROXY="+proxyAddr,
				"-e", "HTTPS_PROXY="+proxyAddr,
				"-e", "ALL_PROXY="+proxyAddr,
				"-e", "http_proxy="+proxyAddr,
				"-e", "https_proxy="+proxyAddr,
				"-e", "all_proxy="+proxyAddr,
				"-e", "NO_PROXY=",
				"-e", "no_proxy=",
				"-e", "FAKTRI_SANDBOX_EFFECTIVE=docker-egress-proxy",
			)
		} else {
			dockerArgs = append(dockerArgs,
				"--network", "none",
				"-e", "FAKTRI_SANDBOX_EFFECTIVE=docker-network-none",
			)
		}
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
	var err1 error
	if c.containerProxy != nil {
		err1 = c.containerProxy.Close()
	}
	err2 := c.inner.Cleanup()
	if err1 != nil {
		return err1
	}
	return err2
}
