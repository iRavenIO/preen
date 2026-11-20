package plan

import (
	"fmt"
	"sort"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/scanner"
)

// PartBundle is the Part of an item that is an app bundle, and RuleBundle the
// rule id such an item is offered under. Both live in package apps, which the
// scanner, the plan and the executor all import. The plan and the executor
// treat a bundle the same wherever it lies; the scanner is the only code that
// offers one.
const (
	PartBundle = apps.PartBundle
	RuleBundle = apps.RuleBundle
)

// PartPreferences is the Part of an item that is one preference file of an app.
const PartPreferences = catalogue.PartPreferences

// PartSystem is the Part of an item that is a file of an app under /Library.
// The plan always refuses it: this program lists it and does not remove it.
const PartSystem = scanner.PartSystem

// IsAppItem reports whether an item belongs to the applications module: a part
// of an installed app, a leftover of a removed one, or a bundle. These items
// get the checks of design part 4 on top of every other check. The test is
// wide on purpose: the module, or either of its two rules, is enough.
func IsAppItem(it scanner.Item) bool {
	return it.Module == "applications" ||
		it.RuleID == scanner.RulePart || it.RuleID == scanner.RuleLeftover || it.RuleID == RuleBundle
}

// IsPreference reports whether an item claims to be one preference file of an
// app. Only an application part or leftover may be one.
func IsPreference(it scanner.Item) bool {
	return it.Part == PartPreferences && IsAppItem(it)
}

// KindGuard refuses an item that claims a kind of item it may not be. A
// bundle is offered under the bundle rule and under no other, and the bundle
// rule offers nothing else; a preference file is a part or a leftover and
// nothing else. It looks at every item, of every module, so that no other kind
// of item can take the branches of a bundle or a preference file.
func KindGuard(it scanner.Item) string {
	switch {
	case it.Part == PartBundle && it.RuleID != RuleBundle:
		return "an item with the part bundle must come from the bundle rule"
	case it.RuleID == RuleBundle && it.Part != PartBundle:
		return "an item of the bundle rule must be a bundle"
	case it.Part == PartPreferences && it.RuleID != scanner.RulePart && it.RuleID != scanner.RuleLeftover:
		return "an item with the part preferences must be a part or a leftover of an app"
	case it.Part == PartSystem && (it.RuleID != scanner.RulePart && it.RuleID != scanner.RuleLeftover):
		return "an item with the part system must be a part or a leftover of an app"
	case it.Part == PartSystem && it.Module != "applications":
		return "an item with the part system must be in the applications module"
	case it.Part == PartSystem && !scanner.IsSystemEntry(it.Path):
		return "an item with the part system must be one entry of a folder under /Library that holds files of apps"
	}
	return ""
}

// IsSystem reports whether an item is a file of an app under /Library.
func IsSystem(it scanner.Item) bool { return IsAppItem(it) && it.Part == PartSystem }

// IsLeftover reports whether an item is a leftover of an app that is gone.
func IsLeftover(it scanner.Item) bool {
	return IsAppItem(it) && (it.RuleID == scanner.RuleLeftover || it.Group == scanner.GroupLeftovers)
}

// IsShared reports whether an item is a part that several apps claim: it carries
// more than one app key. A bundle is never shared.
func IsShared(it scanner.Item) bool {
	return IsAppItem(it) && !IsBundle(it) && len(it.AppKeys) > 1
}

// IsBundle reports whether an item is an app bundle.
func IsBundle(it scanner.Item) bool { return IsAppItem(it) && it.Part == PartBundle }

