package plan

import (
	"fmt"
	"path/filepath"

	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

// Selection says what the command line asks for. The result starts from the
// preselected items (nothing when None is set), then adds what All, Groups,
// Rules and Named pick, then removes what the Except fields pick.
type Selection struct {
	None         bool     // start from nothing instead of the preselected items
	All          bool     // everything listed
	Groups       []string // group ids
	Rules        []string // rule ids
	Named        []string // item ids or exact absolute paths
	ExceptGroups []string
	ExceptRules  []string
	ExceptNamed  []string
}

// Unmatched is a name in a Selection that picks nothing: a group or rule that
// the scanned modules do not have, or an item that is not in the scan.
type Unmatched struct {
	Kind string // "group", "rule" or "item"
	Name string
	// Except is true for a name in one of the Except fields.
	Except bool
}

func (u Unmatched) String() string { return fmt.Sprintf("%s %q", u.Kind, u.Name) }

// Select turns a selection into item ids, in scan order and without
// duplicates. A group or rule name must be a group or rule of the scanned
// modules, also one with no items in this scan. An item name picks an item
// only when it is that item's id, or a path equal to exactly one scanned
// item's path. A path above or inside scanned items, or one that fits several
// items, names nothing. Every name that picks nothing is returned in
// unmatched. Select never confirms anything and never leaves out a partial or
// blocked item that was selected: the plan refuses it and says why.
func Select(s *scanner.Session, sel Selection) (ids []string, unmatched []Unmatched) {
	items := s.Items()
	groups, rules := map[string]bool{}, map[string]bool{}
	for _, g := range s.Groups() {
		groups[g.ID] = true
		for _, r := range g.Rules {
			rules[r] = true
		}
	}

	// byName resolves item names to ids and reports the ones that name nothing.
	byName := func(names []string, except bool) map[string]bool {
		out := map[string]bool{}
		for _, name := range names {
			if _, ok := s.Item(name); ok {
				out[name] = true
				continue
			}
			if filepath.IsAbs(name) {
				var match []string
				for _, it := range items {
					if paths.Relate(it.Path, name) == paths.Equal {
						match = append(match, it.ID)
					}
				}
				if len(match) == 1 {
					out[match[0]] = true
					continue
				}
			}
			unmatched = append(unmatched, Unmatched{"item", name, except})
		}
		return out
	}
	// byField checks names against the known ones and returns the set.
	byField := func(kind string, names []string, known map[string]bool, except bool) map[string]bool {
		out := map[string]bool{}
		for _, name := range names {
			if !known[name] {
				unmatched = append(unmatched, Unmatched{kind, name, except})
				continue
			}
			out[name] = true
		}
		return out
	}

	addGroups := byField("group", sel.Groups, groups, false)
	addRules := byField("rule", sel.Rules, rules, false)
	addNamed := byName(sel.Named, false)
	subGroups := byField("group", sel.ExceptGroups, groups, true)
	subRules := byField("rule", sel.ExceptRules, rules, true)
	subNamed := byName(sel.ExceptNamed, true)

	for _, it := range items {
		in := it.Preselected && !sel.None
		if sel.All || addGroups[it.Group] || addRules[it.RuleID] || addNamed[it.ID] {
			in = true
		}
		if subGroups[it.Group] || subRules[it.RuleID] || subNamed[it.ID] {
			in = false
		}
		if in {
			ids = append(ids, it.ID)
		}
	}
	return ids, unmatched
}
