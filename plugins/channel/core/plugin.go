// Package channelcore implements channel.registry along with cli:stdout, webhook notifiers,
// and cron & git-poll triggers (obeying ignore_faktri_commits, B9, B11).
package channelcore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	chseam "github.com/pvkarthikk/FaktriOS/internal/seams/channel"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	redactseam "github.com/pvkarthikk/FaktriOS/internal/seams/redact"
)

// Plugin provides channel.registry and mounts Phase 4 triggers (cron, git) and notifiers (cli:stdout, webhook).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "channel/core" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(policyseam.ServiceKey),
		cordis.Require(mseam.LoaderKey),
		cordis.Require(engseam.ServiceKey),
		cordis.Require(redactseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	red, _ := cordis.MustUse[redactseam.Scrubber](ctx, redactseam.ServiceKey)

	reg := &registry{
		notifiers: map[string]chseam.Notifier{},
		triggers:  map[string]chseam.Trigger{},
		redact:    red,
	}
	if _, err := ctx.Provide(chseam.ServiceKey, reg); err != nil {
		return err
	}
	ctx.Effect(reg.RegisterNotifier(stdoutNotifier{}))
	ctx.Effect(reg.RegisterNotifier(webhookNotifier{}))
	ctx.Effect(reg.RegisterTrigger(&cronTrigger{policy: pol, loader: ldr, engine: eng}))
	ctx.Effect(reg.RegisterTrigger(&gitPollTrigger{policy: pol, loader: ldr, engine: eng, lastSeen: map[string]string{}}))
	return nil
}

type registry struct {
	mu        sync.RWMutex
	notifiers map[string]chseam.Notifier
	triggers  map[string]chseam.Trigger
	redact    redactseam.Scrubber
}

func (r *registry) RegisterNotifier(n chseam.Notifier) cordis.Disposer {
	k := n.Kind()
	r.mu.Lock()
	r.notifiers[k] = n
	r.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			delete(r.notifiers, k)
			r.mu.Unlock()
		})
	}
}

func (r *registry) RegisterTrigger(t chseam.Trigger) cordis.Disposer {
	k := t.Kind()
	r.mu.Lock()
	r.triggers[k] = t
	r.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			delete(r.triggers, k)
			r.mu.Unlock()
		})
	}
}

func (r *registry) Notify(targets []string, n chseam.Notification) []error {
	n.Summary = r.redact.Scrub(n.Summary)
	var errs []error
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, tgt := range targets {
		kind := tgt
		if idx := strings.Index(tgt, ":"); idx > 0 {
			kind = tgt[:idx]
		}
		if strings.HasPrefix(tgt, "http://") || strings.HasPrefix(tgt, "https://") {
			kind = "webhook"
		}
		if nf, ok := r.notifiers[kind]; ok {
			if err := nf.Send(tgt, n); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errs
}

func (r *registry) PollTriggers(kind, bayID string) (int, error) {
	r.mu.RLock()
	tr, ok := r.triggers[kind]
	r.mu.RUnlock()
	if !ok {
		return 0, fmt.Errorf("unknown trigger kind %q", kind)
	}
	return tr.PollOnce(bayID)
}

func (r *registry) NotifierKinds() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.notifiers))
	for k := range r.notifiers {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (r *registry) TriggerKinds() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.triggers))
	for k := range r.triggers {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type stdoutNotifier struct{}

func (stdoutNotifier) Kind() string { return "cli" }
func (stdoutNotifier) Send(_ string, _ chseam.Notification) error {
	return nil
}

type webhookNotifier struct{}

func (webhookNotifier) Kind() string { return "webhook" }
func (webhookNotifier) Send(target string, n chseam.Notification) error {
	url := strings.TrimPrefix(target, "webhook:")
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return nil
	}
	b, _ := json.Marshal(n)
	cl := &http.Client{Timeout: 5 * time.Second}
	resp, err := cl.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("webhook %s returned HTTP %d", url, resp.StatusCode)
	}
	return nil
}

type cronTrigger struct {
	policy policyseam.Service
	loader mseam.Loader
	engine engseam.Scheduler
}

func (*cronTrigger) Kind() string { return "cron" }
func (c *cronTrigger) PollOnce(bayID string) (int, error) {
	bay, err := c.policy.GetBay(bayID)
	if err != nil || bay == nil || bay.Status != "active" {
		return 0, err
	}
	lm, err := c.loader.LoadBytes(bay.ManifestPath, []byte(bay.ManifestYAML))
	if err != nil {
		return 0, err
	}
	fired := 0
	for _, tr := range lm.Manifest.Triggers {
		if tr.Type == "cron" && (tr.Enabled == nil || *tr.Enabled) {
			if _, err := c.engine.Enqueue(engseam.EnqueueRequest{
				BayID:       bay.ID,
				TriggerType: "cron",
				InitiatorID: "svc_cron",
			}); err == nil {
				fired++
			}
		}
	}
	return fired, nil
}

type gitPollTrigger struct {
	policy   policyseam.Service
	loader   mseam.Loader
	engine   engseam.Scheduler
	mu       sync.Mutex
	lastSeen map[string]string
}

func (*gitPollTrigger) Kind() string { return "git" }
func (g *gitPollTrigger) PollOnce(bayID string) (int, error) {
	bay, err := g.policy.GetBay(bayID)
	if err != nil || bay == nil || bay.Status != "active" {
		return 0, err
	}
	lm, err := g.loader.LoadBytes(bay.ManifestPath, []byte(bay.ManifestYAML))
	if err != nil {
		return 0, err
	}
	fired := 0
	for _, tr := range lm.Manifest.Triggers {
		if tr.Type != "git" || (tr.Enabled != nil && !*tr.Enabled) {
			continue
		}
		branch := tr.Branch
		if branch == "" {
			branch = bay.TrustedBranch
		}
		shaB, err := exec.Command("git", "-C", bay.RepoPath, "rev-parse", branch).Output()
		if err != nil {
			continue
		}
		sha := strings.TrimSpace(string(shaB))
		g.mu.Lock()
		prev := g.lastSeen[bay.ID+":"+tr.ID]
		g.lastSeen[bay.ID+":"+tr.ID] = sha
		g.mu.Unlock()
		if sha == "" || sha == prev {
			continue
		}
		// B9 / N4: Obey ignore_faktri_commits (default true)!
		ignoreBot := tr.IgnoreFaktriCommits == nil || *tr.IgnoreFaktriCommits
		if ignoreBot {
			msgB, _ := exec.Command("git", "-C", bay.RepoPath, "log", "-n", "1", "--format=%B", sha).Output()
			if strings.Contains(string(msgB), "Faktri-Bot-Commit: true") {
				continue
			}
		}
		authorB, _ := exec.Command("git", "-C", bay.RepoPath, "log", "-n", "1", "--format=%ae", sha).Output()
		if _, err := g.engine.Enqueue(engseam.EnqueueRequest{
			BayID:          bay.ID,
			TriggerType:    "git",
			InitiatorID:    "svc_git",
			GitAuthorEmail: strings.TrimSpace(string(authorB)),
		}); err == nil {
			fired++
		}
	}
	return fired, nil
}
