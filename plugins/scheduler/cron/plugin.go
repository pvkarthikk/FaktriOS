// Package schedulercron implements scheduler.cron: a real timer-driven background loop for
// bay cron triggers, F14 approval reminders, daily digests, and external watcher polling (K14).
package schedulercron

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	chseam "github.com/pvkarthikk/FaktriOS/internal/seams/channel"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	fedseam "github.com/pvkarthikk/FaktriOS/internal/seams/federation"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	pauseseam "github.com/pvkarthikk/FaktriOS/internal/seams/pause"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	schedseam "github.com/pvkarthikk/FaktriOS/internal/seams/scheduler"
	wseam "github.com/pvkarthikk/FaktriOS/internal/seams/watcher"
	reminderdigest "github.com/pvkarthikk/FaktriOS/plugins/reminder/digest"
)

// Plugin provides scheduler.cron and cleanly stops its goroutine on ctx.Dispose().
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "scheduler/cron" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(policyseam.ServiceKey),
		cordis.Require(mseam.LoaderKey),
		cordis.Require(engseam.ServiceKey),
		cordis.Optional(reminderdigest.ServiceKey),
		cordis.Optional(chseam.ServiceKey),
		cordis.Optional(wseam.ServiceKey),
		cordis.Optional(pauseseam.ServiceKey),
		cordis.Optional(fedseam.TransportKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	rem, _ := cordis.Use[reminderdigest.Service](ctx, reminderdigest.ServiceKey)
	ch, _ := cordis.Use[chseam.Registry](ctx, chseam.ServiceKey)
	wr, _ := cordis.Use[wseam.Registry](ctx, wseam.ServiceKey)
	ps, _ := cordis.Use[pauseseam.Controller](ctx, pauseseam.ServiceKey)

	svc := &cronService{
		ctx:              ctx,
		policy:           pol,
		loader:           ldr,
		engine:           eng,
		reminder:         rem,
		channels:         ch,
		watchers:         wr,
		pause:            ps,
		firedMinutes:     map[string]bool{},
		reminderInterval: time.Hour,
		digestHourUTC:    9,
	}
	if _, err := ctx.Provide(schedseam.ServiceKey, svc); err != nil {
		return err
	}
	ctx.Effect(svc.Stop)
	return nil
}

type cronService struct {
	ctx      *cordis.Context
	policy   policyseam.Service
	loader   mseam.Loader
	engine   engseam.Scheduler
	reminder reminderdigest.Service
	channels chseam.Registry
	watchers wseam.Registry
	pause    pauseseam.Controller

	mu               sync.Mutex
	running          bool
	cancel           context.CancelFunc
	done             chan struct{}
	firedMinutes     map[string]bool
	lastReminderAt   time.Time
	lastDigestDay    string
	reminderInterval time.Duration
	digestHourUTC    int
}

func (s *cronService) Start(interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.running = true
	s.cancel = cancel
	s.done = done
	s.mu.Unlock()

	go func() {
		defer close(done)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case now := <-t.C:
				s.TickNow(now.UTC())
			}
		}
	}()
}

