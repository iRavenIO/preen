package plan

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/scanner"
)

// checkRoot is the per-item check of a planner built for the root engine. An
// item passes only when it is a plain item of an entry of scope root that goes to
// the person's Trash, its path passes the root lists (the allow-list and the
// protected list), the scan did not block it, it is not ignored, nothing that
// owns it runs, and a never-auto item is confirmed. Everything else the person's
// check knows about (apps, bundles, Files, preferences, commands, the Finder) is
// refused here: the root engine moves, and only moves.
func (p *Planner) checkRoot(it scanner.Item, ignored []string, confirmed bool) (Action, *Rejected) {
	rej := func(r Reason, format string, args ...any) (Action, *Rejected) {
		return "", &Rejected{ItemID: it.ID, Path: it.Path, Reason: r, Detail: fmt.Sprintf(format, args...)}
	}
	if it.Partial {
		return rej(ReasonPartial, "part of the item could not be read")
	}
	if it.Remove != catalogue.RemoveTrash {
		return rej(ReasonPolicy, "%s", RootNeverDeletes)
	}
	// The apps of the whole Mac: an item of the applications module whose
	// entry carries a tie has its own, narrow rules. Any other item of that module
	// is refused below.
	if it.Module == "applications" {
		if ent, ok := p.d.Entry(it.RuleID); ok && ent.Scope == catalogue.ScopeRoot && ent.Tie != "" {
			return p.checkRootApp(it, ent, ignored, confirmed)
		}
	}
	switch it.Risk {
	case catalogue.RiskSafe, catalogue.RiskReview, catalogue.RiskNeverAuto:
	default:
		return rej(ReasonPolicy, "unknown risk %q", it.Risk)
	}
	if KindGuard(it) != "" || IsAppItem(it) || IsFilesItem(it) {
		return rej(ReasonPolicy, "the root engine moves plain system items only")
	}
	ent, ok := p.d.Entry(it.RuleID)
	if !ok || ent.Scope != catalogue.ScopeRoot || len(ent.ExpectedOwners) == 0 {
		return rej(ReasonPolicy, "the item's entry is not an entry of scope root")
	}
	// The two owner marks are asked again below; any other mark refuses.
	if it.Blocked != "" && it.Blocked != scanner.BlockedOwnerRunning && it.Blocked != scanner.BlockedOwnerUnknown {
		return rej(ReasonPolicy, "%s: %s", it.Blocked, it.BlockedBy)
	}
	if v := p.d.RootCheck(it.Path); !v.Allowed {
		return rej(ReasonProtected, "%s (%s)", v.Reason, v.Detail)
	}
	if ig, _, hit := IgnoredBy(it.Path, ignored); hit {
		return rej(ReasonIgnored, "the path is on the ignore list: %s", ig)
	}
	if len(it.Owners) > 0 {
		running, who, err := p.d.Owners(it.Owners)
		switch {
		case err != nil:
			return rej(ReasonOwnerUnknown, "could not tell whether the owners run: %v", err)
		case running:
			if p.d.OwnerName != nil {
				if name := p.d.OwnerName(who); name != "" {
					return rej(ReasonOwnerRunning, "quit %s to clean (%s is running)", name, who)
				}
			}
			return rej(ReasonOwnerRunning, "%s is running", who)
		}
	}
	if it.Risk == catalogue.RiskNeverAuto && !confirmed {
		return rej(ReasonNeedsConfirmation, "this item needs to be confirmed on its own")
	}
	return ActionTrash, nil
}

// rootCaps refuses a root plan above the caps: more than MaxRootItems accepted
// items, or more than MaxRootBytes of them on disk. At the cap is allowed.
func rootCaps(pl *Plan) error {
	var bytes int64
	for _, a := range pl.Accepted {
		bytes += a.Item.SizeOnDisk
	}
	if len(pl.Accepted) > MaxRootItems || bytes > MaxRootBytes {
		return fmt.Errorf("%w (%d items, %d bytes)", ErrRootTooLarge, len(pl.Accepted), bytes)
	}
	return nil
}