// AppPolicy refuses an application item that would not go to the Trash (a
// bundle may also go through the Finder, see ActionRecycle), or a
// bundle that carries no app key (the plan could not tie parts to it), or one
// that claims a kind it may not be (see KindGuard).
func AppPolicy(it scanner.Item, act Action) string {
	if why := KindGuard(it); why != "" {
		return why
	}
	// A permanent delete is allowed only where PermanentAllowed says so.
	if act == ActionDeletePermanently && !permanentApp(it) {
		return "this kind of item of the applications module is only moved to the Trash"
	}
	switch {
	case it.Remove != catalogue.RemoveTrash || act != ActionTrash && act != ActionDeletePermanently && !(act == ActionRecycle && IsBundle(it)):
		return "an item of the applications module is only moved to the Trash"
	case it.Risk == catalogue.RiskSafe:
		return "nothing in the applications module is safe to remove without being asked"
	case !IsBundle(it) && !IsLeftover(it) && it.AppKey == "" && len(it.AppKeys) == 0:
		return "a part of an app that carries no app key cannot be tied to its app"
	case IsBundle(it) && it.AppKey == "":
		return "a bundle without an app key cannot be tied to its parts"
	}
	return ""
}

// appChecks are the checks only an application item gets, after the owners by
// id. They fail closed: a missing seam is a refusal. They return the reason and
// detail of a refusal.
func (p *Planner) appChecks(it scanner.Item, st *makeState, qa *quitApp) (Reason, string) {
	if p.d.RunningInside == nil {
		return ReasonOwnerUnknown, "cannot tell whether anything runs from inside the item"
	}
	who, running, err := p.d.RunningInside(it.Path)
	switch {
	case running:
		// An app that the person agreed to quit may run: the run quits it first.
		if qa != nil {
			if r, detail, ok := qa.accept(p); ok {
				st.needsQuit = true
				return "", ""
			} else if r != "" {
				return r, detail
			}
		}
		if who == "" {
			who = "a program"
		}
		return ReasonOwnerRunning, fmt.Sprintf("quit %s (it runs from inside the item)", who)
	case err != nil:
		return ReasonOwnerUnknown, fmt.Sprintf("could not tell whether anything runs from inside the item: %v", err)
	}
	if !IsLeftover(it) {
		return "", ""
	}
	if p.d.AppKnown == nil {
		return ReasonAppUnknown, "cannot ask Launch Services whether the app is installed"
	}
	if it.App == "" {
		return ReasonAppUnknown, "the leftover names no app id to ask about"
	}
	known, err := p.d.AppKnown(it.App)
	switch {
	case err != nil:
		return ReasonAppUnknown, fmt.Sprintf("could not ask Launch Services about %s: %v", it.App, err)
	case known:
		return ReasonAppInstalled, fmt.Sprintf("an app with the id %s is installed now", it.App)
	}
	return "", ""
}

// appStops remembers, for each app key, the first requested part of that app
// that was refused because something of the app runs, or because that could
// not be told.
type appStops map[string]Rejected

// note records a refusal of a part of an app. Other reasons, and items that are
// not parts, do not stop a bundle.
func (s appStops) note(it scanner.Item, r Rejected) {
	if !IsAppItem(it) || IsBundle(it) || IsLeftover(it) {
		return
	}
	if r.Reason != ReasonOwnerRunning && r.Reason != ReasonOwnerUnknown &&
		r.Reason != ReasonQuitRefused && r.Reason != ReasonThisSession {
		return
	}
	keys := append([]string{it.AppKey}, it.AppKeys...)
	for _, k := range keys {
		if k == "" {
			continue
		}
		if _, ok := s[k]; !ok {
			s[k] = r
		}
	}
}

// dropBundles moves to Rejected every accepted bundle whose app has a requested
// part that was refused as running or unknown: something of that app runs, so
// the app is not moved. The bundle gets the reason of that part.
func (s appStops) dropBundles(pl *Plan) {
	if len(s) == 0 {
		return
	}
	kept := pl.Accepted[:0:0]
	for _, a := range pl.Accepted {
		if IsBundle(a.Item) {
			if r, ok := s[a.Item.AppKey]; ok {
				pl.Rejected = append(pl.Rejected, Rejected{ItemID: a.Item.ID, Path: a.Item.Path, Reason: r.Reason,
					Detail: fmt.Sprintf("a part of the app is refused (%s): %s", r.Path, r.Detail)})
				continue
			}
		}
		kept = append(kept, a)
	}
	pl.Accepted = kept
}