func (s *cronService) Stop() {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	cancel := s.cancel
	done := s.done
	s.running = false
	s.cancel = nil
	s.done = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (s *cronService) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func reminderTargets() []string {
	raw := strings.TrimSpace(os.Getenv("FAKTRI_NOTIFICATION_TARGETS"))
	if raw == "" {
		return []string{"slack"}
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (s *cronService) TickNow(now time.Time) schedseam.TickSummary {
	now = now.UTC()
	var sum schedseam.TickSummary
	minuteKey := now.Format("200601021504")

	bays, err := s.policy.ListBays()
	if err == nil {
		for _, br := range bays {
			if br.Status != "active" || strings.TrimSpace(br.ManifestYAML) == "" {
				continue
			}
			lm, err := s.loader.LoadBytes(br.ManifestPath, []byte(br.ManifestYAML))
			if err != nil {
				continue
			}
			// 1. Cron triggers (N14: skip paused bays).
			for _, trig := range lm.Manifest.Triggers {
				if trig.Type != "cron" || trig.Schedule == "" {
					continue
				}
				if trig.Enabled != nil && !*trig.Enabled {
					continue
				}
				matched, err := s.MatchesCron(trig.Schedule, now)
				if err != nil || !matched {
					continue
				}
				dedupKey := br.ID + ":" + trig.ID + ":" + minuteKey
				s.mu.Lock()
				already := s.firedMinutes[dedupKey]
				if !already {
					s.firedMinutes[dedupKey] = true
				}
				s.mu.Unlock()
				if already {
					continue
				}
				if s.pause != nil {
					if p, _ := s.pause.IsBayPaused(br.ID); p != nil {
						continue
					}
				}
				if _, err := s.engine.Enqueue(engseam.EnqueueRequest{
					BayID:       br.ID,
					TriggerType: "cron",
					InitiatorID: "svc_cron",
				}); err == nil {
					sum.CronRunsEnqueued++
				}
			}
			// 2. External watchers declared in deps[].external (K10, K14).
			if s.watchers != nil {
				for _, dep := range lm.Manifest.Deps {
					if dep.External == nil || dep.External.Source == "" || dep.External.Ref == "" {
						continue
					}
					if _, _, err := s.watchers.PollOnce(dep.External.Source, dep.External.Ref, dep.Bay); err == nil {
						sum.WatchersPolled++
					}
				}
			}
		}
	}

	// 3. F14 pending approval reminders on reminderInterval.
	targets := reminderTargets()
	if s.reminder != nil {
		s.mu.Lock()
		dueRem := s.lastReminderAt.IsZero() || now.Sub(s.lastReminderAt) >= s.reminderInterval
		if dueRem {
			s.lastReminderAt = now
		}
		s.mu.Unlock()
		if dueRem {
			if n, err := s.reminder.SendPendingReminders(targets); err == nil {
				sum.RemindersSent = n
			}
		}

		// 4. F14 daily digest once per UTC day at/after digestHourUTC.
		day := now.Format("2006-01-02")
		s.mu.Lock()
		dueDigest := s.lastDigestDay != day && now.Hour() >= s.digestHourUTC
		if dueDigest {
			s.lastDigestDay = day
		}
		s.mu.Unlock()
		if dueDigest && s.channels != nil {
			if digest, err := s.reminder.BuildDailyDigest(); err == nil {
				s.channels.Notify(targets, chseam.Notification{
					Event:   "daily_digest",
					Summary: digest,
				})
				sum.DigestSent = true
			}
		}
	}

	// 5. P1.18: Drain offline federation outbox for non-revoked peers.
	if s.ctx != nil {
		if fed, ok := cordis.Use[fedseam.Transport](s.ctx, fedseam.TransportKey); ok {
			if peers, err := fed.ListPeers(); err == nil {
				for _, p := range peers {
					if p.Status == "revoked" || p.Endpoint == "" {
						continue
					}
					_, _, _ = fed.FlushOutbox(p.PeerID)
				}
			}
		}
	}

	return sum
}

// MatchesCron evaluates standard 5-field cron expressions (min hour dom month dow) and @hourly/@daily.
func (s *cronService) MatchesCron(expr string, t time.Time) (bool, error) {
	expr = strings.TrimSpace(expr)
	switch expr {
	case "@hourly":
		return t.Minute() == 0, nil
	case "@daily", "@midnight":
		return t.Hour() == 0 && t.Minute() == 0, nil
	}
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return false, fmt.Errorf("invalid cron expression %q: expected 5 fields", expr)
	}
	checks := []struct {
		field string
		val   int
		min   int
		max   int
	}{
		{fields[0], t.Minute(), 0, 59},
		{fields[1], t.Hour(), 0, 23},
		{fields[2], t.Day(), 1, 31},
		{fields[3], int(t.Month()), 1, 12},
		{fields[4], int(t.Weekday()), 0, 6},
	}
	for _, c := range checks {
		ok, err := matchCronField(c.field, c.val, c.min, c.max)
		if err != nil {
			return false, fmt.Errorf("invalid cron field %q: %w", c.field, err)
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

func matchCronField(field string, val, minV, maxV int) (bool, error) {
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "*" {
			return true, nil
		}
		step := 1
		if idx := strings.Index(part, "/"); idx >= 0 {
			s, err := strconv.Atoi(part[idx+1:])
			if err != nil || s <= 0 {
				return false, fmt.Errorf("bad step %q", part)
			}
			step = s
			part = part[:idx]
		}
		lo, hi := minV, maxV
		if part != "*" {
			if idx := strings.Index(part, "-"); idx >= 0 {
				a, err1 := strconv.Atoi(part[:idx])
				b, err2 := strconv.Atoi(part[idx+1:])
				if err1 != nil || err2 != nil || a > b {
					return false, fmt.Errorf("bad range %q", part)
				}
				lo, hi = a, b
			} else {
				n, err := strconv.Atoi(part)
				if err != nil {
					return false, fmt.Errorf("bad value %q", part)
				}
				if step == 1 {
					if n == val {
						return true, nil
					}
					continue
				}
				lo = n
			}
		}
		if val >= lo && val <= hi && (val-lo)%step == 0 {
			return true, nil
		}
	}
	return false, nil
}