// Review lets the root engine settle a stored plan with what its dry run said,
// before the person sees it: f is asked about each accepted item, in order. It
// returns the facts about Restore for the item (kept with the plan), or a
// refusal, which moves the item from the accepted to the rejected. It works only
// on a plan of a planner built for the root engine, that was not taken, and it
// returns a copy of the settled plan.
func (p *Planner) Review(planID string, f func(Accepted) (*RestoreFacts, *Rejected)) (*Plan, error) {
	if !p.d.RootEngine {
		return nil, errors.New("plan: only a root plan is reviewed")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.plans[planID]
	if !ok {
		return nil, ErrUnknownPlan
	}
	if s.taken {
		return nil, ErrPlanUsed
	}
	if s.expire(p.d.Now()) {
		return nil, ErrPlanExpired
	}
	kept := s.plan.Accepted[:0:0]
	for _, a := range s.plan.Accepted {
		facts, refused := f(a)
		if refused != nil {
			s.plan.Rejected = append(s.plan.Rejected, *refused)
			continue
		}
		if facts != nil {
			c := *facts
			a.Restore = &c
		}
		kept = append(kept, a)
	}
	s.plan.Accepted = kept
	return clonePlan(s.plan), nil
}

// The kinds of an item of the applications module in a root plan, by the tie of
// its entry.
const (
	RootAppBundle   = "bundle"   // tie app-bundle
	RootAppPart     = "part"     // tie app-id: a file under /Library of an installed app
	RootAppLeftover = "leftover" // tie gone-id: a file of an app that is gone
)

// RootAppKind says which kind of item of the applications module an entry makes,
// "" for an entry that is none of them.
func RootAppKind(ent catalogue.Entry) string {
	switch ent.Tie {
	case catalogue.TieAppBundle:
		return RootAppBundle
	case catalogue.TieAppID:
		return RootAppPart
	case catalogue.TieGoneID:
		return RootAppLeftover
	}
	return ""
}

// ReasonBlocked is the reason of an item of the applications module that the scan
// listed as blocked (kept by macOS, holds a system extension, a startup item that
// cannot be stopped, unreadable, belongs to an app that cannot be uninstalled,
// another owner than its entry expects): it is never planned.
// ReasonNeedsApp is the reason of a file of an installed app whose bundle is not
// in the same plan, or is not the bundle that file belongs to.
const (
	ReasonBlocked  Reason = "blocked"
	ReasonNeedsApp Reason = "needs-app"
)

// checkRootApp is the check of an item of the applications module in a root plan.
// The kind is the one the entry's tie says, and the item must be what that kind is:
//
//   - a bundle: one of the bundle rule's items (part bundle, an app key, an id, its
//     own path as the app's path), whose stops are labels that can be named safely;
//   - a part of an installed app: a file under /Library with an app key, an id, the
//     app's id and path and the id its name carries; the plan keeps it only when the
//     bundle of that app is in the same plan (keepOnlyWithTheirApp);
//   - a leftover: a file under /Library of an app that is gone, never-auto, with no
//     app key; it stands alone.
//
// A blocked item is refused with the reason it carries. The root lists, the
// ignore lists, the confirmation of a never-auto item and the cap are as for every
// root item. Nothing about whether the app runs is asked here: the root engine looks
// at that again when it moves the bundle.
func (p *Planner) checkRootApp(it scanner.Item, ent catalogue.Entry, ignored []string, confirmed bool) (Action, *Rejected) {
	rej := func(r Reason, format string, args ...any) (Action, *Rejected) {
		return "", &Rejected{ItemID: it.ID, Path: it.Path, Reason: r, Detail: fmt.Sprintf(format, args...)}
	}
	kind := RootAppKind(ent)
	switch {
	case len(ent.ExpectedOwners) == 0 || ent.Module != "applications":
		return rej(ReasonPolicy, "the item's entry is not an entry of the applications module that a root engine may move")
	case it.Risk != catalogue.RiskReview && it.Risk != catalogue.RiskNeverAuto:
		return rej(ReasonPolicy, "nothing of the applications module is safe to remove without being asked")
	}
	switch kind {
	case RootAppBundle:
		switch {
		case it.Part != PartBundle || it.AppKey == "" || it.App == "":
			return rej(ReasonPolicy, "a bundle of a root plan carries its part, app key and id")
		case it.AppPath != it.Path:
			return rej(ReasonPolicy, "the path of a bundle is the path of its app")
		case it.AppIdentity.Ino == 0 || it.Identity.Ino == 0:
			return rej(ReasonPolicy, "a bundle of a root plan carries the identity of the object the scan saw")
		case it.Risk != catalogue.RiskReview:
			return rej(ReasonPolicy, "a bundle is offered for review")
		}
		for _, l := range it.Stops {
			if !safeStopLabel(l) {
				return rej(ReasonPolicy, "a job to stop has a label that cannot be named safely")
			}
		}
	case RootAppPart:
		switch {
		case it.Part != PartSystem || !rootSystemEntry(it.Path):
			return rej(ReasonPolicy, "a file of an app under /Library must be one entry of a folder that holds files of apps")
		case it.AppKey == "" || len(it.AppKeys) > 1 || it.App == "" || it.AppPath == "" || len(it.Owners) != 1 || it.Owners[0] == "":
			return rej(ReasonShared, "a file of an app must belong to exactly one app, named by its app key, id and path")
		case it.Risk != catalogue.RiskReview:
			return rej(ReasonPolicy, "a file of an app is offered for review")
		case it.AppIdentity.Ino == 0 || it.Identity.Ino == 0:
			return rej(ReasonPolicy, "a file of an app carries the identity of the object the scan saw and of its app")
		}
	case RootAppLeftover:
		switch {
		case it.Part != PartSystem || !rootSystemEntry(it.Path):
			return rej(ReasonPolicy, "a leftover must be one entry of a folder that holds files of apps")
		case it.Risk != catalogue.RiskNeverAuto || it.AppKey != "" || len(it.AppKeys) > 0 || len(it.Owners) != 1 || it.Owners[0] == "":
			return rej(ReasonPolicy, "a leftover is never-auto, belongs to no installed app, and names the id of the app that is gone")
		}
	default:
		return rej(ReasonPolicy, "the item's entry has no tie")
	}
	if it.Blocked != "" {
		return rej(ReasonBlocked, "%s: %s", it.Blocked, it.BlockedBy)
	}
	if v := p.d.RootCheck(it.Path); !v.Allowed {
		return rej(ReasonProtected, "%s (%s)", v.Reason, v.Detail)
	}
	if ig, _, hit := IgnoredBy(it.Path, ignored); hit {
		return rej(ReasonIgnored, "the path is on the ignore list: %s", ig)
	}
	if it.Risk == catalogue.RiskNeverAuto && !confirmed {
		return rej(ReasonNeedsConfirmation, "this item needs to be confirmed on its own")
	}
	return ActionTrash, nil
}

// rootSystemEntry says whether a path, in the logical form the root scan gives, is
// one entry directly in one of the four folders under /Library that hold files of
// apps.
func rootSystemEntry(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.IndexByte(path, 0) >= 0 {
		return false
	}
	dir, base := filepath.Split(path)
	dir = filepath.Clean(dir)
	if base == "" || base == "." || base == ".." {
		return false
	}
	for _, f := range root.SystemFolders() {
		if dir == f {
			return true
		}
	}
	return false
}

// safeStopLabel says whether a job label may be named in a plan to be stopped:
// letters, digits, dot, hyphen and underscore, at most 255 bytes.
func safeStopLabel(s string) bool {
	if s == "" || len(s) > 255 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// isRootBundle and isRootPart say what an accepted item of a root plan is by
// what the scan put on it (the planner has accepted it by its entry already).
func isRootBundle(it scanner.Item) bool {
	return it.Module == "applications" && it.Part == PartBundle
}

func isRootPart(it scanner.Item) bool {
	return it.Module == "applications" && it.Part == PartSystem && it.AppKey != ""
}

// keepOnlyWithTheirApp moves to Rejected every accepted file of an installed app
// whose bundle is not in the same plan: the bundle of the same app key, the same
// id, at the path and with the identity the file names. A file is never planned for
// an app the person did not choose. A leftover has no app and is not looked at.
func keepOnlyWithTheirApp(pl *Plan) {
	bundles := map[string]scanner.Item{}
	twice := map[string]bool{}
	for _, a := range pl.Accepted {
		if isRootBundle(a.Item) {
			if _, dup := bundles[a.Item.AppKey]; dup {
				twice[a.Item.AppKey] = true
			}
			bundles[a.Item.AppKey] = a.Item
		}
	}
	kept := pl.Accepted[:0:0]
	for _, a := range pl.Accepted {
		it := a.Item
		if (isRootBundle(it) || isRootPart(it)) && twice[it.AppKey] {
			pl.Rejected = append(pl.Rejected, Rejected{ItemID: it.ID, Path: it.Path, Reason: ReasonPolicy,
				Detail: "two bundles of this plan carry the same app key, so neither is moved"})
			continue
		}
		if isRootPart(it) {
			b, ok := bundles[it.AppKey]
			if !ok || b.App != it.App || b.Path != it.AppPath || !apps.SameIdentity(b.AppIdentity, it.AppIdentity) {
				pl.Rejected = append(pl.Rejected, Rejected{ItemID: it.ID, Path: it.Path, Reason: ReasonNeedsApp,
					Detail: "the bundle of the app this file belongs to is not in this plan"})
				continue
			}
		}
		kept = append(kept, a)
	}
	pl.Accepted = kept
}

// systemFolderRank orders the files of one app: the plists that start things
// first, then the tools they run, then the support folders.
func systemFolderRank(path string) int {
	switch {
	case strings.HasPrefix(path, "/Library/LaunchDaemons/"):
		return 0
	case strings.HasPrefix(path, "/Library/LaunchAgents/"):
		return 1
	case strings.HasPrefix(path, "/Library/PrivilegedHelperTools/"):
		return 2
	}
	return 3
}

// rootOrder is the order a root plan runs in. The plain items of a root plan come
// first, as they were asked for. Then each app, in the order its bundle was named:
// its bundle, then its files (plists, tools, support folders; within each, as they
// were named). The leftovers come last, each on its own. The executor takes this
// order as it is.
func rootOrder(in []Accepted) []Accepted {
	var plain, leftovers []Accepted
	var bundles []Accepted
	parts := map[string][]Accepted{}
	for _, a := range in {
		switch {
		case isRootBundle(a.Item):
			bundles = append(bundles, a)
		case isRootPart(a.Item):
			parts[a.Item.AppKey] = append(parts[a.Item.AppKey], a)
		case a.Item.Module == "applications":
			leftovers = append(leftovers, a)
		default:
			plain = append(plain, a)
		}
	}
	if len(bundles) == 0 && len(parts) == 0 && len(leftovers) == 0 {
		return in
	}
	out := append([]Accepted(nil), plain...)
	for _, b := range bundles {
		out = append(out, b)
		ps := parts[b.Item.AppKey]
		sort.SliceStable(ps, func(i, j int) bool { return systemFolderRank(ps[i].Item.Path) < systemFolderRank(ps[j].Item.Path) })
		out = append(out, ps...)
		delete(parts, b.Item.AppKey)
	}
	return append(out, leftovers...)
}
