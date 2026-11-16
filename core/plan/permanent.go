package plan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

// Removal is the choice of how the items that may be deleted for good are
// removed in one run. The zero value is the Trash.
type Removal string

const (
	// RemovalTrash moves what the plan moves to the Trash, as always.
	RemovalTrash Removal = "trash"
	// RemovalDeletePermanently deletes, for this run only, the kinds that
	// PermanentAllowed names. Every other item goes the way it always went.
	RemovalDeletePermanently Removal = "delete-permanently"
)

// Valid reports whether r is one of the two choices or empty (the Trash).
func (r Removal) Valid() bool {
	return r == "" || r == RemovalTrash || r == RemovalDeletePermanently
}

// Permanent reports whether r is the choice to delete for good.
func (r Removal) Permanent() bool { return r == RemovalDeletePermanently }

// Whole-request refusals of a removal choice.
var (
	ErrUnknownRemoval  = errors.New("plan: the removal is neither trash nor delete-permanently")
	ErrPermanentAsRoot = errors.New("plan: deleting permanently is never done as root")
)

// PermanentAllowed says whether an item may be deleted permanently at all. It
// is the one rule of the design (section 4), used for the display flag, by the
// planner and again by the executor. The item's remove method must be trash,
// its risk review and KindGuard must pass; then:
//
//   - an item of another module needs the catalogue flag of its entry, found
//     through entry (a nil entry lookup or an unknown entry says no);
//   - an item of the applications module is allowed only as permanentApp says.
//
// For a bundle the answer only says "may be": the plan decides with the
// bundle verdict and the removability walk.
func PermanentAllowed(it scanner.Item, entry func(ruleID string) (catalogue.Entry, bool)) bool {
	// Nothing in Files is ever deleted, whatever its entry says or lacks.
	if IsFilesItem(it) {
		return false
	}
	if it.Remove != catalogue.RemoveTrash || it.Risk != catalogue.RiskReview || KindGuard(it) != "" {
		return false
	}
	if IsAppItem(it) {
		return permanentApp(it)
	}
	if entry == nil {
		return false
	}
	e, ok := entry(it.RuleID)
	return ok && e.CanDeletePermanently && e.Risk == catalogue.RiskReview &&
		e.Remove == catalogue.RemoveTrash && e.Module == it.Module &&
		e.Module != "files" && e.Module != "applications"
}

// permanentApp is the rule for an item of the applications module: not a file
// under /Library, nothing it holds, and one of
//
//   - a part that one app claims, tied to it by its id or its container, of a
//     kind that is not the bundle, the system or a launch agent (a startup
//     plist is Trash only);
//   - a leftover;
//   - a bundle.
func permanentApp(it scanner.Item) bool {
	if !IsAppItem(it) || IsSystem(it) || it.Holds != "" ||
		it.Remove != catalogue.RemoveTrash || it.Risk != catalogue.RiskReview {
		return false
	}
	switch {
	case it.Part == catalogue.PartLaunchAgent:
		return false // a startup plist is Trash only, leftover or not
	case IsBundle(it):
		return true
	case IsLeftover(it):
		return true
	case IsShared(it):
		return false
	case it.Match != apps.MatchID && it.Match != apps.MatchContainer:
		return false
	}
	switch it.Part {
	case catalogue.PartSupport, catalogue.PartContainer, catalogue.PartPreferences, catalogue.PartCaches,
		catalogue.PartLogs, catalogue.PartSavedState, catalogue.PartWebData, catalogue.PartScripts:
		return true
	}
	return false
}

// RemovableBundle says whether the person can remove every entry of the
// bundle, by the walk of fsx.CheckRemovable (design section 6.2). It opens the
// folder that holds the bundle by its resolved path, as InspectBundle does.
// Any error means "not removable", and a caller must fail closed.
func RemovableBundle(it scanner.Item) error {
	path := it.Path
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("%q is not an absolute clean path", path)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return err
	}
	parent, err := fsx.OpenRoot(resolved)
	if err != nil {
		return err
	}
	defer parent.Close()
	if got, err := parent.Path(); err != nil || got != resolved {
		return fmt.Errorf("the folder of %s is not the folder it was resolved to", path)
	}
	_, err = parent.CheckRemovable(context.Background(), filepath.Base(path), it.Identity,
		uint32(os.Getuid()), paths.ProtectedName)
	return err
}

