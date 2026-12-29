package cordis

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
)

func TestReactiveInjectSuspendAndReactivate(t *testing.T) {
	ctx := New()
	defer ctx.Dispose()

	const keySvc ServiceKey = "demo.svc"
	var activations int
	var disposals int

	// Mount consumer BEFORE provider (out-of-order mounting).
	consumerScope, err := ctx.Plugin(FuncPlugin{
		ID:   "consumer",
		Deps: []Dependency{Require(keySvc)},
		Fn: func(c *Context, _ any) error {
			val, err := MustUse[string](c, keySvc)
			if err != nil {
				return err
			}
			if val == "" {
				return errors.New("empty service value")
			}
			activations++
			c.Effect(func() { disposals++ })
			return nil
		},
	}, nil)
	if err != nil {
		t.Fatalf("mount consumer failed: %v", err)
	}
	if consumerScope.State() != StatePending {
		t.Fatalf("expected consumer pending, got %s", consumerScope.State())
	}

	// Mount provider -> consumer auto-activates.
	prov1, err := ctx.Plugin(FuncPlugin{
		ID: "provider-1",
		Fn: func(c *Context, _ any) error {
			_, err := c.Provide(keySvc, "v1")
			return err
		},
	}, nil)
	if err != nil {
		t.Fatalf("mount provider-1 failed: %v", err)
	}
	if consumerScope.State() != StateActive || activations != 1 {
		t.Fatalf("expected consumer active (1), got state=%s activations=%d", consumerScope.State(), activations)
	}

	// Dispose provider-1 -> consumer suspends and unwinds effects.
	prov1.Dispose()
	if consumerScope.State() != StateSuspended || disposals != 1 {
		t.Fatalf("expected consumer suspended (disposals=1), got state=%s disposals=%d", consumerScope.State(), disposals)
	}

	// Mount replacement provider-2 -> consumer reactivates automatically.
	if _, err := ctx.Plugin(FuncPlugin{
		ID: "provider-2",
		Fn: func(c *Context, _ any) error {
			_, err := c.Provide(keySvc, "v2")
			return err
		},
	}, nil); err != nil {
		t.Fatalf("mount provider-2 failed: %v", err)
	}
	if consumerScope.State() != StateActive || activations != 2 {
		t.Fatalf("expected consumer reactivated (2), got state=%s activations=%d", consumerScope.State(), activations)
	}
}

