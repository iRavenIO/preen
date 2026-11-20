package plan

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

// The person's side of an uninstall that the root engine finishes (part 8,
// design 6.2 and 6.3). For an app that goes to root, the person's engine plans
// and runs its own side only: the quit phase, the home parts and the settings
// step. The bundle is left out of the person's plan, and the files under
// /Library are not here at all. The caller (the relay) names such an app by its
// app key together with the bundle's path and identity as the root scan offered
// them, so that a wrong tie is refused and not trusted.

// BundleByAdministrator is what the plan says of the bundle of an app that goes
// to root: it is not planned here and not moved by this engine.
const BundleByAdministrator = "by administrator"

// Whole-request refusals of the root apps. No plan is made.
var (
	ErrRootAppNeedsBundle = errors.New("plan: root_apps names an app whose bundle is not among the items")
	ErrRootAppTie         = errors.New("plan: root_apps names a bundle that is not the one the scan saw: another path, id or identity")
	ErrRootAppTwice       = errors.New("plan: root_apps names one app twice")
	ErrRootAppRoot        = errors.New("plan: a root plan takes no root apps")
	ErrRootAppLabel       = errors.New("plan: root_apps names a job label that is empty, repeated or cannot be named safely")
)

// Reasons the root apps add to the plan's.
const (
	// ReasonOtherPerson: the bundle belongs to another person's account.
	ReasonOtherPerson Reason = "other-person"
	// ReasonMacOS: macOS keeps the app.
	ReasonMacOS Reason = "macos"
)

// personUID is the user the engine runs as. A variable so that a test can say
// who the person is.
var personUID = os.Geteuid

// firstPersonUID is the first user id of an ordinary person's account.
const firstPersonUID = 500

// RootBundleVerdict is BundleVerdict for a bundle that the root engine moves: the
// person's engine does not judge whether it can move the bundle, so only the
// needs-admin and needs-helper verdicts and the Finder route are lifted. Everything else stays: an
// Apple app, Preen's own app, the program that runs this engine, another id or
// identity, a system extension, another device, another person's app (owner id
// 500 or more that is not the person's) and an app that macOS keeps. The plan and
// the executor both call it, so the two cannot disagree. exe is the engine's own
// executable.
func RootBundleVerdict(it scanner.Item, f apps.BundleFacts, exe string) (Reason, string) {
	r, detail, _ := BundleVerdict(it, f, exe)
	if r != "" && r != ReasonNeedsAdmin && r != ReasonNeedsHelper {
		return r, detail
	}
	if r == ReasonNeedsAdmin || r == ReasonNeedsHelper {
		// needs-admin is the first answer and hides the other doubts: look at them.
		switch {
		case f.SystemExtension:
			return ReasonSystemExtension, "the bundle holds a system extension; remove it in Finder so macOS removes the extension"
		case f.Dev != f.ParentDev:
			return ReasonOtherDevice, "the bundle is on another device than its folder"
		case !apps.SameIdentity(f.Identity, it.Identity):
			return ReasonChanged, "the bundle is not the folder the scan saw"
		}
	}
	if f.OwnerUID >= firstPersonUID && f.OwnerUID != uint32(personUID()) {
		return ReasonOtherPerson, fmt.Sprintf("the bundle belongs to another person's account (user %d)", f.OwnerUID)
	}
	if kept, why := keptByMacOS(it.Path); kept {
		return ReasonMacOS, why
	}
	return "", ""
}

// keptByMacOS says whether macOS keeps the app at path: judged from open handles
// below the system root for a bundle one or two folders below /Applications. A
// bundle anywhere else is not judged. A folder that cannot be read counts as kept.
func keptByMacOS(path string) (bool, string) {
	root, err := paths.SystemRoot()
	if err != nil {
		return true, "the system root cannot be read, so it is not known whether macOS keeps the app"
	}
	// In a test build the system root is a folder of its own; in a release build it
	// is "/" and the path is the logical one.
	rel := path
	if root != "/" && strings.HasPrefix(path, root+"/") {
		rel = path[len(root):]
	}
	if !strings.HasPrefix(rel, "/Applications/") {
		return false, ""
	}
	comps := strings.Split(strings.Trim(rel, "/"), "/")
	if len(comps) < 2 || len(comps) > 3 {
		return false, ""
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return true, "the system root cannot be read, so it is not known whether macOS keeps the app"
	}
	j, err := apps.JudgeBundleAt(root, comps, nil)
	switch {
	case err != nil:
		return true, "whether macOS keeps the app cannot be told: " + err.Error()
	case j.Kept:
		return true, "macOS keeps this app. It cannot be removed."
	}
	return false, ""
}

