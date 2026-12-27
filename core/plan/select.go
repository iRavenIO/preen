package plan

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/scanner"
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
	// Apps and Resets name installed apps, one app each, by name, bundle id or
	// the path of the bundle as a scan printed it. An app picks its default
	// items; a reset picks the same without the bundle.
	Apps   []string
	Resets []string
	// Sources name Downloads source groups: the app that downloaded the entries
	// (AirDrop, Other, Safari). A source takes the entries of that app that can
	// be ticked: not the never-auto ones, which need their own yes, and not the
	// ones another module offers. It is the one group selection of the Files
	// module, as CleanMyMac allows it.
	Sources []string
	// DupGroup and Keep select the other copies of one group of equal files.
	// DupGroup is the group id, Keep the copy that
	// stays, by item id or exact path. Without Keep nothing is selected, and the
	// result says so (Selected.DupNoKeep). A Keep that is not a copy of that group
	// names nothing. The plan still refuses a selection that leaves no copy.
	DupGroup string
	Keep     string
	// QuitRunning lets --app pick an app whose bundle is blocked only because
	// the app runs: the caller then plans its quit (QuitApps of the plan
	// request). Without it such an app is refused.
	QuitRunning bool
}

// Unmatched is a name in a Selection that picks nothing: a group or rule that
// the scanned modules do not have, or an item that is not in the scan.
type Unmatched struct {
	// Kind is the selector that named it: group, rule, item, app, reset,
	// source, dup-group, keep or all.
	Kind string
	Name string
	// Except is true for a name in one of the Except fields.
	Except bool
}

func (u Unmatched) String() string { return fmt.Sprintf("%s %q", u.Kind, u.Name) }

// RefusedInstalledApps is the reason given when a selector would take every
// installed app (or every part of one rule) at once.
const RefusedInstalledApps = "installed apps are selected one app at a time"

// RefusedFiles is the reason given when a selector would take the items of the
// Files module as a whole: there is no select-all across the module, and nothing
// in it is ticked for the person.
const RefusedFiles = "the items of Files are named one by one"

// SourceLeftOut counts the Downloads entries of a source that a source selector
// did not take, so that a caller can say so: they are named one by one.
type SourceLeftOut struct {
	Source string
	// NeverAuto entries need their own yes; Elsewhere entries are offered by
	// another module in this session.
	NeverAuto, Elsewhere int
}

// Refusal is a selector that exists but is not allowed to pick items: the
// applications module and the Files module have no whole-module selector. It is
// not a typing mistake like an Unmatched name, and a caller can tell the two
// apart. Module names the Files module for its refusals and is empty for the
// applications module's.
type Refusal struct {
	Kind   string // "all", "group" or "rule"
	Name   string // empty for "all"
	Reason string
	Module string
}

func (r Refusal) String() string {
	if r.Name == "" {
		return fmt.Sprintf("%s: %s", r.Kind, r.Reason)
	}
	return fmt.Sprintf("%s %q: %s", r.Kind, r.Name, r.Reason)
}

// AppChoice is one bundle that a name or id fits.
type AppChoice struct {
	Name, ID, Path string
	// Offered is false for an app of the index whose bundle the scan did not
	// offer; Why says in a few words why.
	Offered bool
	Why     string
}

// NotOffered is an app selector that fits exactly one app of the index, whose
// bundle the scan did not offer. It selects nothing.
type NotOffered struct {
	Flag, Arg string
	App       AppChoice
}

// BlockedApp is an app named with --app whose bundle the scan shows blocked or
// partial. --app means uninstall, so nothing of the app is selected; --reset
// takes its data alone.
type BlockedApp struct {
	Arg, Name, Path string
	// Blocked is the scan's reason, BlockedBy its short text, and Partial
	// says the bundle could not be read in full.
	Blocked, BlockedBy string
	Partial            bool
}

// Ambiguity is an app selector that fits more than one bundle. It selects
// nothing; the caller lists the candidates with their paths.
type Ambiguity struct {
	Flag       string // "app" or "reset"
	Name       string
	Candidates []AppChoice
}