// dropShared is the second pass over the accepted list. An item that several
// bundles claim stays only when the bundle of every one of those apps is
// accepted in the same plan; otherwise it moves to Rejected as shared.
func dropShared(pl *Plan) {
	bundles := map[string]bool{}
	for _, a := range pl.Accepted {
		if IsBundle(a.Item) && a.Item.AppKey != "" {
			bundles[a.Item.AppKey] = true
		}
	}
	kept := pl.Accepted[:0:0]
	for _, a := range pl.Accepted {
		it := a.Item
		if IsAppItem(it) && len(it.AppKeys) > 1 {
			missing := 0
			for _, k := range it.AppKeys {
				if k == "" || !bundles[k] {
					missing++
				}
			}
			if missing > 0 {
				pl.Rejected = append(pl.Rejected, Rejected{ItemID: it.ID, Path: it.Path, Reason: ReasonShared,
					Detail: fmt.Sprintf("%d apps share it and the bundle of %d of them is not in this plan", len(it.AppKeys), missing)})
				continue
			}
		}
		kept = append(kept, a)
	}
	pl.Accepted = kept
}

// RunOrder returns the accepted items in the order they must run: first every
// bundle, then the items that belong to one app or to none (parts with an app
// key, leftovers, items of other modules), then the parts that several apps
// share, each group in its existing order. Nothing of an app's data is touched
// before its bundle is in the Trash, so a bundle that does not go leaves its
// parts alone (the executor refuses them as app-stays), and a shared part runs
// after the bundle of every one of its apps has had its turn. A list with no
// bundle and no shared part is returned as it is.
func RunOrder(in []Accepted) []Accepted {
	var head, first, shared []Accepted
	for _, a := range in {
		switch {
		case IsBundle(a.Item):
			head = append(head, a)
		case IsShared(a.Item):
			shared = append(shared, a)
		default:
			first = append(first, a)
		}
	}
	if len(head) == 0 && len(shared) == 0 {
		return in
	}
	return append(append(head, first...), shared...)
}

// ReasonAppStays refuses a part of an app whose bundle the request named and the
// plan refused: the app stays installed, so its files stay. DetailAppStays is its
// sentence.
const (
	ReasonAppStays Reason = "app-stays"
	DetailAppStays        = "the app could not be removed, so its files were left alone"
)

// refuseStayingApps refuses every part of an app whose bundle the request named
// and that ended neither in Accepted nor in RootApps. A part that several apps
// share is refused when any of those apps stays: a part shared with an app that
// stays installed must stay. A leftover has no app and is not touched. It runs
// last, after every other step has dropped what it drops.
func (pl *Plan) refuseStayingApps(selected map[string]bool) {
	going := map[string]bool{}
	for _, a := range pl.Accepted {
		if IsBundle(a.Item) && a.Item.AppKey != "" {
			going[a.Item.AppKey] = true
		}
	}
	for _, ra := range pl.RootApps {
		going[ra.AppKey] = true
	}
	stay := map[string]bool{}
	for k := range selected {
		if !going[k] {
			stay[k] = true
		}
	}
	if len(stay) == 0 {
		return
	}
	for k := range stay {
		pl.BundlesRefused = append(pl.BundlesRefused, k)
	}
	sort.Strings(pl.BundlesRefused)
	kept := pl.Accepted[:0:0]
	for _, a := range pl.Accepted {
		it := a.Item
		hit := false
		if IsAppItem(it) && !IsBundle(it) && !IsLeftover(it) {
			for _, k := range append([]string{it.AppKey}, it.AppKeys...) {
				if k != "" && stay[k] {
					hit = true
				}
			}
		}
		if hit {
			pl.Rejected = append(pl.Rejected, Rejected{ItemID: it.ID, Path: it.Path, Reason: ReasonAppStays, Detail: DetailAppStays})
			continue
		}
		kept = append(kept, a)
	}
	pl.Accepted = kept
}
