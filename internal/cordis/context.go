package cordis

import (
	"fmt"
	"sync"
)

// Context is the service repository, event dispatcher, realm boundary, and
// plugin mounting handle passed to every Plugin.Apply.
type Context struct {
	mu       sync.RWMutex
	root     *Context
	parent   *Context
	scope    *Scope
	registry *Registry
	bus      *eventBus
	services map[ServiceKey]any
	isolated map[ServiceKey]bool
}

// New creates a fresh root Cordis Context.
func New() *Context {
	root := &Context{
		services: make(map[ServiceKey]any),
		isolated: make(map[ServiceKey]bool),
		bus:      newEventBus(),
	}
	root.root = root
	root.registry = newRegistry(root)
	root.scope = newScope(nil, nil, root, nil)
	root.scope.state = StateActive
	return root
}

// Root returns the root Context.
func (c *Context) Root() *Context {
	return c.root
}

// Scope returns the Scope owning this Context.
func (c *Context) Scope() *Scope {
	return c.scope
}

// Registry returns the shared Registry tracking all mounted scopes.
func (c *Context) Registry() *Registry {
	return c.registry
}

func (c *Context) child(scope *Scope) *Context {
	return &Context{
		root:     c.root,
		parent:   c,
		scope:    scope,
		registry: c.registry,
		bus:      c.bus,
		services: make(map[ServiceKey]any),
		isolated: make(map[ServiceKey]bool),
	}
}

// Isolate returns a child Context where the specified service keys resolve
// strictly within this realm (shadowing parent realms without mutating siblings).
func (c *Context) Isolate(keys ...ServiceKey) *Context {
	iso := make(map[ServiceKey]bool, len(keys))
	for _, k := range keys {
		iso[k] = true
	}
	s := newScope(FuncPlugin{ID: "realm"}, nil, nil, c.scope)
	s.state = StateActive
	child := &Context{
		root:     c.root,
		parent:   c,
		scope:    s,
		registry: c.registry,
		bus:      c.bus,
		services: make(map[ServiceKey]any),
		isolated: iso,
	}
	s.ctx = child
	c.scope.addChild(s)
	return child
}

// serviceStore returns the Context map where key should be stored: if key is
// isolated on c (or an ancestor realm), it binds to that realm; otherwise it
// binds to the root Context so sibling plugins can discover it.
func (c *Context) serviceStore(key ServiceKey) *Context {
	for cur := c; cur != nil; cur = cur.parent {
		if cur.isolated[key] {
			return cur
		}
	}
	return c.root
}

func (c *Context) getService(key ServiceKey) (any, bool) {
	for cur := c; cur != nil; cur = cur.parent {
		cur.mu.RLock()
		val, ok := cur.services[key]
		iso := cur.isolated[key]
		cur.mu.RUnlock()
		if ok {
			return val, true
		}
		if iso {
			return nil, false
		}
	}
	return nil, false
}

// Provide registers impl under key and records a reversible Effect that removes
// it (and suspends dependents) when this Context's scope disposes.
func (c *Context) Provide(key ServiceKey, impl any) (Disposer, error) {
	store := c.serviceStore(key)
	store.mu.Lock()
	if _, exists := store.services[key]; exists {
		store.mu.Unlock()
		return nil, fmt.Errorf("cordis: service %q is already provided in this realm", key)
	}
	store.services[key] = impl
	store.mu.Unlock()

	if c.scope != nil {
		c.scope.recordProvide(key)
	}

	var once sync.Once
	dispose := func() {
		once.Do(func() {
			store.mu.Lock()
			delete(store.services, key)
			store.mu.Unlock()
			if c.scope != nil {
				c.scope.forgetProvide(key)
			}
			c.registry.reconcile()
		})
	}
	c.Effect(dispose)
	c.registry.reconcile()
	return dispose, nil
}

// Effect registers a reversible cleanup function run in LIFO order on dispose/suspend.
func (c *Context) Effect(fn Disposer) {
	if c.scope != nil && fn != nil {
		c.scope.addEffect(fn)
	}
}

// Plugin mounts p into a child scope. If p's required Inject keys are present,
// it activates immediately; otherwise it stays pending and auto-activates when
// those services are provided.
func (c *Context) Plugin(p Plugin, cfg any) (*Scope, error) {
	if p == nil {
		return nil, fmt.Errorf("cordis: cannot mount nil plugin")
	}
	if p.Name() == "" {
		return nil, fmt.Errorf("cordis: plugin name cannot be empty")
	}
	s := newScope(p, cfg, nil, c.scope)
	childCtx := c.child(s)
	s.ctx = childCtx
	c.scope.addChild(s)

	c.registry.registerScope(s)
	if err := c.registry.detectCycles(); err != nil {
		c.registry.unregisterScope(s)
		c.scope.removeChild(s)
		return nil, err
	}
	if err := c.registry.reconcileErr(); err != nil {
		return s, err
	}
	return s, nil
}