// Selected is the full answer of SelectResult.
type Selected struct {
	IDs       []string
	Unmatched []Unmatched
	// Ambiguous lists the app selectors that fit several bundles. A caller
	// stops when it is not empty.
	Ambiguous []Ambiguity
	// NotOffered lists the app selectors that fit one app that is not offered.
	NotOffered []NotOffered
	// BlockedApps lists the --app selectors refused because the bundle is
	// blocked or partial.
	BlockedApps []BlockedApp
	// ProtectedApps names the apps picked by --app or --reset of which nothing
	// was taken because their items are never-auto.
	ProtectedApps []string
	// Conflicts names the apps picked by both --app and --reset.
	Conflicts []string
	// Uninstalls are the ids of the bundles taken because of --app, so that a
	// caller can tell when the plan then refuses one of them.
	Uninstalls []string
	// Refused lists the selectors that would have taken installed apps, and
	// took nothing from them. A caller stops when it is not empty.
	Refused []Refusal
	// SourceLeftOut lists, per source selector that took something, the entries
	// it left out.
	SourceLeftOut []SourceLeftOut
	// DupNoKeep is the group id of a DupGroup selector that came without Keep, and
	// so selected nothing. A caller says so and stops.
	DupNoKeep string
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
	if r.DupNoKeep != "" {
		unmatched = append(unmatched, Unmatched{Kind: "keep", Name: ""})
	}
	for _, a := range r.Ambiguous {
		unmatched = append(unmatched, Unmatched{Kind: a.Flag, Name: a.Name})
	}
	for _, n := range r.NotOffered {
		unmatched = append(unmatched, Unmatched{Kind: n.Flag, Name: n.Arg})
	}
	for _, b := range r.BlockedApps {
		unmatched = append(unmatched, Unmatched{Kind: "app", Name: b.Arg})
	}
	for _, c := range r.Conflicts {
		unmatched = append(unmatched, Unmatched{Kind: "app", Name: c})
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
	// An item of Folder sizes is reached only by naming its id.
	nodes := map[string]bool{}
	for _, n := range sel.Named {
		if it, ok := s.Item(n); ok && it.Node && !nodes[it.ID] {
			nodes[it.ID] = true
			items = append(items, it)
		}
	}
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

	// The whole-module selectors of the Files module pick nothing, either: no
	// select-all, no group, no rule. Each is reported, so that the caller stops
	// with a pointer to --item, and the items are taken by id or exact path only.
	filesScanned := false
	for _, m := range s.Modules() {
		filesScanned = filesScanned || m == scanner.FilesModule
	}
	if filesScanned {
		if sel.All {
			res.Refused = append(res.Refused, Refusal{Kind: "all", Reason: RefusedFiles, Module: scanner.FilesModule})
		}
		for _, g := range sel.Groups {
			if isFilesGroup(g) {
				res.Refused = append(res.Refused, Refusal{Kind: "group", Name: g, Reason: RefusedFiles, Module: scanner.FilesModule})
			}
		}
		for _, r := range sel.Rules {
			if strings.HasPrefix(r, "files.") {
				res.Refused = append(res.Refused, Refusal{Kind: "rule", Name: r, Reason: RefusedFiles, Module: scanner.FilesModule})
			}
		}
	}

	// A source takes the Downloads entries of one app that can be ticked. A name
	// is compared whole, without case: no part of it counts, no pattern.
	sourcePick := map[string]bool{}
	for _, name := range sel.Sources {
		var left SourceLeftOut
		found := false
		for _, it := range items {
			if !scanner.IsFiles(it) || it.Group != scanner.GroupDownloads || it.Source == "" || !strings.EqualFold(it.Source, name) {
				continue
			}
			found = true
			left.Source = it.Source
			switch {
			case it.Risk == catalogue.RiskNeverAuto:
				left.NeverAuto++
			case it.Elsewhere != "":
				left.Elsewhere++
			default:
				sourcePick[it.ID] = true
			}
		}
		if !found {
			unmatched = append(unmatched, Unmatched{Kind: "source", Name: name})
			continue
		}
		if left.NeverAuto > 0 || left.Elsewhere > 0 {
			res.SourceLeftOut = append(res.SourceLeftOut, left)
		}
	}

	// The other copies of one group of equal files: every member but the one named
	// to stay. The group id and the copy are compared whole.
	dupPick := map[string]bool{}
	if sel.DupGroup != "" || sel.Keep != "" {
		var members []scanner.Item
		if sel.DupGroup != "" {
			for _, it := range items {
				if scanner.IsFiles(it) && it.DupGroup == sel.DupGroup {
					members = append(members, it)
				}
			}
		}
		keepID := ""
		switch {
		case len(members) == 0:
			if sel.DupGroup != "" {
				unmatched = append(unmatched, Unmatched{Kind: "dup-group", Name: sel.DupGroup})
			} else {
				unmatched = append(unmatched, Unmatched{Kind: "keep", Name: sel.Keep})
			}
		case sel.Keep == "":
			res.DupNoKeep = sel.DupGroup
		default:
			var byPath []string
			for _, m := range members {
				if m.ID == sel.Keep {
					keepID = m.ID
				}
				if filepath.IsAbs(sel.Keep) && paths.Relate(m.Path, sel.Keep) == paths.Equal {
					byPath = append(byPath, m.ID)
				}
			}
			if keepID == "" && len(byPath) == 1 {
				keepID = byPath[0]
			}
			if keepID == "" {
				unmatched = append(unmatched, Unmatched{Kind: "keep", Name: sel.Keep})
			} else {
				for _, m := range members {
					if m.ID != keepID {
						dupPick[m.ID] = true
					}
				}
			}
		}
	}

	// The whole-module selectors of the applications module pick nothing.
	hasApps := groups[scanner.GroupInstalledApps] || groups[scanner.GroupLeftovers]
	if sel.All && hasApps {
		res.Refused = append(res.Refused, Refusal{Kind: "all", Reason: RefusedInstalledApps})
	}
	if addGroups[scanner.GroupInstalledApps] {
		res.Refused = append(res.Refused, Refusal{Kind: "group", Name: scanner.GroupInstalledApps, Reason: RefusedInstalledApps})
	}
	for _, rule := range []string{scanner.RulePart, RuleBundle} {
		if addRules[rule] {
			res.Refused = append(res.Refused, Refusal{Kind: "rule", Name: rule, Reason: RefusedInstalledApps})
		}
	}
	appKeys := map[string]bool{}   // apps picked with their bundle
	resetKeys := map[string]bool{} // apps picked without it
	names := map[string]string{}   // app key -> name to show
	bundleOf := map[string]scanner.Item{}
	for _, it := range items {
		if IsBundle(it) && it.AppKey != "" {
			bundleOf[it.AppKey] = it
		}
	}
	index := s.IndexApps()
	type picked struct {
		flag, arg, key string
	}
	var pickedApps []picked
	for _, f := range []struct {
		flag  string
		names []string
	}{{"app", sel.Apps}, {"reset", sel.Resets}} {
		for _, name := range f.names {
			found := findApps(index, name)
			switch len(found) {
			case 0:
				unmatched = append(unmatched, Unmatched{Kind: f.flag, Name: name})
			case 1:
				if !found[0].Offered || bundleOf[found[0].Key].ID == "" {
					res.NotOffered = append(res.NotOffered, NotOffered{Flag: f.flag, Arg: name, App: choiceOf(found[0])})
					continue
				}
				pickedApps = append(pickedApps, picked{f.flag, name, found[0].Key})
			default:
				amb := Ambiguity{Flag: f.flag, Name: name}
				for _, ia := range found {
					amb.Candidates = append(amb.Candidates, choiceOf(ia))
				}
				res.Ambiguous = append(res.Ambiguous, amb)
			}
		}
	}
	for _, p := range pickedApps {
		b := bundleOf[p.key]
		names[p.key] = b.AppName
		if p.flag == "app" {
			if (b.Blocked != "" && !(sel.QuitRunning && b.Blocked == string(ReasonOwnerRunning))) || b.Partial {
				res.BlockedApps = append(res.BlockedApps, BlockedApp{Arg: p.arg, Name: b.AppName, Path: b.Path,
					Blocked: b.Blocked, BlockedBy: b.BlockedBy, Partial: b.Partial})
				continue
			}
			appKeys[p.key] = true
		} else {
			resetKeys[p.key] = true
		}
	}
	for k := range appKeys {
		if resetKeys[k] {
			res.Conflicts = append(res.Conflicts, names[k])
			delete(appKeys, k)
			delete(resetKeys, k)
		}
	}

	for _, it := range items {
		app := IsAppItem(it) || it.Group == scanner.GroupInstalledApps || it.Group == scanner.GroupLeftovers
		// Nothing of the applications module is ticked for the person, and nothing
		// of Files is picked but by its id or its path.
		fileItem := scanner.IsFiles(it)
		in := it.Preselected && !sel.None && !app && !fileItem
		switch {
		case fileItem:
			in = addNamed[it.ID] || sourcePick[it.ID] || dupPick[it.ID]
		case !app:
			if sel.All || addGroups[it.Group] || addRules[it.RuleID] || addNamed[it.ID] {
				in = true
			}
		case addNamed[it.ID]:
			in = true
		case it.AppKey != "" && (appKeys[it.AppKey] || resetKeys[it.AppKey]) && appDefault(it, appKeys[it.AppKey]):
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
			if IsBundle(it) && appKeys[it.AppKey] && !addNamed[it.ID] {
				res.Uninstalls = append(res.Uninstalls, it.ID)
			}
		}
	}
	// An app of which nothing was taken because it is a protected kind says so.
	taken := map[string]bool{}
	for _, id := range ids {
		if it, ok := s.Item(id); ok {
			taken[it.AppKey] = true
		}
	}
	for k := range appKeys {
		if !taken[k] && bundleOf[k].Risk == catalogue.RiskNeverAuto {
			res.ProtectedApps = append(res.ProtectedApps, names[k])
		}
	}
	for k := range resetKeys {
		if !taken[k] && bundleOf[k].Risk == catalogue.RiskNeverAuto {
			res.ProtectedApps = append(res.ProtectedApps, names[k])
		}
	}
	sort.Strings(res.ProtectedApps)
	sort.Strings(res.Conflicts)
	res.IDs, res.Unmatched = ids, unmatched
	return res
}

// isFilesGroup says whether the id is a group of the Files module.
func isFilesGroup(id string) bool {
	switch id {
	case scanner.GroupLargeOld, scanner.GroupDownloads, "duplicates", "folder-sizes", scanner.GroupSimilarPhotos:
		return true
	}
	return false
}

// appDefault says whether an item of an app picked by --app (withBundle) or by
// --reset is one of the items that selector takes: the items marked as the
// default ones of the app, and, for --app, the bundle. A bundle that is blocked
// or partial never gets here (--app refuses the app first), and a bundle of a
// never-auto app is never taken; it is named with --item.
func appDefault(it scanner.Item, withBundle bool) bool {
	if IsBundle(it) {
		return withBundle && it.Risk == catalogue.RiskReview
	}
	return it.AppDefault
}

// findApps returns the apps of the index an app selector fits: a path equal to
// the app's path, or a name equal (without case) to the app's file name without
// .app, its bundle name or its display name, or an id equal (without case) to
// its bundle id. No part of a name or id is matched.
func findApps(index []scanner.IndexApp, arg string) []scanner.IndexApp {
	var out []scanner.IndexApp
	for _, ia := range index {
		var fits bool
		if filepath.IsAbs(arg) {
			fits = paths.Relate(ia.Path, arg) == paths.Equal
		} else {
			fits = strings.EqualFold(ia.FileName, arg) ||
				(ia.BundleName != "" && strings.EqualFold(ia.BundleName, arg)) ||
				(ia.DisplayName != "" && strings.EqualFold(ia.DisplayName, arg)) ||
				(ia.ID != "" && strings.EqualFold(ia.ID, arg))
		}
		if fits {
			out = append(out, ia)
		}
	}
	return out
}

func choiceOf(ia scanner.IndexApp) AppChoice {
	name := ia.DisplayName
	if name == "" {
		name = ia.BundleName
	}
	if name == "" {
		name = ia.FileName
	}
	return AppChoice{Name: name, ID: ia.ID, Path: ia.Path, Offered: ia.Offered, Why: ia.Why}
}
