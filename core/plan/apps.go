package plan

import (
	"fmt"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/scanner"
)

// PartBundle is the Part of an item that is an app bundle. The plan and the
// executor treat it the same wherever the bundle lies; the scanner is the
// only code that offers one.
const PartBundle = "bundle"

// IsAppItem reports whether an item belongs to the applications module: a part
// of an installed app, a leftover of a removed one, or a bundle. These items
// get the checks of design part 4 on top of every other check. The test is
// wide on purpose: the module, or either of its two rules, is enough.
func IsAppItem(it scanner.Item) bool {
	return it.Module == "applications" ||
		it.RuleID == scanner.RulePart || it.RuleID == scanner.RuleLeftover
}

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

// appPolicy refuses an application item that would not go to the Trash, or a
// bundle that carries no app key (the plan could not tie parts to it).
func appPolicy(it scanner.Item, act Action) string {
	switch {
	case it.Remove != catalogue.RemoveTrash || act != ActionTrash:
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
func (p *Planner) appChecks(it scanner.Item) (Reason, string) {
	if p.d.RunningInside == nil {
		return ReasonOwnerUnknown, "cannot tell whether anything runs from inside the item"
	}
	who, running, err := p.d.RunningInside(it.Path)
	switch {
	case running:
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

// RunOrder returns the accepted items in the order they must run: first the items
// that belong to one app or to none (parts with an app key, leftovers, items of
// other modules), then the parts that several apps share, then the bundles, each
// group in its existing order. A shared part runs after every single-app part
// of its apps has had its turn, and every bundle runs last. A list with no
// shared part and no bundle is returned as it is.
func RunOrder(in []Accepted) []Accepted {
	var first, shared, last []Accepted
	for _, a := range in {
		switch {
		case IsBundle(a.Item):
			last = append(last, a)
		case IsShared(a.Item):
			shared = append(shared, a)
		default:
			first = append(first, a)
		}
	}
	if len(shared) == 0 && len(last) == 0 {
		return in
	}
	return append(append(first, shared...), last...)
}