// On registers an emit listener with automatic Effect disposal.
func (c *Context) On(spec EventSpec, fn EmitHandler, opts ...ListenerOptions) (Disposer, error) {
	if spec.Mode != ModeEmit {
		return nil, fmt.Errorf("cordis: On requires ModeEmit, got %q for %q", spec.Mode, spec.Name)
	}
	var lo ListenerOptions
	if len(opts) > 0 {
		lo = opts[0]
	}
	d, err := c.bus.add(spec, &listenerEntry{owner: c.scope.Name(), prepend: lo.Prepend, emit: fn})
	if err != nil {
		return nil, err
	}
	c.Effect(d)
	return d, nil
}

// Waterfall registers an around-middleware listener with automatic Effect disposal.
func (c *Context) Waterfall(spec EventSpec, fn WaterfallHandler, opts ...ListenerOptions) (Disposer, error) {
	if spec.Mode != ModeWaterfall {
		return nil, fmt.Errorf("cordis: Waterfall requires ModeWaterfall, got %q for %q", spec.Mode, spec.Name)
	}
	var lo ListenerOptions
	if len(opts) > 0 {
		lo = opts[0]
	}
	d, err := c.bus.add(spec, &listenerEntry{owner: c.scope.Name(), prepend: lo.Prepend, waterfall: fn})
	if err != nil {
		return nil, err
	}
	c.Effect(d)
	return d, nil
}

// Bail registers a bail listener with automatic Effect disposal.
func (c *Context) Bail(spec EventSpec, fn BailHandler, opts ...ListenerOptions) (Disposer, error) {
	if spec.Mode != ModeBail {
		return nil, fmt.Errorf("cordis: Bail requires ModeBail, got %q for %q", spec.Mode, spec.Name)
	}
	var lo ListenerOptions
	if len(opts) > 0 {
		lo = opts[0]
	}
	d, err := c.bus.add(spec, &listenerEntry{owner: c.scope.Name(), prepend: lo.Prepend, bail: fn})
	if err != nil {
		return nil, err
	}
	c.Effect(d)
	return d, nil
}

// Serial registers an ordered listener with automatic Effect disposal.
func (c *Context) Serial(spec EventSpec, fn SerialHandler, opts ...ListenerOptions) (Disposer, error) {
	if spec.Mode != ModeSerial {
		return nil, fmt.Errorf("cordis: Serial requires ModeSerial, got %q for %q", spec.Mode, spec.Name)
	}
	var lo ListenerOptions
	if len(opts) > 0 {
		lo = opts[0]
	}
	d, err := c.bus.add(spec, &listenerEntry{owner: c.scope.Name(), prepend: lo.Prepend, serial: fn})
	if err != nil {
		return nil, err
	}
	c.Effect(d)
	return d, nil
}

// Parallel registers a concurrent listener with automatic Effect disposal.
func (c *Context) Parallel(spec EventSpec, fn ParallelHandler, opts ...ListenerOptions) (Disposer, error) {
	if spec.Mode != ModeParallel {
		return nil, fmt.Errorf("cordis: Parallel requires ModeParallel, got %q for %q", spec.Mode, spec.Name)
	}
	var lo ListenerOptions
	if len(opts) > 0 {
		lo = opts[0]
	}
	d, err := c.bus.add(spec, &listenerEntry{owner: c.scope.Name(), prepend: lo.Prepend, parallel: fn})
	if err != nil {
		return nil, err
	}
	c.Effect(d)
	return d, nil
}

// Emit dispatches a ModeEmit event.
func (c *Context) Emit(spec EventSpec, payload any) error {
	return c.bus.emit(c, spec, payload)
}

// DispatchWaterfall dispatches a ModeWaterfall around-middleware chain ending at base.
func (c *Context) DispatchWaterfall(spec EventSpec, payload any, base WaterfallNext) (any, error) {
	return c.bus.waterfall(c, spec, payload, base)
}

// DispatchBail dispatches a ModeBail event returning the first non-nil result.
func (c *Context) DispatchBail(spec EventSpec, payload any) (any, error) {
	return c.bus.bail(c, spec, payload)
}

// DispatchSerial dispatches a ModeSerial event stopping on the first error.
func (c *Context) DispatchSerial(spec EventSpec, payload any) error {
	return c.bus.serial(c, spec, payload)
}

// DispatchParallel dispatches a ModeParallel event concurrently and joins errors.
func (c *Context) DispatchParallel(spec EventSpec, payload any) error {
	return c.bus.parallel(c, spec, payload)
}

// Dispose tears down this Context's scope (and all children/effects LIFO).
func (c *Context) Dispose() {
	if c.scope != nil {
		c.scope.Dispose()
	}
}