func TestLIFOEffectUnwindingAndApplyRollback(t *testing.T) {
	ctx := New()
	var order []string

	s, err := ctx.Plugin(FuncPlugin{
		ID: "lifo-plugin",
		Fn: func(c *Context, _ any) error {
			c.Effect(func() { order = append(order, "first") })
			c.Effect(func() { order = append(order, "second") })
			c.Effect(func() { order = append(order, "third") })
			return nil
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Dispose()
	if strings.Join(order, ",") != "third,second,first" {
		t.Fatalf("expected LIFO order third,second,first, got %v", order)
	}

	var rolledBack bool
	failScope, err := ctx.Plugin(FuncPlugin{
		ID: "failing-plugin",
		Fn: func(c *Context, _ any) error {
			c.Effect(func() { rolledBack = true })
			return errors.New("boom")
		},
	}, nil)
	if err == nil || failScope.State() != StateFailed || !rolledBack {
		t.Fatalf("expected failed state with rollback, err=%v state=%v rolledBack=%v", err, failScope.State(), rolledBack)
	}
}

func TestAllFiveEventDispatchModes(t *testing.T) {
	ctx := New()
	defer ctx.Dispose()

	evEmit := EventSpec{Name: "test/emit", Mode: ModeEmit}
	evWF := EventSpec{Name: "test/wf", Mode: ModeWaterfall}
	evBail := EventSpec{Name: "test/bail", Mode: ModeBail}
	evSerial := EventSpec{Name: "test/serial", Mode: ModeSerial}
	evPar := EventSpec{Name: "test/par", Mode: ModeParallel}

	// ModeEmit.
	var emitted []string
	_, _ = ctx.On(evEmit, func(_ *Context, p any) { emitted = append(emitted, "a:"+p.(string)) })
	_, _ = ctx.On(evEmit, func(_ *Context, p any) { emitted = append(emitted, "b:"+p.(string)) })
	if err := ctx.Emit(evEmit, "hi"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(emitted, ",") != "a:hi,b:hi" {
		t.Fatalf("unexpected emit order: %v", emitted)
	}

	// ModeWaterfall with Prepend and wrapping.
	_, _ = ctx.Waterfall(evWF, func(_ *Context, p any, next WaterfallNext) (any, error) {
		res, err := next(p.(string) + "->normal")
		return res.(string) + "->normal_after", err
	})
	_, _ = ctx.Waterfall(evWF, func(_ *Context, p any, next WaterfallNext) (any, error) {
		return next(p.(string) + "->prepended")
	}, ListenerOptions{Prepend: true})
	wfRes, err := ctx.DispatchWaterfall(evWF, "start", func(p any) (any, error) {
		return p.(string) + "->base", nil
	})
	if err != nil || wfRes.(string) != "start->prepended->normal->base->normal_after" {
		t.Fatalf("unexpected waterfall result: %v (err=%v)", wfRes, err)
	}

	// Mode mismatch rejected.
	if _, err := ctx.On(EventSpec{Name: "test/wf", Mode: ModeEmit}, func(_ *Context, _ any) {}); err == nil {
		t.Fatalf("expected dispatch mode mismatch error")
	}

	// ModeBail stops at first non-nil.
	_, _ = ctx.Bail(evBail, func(_ *Context, _ any) any { return nil })
	_, _ = ctx.Bail(evBail, func(_ *Context, _ any) any { return "stopped" })
	_, _ = ctx.Bail(evBail, func(_ *Context, _ any) any { t.Fatal("should not run after bail"); return "bad" })
	bailRes, err := ctx.DispatchBail(evBail, nil)
	if err != nil || bailRes != "stopped" {
		t.Fatalf("unexpected bail result: %v (err=%v)", bailRes, err)
	}

	// ModeSerial stops on error.
	var ranSecond bool
	_, _ = ctx.Serial(evSerial, func(_ *Context, _ any) error { return errors.New("stop") })
	_, _ = ctx.Serial(evSerial, func(_ *Context, _ any) error { ranSecond = true; return nil })
	if err := ctx.DispatchSerial(evSerial, nil); err == nil || ranSecond {
		t.Fatalf("expected serial stop on error, err=%v ranSecond=%v", err, ranSecond)
	}

	// ModeParallel executes concurrently and joins errors.
	var count atomic.Int32
	_, _ = ctx.Parallel(evPar, func(_ *Context, _ any) error { count.Add(1); return nil })
	_, _ = ctx.Parallel(evPar, func(_ *Context, _ any) error { count.Add(1); return errors.New("p2") })
	if err := ctx.DispatchParallel(evPar, nil); err == nil || count.Load() != 2 {
		t.Fatalf("expected parallel err and count=2, err=%v count=%d", err, count.Load())
	}
}

func TestIsolateRealmAndSealedProtection(t *testing.T) {
	root := New()
	defer root.Dispose()

	const keySvc ServiceKey = "realm.svc"
	if _, err := root.Provide(keySvc, "root-impl"); err != nil {
		t.Fatal(err)
	}

	realm := root.Isolate(keySvc)
	if _, err := realm.Provide(keySvc, "realm-impl"); err != nil {
		t.Fatal(err)
	}

	rootVal, _ := Use[string](root, keySvc)
	realmVal, _ := Use[string](realm, keySvc)
	if rootVal != "root-impl" || realmVal != "realm-impl" {
		t.Fatalf("isolation failed: root=%q realm=%q", rootVal, realmVal)
	}

	// Sealed plugin cannot be disabled via profile override.
	loader := NewLoader()
	loader.Register(Profile{
		Name: "sec",
		Entries: []ProfileEntry{
			{Plugin: FuncPlugin{ID: "security-guard", Sealed_: true}},
		},
	})
	testCtx := New()
	defer testCtx.Dispose()
	if err := loader.MountProfile(testCtx, "sec", ProfileOverride{Name: "security-guard", Disabled: true}); err == nil {
		t.Fatalf("expected error refusing to disable sealed plugin")
	}
}
