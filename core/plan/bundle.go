package plan

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

// PreenID is the bundle id of Preen's own app. It is never moved.
const PreenID = apps.PreenID

// Reasons of bundle and preference items.
const (
	// ReasonBundleUnknown: the bundle could not be inspected, or the plan has
	// no way to inspect it or to tell where the engine runs from.
	ReasonBundleUnknown Reason = "bundle-unknown"
	// ReasonNoID: the item names no bundle id to compare the bundle with.
	ReasonNoID Reason = "no-id"
	// ReasonChanged: the bundle is not the one the scan saw (another id, or
	// another folder).
	ReasonChanged Reason = "changed"
	// ReasonNeedsAdmin: the bundle is owned by another user, its folder cannot
	// be written by the user, or it holds a launch daemon or privileged helper.
	ReasonNeedsAdmin Reason = "needs-admin"
	// ReasonNeedsHelper: the bundle is owned by root. Only Preen's helper can move
	// it; the Finder cannot be asked for a password by this engine.
	ReasonNeedsHelper Reason = "needs-helper"
	// ReasonSystemExtension: the bundle holds a system extension.
	ReasonSystemExtension Reason = "system-extension"
	// ReasonOtherDevice: the bundle is not on the device of its folder.
	ReasonOtherDevice Reason = "other-device"
)

// NeedsHelperDetail is the detail of a bundle that root owns and that is not
// linked to the helper's part of the plan.
const NeedsHelperDetail = "an administrator must remove this app; switch on Preen's helper, then scan again"

// AppleIDPrefix starts the id of every bundle of Apple's.
const AppleIDPrefix = "com.apple."

// HoldsEngine reports whether the executable exe lies inside the bundle, or is
// it. See apps.HoldsEngine.
func HoldsEngine(bundle, exe string) bool { return apps.HoldsEngine(bundle, exe) }

// BundleVerdict applies the rules that depend on what the bundle is, to what
// InspectBundle found now, the item the scan made and the engine's own
// executable. It returns the reason of a refusal and a detail that says which
// rule, or "". The plan and the executor both call it, so the two cannot
// disagree.
//
// The third result is true when the bundle is accepted but only the Finder may
// move it: the reason is "" and the only things against a plain move are that
// the bundle is owned by another user (not root) or that its folder cannot be
// written by the person. A bundle that root owns is never offered to the
// Finder: it is refused as needs-helper, because the engine cannot ask the
// Finder for a password and only the helper can move it. Any other doubt as well
// (a launch daemon or helper, a system extension, another device, another
// identity) leaves the refusal as it is for a bundle that has nothing to do with
// ownership.
func BundleVerdict(it scanner.Item, f apps.BundleFacts, exe string) (Reason, string, bool) {
	if it.App == "" {
		return ReasonNoID, "the item names no bundle id", false
	}
	if f.ID == "" {
		return ReasonChanged, "the bundle has no id now", false
	}
	if !strings.EqualFold(f.ID, it.App) {
		return ReasonChanged, fmt.Sprintf("the bundle id is %s now, the scan saw %s", f.ID, it.App), false
	}
	switch {
	case strings.HasPrefix(strings.ToLower(f.ID), AppleIDPrefix):
		return ReasonProtected, "an Apple app (" + f.ID + ") is never moved", false
	case strings.EqualFold(f.ID, PreenID):
		return ReasonProtected, "Preen's own app is never moved", false
	case HoldsEngine(it.Path, exe):
		return ReasonProtected, "the bundle holds the program that is running this engine", false
	}
	if (!f.OwnedByUser || !f.ParentWritable) && !f.HasDaemon && !f.SystemExtension &&
		f.Dev == f.ParentDev && apps.SameIdentity(f.Identity, it.Identity) {
		if !f.OwnedByUser && f.OwnerUID == 0 {
			return ReasonNeedsHelper, NeedsHelperDetail, false
		}
		return "", "", true
	}
	switch {
	case !f.OwnedByUser && f.OwnerUID == 0:
		return ReasonNeedsHelper, NeedsHelperDetail, false
	case !f.OwnedByUser:
		return ReasonNeedsAdmin, fmt.Sprintf("the bundle is owned by user %d; move it to the Trash in Finder", f.OwnerUID), false
	case !f.ParentWritable:
		return ReasonNeedsAdmin, "the folder that holds the bundle cannot be written by you; move it to the Trash in Finder", false
	case f.HasDaemon:
		return ReasonNeedsAdmin, "the bundle holds a launch daemon or a privileged helper; move it to the Trash in Finder", false
	case f.SystemExtension:
		return ReasonSystemExtension, "the bundle holds a system extension; remove it in Finder so macOS removes the extension", false
	case f.Dev != f.ParentDev:
		return ReasonOtherDevice, "the bundle is on another device than its folder", false
	case !apps.SameIdentity(f.Identity, it.Identity):
		return ReasonChanged, "the bundle is not the folder the scan saw", false
	}
	return "", "", false
}