// RootApp names an app that goes to root: its app key, the bundle's logical path
// and identity (device, inode, creation time) as the root scan offered them, and
// the labels of the jobs of the system domain that the root plan stops for it
// (the `stops` of the root scan's bundle item).
type RootApp struct {
	AppKey   string
	Path     string
	Identity fsx.Identity
	Stops    []string
}

// RootAppPlan is what the plan says of one app that goes to root: its bundle is
// "by administrator", and these are the facts the run needs of it. Item is the
// bundle's item as the person's scan made it; the plan did not accept it and the
// person's engine never moves it.
type RootAppPlan struct {
	AppKey, Name, BundleID, BundlePath string
	// BundleItem is the id of the bundle's item.
	BundleItem string
	Identity   fsx.Identity
	// Stops are the labels of the system jobs that the root plan stops first.
	Stops []string
	// Bundle is BundleByAdministrator.
	Bundle string
	Item   scanner.Item
}

// RootRefused is an app whose bundle the root side refused for this plan, with
// its reason and detail as the root side gave them.
type RootRefused struct {
	AppKey string
	Reason Reason
	Detail string
}

// refusedByRoot refuses an item of an app that the root side refused: the bundle
// with the root side's own sentence, every part of the app (and every part it
// shares with another app) with a sentence that names the cause. A leftover has no
// app and is never refused here.
func (s *makeState) refusedByRoot(it scanner.Item) *Rejected {
	if len(s.refused) == 0 || !IsAppItem(it) || IsLeftover(it) {
		return nil
	}
	for _, k := range append([]string{it.AppKey}, it.AppKeys...) {
		r, ok := s.refused[k]
		if k == "" || !ok {
			continue
		}
		detail := r.Detail
		if !IsBundle(it) {
			detail = "the administrator's part refused its app (" + r.Detail + "), so none of its files are removed"
		}
		return &Rejected{ItemID: it.ID, Path: it.Path, Reason: r.Reason, Detail: detail}
	}
	return nil
}

// rootState is the root apps of one Make, by app key.
type rootState struct {
	apps  map[string]RootApp
	order []string
}

// newRootState checks root_apps against the items of the request, before
// anything is read from the Mac. It returns nil when the request names none.
func (p *Planner) newRootState(req Request, items []scanner.Item) (*rootState, error) {
	if len(req.RootApps) == 0 {
		return nil, nil
	}
	if p.d.RootEngine {
		return nil, ErrRootAppRoot
	}
	st := &rootState{apps: map[string]RootApp{}}
	for _, ra := range req.RootApps {
		if ra.AppKey == "" {
			return nil, fmt.Errorf("%w (no app key)", ErrRootAppNeedsBundle)
		}
		if _, dup := st.apps[ra.AppKey]; dup {
			return nil, fmt.Errorf("%w (%q)", ErrRootAppTwice, ra.AppKey)
		}
		var bundle *scanner.Item
		for i := range items {
			if IsBundle(items[i]) && items[i].AppKey == ra.AppKey {
				bundle = &items[i]
				break
			}
		}
		if bundle == nil {
			return nil, fmt.Errorf("%w (%q)", ErrRootAppNeedsBundle, ra.AppKey)
		}
		if bundle.Path != ra.Path || ra.Identity.Ino == 0 || !sameFsxIdentity(bundle.Identity, ra.Identity) {
			return nil, fmt.Errorf("%w (%q)", ErrRootAppTie, ra.AppKey)
		}
		seenLabel := map[string]bool{}
		for _, l := range ra.Stops {
			if l == "" || !safeStopLabel(l) || seenLabel[l] {
				return nil, fmt.Errorf("%w (%q)", ErrRootAppLabel, l)
			}
			seenLabel[l] = true
		}
		ra.Stops = append([]string(nil), ra.Stops...)
		st.apps[ra.AppKey] = ra
		st.order = append(st.order, ra.AppKey)
	}
	return st, nil
}

func sameFsxIdentity(a, b fsx.Identity) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Birth.Equal(b.Birth)
}

// goesToRoot says whether the item is the bundle of an app of root_apps.
func (s *makeState) goesToRoot(it scanner.Item) (RootApp, bool) {
	if s.root == nil || !IsBundle(it) {
		return RootApp{}, false
	}
	ra, ok := s.root.apps[it.AppKey]
	return ra, ok && ra.Path == it.Path
}

