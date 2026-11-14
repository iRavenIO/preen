package plan

import (
	"fmt"
	"path/filepath"

	"gitlab.com/koushamad/preen/core/catalogue"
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

// RefusedInstalledApps is the reason given when a selector would take every
// installed app (or every part of one rule) at once.
const RefusedInstalledApps = "installed apps are selected one app at a time"

// Refusal is a selector that exists but is not allowed to pick items: the
// applications module has no whole-module selector. It is not a typing mistake
// like an Unmatched name, and a caller can tell the two apart.
type Refusal struct {
	Kind   string // "all", "group" or "rule"
	Name   string // empty for "all"
	Reason string
}

func (r Refusal) String() string {
	if r.Name == "" {
		return fmt.Sprintf("%s: %s", r.Kind, r.Reason)
	}
	return fmt.Sprintf("%s %q: %s", r.Kind, r.Name, r.Reason)
}

// Selected is the full answer of SelectResult.
type Selected struct {
	IDs       []string
	Unmatched []Unmatched
	// Refused lists the selectors that would have taken installed apps, and
	// took nothing from them. A caller stops when it is not empty.
	Refused []Refusal
}

// Select turns a selection into item ids, in scan order and without
// duplicates. A group or rule name must be a group or rule of the scanned
// modules, also one with no items in this scan. An item name picks an item
// only when it is that item's id, or a path equal to exactly one scanned
// item's path. A path above or inside scanned items, or one that fits several
// items, names nothing. Every name that picks nothing is returned in
// unmatched. Select never confirms anything and never leaves out a partial or
// blocked item that was selected: the plan refuses it and says why.
//
// Select is SelectResult for callers that know only unmatched names: a refused
// selector is added to unmatched, so such a caller stops instead of going on
// with a selection the person did not mean.
func Select(s *scanner.Session, sel Selection) (ids []string, unmatched []Unmatched) {
	r := SelectResult(s, sel)
	unmatched = r.Unmatched
	for _, f := range r.Refused {
		unmatched = append(unmatched, Unmatched{Kind: f.Kind, Name: f.Name})
	}
	return r.IDs, unmatched
}

// SelectResult is Select with the refused selectors reported apart.
//
// The applications module has no whole-module selector. In its items, All, the
// group installed-apps and the rule of its parts select nothing, and each is
// reported in Refused, so that the caller can stop with a pointer to the
// one-app-at-a-time selectors. The leftovers group, and the rule of the
// leftovers, select the leftovers that are `review` and not the `never-auto`
// ones. An item of the module is taken by its id or its exact path, by the
// Named selector, whatever its risk.
func SelectResult(s *scanner.Session, sel Selection) (res Selected) {
	items := s.Items()
	var ids []string
	var unmatched []Unmatched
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

	// The whole-module selectors of the applications module pick nothing.
	hasApps := groups[scanner.GroupInstalledApps] || groups[scanner.GroupLeftovers]
	if sel.All && hasApps {
		res.Refused = append(res.Refused, Refusal{Kind: "all", Reason: RefusedInstalledApps})
	}
	if addGroups[scanner.GroupInstalledApps] {
		res.Refused = append(res.Refused, Refusal{Kind: "group", Name: scanner.GroupInstalledApps, Reason: RefusedInstalledApps})
	}
	if addRules[scanner.RulePart] {
		res.Refused = append(res.Refused, Refusal{Kind: "rule", Name: scanner.RulePart, Reason: RefusedInstalledApps})
	}

	for _, it := range items {
		app := IsAppItem(it) || it.Group == scanner.GroupInstalledApps || it.Group == scanner.GroupLeftovers
		// Nothing of the applications module is ticked for the person.
		in := it.Preselected && !sel.None && !app
		switch {
		case !app:
			if sel.All || addGroups[it.Group] || addRules[it.RuleID] || addNamed[it.ID] {
				in = true
			}
		case addNamed[it.ID]:
			in = true
		case it.Risk == catalogue.RiskReview && IsLeftover(it) &&
			(addGroups[scanner.GroupLeftovers] || addRules[scanner.RuleLeftover]):
			// The leftovers group takes the review leftovers only.
			in = true
		}
		if subGroups[it.Group] || subRules[it.RuleID] || subNamed[it.ID] {
			in = false
		}
		if in {
			ids = append(ids, it.ID)
		}
	}
	res.IDs, res.Unmatched = ids, unmatched
	return res
}
