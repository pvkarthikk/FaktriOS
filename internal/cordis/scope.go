package cordis

import (
	"fmt"
	"sync"
)

// ScopeState tracks a plugin scope's lifecycle.
type ScopeState string

const (
	StatePending   ScopeState = "pending"
	StateActive    ScopeState = "active"
	StateSuspended ScopeState = "suspended"
	StateDisposed  ScopeState = "disposed"
	StateFailed    ScopeState = "failed"
)

// Scope owns one mounted plugin instance, its child scopes, its provided
// services, and its reversible effects (unwound strictly LIFO on teardown).
type Scope struct {
	mu       sync.Mutex
	plugin   Plugin
	cfg      any
	ctx      *Context
	parent   *Scope
	children []*Scope
	effects  []Disposer
	provides []ServiceKey
	state    ScopeState
	err      error
}

func newScope(p Plugin, cfg any, ctx *Context, parent *Scope) *Scope {
	return &Scope{
		plugin: p,
		cfg:    cfg,
		ctx:    ctx,
		parent: parent,
		state:  StatePending,
	}
}

// State returns the scope's current lifecycle state.
func (s *Scope) State() ScopeState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// Err returns the last error encountered during activation, if any.
func (s *Scope) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Name returns the mounted plugin's name.
func (s *Scope) Name() string {
	if s.plugin == nil {
		return "root"
	}
	return s.plugin.Name()
}

// Sealed reports whether the mounted plugin is sealed.
func (s *Scope) Sealed() bool {
	if s.plugin == nil {
		return false
	}
	return isSealed(s.plugin)
}

func (s *Scope) addEffect(fn Disposer) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	s.effects = append(s.effects, fn)
	s.mu.Unlock()
}

func (s *Scope) addChild(child *Scope) {
	s.mu.Lock()
	s.children = append(s.children, child)
	s.mu.Unlock()
}

func (s *Scope) removeChild(child *Scope) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, c := range s.children {
		if c == child {
			s.children = append(s.children[:i], s.children[i+1:]...)
			break
		}
	}
}

func (s *Scope) recordProvide(key ServiceKey) {
	s.mu.Lock()
	s.provides = append(s.provides, key)
	s.mu.Unlock()
}

func (s *Scope) forgetProvide(key ServiceKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, k := range s.provides {
		if k == key {
			s.provides = append(s.provides[:i], s.provides[i+1:]...)
			break
		}
	}
}

// unwindChildrenAndEffects disposes child scopes (LIFO) then runs effects (LIFO).
func (s *Scope) unwindChildrenAndEffects() {
	s.mu.Lock()
	children := s.children
	s.children = nil
	effects := s.effects
	s.effects = nil
	s.provides = nil
	s.mu.Unlock()

	for i := len(children) - 1; i >= 0; i-- {
		children[i].Dispose()
	}
	for i := len(effects) - 1; i >= 0; i-- {
		effects[i]()
	}
}

// suspend tears down active effects while remaining registered so the scope
// reactivates automatically once its required services return.
func (s *Scope) suspend() {
	s.mu.Lock()
	if s.state != StateActive {
		s.mu.Unlock()
		return
	}
	s.state = StateSuspended
	s.mu.Unlock()

	s.unwindChildrenAndEffects()
}

// Dispose permanently unmounts this scope and unwinds all children and effects LIFO.
func (s *Scope) Dispose() {
	s.mu.Lock()
	if s.state == StateDisposed {
		s.mu.Unlock()
		return
	}
	s.state = StateDisposed
	parent := s.parent
	s.mu.Unlock()

	s.unwindChildrenAndEffects()
	if parent != nil {
		parent.removeChild(s)
	}
	if s.ctx != nil && s.ctx.registry != nil && s.plugin != nil {
		s.ctx.registry.unregisterScope(s)
		s.ctx.registry.reconcile()
	}
}

func (s *Scope) depsSatisfied() bool {
	if s.plugin == nil {
		return true
	}
	for _, dep := range s.plugin.Inject() {
		if dep.Optional {
			continue
		}
		if _, ok := s.ctx.getService(dep.Key); !ok {
			return false
		}
	}
	return true
}

func (s *Scope) missingDeps() []ServiceKey {
	if s.plugin == nil {
		return nil
	}
	var missing []ServiceKey
	for _, dep := range s.plugin.Inject() {
		if dep.Optional {
			continue
		}
		if _, ok := s.ctx.getService(dep.Key); !ok {
			missing = append(missing, dep.Key)
		}
	}
	return missing
}

func (s *Scope) tryActivate() (bool, error) {
	s.mu.Lock()
	if s.state != StatePending && s.state != StateSuspended {
		s.mu.Unlock()
		return false, nil
	}
	if !s.depsSatisfied() {
		s.mu.Unlock()
		return false, nil
	}
	s.state = StateActive
	s.err = nil
	s.mu.Unlock()

	if err := s.plugin.Apply(s.ctx, s.cfg); err != nil {
		s.unwindChildrenAndEffects()
		s.mu.Lock()
		s.state = StateFailed
		s.err = fmt.Errorf("plugin %q apply failed: %w", s.plugin.Name(), err)
		retErr := s.err
		s.mu.Unlock()
		return false, retErr
	}
	return true, nil
}