// rootAppOf returns the root app of an app key, or false.
func (s *makeState) rootAppOf(key string) (RootApp, bool) {
	if s.root == nil {
		return RootApp{}, false
	}
	ra, ok := s.root.apps[key]
	return ra, ok
}

// rootBundleChecks is bundleChecks for a bundle that the root engine moves (see
// RootBundleVerdict).
func (p *Planner) rootBundleChecks(it scanner.Item) (Reason, string) {
	isRoot := p.d.IsRoot
	if isRoot == nil {
		isRoot = RunsAsRoot
	}
	if isRoot() {
		return ReasonPolicy, RootRefusal
	}
	if v := paths.CheckBundle(it.Path); !v.Allowed {
		return ReasonProtected, fmt.Sprintf("%s (%s)", v.Reason, v.Protected)
	}
	if p.d.InspectBundle == nil || p.d.EngineExe == nil {
		return ReasonBundleUnknown, "cannot inspect the bundle"
	}
	f, err := p.d.InspectBundle(it.Path)
	if err != nil {
		return ReasonBundleUnknown, fmt.Sprintf("could not inspect the bundle: %v", err)
	}
	exe, err := p.d.EngineExe()
	if err != nil {
		return ReasonBundleUnknown, fmt.Sprintf("could not tell where the engine runs from: %v", err)
	}
	return RootBundleVerdict(it, f, exe)
}

// moveRootBundles takes the bundles of the root apps out of the accepted list,
// without a refusal, and writes what the plan says of each. It runs after every
// other step, so that the quit and settings parts see the bundle as they always
// do.
func (s *makeState) moveRootBundles(pl *Plan) {
	if s.root == nil {
		return
	}
	kept := pl.Accepted[:0:0]
	byKey := map[string]RootAppPlan{}
	for _, a := range pl.Accepted {
		if ra, ok := s.goesToRoot(a.Item); ok {
			byKey[a.Item.AppKey] = RootAppPlan{AppKey: a.Item.AppKey, Name: nameOfApp(a.Item), BundleID: a.Item.App,
				BundlePath: a.Item.Path, BundleItem: a.Item.ID, Identity: a.Item.Identity, Stops: append([]string(nil), ra.Stops...),
				Bundle: BundleByAdministrator, Item: a.Item}
			continue
		}
		kept = append(kept, a)
	}
	pl.Accepted = kept
	for _, k := range s.root.order {
		if rp, ok := byKey[k]; ok {
			pl.RootApps = append(pl.RootApps, rp)
		}
	}
	// An app whose bundle was refused is not uninstalled by the root engine, so
	// none of its own files go either: the app would be left half removed.
	refusedBy := map[string]Rejected{}
	for _, r := range pl.Rejected {
		for k := range s.root.apps {
			if r.Path == s.root.apps[k].Path {
				refusedBy[k] = r
			}
		}
	}
	if len(refusedBy) == 0 {
		return
	}
	kept = pl.Accepted[:0:0]
	for _, a := range pl.Accepted {
		it := a.Item
		if r, ok := refusedBy[it.AppKey]; ok && IsAppItem(it) && !IsBundle(it) && !IsLeftover(it) && !IsShared(it) && it.AppKey != "" {
			pl.Rejected = append(pl.Rejected, Rejected{ItemID: it.ID, Path: it.Path, Reason: r.Reason,
				Detail: "the bundle of its app is refused (" + r.Detail + "), so none of the app is removed"})
			continue
		}
		kept = append(kept, a)
	}
	pl.Accepted = kept
}

// cloneRoot copies the root apps of a plan.
func cloneRoot(c, p *Plan) {
	if p.RootApps == nil {
		return
	}
	c.RootApps = make([]RootAppPlan, len(p.RootApps))
	for i, r := range p.RootApps {
		r.Stops = append([]string(nil), r.Stops...)
		r.Item.Owners = append([]string(nil), r.Item.Owners...)
		r.Item.AppKeys = append([]string(nil), r.Item.AppKeys...)
		r.Item.Stops = append([]string(nil), r.Item.Stops...)
		c.RootApps[i] = r
	}
}

// rootJobsFor reads the running program of each job in labels from launchd, for
// the running set of an app that goes to root. An engine without the seam, or a
// read that fails, passes no process: every root process keeps its refusal.
func (p *Planner) rootJobsFor(labels []string) []memory.RootJob {
	if p.d.RootJobs == nil || len(labels) == 0 {
		return nil
	}
	jobs, err := p.d.RootJobs(labels)
	if err != nil {
		return nil
	}
	return jobs
}
