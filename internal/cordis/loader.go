package cordis

import (
	"fmt"
	"sort"
)

// ProfileEntry describes one plugin inside a composable Profile.
type ProfileEntry struct {
	Plugin   Plugin
	Config   any
	Disabled bool
}

// Profile is a named, extendable list of plugins (inspired by DeepSeek Harness profiles).
type Profile struct {
	Name    string
	Extends []string
	Entries []ProfileEntry
}

// ProfileOverride toggles or reconfigures a named plugin when mounting a profile.
type ProfileOverride struct {
	Name        string
	Disabled    bool
	Config      any
	HasConfig   bool
	AllowUnseal bool
}

// Loader stores named Profiles and resolves inheritance, overrides, and Sealed guards.
type Loader struct {
	profiles map[string]Profile
}

// NewLoader creates a profile Loader.
func NewLoader() *Loader {
	return &Loader{
		profiles: make(map[string]Profile),
	}
}

// Register adds or replaces a named Profile.
func (l *Loader) Register(p Profile) {
	l.profiles[p.Name] = p
}

// Names returns all registered profile names sorted alphabetically.
func (l *Loader) Names() []string {
	out := make([]string, 0, len(l.profiles))
	for k := range l.profiles {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Resolve flattens a profile and its Extends ancestors in order.
func (l *Loader) Resolve(name string) ([]ProfileEntry, error) {
	visited := map[string]bool{}
	var order []string
	var visit func(n string) error
	visit = func(n string) error {
		if visited[n] {
			return nil
		}
		p, ok := l.profiles[n]
		if !ok {
			return fmt.Errorf("cordis: unknown profile %q", n)
		}
		visited[n] = true
		for _, parent := range p.Extends {
			if err := visit(parent); err != nil {
				return err
			}
		}
		order = append(order, n)
		return nil
	}
	if err := visit(name); err != nil {
		return nil, err
	}

	idxByName := map[string]int{}
	var merged []ProfileEntry
	for _, pname := range order {
		for _, entry := range l.profiles[pname].Entries {
			pName := entry.Plugin.Name()
			if idx, exists := idxByName[pName]; exists {
				if isSealed(merged[idx].Plugin) && entry.Disabled {
					return nil, fmt.Errorf("cordis: cannot disable sealed plugin %q via profile %q", pName, pname)
				}
				merged[idx] = entry
			} else {
				idxByName[pName] = len(merged)
				merged = append(merged, entry)
			}
		}
	}
	return merged, nil
}

// MountProfile resolves profile name, applies overrides (refusing to disable
// Sealed plugins without AllowUnseal), mounts every enabled plugin into ctx,
// and verifies every mounted plugin reached StateActive.
func (l *Loader) MountProfile(ctx *Context, name string, overrides ...ProfileOverride) error {
	entries, err := l.Resolve(name)
	if err != nil {
		return err
	}

	ovMap := make(map[string]ProfileOverride, len(overrides))
	for _, ov := range overrides {
		ovMap[ov.Name] = ov
	}

	ctx.Registry().setProfile(name)

	for _, entry := range entries {
		pName := entry.Plugin.Name()
		disabled := entry.Disabled
		cfg := entry.Config
		if ov, ok := ovMap[pName]; ok {
			if ov.Disabled && isSealed(entry.Plugin) && !ov.AllowUnseal {
				return fmt.Errorf("cordis: cannot disable sealed plugin %q via override", pName)
			}
			disabled = ov.Disabled
			if ov.HasConfig {
				cfg = ov.Config
			}
		}
		if disabled {
			continue
		}
		if _, err := ctx.Plugin(entry.Plugin, cfg); err != nil {
			return err
		}
	}

	if err := ctx.Registry().detectCycles(); err != nil {
		return err
	}
	return ctx.Registry().VerifyReady()
}
