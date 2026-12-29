package cordis

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// ScopeSnapshot captures the observable state of one mounted plugin.
type ScopeSnapshot struct {
	Name        string       `json:"name"`
	State       ScopeState   `json:"state"`
	Sealed      bool         `json:"sealed"`
	Inject      []ServiceKey `json:"inject"`
	Optional    []ServiceKey `json:"optional,omitempty"`
	Provides    []ServiceKey `json:"provides,omitempty"`
	MissingDeps []ServiceKey `json:"missing_deps,omitempty"`
	Error       string       `json:"error,omitempty"`
}

// EventSnapshot captures an event channel and its registered listeners.
type EventSnapshot struct {
	Name      string       `json:"name"`
	Mode      DispatchMode `json:"mode"`
	Listeners []string     `json:"listeners"`
}

// RegistrySnapshot provides a deterministic, serializable view of the kernel.
type RegistrySnapshot struct {
	Profile string          `json:"profile,omitempty"`
	Plugins []ScopeSnapshot `json:"plugins"`
	Events  []EventSnapshot `json:"events"`
}

// Registry coordinates reactive activation, suspension, cycle detection, and
// introspection across all scopes in a Cordis tree.
type Registry struct {
	mu          sync.Mutex
	root        *Context
	scopes      []*Scope
	profile     string
	reconciling bool
	recheck     bool
}

func newRegistry(root *Context) *Registry {
	return &Registry{root: root}
}

func (r *Registry) setProfile(name string) {
	r.mu.Lock()
	r.profile = name
	r.mu.Unlock()
}

func (r *Registry) registerScope(s *Scope) {
	r.mu.Lock()
	r.scopes = append(r.scopes, s)
	r.mu.Unlock()
}

func (r *Registry) unregisterScope(s *Scope) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, cur := range r.scopes {
		if cur == s {
			r.scopes = append(r.scopes[:i], r.scopes[i+1:]...)
			break
		}
	}
}

// reconcile brings all scopes to their fixed-point lifecycle state without
// returning errors (used by Disposers).
func (r *Registry) reconcile() {
	_ = r.reconcileErr()
}

func (r *Registry) reconcileErr() error {
	r.mu.Lock()
	if r.reconciling {
		r.recheck = true
		r.mu.Unlock()
		return nil
	}
	r.reconciling = true
	r.mu.Unlock()

	var errs []error
	defer func() {
		r.mu.Lock()
		r.reconciling = false
		r.recheck = false
		r.mu.Unlock()
	}()

	for pass := 0; pass < 64; pass++ {
		changed := false
		r.mu.Lock()
		snapshot := make([]*Scope, len(r.scopes))
		copy(snapshot, r.scopes)
		r.recheck = false
		r.mu.Unlock()

		// 1. Suspend any active scopes whose required services disappeared.
		for _, s := range snapshot {
			if s.State() == StateActive && !s.depsSatisfied() {
				s.suspend()
				changed = true
			}
		}

		// 2. Activate any pending/suspended scopes whose required services exist.
		for _, s := range snapshot {
			st := s.State()
			if (st == StatePending || st == StateSuspended) && s.depsSatisfied() {
				activated, err := s.tryActivate()
				if err != nil {
					errs = append(errs, err)
				}
				if activated {
					changed = true
				}
			}
		}

		r.mu.Lock()
		more := r.recheck
		r.mu.Unlock()
		if !changed && !more {
			break
		}
	}
	return errors.Join(errs...)
}

