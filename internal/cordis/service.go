// Package cordis implements a domain-free Go plugin kernel modeled on Cordis
// and DeepSeek Harness (dsh): spatiotemporal composability, named services in
// Context, isolated realms, declarative Inject dependencies, five typed event
// dispatch modes, and reversible LIFO Effects.
package cordis

import "fmt"

// ServiceKey uniquely names a service capability inside a Context.
type ServiceKey string

// Dependency declares a required or optional service key for a plugin.
type Dependency struct {
	Key      ServiceKey
	Optional bool
}

// Require returns a mandatory service dependency.
func Require(key ServiceKey) Dependency {
	return Dependency{Key: key, Optional: false}
}

// Optional returns an optional service dependency that does not block activation.
func Optional(key ServiceKey) Dependency {
	return Dependency{Key: key, Optional: true}
}

// Disposer undoes a registration or releases a resource acquired during Apply.
type Disposer func()

// Plugin is the unit of composition in Cordis. Every capability in FaktriOS
// implements Plugin and registers its services, event listeners, and commands
// as reversible effects on ctx.
type Plugin interface {
	Name() string
	Inject() []Dependency
	Apply(ctx *Context, cfg any) error
}

// SealedPlugin marks a security-critical plugin that cannot be disabled by
// profile overrides unless AllowUnseal is explicitly set.
type SealedPlugin interface {
	Plugin
	Sealed() bool
}

// FuncPlugin adapts a function into a Cordis Plugin.
type FuncPlugin struct {
	ID      string
	Deps    []Dependency
	Sealed_ bool
	Fn      func(ctx *Context, cfg any) error
}

func (f FuncPlugin) Name() string          { return f.ID }
func (f FuncPlugin) Inject() []Dependency  { return append([]Dependency(nil), f.Deps...) }
func (f FuncPlugin) Sealed() bool          { return f.Sealed_ }
func (f FuncPlugin) Apply(ctx *Context, cfg any) error {
	if f.Fn == nil {
		return nil
	}
	return f.Fn(ctx, cfg)
}

func isSealed(p Plugin) bool {
	if sp, ok := p.(SealedPlugin); ok {
		return sp.Sealed()
	}
	return false
}

// Use resolves a typed service from ctx (walking parent realms and respecting
// Isolate boundaries). Returns (zero, false) if not registered or wrong type.
func Use[T any](ctx *Context, key ServiceKey) (T, bool) {
	var zero T
	if ctx == nil {
		return zero, false
	}
	raw, ok := ctx.getService(key)
	if !ok {
		return zero, false
	}
	val, ok := raw.(T)
	if !ok {
		return zero, false
	}
	return val, true
}

// MustUse resolves a typed service from ctx or returns a descriptive error.
func MustUse[T any](ctx *Context, key ServiceKey) (T, error) {
	val, ok := Use[T](ctx, key)
	if !ok {
		var zero T
		return zero, fmt.Errorf("cordis: required service %q not available (or wrong type)", key)
	}
	return val, nil
}