// RootRefusal is the detail of a bundle refused because the engine runs as
// root: a bundle that root moves lands in root's Trash, out of the person's
// reach.
const RootRefusal = "an app is never moved by root; run preen as yourself"

// RunsAsRoot says whether this process runs with the user id 0, really or
// effectively.
func RunsAsRoot() bool { return os.Geteuid() == 0 || os.Getuid() == 0 }

// bundleChecks are the checks only a bundle gets, in place of the general path
// check: the shape and links of its path, and what the bundle is now. The
// third result is BundleVerdict's: the bundle goes through the Finder.
func (p *Planner) bundleChecks(it scanner.Item) (Reason, string, bool) {
	isRoot := p.d.IsRoot
	if isRoot == nil {
		isRoot = RunsAsRoot
	}
	if isRoot() {
		return ReasonPolicy, RootRefusal, false
	}
	if v := paths.CheckBundle(it.Path); !v.Allowed {
		return ReasonProtected, fmt.Sprintf("%s (%s)", v.Reason, v.Protected), false
	}
	if p.d.InspectBundle == nil || p.d.EngineExe == nil {
		return ReasonBundleUnknown, "cannot inspect the bundle", false
	}
	f, err := p.d.InspectBundle(it.Path)
	if err != nil {
		return ReasonBundleUnknown, fmt.Sprintf("could not inspect the bundle: %v", err), false
	}
	exe, err := p.d.EngineExe()
	if err != nil {
		return ReasonBundleUnknown, fmt.Sprintf("could not tell where the engine runs from: %v", err), false
	}
	return BundleVerdict(it, f, exe)
}

// PreferenceShape checks what is true of a preference item whatever the disk
// says: the folder is exactly the home's Library/Preferences, in either
// spelling of the home, and the name is "<App>.plist" with the app's id,
// ignoring case. It returns why not, or "".
func PreferenceShape(it scanner.Item, h Homes) string {
	if it.App == "" {
		return "the preference item names no app id"
	}
	dir, name := filepath.Dir(it.Path), filepath.Base(it.Path)
	if dir != h.Plain+"/Library/Preferences" && dir != h.Resolved+"/Library/Preferences" {
		return "a preference file is only ever in the home's Library/Preferences"
	}
	if !strings.HasSuffix(name, ".plist") || !strings.EqualFold(strings.TrimSuffix(name, ".plist"), it.App) {
		return "the file name is not the app's bundle id with .plist"
	}
	return ""
}

// preferenceChecks are the checks only a preference file gets, in place of the
// general path check, which refuses everything in that folder.
func (p *Planner) preferenceChecks(it scanner.Item, st *makeState) (Reason, string) {
	h, err := st.homeForms()
	if err != nil {
		return ReasonProtected, "home folder: " + err.Error()
	}
	if why := PreferenceShape(it, h); why != "" {
		return ReasonPolicy, why
	}
	if v := paths.CheckPreference(it.Path); !v.Allowed {
		return ReasonProtected, fmt.Sprintf("%s (%s)", v.Reason, v.Protected)
	}
	return "", ""
}