// detectCycles checks whether the mounted scopes form a service-dependency cycle.
// Note: we evaluate static declarations for plugins providing keys registered
// directly or known via Inject. At runtime, because plugins call ctx.Provide inside
// Apply, we detect immediate static self-cycles and wait-for cycles cleanly when
// VerifyReady reports unresolved Pending plugins.
func (r *Registry) detectCycles() error {
	r.mu.Lock()
	snapshot := make([]*Scope, len(r.scopes))
	copy(snapshot, r.scopes)
	r.mu.Unlock()

	providerOf := map[ServiceKey]string{}
	depsOf := map[string][]ServiceKey{}
	for _, s := range snapshot {
		if s.plugin == nil || s.State() == StateDisposed {
			continue
		}
		name := s.plugin.Name()
		s.mu.Lock()
		provs := append([]ServiceKey(nil), s.provides...)
		s.mu.Unlock()
		for _, k := range provs {
			providerOf[k] = name
		}
		for _, d := range s.plugin.Inject() {
			if !d.Optional {
				depsOf[name] = append(depsOf[name], d.Key)
			}
		}
	}

	state := map[string]int{} // 0=unvisited, 1=visiting, 2=done
	var stack []string
	var dfs func(name string) error
	dfs = func(name string) error {
		state[name] = 1
		stack = append(stack, name)
		for _, key := range depsOf[name] {
			prov, ok := providerOf[key]
			if !ok {
				continue
			}
			if state[prov] == 1 {
				for i, n := range stack {
					if n == prov {
						cycle := append(append([]string(nil), stack[i:]...), prov)
						return fmt.Errorf("cordis: circular plugin dependency: %s", strings.Join(cycle, " -> "))
					}
				}
			}
			if state[prov] == 0 {
				if err := dfs(prov); err != nil {
					return err
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[name] = 2
		return nil
	}

	names := make([]string, 0, len(depsOf))
	for n := range depsOf {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if state[n] == 0 {
			if err := dfs(n); err != nil {
				return err
			}
		}
	}
	return nil
}

// VerifyReady returns an error if any mounted plugin is Failed, Pending, or Suspended.
func (r *Registry) VerifyReady() error {
	r.mu.Lock()
	snapshot := make([]*Scope, len(r.scopes))
	copy(snapshot, r.scopes)
	r.mu.Unlock()

	var errs []error
	for _, s := range snapshot {
		if s.plugin == nil {
			continue
		}
		switch s.State() {
		case StateActive, StateDisposed:
		case StateFailed:
			errs = append(errs, s.Err())
		case StatePending, StateSuspended:
			missing := s.missingDeps()
			errs = append(errs, fmt.Errorf("cordis: plugin %q is %s (missing services: %v)", s.Name(), s.State(), missing))
		}
	}
	return errors.Join(errs...)
}

// Snapshot returns a deterministically sorted snapshot of all mounted plugins
// and registered event channels.
func (r *Registry) Snapshot() RegistrySnapshot {
	r.mu.Lock()
	profile := r.profile
	scopes := make([]*Scope, len(r.scopes))
	copy(scopes, r.scopes)
	r.mu.Unlock()

	snap := RegistrySnapshot{
		Profile: profile,
		Plugins: make([]ScopeSnapshot, 0, len(scopes)),
		Events:  []EventSnapshot{},
	}

	for _, s := range scopes {
		if s.plugin == nil {
			continue
		}
		var req, opt []ServiceKey
		for _, d := range s.plugin.Inject() {
			if d.Optional {
				opt = append(opt, d.Key)
			} else {
				req = append(req, d.Key)
			}
		}
		sort.Slice(req, func(i, j int) bool { return req[i] < req[j] })
		sort.Slice(opt, func(i, j int) bool { return opt[i] < opt[j] })

		s.mu.Lock()
		provs := append([]ServiceKey(nil), s.provides...)
		st := s.state
		err := s.err
		s.mu.Unlock()
		sort.Slice(provs, func(i, j int) bool { return provs[i] < provs[j] })

		missing := s.missingDeps()
		sort.Slice(missing, func(i, j int) bool { return missing[i] < missing[j] })

		item := ScopeSnapshot{
			Name:        s.plugin.Name(),
			State:       st,
			Sealed:      isSealed(s.plugin),
			Inject:      req,
			Optional:    opt,
			Provides:    provs,
			MissingDeps: missing,
		}
		if item.Inject == nil {
			item.Inject = []ServiceKey{}
		}
		if err != nil {
			item.Error = err.Error()
		}
		snap.Plugins = append(snap.Plugins, item)
	}
	sort.Slice(snap.Plugins, func(i, j int) bool {
		return snap.Plugins[i].Name < snap.Plugins[j].Name
	})

	r.root.bus.mu.RLock()
	for name, ch := range r.root.bus.channels {
		owners := make([]string, 0, len(ch.listeners))
		for _, l := range ch.listeners {
			label := l.owner
			if l.prepend {
				label += " (prepend)"
			}
			owners = append(owners, label)
		}
		snap.Events = append(snap.Events, EventSnapshot{
			Name:      name,
			Mode:      ch.mode,
			Listeners: owners,
		})
	}
	r.root.bus.mu.RUnlock()
	sort.Slice(snap.Events, func(i, j int) bool { return snap.Events[i].Name < snap.Events[j].Name })
	return snap
}

// RenderASCII formats a human-readable snapshot of plugins, services, and events.
func (s RegistrySnapshot) RenderASCII(includeGraph bool) string {
	var b strings.Builder
	if s.Profile != "" {
		fmt.Fprintf(&b, "Profile: %s\n", s.Profile)
	}
	fmt.Fprintf(&b, "Plugins (%d):\n", len(s.Plugins))
	for _, p := range s.Plugins {
		sealTag := ""
		if p.Sealed {
			sealTag = " [sealed]"
		}
		fmt.Fprintf(&b, "  - %-28s %-9s%s", p.Name, p.State, sealTag)
		if len(p.Provides) > 0 {
			fmt.Fprintf(&b, " provides=%v", p.Provides)
		}
		if len(p.Inject) > 0 {
			fmt.Fprintf(&b, " inject=%v", p.Inject)
		}
		b.WriteByte('\n')
	}
	if len(s.Events) > 0 {
		fmt.Fprintf(&b, "Events (%d):\n", len(s.Events))
		for _, e := range s.Events {
			fmt.Fprintf(&b, "  - %-24s @mode=%-10s listeners=[%s]\n", e.Name, e.Mode, strings.Join(e.Listeners, ", "))
		}
	}
	if includeGraph {
		b.WriteString("\nDependency Graph:\n")
		providers := map[ServiceKey]string{}
		for _, p := range s.Plugins {
			for _, k := range p.Provides {
				providers[k] = p.Name
			}
		}
		var edges []string
		for _, p := range s.Plugins {
			for _, k := range p.Inject {
				if prov, ok := providers[k]; ok {
					edges = append(edges, fmt.Sprintf("  %s --(%s)--> %s", prov, k, p.Name))
				}
			}
		}
		sort.Strings(edges)
		for _, e := range edges {
			b.WriteString(e)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// RenderMermaid formats the plugin service dependency graph as Mermaid flowchart syntax.
func (s RegistrySnapshot) RenderMermaid() string {
	var b strings.Builder
	b.WriteString("flowchart LR\n")
	providers := map[ServiceKey]string{}
	for _, p := range s.Plugins {
		id := sanitizeMermaidID(p.Name)
		label := p.Name
		if p.Sealed {
			label += " (sealed)"
		}
		fmt.Fprintf(&b, "  %s[%q]\n", id, label)
		for _, k := range p.Provides {
			providers[k] = p.Name
		}
	}
	var edges []string
	for _, p := range s.Plugins {
		for _, k := range p.Inject {
			if prov, ok := providers[k]; ok {
				edges = append(edges, fmt.Sprintf("  %s -->|%s| %s", sanitizeMermaidID(prov), k, sanitizeMermaidID(p.Name)))
			}
		}
	}
	sort.Strings(edges)
	for _, e := range edges {
		b.WriteString(e)
		b.WriteByte('\n')
	}
	return b.String()
}

func sanitizeMermaidID(raw string) string {
	r := strings.NewReplacer("/", "_", "-", "_", ".", "_")
	return "plg_" + r.Replace(raw)
}