// permanentAction turns the Trash action of an accepted item into
// ActionDeletePermanently when the request chose it and the item may be. It runs
// after every other check has passed, so it only ever changes how an item that
// is accepted anyway is removed. A bundle changes only with the plain Trash
// verdict (a Finder bundle has ActionRecycle and is not touched here) and only
// when the removability walk ends with no error at all.
func (p *Planner) permanentAction(it scanner.Item, act Action, removal Removal) Action {
	if !removal.Permanent() || act != ActionTrash || !PermanentAllowed(it, p.d.Entry) {
		return act
	}
	if IsAppItem(it) && AppPolicy(it, ActionDeletePermanently) != "" {
		return act
	}
	if IsBundle(it) {
		walk := p.d.Removable
		if walk == nil {
			walk = RemovableBundle
		}
		if walk(it) != nil {
			return act
		}
	}
	return ActionDeletePermanently
}

// partsFollowBundle puts the parts of an app in the Trash when the request named
// the app's bundle and the bundle is not deleted permanently in this plan: it
// goes to the Trash or the Finder, was refused, or was dropped. If the app may
// stay or come back from the Trash, its data must be there too. Parts of an app
// whose bundle is not named (a reset) and leftovers are not touched. selected
// holds the app keys of the bundles the request named.
func partsFollowBundle(pl *Plan, selected map[string]bool) {
	gone := map[string]bool{}
	for _, a := range pl.Accepted {
		if IsBundle(a.Item) && a.Action == ActionDeletePermanently {
			gone[a.Item.AppKey] = true
		}
	}
	for i, a := range pl.Accepted {
		it := a.Item
		if a.Action != ActionDeletePermanently || !IsAppItem(it) || IsBundle(it) || IsLeftover(it) {
			continue
		}
		keys := append([]string{it.AppKey}, it.AppKeys...)
		for _, k := range keys {
			if k != "" && selected[k] && !gone[k] {
				pl.Accepted[i].Action = ActionTrash
				break
			}
		}
	}
}

// ActionTotal is the number of items and the size on disk of one action.
type ActionTotal struct {
	Items int
	Bytes int64
}

// Totals counts the accepted items per action.
func (p *Plan) Totals() map[Action]ActionTotal {
	out := map[Action]ActionTotal{}
	for _, a := range p.Accepted {
		t := out[a.Action]
		t.Items++
		t.Bytes += a.Item.SizeOnDisk
		out[a.Action] = t
	}
	return out
}

// AppTotal says, for one app, how much of it the plan deletes permanently and
// how much goes to the Trash (a Finder move counts as the Trash). The row with
// Shared set holds the parts that several apps claim, which belong to none of
// them; they always go to the Trash.
type AppTotal struct {
	Key, Name               string
	Shared                  bool
	DeleteItems, TrashItems int
	DeleteBytes, TrashBytes int64
}

// AppTotals counts the accepted application items per app, in the order the
// apps first appear, and the shared parts in one last row. Per-app Trash and
// delete counts add up to Totals(), except for an action no application item
// has. A part with no app key and exactly one entry in AppKeys is that app's.
func (p *Plan) AppTotals() []AppTotal {
	var out []AppTotal
	at := map[string]int{}
	row := func(key, name string, shared bool) int {
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, AppTotal{Key: key, Name: name, Shared: shared})
		}
		return i
	}
	for _, a := range p.Accepted {
		it := a.Item
		if !IsAppItem(it) {
			continue
		}
		var i int
		if IsShared(it) {
			i = row("shared", "shared", true)
		} else {
			key, name := it.AppKey, it.AppName
			if key == "" && len(it.AppKeys) == 1 {
				key = it.AppKeys[0]
			}
			if key == "" { // a leftover has no key: its id names the app
				key = "leftover:" + it.App
			}
			if name == "" {
				name = it.App
			}
			i = row(key, name, false)
		}
		switch a.Action {
		case ActionDeletePermanently:
			out[i].DeleteItems++
			out[i].DeleteBytes += it.SizeOnDisk
		case ActionTrash, ActionRecycle:
			out[i].TrashItems++
			out[i].TrashBytes += it.SizeOnDisk
		}
	}
	// The shared row goes last.
	for i, r := range out {
		if r.Shared && i != len(out)-1 {
			out = append(append(out[:i:i], out[i+1:]...), r)
			break
		}
	}
	return out
}
