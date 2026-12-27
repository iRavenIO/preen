package catalogue

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"gopkg.in/yaml.v3"
)

// descFile is the file, next to the entry files, that gives modules and
// groups their display names. Load reads it and does not treat it as entries.
const descFile = "modules.yaml"

// Module is a module as the person sees it.
type Module struct {
	ID      string
	Title   string
	Summary string
	// Ready is false for a module whose entries load and are checked but
	// that is not offered yet.
	Ready bool
	// CommandLine marks a module that is not ready and that the command line
	// scans all the same, "all" included.
	CommandLine bool
	Groups      []Group // in file order
}

// Group is one results tile of a module.
type Group struct {
	ID     string
	Title  string
	Module string
}

type rawDesc struct {
	Modules []struct {
		ID      string `yaml:"id"`
		Title   string `yaml:"title"`
		Summary string `yaml:"summary"`
		Ready   *bool  `yaml:"ready"`
		CLI     bool   `yaml:"command_line"`
	} `yaml:"modules"`
	Groups []struct {
		ID     string `yaml:"id"`
		Title  string `yaml:"title"`
		Module string `yaml:"module"`
	} `yaml:"groups"`
}

// loadDesc reads and checks modules.yaml on its own: ids, titles, and that
// every group belongs to a described module.
func loadDesc(fsys fs.FS) ([]Module, error) {
	data, err := fs.ReadFile(fsys, descFile)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrDescribe, descFile, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var raw rawDesc
	if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %s: %v", ErrDecode, descFile, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %s: more than one YAML document", ErrDecode, descFile)
	}
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s: %s", ErrDescribe, descFile, fmt.Sprintf(format, args...))
	}
	var mods []Module
	at := map[string]int{}
	for _, m := range raw.Modules {
		switch {
		case !idRE.MatchString(m.ID):
			return nil, bad("module id %q must match [a-z0-9.-]+", m.ID)
		case strings.TrimSpace(m.Title) == "":
			return nil, bad("module %q: title is empty", m.ID)
		case strings.TrimSpace(m.Summary) == "":
			return nil, bad("module %q: summary is empty", m.ID)
		}
		if _, dup := at[m.ID]; dup {
			return nil, bad("module %q is described twice", m.ID)
		}
		at[m.ID] = len(mods)
		ready := m.Ready == nil || *m.Ready
		mods = append(mods, Module{ID: m.ID, Title: m.Title, Summary: m.Summary, Ready: ready, CommandLine: m.CLI})
	}
	seen := map[string]bool{}
	for _, g := range raw.Groups {
		i, ok := at[g.Module]
		switch {
		case !idRE.MatchString(g.ID):
			return nil, bad("group id %q must match [a-z0-9.-]+", g.ID)
		case strings.TrimSpace(g.Title) == "":
			return nil, bad("group %q: title is empty", g.ID)
		case !ok:
			return nil, bad("group %q: module %q is not described", g.ID, g.Module)
		case seen[g.ID]:
			return nil, bad("group %q is described twice", g.ID)
		}
		seen[g.ID] = true
		mods[i].Groups = append(mods[i].Groups, Group{ID: g.ID, Title: g.Title, Module: g.Module})
	}
	return mods, nil
}

// checkDesc ties the descriptions to the entries: every group an entry uses
// is described under the entry's own module, and every described group is
// used by some entry. The one exception is the groups of the applications
// module when the catalogue has an app-locations table, and of the files module
// when it has a file-kinds table: those modules' items come from their own
// scanners, not from entries.
func checkDesc(mods []Module, entries []Entry, appTable, fileTable bool) error {
	groups := map[string]Group{}
	for _, m := range mods {
		for _, g := range m.Groups {
			groups[g.ID] = g
		}
	}
	used := map[string]bool{}
	for _, e := range entries {
		g, ok := groups[e.Group]
		switch {
		case !ok:
			return fmt.Errorf("%w: entry %q: group %q has no title in %s", ErrDescribe, e.ID, e.Group, descFile)
		case g.Module != e.Module:
			return fmt.Errorf("%w: entry %q: group %q belongs to module %q, not %q", ErrDescribe, e.ID, e.Group, g.Module, e.Module)
		}
		used[e.Group] = true
	}
	for _, m := range mods {
		for _, g := range m.Groups {
			if !used[g.ID] && !(appTable && m.ID == appsModule) && !(fileTable && m.ID == filesModule) {
				return fmt.Errorf("%w: group %q is described in %s but no entry uses it", ErrDescribe, g.ID, descFile)
			}
		}
	}
	return nil
}

// Modules returns copies of the ready modules, in file order, each with its
// groups in file order.
func (c *Catalogue) Modules() []Module {
	out := []Module{}
	for _, m := range c.AllModules() {
		if m.Ready {
			out = append(out, m)
		}
	}
	return out
}

// AllModules is Modules including the modules that are not ready. It is for
// tests and checks, not for what the person is offered.
func (c *Catalogue) AllModules() []Module {
	out := make([]Module, len(c.modules))
	for i, m := range c.modules {
		m.Groups = append([]Group(nil), m.Groups...)
		out[i] = m
	}
	return out
}

// ModuleReady reports whether the module is described and ready. A module
// the catalogue does not describe is not ready.
func (c *Catalogue) ModuleReady(id string) bool {
	for _, m := range c.modules {
		if m.ID == id {
			return m.Ready
		}
	}
	return false
}

// CommandLineModule reports whether the command line scans the module though it
// is not ready.
func (c *Catalogue) CommandLineModule(id string) bool {
	for _, m := range c.modules {
		if m.ID == id {
			return m.CommandLine
		}
	}
	return false
}

// Group returns the description of one group.
func (c *Catalogue) Group(id string) (Group, bool) {
	for _, m := range c.modules {
		for _, g := range m.Groups {
			if g.ID == id {
				return g, true
			}
		}
	}
	return Group{}, false
}

// GroupTitle returns the display name of a group. A group the catalogue does
// not describe shows under its id.
func (c *Catalogue) GroupTitle(id string) string {
	if g, ok := c.Group(id); ok {
		return g.Title
	}
	return id
}

// splitRootGroups takes the groups that only entries of scope root use out of
// the modules: the person's module list never shows a group the person's scan
// cannot fill (the groups of the applications module are the app scanner's
// and stay). They are kept apart, for the root engine (RootGroups).
func splitRootGroups(mods []Module, entries []Entry, appTable bool) ([]Module, []Group) {
	person := map[string]bool{}
	root := map[string]bool{}
	for _, e := range entries {
		if e.Scope == ScopeRoot {
			root[e.Group] = true
		} else {
			person[e.Group] = true
		}
	}
	var rootOnly []Group
	out := make([]Module, len(mods))
	for i, m := range mods {
		kept := []Group{}
		for _, g := range m.Groups {
			// The groups of the applications module are filled by the app
			// scanner of the person, entries or not.
			if root[g.ID] && !person[g.ID] && !(appTable && m.ID == appsModule) {
				rootOnly = append(rootOnly, g)
				continue
			}
			kept = append(kept, g)
		}
		m.Groups = kept
		out[i] = m
	}
	return out, rootOnly
}

// RootGroups returns copies of the groups that only entries of scope root use,
// in modules.yaml order. The person's Modules and Group never show them.
func (c *Catalogue) RootGroups() []Group {
	return append([]Group(nil), c.rootGroups...)
}
