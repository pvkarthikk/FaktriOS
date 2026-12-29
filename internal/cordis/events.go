package cordis

import (
	"errors"
	"fmt"
	"sync"
)

// DispatchMode defines an event's public invocation contract (Cordis Primer).
type DispatchMode string

const (
	ModeEmit      DispatchMode = "emit"      // synchronous fire-and-forget observation
	ModeWaterfall DispatchMode = "waterfall" // around-middleware (ctx, payload, next)
	ModeBail      DispatchMode = "bail"      // stops at first non-nil return value
	ModeSerial    DispatchMode = "serial"    // ordered execution, stops on error
	ModeParallel  DispatchMode = "parallel"  // concurrent fan-out joining errors
)

// EventSpec declares a typed event name and its immutable dispatch mode.
type EventSpec struct {
	Name string
	Mode DispatchMode
}

// ListenerOptions configures listener placement.
type ListenerOptions struct {
	// Prepend inserts the listener before ordinary registrations (used by Sealed
	// security interceptors on waterfall hooks).
	Prepend bool
}

// EmitHandler observes an event with no return value.
type EmitHandler func(ctx *Context, payload any)

// WaterfallNext delegates to the next listener in a waterfall chain.
type WaterfallNext func(payload any) (any, error)

// WaterfallHandler wraps, transforms, or short-circuits a waterfall event.
type WaterfallHandler func(ctx *Context, payload any, next WaterfallNext) (any, error)

// BailHandler returns a non-nil value to short-circuit dispatch.
type BailHandler func(ctx *Context, payload any) any

// SerialHandler runs in registration order and may abort by returning an error.
type SerialHandler func(ctx *Context, payload any) error

// ParallelHandler runs concurrently with peer listeners.
type ParallelHandler func(ctx *Context, payload any) error

type listenerEntry struct {
	id        uint64
	owner     string
	prepend   bool
	emit      EmitHandler
	waterfall WaterfallHandler
	bail      BailHandler
	serial    SerialHandler
	parallel  ParallelHandler
}

type eventChannel struct {
	mode      DispatchMode
	listeners []*listenerEntry
}

type eventBus struct {
	mu       sync.RWMutex
	nextID   uint64
	channels map[string]*eventChannel
}

func newEventBus() *eventBus {
	return &eventBus{
		channels: make(map[string]*eventChannel),
	}
}

func (b *eventBus) ensureModeLocked(spec EventSpec) (*eventChannel, error) {
	ch, ok := b.channels[spec.Name]
	if !ok {
		ch = &eventChannel{mode: spec.Mode}
		b.channels[spec.Name] = ch
		return ch, nil
	}
	if ch.mode != spec.Mode {
		return nil, fmt.Errorf("cordis: event %q registered with mode %q, cannot use as %q", spec.Name, ch.mode, spec.Mode)
	}
	return ch, nil
}

func (b *eventBus) add(spec EventSpec, entry *listenerEntry) (Disposer, error) {
	b.mu.Lock()
	ch, err := b.ensureModeLocked(spec)
	if err != nil {
		b.mu.Unlock()
		return nil, err
	}
	b.nextID++
	entry.id = b.nextID
	if entry.prepend {
		// Keep prepended listeners in FIFO order among themselves, before normal ones.
		idx := 0
		for idx < len(ch.listeners) && ch.listeners[idx].prepend {
			idx++
		}
		ch.listeners = append(ch.listeners, nil)
		copy(ch.listeners[idx+1:], ch.listeners[idx:])
		ch.listeners[idx] = entry
	} else {
		ch.listeners = append(ch.listeners, entry)
	}
	b.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			c, ok := b.channels[spec.Name]
			if !ok {
				return
			}
			for i, e := range c.listeners {
				if e.id == entry.id {
					c.listeners = append(c.listeners[:i], c.listeners[i+1:]...)
					break
				}
			}
		})
	}, nil
}

func (b *eventBus) snapshot(spec EventSpec) ([]*listenerEntry, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	ch, ok := b.channels[spec.Name]
	if !ok {
		return nil, nil
	}
	if ch.mode != spec.Mode {
		return nil, fmt.Errorf("cordis: event %q registered with mode %q, cannot dispatch as %q", spec.Name, ch.mode, spec.Mode)
	}
	cp := make([]*listenerEntry, len(ch.listeners))
	copy(cp, ch.listeners)
	return cp, nil
}

func (b *eventBus) emit(ctx *Context, spec EventSpec, payload any) error {
	if spec.Mode != ModeEmit {
		return fmt.Errorf("cordis: event %q is %q, not %q", spec.Name, spec.Mode, ModeEmit)
	}
	list, err := b.snapshot(spec)
	if err != nil {
		return err
	}
	for _, e := range list {
		e.emit(ctx, payload)
	}
	return nil
}

func (b *eventBus) waterfall(ctx *Context, spec EventSpec, payload any, base WaterfallNext) (any, error) {
	if spec.Mode != ModeWaterfall {
		return nil, fmt.Errorf("cordis: event %q is %q, not %q", spec.Name, spec.Mode, ModeWaterfall)
	}
	list, err := b.snapshot(spec)
	if err != nil {
		return nil, err
	}
	var dispatch func(idx int, cur any) (any, error)
	dispatch = func(idx int, cur any) (any, error) {
		if idx >= len(list) {
			if base != nil {
				return base(cur)
			}
			return cur, nil
		}
		e := list[idx]
		return e.waterfall(ctx, cur, func(nextPayload any) (any, error) {
			return dispatch(idx+1, nextPayload)
		})
	}
	return dispatch(0, payload)
}

func (b *eventBus) bail(ctx *Context, spec EventSpec, payload any) (any, error) {
	if spec.Mode != ModeBail {
		return nil, fmt.Errorf("cordis: event %q is %q, not %q", spec.Name, spec.Mode, ModeBail)
	}
	list, err := b.snapshot(spec)
	if err != nil {
		return nil, err
	}
	for _, e := range list {
		if res := e.bail(ctx, payload); res != nil {
			return res, nil
		}
	}
	return nil, nil
}

func (b *eventBus) serial(ctx *Context, spec EventSpec, payload any) error {
	if spec.Mode != ModeSerial {
		return fmt.Errorf("cordis: event %q is %q, not %q", spec.Name, spec.Mode, ModeSerial)
	}
	list, err := b.snapshot(spec)
	if err != nil {
		return err
	}
	for _, e := range list {
		if err := e.serial(ctx, payload); err != nil {
			return err
		}
	}
	return nil
}

func (b *eventBus) parallel(ctx *Context, spec EventSpec, payload any) error {
	if spec.Mode != ModeParallel {
		return fmt.Errorf("cordis: event %q is %q, not %q", spec.Name, spec.Mode, ModeParallel)
	}
	list, err := b.snapshot(spec)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return nil
	}
	var wg sync.WaitGroup
	errs := make([]error, len(list))
	for i, e := range list {
		wg.Add(1)
		go func(idx int, fn ParallelHandler) {
			defer wg.Done()
			errs[idx] = fn(ctx, payload)
		}(i, e.parallel)
	}
	wg.Wait()
	return errors.Join(errs...)
}
