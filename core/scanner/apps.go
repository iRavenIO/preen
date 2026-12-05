package scanner

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/paths"
)

// The applications module has no catalogue entries: its items come from the
// app index and the matcher. These are its rule ids and groups. A note or an
// item of the module is filed under one of the two rules.
const (
	appsModule         = "applications"
	GroupInstalledApps = "installed-apps"
	GroupLeftovers     = "leftovers"
	// RulePart is the rule of the parts of installed apps, RuleLeftover the rule
	// of the leftovers of apps that are gone.
	RulePart     = "apps.part"
	RuleLeftover = "apps.leftover"
	// MatchBundle is the Match of a bundle item.
	MatchBundle = "bundle"

	// bundleMark starts the rel of a bundle item, and of a system file item,
	// which lie outside the home: the components after it are the absolute
	// path. No path below the home starts with it, so neither collides with a
	// home item.
	bundleMark = "\x00bundle"

	// leftoverQuietDays is how long nothing inside a leftover may have changed
	// for it to be offered (design section 5).
	leftoverQuietDays = 30

	// largeItemBytes is the size on disk from which an item of the module is
	// never-auto and is never ticked with its app: something that big is rarely
	// a cache, and removing it by mistake cannot be undone by the person at once.
	largeItemBytes = 1 << 30
	// HoldsLarge is the Holds value of an item held by its size alone.
	HoldsLarge = "large"
	// maxUnreadableNotes is how many unreadable containers of one location get a
	// note each. More than this get one note for the location.
	maxUnreadableNotes = 5
	// maxNamedBundles is how many refused bundles the note of the refusals names.
	maxNamedBundles = 3
)

// isAppsModule reports whether m is the applications module and the catalogue
// can feed it: it describes the module and has a table of app locations.
func (sc *Scanner) isAppsModule(m string) bool {
	if m != appsModule || len(sc.Catalogue.AppLocations()) == 0 {
		return false
	}
	for _, d := range sc.Catalogue.AllModules() {
		if d.ID == appsModule {
			return true
		}
	}
	return false
}

// isPreferencesLocation reports whether a row of the app-locations table is the
// preferences row: the one protected folder the module may open, and only as
// the part preferences.
func isPreferencesLocation(loc catalogue.AppLocation) bool {
	return loc.Part == catalogue.PartPreferences && loc.Location == catalogue.PreferencesLocation
}

// preferencesFolderAllowed is the folder test for the preferences location,
// and for nothing else: the resolved folder that was opened must be exactly the
// resolved home plus Library/Preferences. The general rule folder check refuses
// this folder, because it is subtree protected; nothing else may call this.
func (r *run) preferencesFolderAllowed(path string) bool {
	return path == filepath.Join(r.resolvedHome, "Library", "Preferences")
}

// itemPathAllowed is the protected-path check of one item. It is the general
// check for every item, with two branches. The first: an item of the applications module
// that is a preference file. That branch is taken only when all of these hold:
// the item comes from the app source (ext carries the app fields, which no
// other source sets), its rule is one of the two applications rules, its part
// is preferences, and its place is exactly Library/Preferences/<one name>. It
// then asks paths.CheckPreference, the one check made for that shape, in place
// of the general check, which refuses the folder. An item of any other module,
// rule, part or place can never take the branch.
func (r *run) itemPathAllowed(e catalogue.Entry, ext *listedExt, rel []string, full string) bool {
	if ext != nil && ext.app != nil && ext.app.part == catalogue.PartPreferences &&
		e.Module == appsModule && (e.ID == RulePart || e.ID == RuleLeftover) &&
		len(rel) == 3 && rel[0] == "Library" && rel[1] == "Preferences" {
		return paths.CheckPreference(full).Allowed
	}
	// An app bundle lies outside the home, where the general check refuses
	// everything. The same keying as above: the app fields, the bundle rule, the
	// part bundle, the module, and a rel that starts with bundleMark. The answer
	// is paths.CheckBundle's, except that a bundle that sits on another device is
	// still listed, blocked as other-device, so the person is told why.
	if ext != nil && ext.app != nil && ext.app.part == catalogue.PartBundle &&
		e.Module == appsModule && e.ID == apps.RuleBundle && len(rel) > 1 && rel[0] == bundleMark {
		v := paths.CheckBundle(full)
		return v.Allowed || (v.Reason == paths.ReasonOtherDevice && ext.app.blocked == BlockedOtherDevice)
	}
	// A file of an app under /Library lies outside the home too. It is listed
	// only: the same keying (the app fields, the part system, one of the two
	// applications rules, the module, a rel that starts with bundleMark), and
	// the path must be a direct entry of one of the four folders.
	if ext != nil && ext.app != nil && ext.app.part == PartSystem &&
		e.Module == appsModule && (e.ID == RulePart || e.ID == RuleLeftover) && len(rel) > 1 && rel[0] == bundleMark {
		return IsSystemEntry(full)
	}
	return r.checker.Check(full).Allowed
}

// appFields are the fields of an item that only the applications module sets.
type appFields struct {
	key, app, name, part, match, holds string
	keys                               []string
	shared                             bool
	// blocked and blockedBy are the reason a bundle cannot be removed by this
	// program alone, for display. lastOpened is the date the index has for a
	// bundle.
	blocked, blockedBy string
	lastOpened         time.Time
	// unused is the six-month rule applied to lastOpened at the scan's time.
	unused bool
	// viaFinder is set on a bundle whose only obstacle is its ownership: the
	// Finder moves it, after asking for a password. It is not blocked.
	viaFinder bool
	// needsHelper is set on a bundle that root owns and that is blocked as
	// needs-admin: only Preen's helper can remove it.
	needsHelper bool
}

func (f *appFields) isBundle() bool { return f.part == catalogue.PartBundle }

// finish sets what is known only after the owner check: whether a bundle is
// ticked with its app, and its last-used date. The date of a bundle is the one
// the index has, and zero when the system has none. The newest time inside the
// bundle says nothing about when the app was opened.
func (f *appFields) finish(it *Item) {
	if !f.isBundle() {
		return
	}
	it.AppDefault = it.Blocked == "" && !it.Partial && it.Risk == catalogue.RiskReview && !it.ViaFinder
	it.LastUsed = f.lastOpened
	it.Unused = f.unused
}

func (f *appFields) apply(it *Item) {
	it.AppKey, it.App, it.AppName = f.key, f.app, f.name
	it.AppKeys = append([]string(nil), f.keys...)
	it.Part, it.Match, it.Holds = f.part, f.match, f.holds
	if f.blocked != "" {
		it.Blocked, it.BlockedBy = f.blocked, f.blockedBy
	}
	if f.viaFinder {
		it.ViaFinder, it.Note = true, NoteViaFinder
	}
	it.NeedsHelper = f.needsHelper
	// A very large item is never-auto, whatever else is true of it. Another
	// reason it is held stays as it is. A bundle is not held for its size.
	if it.SizeOnDisk >= largeItemBytes && !f.isBundle() {
		it.Risk = catalogue.RiskNeverAuto
		if it.Holds == "" {
			it.Holds = HoldsLarge
		}
	}
	// Nothing in this module is ticked for the person. An item that is ticked
	// with its app is a different thing, and says so in AppDefault.
	it.Preselected = false
	it.AppDefault = !f.isBundle() && f.part != PartSystem && (f.match == apps.MatchID || f.match == apps.MatchContainer) &&
		it.Risk == catalogue.RiskReview && it.Holds == "" && !f.shared && !it.Partial
}

// appLocation is one folder of the app locations table, opened for the scan.
type appLocation struct {
	loc   catalogue.AppLocation
	rel   []string
	dir   *fsx.Dir
	dev   uint64
	types map[string]uint32 // entry name -> S_IFDIR or S_IFREG, the kinds the matcher takes
	// metaErr is the error of each container whose metadata could not be read.
	metaErr map[string]error
}

// appKey makes the key of the app at a position of the index. It is a hash of
// the session id and the position, so it is the same for every item of one
// bundle in this session, differs between bundles (two with one id too) and
// says nothing about the app.
func appKey(session string, pos int) string {
	sum := sha256.Sum256([]byte(session + "/app/" + strconv.Itoa(pos)))
	return hex.EncodeToString(sum[:8])
}

// appName is the name to show for an app.
func appName(a apps.App) string {
	switch {
	case a.DisplayName != "":
		return a.DisplayName
	case a.BundleName != "":
		return a.BundleName
	}
	return a.Name
}

// scanApps offers the parts of installed apps and the leftovers of apps that
// are gone, from the app index and the matcher. It offers nothing outside the
// home and never a bundle.
func (r *run) scanApps() error {
	if !r.scanned[appsModule] {
		return nil
	}
	both := []string{RulePart, RuleLeftover}
	if r.sc.Apps == nil {
		r.addNote(RuleNote{RuleID: RuleLeftover, Reason: ReasonIndexIncomplete, Detail: "no app index is available"})
		return nil
	}
	r.at(appsModule, StageAppIndex)
	ix, err := r.sc.Apps(r.ctx)
	if err != nil {
		if cerr := r.ctx.Err(); cerr != nil {
			return cerr
		}
		r.addNote(RuleNote{RuleID: RuleLeftover, Reason: ReasonIndexIncomplete,
			Detail: shorten("the app index could not be built: " + err.Error())})
		return nil
	}
	r.kept = nil

	// List each location one level deep.
	r.at(appsModule, StageMatching)
	var locs []*appLocation
	defer func() {
		for _, l := range locs {
			l.dir.Close()
		}
	}()
	var listings []apps.Listing
	for _, loc := range r.cat.AppLocations() {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		rules := []string{RulePart}
		if loc.Leftovers {
			rules = both
		}
		rel := strings.Split(strings.TrimPrefix(loc.Location, "~/"), "/")
		var dir *fsx.Dir
		var dev uint64
		var ok bool
		if isPreferencesLocation(loc) {
			dir, dev, ok = r.openFolderWith(rules, rel, false, r.preferencesFolderAllowed)
		} else {
			dir, dev, ok = r.openFolderFor(rules, rel, false)
		}
		if !ok {
			continue
		}
		l := &appLocation{loc: loc, rel: rel, dir: dir, dev: dev, types: map[string]uint32{}, metaErr: map[string]error{}}
		locs = append(locs, l)
		entries, err := dir.List()
		if err != nil {
			for _, id := range rules {
				r.addNote(RuleNote{RuleID: id, Path: r.locPath(rel), Reason: openReason(err)})
			}
			continue
		}
		wantMeta := false
		for _, f := range loc.Forms {
			wantMeta = wantMeta || f.Kind == catalogue.FormContainerMetadata
		}
		lst := apps.Listing{Location: loc}
		for _, en := range entries {
			if err := r.ctx.Err(); err != nil {
				return err
			}
			c := apps.Candidate{Name: en.Name}
			switch en.Type {
			case unix.S_IFDIR:
				c.IsDir = true
				l.types[en.Name] = unix.S_IFDIR
			case unix.S_IFREG:
				c.IsFile = true
				l.types[en.Name] = unix.S_IFREG
			}
			if wantMeta && c.IsDir && !strings.HasPrefix(en.Name, ".") {
				id, err := apps.ReadContainerID(dir, en.Name)
				switch {
				case err == nil:
					c.ContainerID = id
				case errors.Is(err, apps.ErrNoContainerMetadata):
				default:
					c.ContainerErr = true
					l.metaErr[en.Name] = err
				}
			}
			lst.Entries = append(lst.Entries, c)
		}
		listings = append(listings, lst)
	}
	byLoc := map[string]*appLocation{}
	for _, l := range locs {
		byLoc[l.loc.Location] = l
	}

	res := apps.Match(ix, r.cat, listings)
	list := ix.Apps()
	carried := carriedBy(list)

	if len(res.LeftoversOff) > 0 {
		r.addNote(RuleNote{RuleID: RuleLeftover, Reason: ReasonIndexIncomplete,
			Detail: shorten(strings.Join(res.LeftoversOff, "; "))})
	}
	unreadable := map[string]bool{}
	for _, n := range res.Unreadable {
		unreadable[n] = true
	}
	r.noteHeldBack(byLoc, res.HeldBack)
	for _, l := range locs {
		var names []string
		for _, c := range listingOf(listings, l.loc.Location) {
			if c.ContainerErr && unreadable[c.Name] {
				names = append(names, c.Name)
			}
		}
		r.noteUnreadable(l, names)
	}
	if n := ix.NoID(); n > 0 {
		r.addNote(RuleNote{RuleID: RuleLeftover, Reason: ReasonNoID,
			Detail: fmt.Sprintf("installed apps without a bundle id: %d; their data cannot be told from a leftover by id", n)})
	}

	r.at(appsModule, StageMeasuring)
	for _, p := range res.Parts {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		l := byLoc[p.Location]
		if l == nil {
			continue
		}
		if err := r.offerPart(l, p, list, carried); err != nil {
			return err
		}
	}

	// Leftovers, with one count of the held back ones for each location.
	held := map[string]int{}
	var heldOrder []*appLocation
	for _, lo := range res.Leftovers {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		l := byLoc[lo.Location]
		if l == nil {
			continue
		}
		wasHeld, err := r.offerLeftover(l, lo)
		if err != nil {
			return err
		}
		if wasHeld {
			if held[l.loc.Location] == 0 {
				heldOrder = append(heldOrder, l)
			}
			held[l.loc.Location]++
		}
	}
	for _, l := range heldOrder {
		r.addNote(RuleNote{RuleID: RuleLeftover, Path: r.locPath(l.rel), Reason: ReasonTooRecent,
			Detail: fmt.Sprintf("%d held back: something inside changed in the last %d days, or could not be read in full",
				held[l.loc.Location], leftoverQuietDays)})
	}
	if err := r.scanSystem(ix, list); err != nil {
		return err
	}
	return r.scanBundles(list, carried)
}

// bundleBlock says why an app bundle cannot be removed by this program alone,
// and a short text for the person, or "" when nothing stands in the way of the
// index's facts. exe is the engine's own executable, or "". The order is the
// one plan.BundleVerdict uses, with macOS first: macOS keeps it, no id, an Apple id, Preen's own id, the bundle
// that holds the engine, needs an administrator (owner, folder, daemon), a
// system extension, another device. The plan and the executor decide again;
// this is for display.
func bundleBlock(a apps.App, otherDevice bool, exe string) (reason, by string) {
	switch {
	case a.MacOS:
		return BlockedMacOS, apps.MacOSText
	case a.BundleID == "":
		return BlockedNoID, "the app has no bundle id"
	case strings.HasPrefix(strings.ToLower(a.BundleID), "com.apple."):
		return BlockedApple, "an Apple app"
	case strings.EqualFold(a.BundleID, apps.PreenID):
		return BlockedProtected, "Preen's own app"
	case apps.HoldsEngine(a.Path, exe):
		return BlockedProtected, "the app holds the program that is running this engine"
	case !a.OwnedByUser && a.OwnerUID == 0:
		return BlockedNeedsAdmin, "root owns the app, so only an administrator can remove it"
	case !a.OwnedByUser:
		return BlockedNeedsAdmin, "the app is not owned by you"
	case !a.ParentWritable:
		return BlockedNeedsAdmin, "the folder that holds the app is not writable by you"
	case a.HasDaemon:
		return BlockedNeedsAdmin, "the app holds a launch daemon or a privileged helper"
	case a.SystemExtension:
		return BlockedSystemExtension, "the app holds a system extension"
	case otherDevice:
		return BlockedOtherDevice, "the app is on another volume than its folder"
	}
	return "", ""
}

// bundleViaFinder reports whether a bundle that bundleBlock refused as
// needs-admin has nothing else against it: it is owned by another user or its
// folder cannot be written, and it holds no launch daemon, no system extension,
// and is not on another device. The Finder can move it. It is for display; the
// plan and the executor decide again with plan.BundleVerdict.
func bundleViaFinder(a apps.App, otherDevice bool, reason string) bool {
	return reason == BlockedNeedsAdmin && !a.HasDaemon && !a.SystemExtension && !otherDevice && !bundleNeedsHelper(a, reason)
}

// bundleNeedsHelper reports whether a bundle that bundleBlock refused as
// needs-admin is owned by root. The Finder is never asked for it: only Preen's
// helper can move it. The plan and the executor decide again with
// plan.BundleVerdict (needs-helper).
func bundleNeedsHelper(a apps.App, reason string) bool {
	return reason == BlockedNeedsAdmin && !a.OwnedByUser && a.OwnerUID == 0
}

// scanBundles offers the app bundles of the index: one item for each app that
// may be offered, is not Apple's system app and was not reached through a link.
// The bundle is measured and identified through a handle of its parent folder,
// opened with no link allowed. Its path is checked by paths.CheckBundle, in
// itemPathAllowed, and a bundle that check refuses is not offered; one note
// counts those with their reasons.
func (r *run) scanBundles(list []apps.App, carried map[string]int) error {
	handles := map[string]*fsx.Dir{}
	devs := map[string]uint64{}
	defer func() {
		for _, d := range handles {
			if d != nil {
				d.Close()
			}
		}
	}()
	refused := map[string]int{}
	var refusedNames []string
	refuse := func(why, name string) {
		refused[why]++
		refusedNames = append(refusedNames, name)
	}
	exe := ""
	if r.sc.EngineExe != nil {
		if x, err := r.sc.EngineExe(); err == nil {
			exe = x
		}
	}
	for pos, a := range list {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if !a.Offered() {
			continue
		}
		parent, name := filepath.Dir(a.Path), filepath.Base(a.Path)
		dir, ok := handles[parent]
		if !ok {
			d, err := fsx.OpenRoot(parent)
			if err == nil {
				if got, perr := d.Path(); perr != nil || got != parent {
					d.Close()
					err = errors.New("moved")
				}
			}
			if err != nil {
				refuse("the folder cannot be opened", name)
				handles[parent] = nil
				continue
			}
			if id, ierr := d.Identity(); ierr == nil {
				devs[parent] = id.Dev
			}
			handles[parent], dir = d, d
		}
		if dir == nil {
			refuse("the folder cannot be opened", name)
			continue
		}
		id, st, err := dir.Lstat(name)
		if err != nil || id.Type != unix.S_IFDIR {
			refuse("the bundle is gone or is not a folder", name)
			continue
		}
		if id.Dev != a.Identity.Dev || id.Ino != a.Identity.Ino {
			refuse("the bundle changed since the index", name)
			continue
		}
		otherDev := a.Dev != a.RootDev || id.Dev != devs[parent]
		reason, by := bundleBlock(a, otherDev, exe)
		via := bundleViaFinder(a, otherDev, reason)
		helper := bundleNeedsHelper(a, reason)
		if via {
			reason, by = "", ""
		}
		owners, protected := r.ownersOf([]int{pos}, list, carried)
		f := &appFields{
			key: appKey(r.sess.id, pos), app: a.BundleID, name: appName(a),
			part: catalogue.PartBundle, match: MatchBundle,
			blocked: reason, blockedBy: by, lastOpened: a.LastOpened, unused: apps.Unused(a.LastOpened, r.now), viaFinder: via, needsHelper: helper,
		}
		risk := catalogue.RiskReview
		if protected {
			risk = catalogue.RiskNeverAuto
		}
		full := filepath.Join(parent, name)
		rel := append([]string{bundleMark}, strings.Split(strings.TrimPrefix(full, "/"), "/")...)
		e := appEntry(apps.RuleBundle, GroupInstalledApps, name, risk, unix.S_IFDIR)
		ext := &listedExt{label: f.name, owners: owners, app: f}
		// The path check decides in itemPathAllowed. It is asked here as well so
		// that the refusals can be counted in one note.
		if v := paths.CheckBundle(full); !v.Allowed && !(v.Reason == paths.ReasonOtherDevice && reason == BlockedOtherDevice) {
			refuse(string(v.Reason), name)
			continue
		}
		// The device of the folder is the one the item is allowed on: a bundle
		// on another device is listed blocked, not dropped.
		if err := r.itemExt(e, dir, id.Dev, rel, id, st, ext); err != nil {
			return err
		}
	}
	r.recordIndex(list, refused)
	if len(refused) > 0 {
		var parts []string
		total := 0
		var ks []string
		for k := range refused {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		for _, k := range ks {
			parts = append(parts, fmt.Sprintf("%s (%d)", k, refused[k]))
			total += refused[k]
		}
		detail := fmt.Sprintf("%d bundles not offered: %s", total, strings.Join(parts, "; "))
		// Name the first three, so that the person can tell which ones.
		shown := refusedNames
		if len(shown) > maxNamedBundles {
			shown = shown[:maxNamedBundles]
		}
		for i, n := range shown {
			shown[i] = plainName(n)
		}
		detail += "; " + strings.Join(shown, ", ")
		if more := len(refusedNames) - len(shown); more > 0 {
			detail += fmt.Sprintf(" and %d more", more)
		}
		r.addNote(RuleNote{RuleID: apps.RuleBundle, Reason: ReasonBundleRefused, Detail: shorten(detail)})
	}
	return nil
}

// noteUnreadable files the notes for the containers of a location whose
// metadata could not be read. Up to maxUnreadableNotes get a note each; more
// than that get one note for the location, with the count and the reasons.
func (r *run) noteUnreadable(l *appLocation, names []string) {
	if len(names) <= maxUnreadableNotes {
		for _, n := range names {
			r.addNote(RuleNote{RuleID: RulePart, Path: r.locPath(append(append([]string(nil), l.rel...), n)),
				Reason: ReasonUnreadable, Detail: "the container's metadata file could not be read: " + errReason(l.metaErr[n])})
		}
		return
	}
	count := map[string]int{}
	denied := false
	for _, n := range names {
		count[errReason(l.metaErr[n])]++
		denied = denied || permissionDenied(l.metaErr[n])
	}
	var reasons []string
	for k := range count {
		reasons = append(reasons, k)
	}
	sort.Slice(reasons, func(i, j int) bool {
		if count[reasons[i]] != count[reasons[j]] {
			return count[reasons[i]] > count[reasons[j]]
		}
		return reasons[i] < reasons[j]
	})
	for i, k := range reasons {
		reasons[i] = fmt.Sprintf("%s (%d)", k, count[k])
	}
	detail := fmt.Sprintf("%d containers' metadata files could not be read: %s", len(names), strings.Join(reasons, "; "))
	if denied {
		detail += "; the system refused access, which usually means Full Disk Access is not granted"
	}
	r.addNote(RuleNote{RuleID: RulePart, Path: r.locPath(l.rel), Reason: ReasonUnreadable, Detail: shorten(detail)})
}

// noteHeldBack files one note for each location and reason that the matcher
// held leftover candidates back for, with the count.
func (r *run) noteHeldBack(byLoc map[string]*appLocation, held []apps.Held) {
	type key struct{ loc, reason string }
	var order []key
	count := map[key]int{}
	who := map[key][]string{}
	for _, h := range held {
		k := key{h.Location, h.Reason}
		if count[k] == 0 {
			order = append(order, k)
		}
		count[k]++
		if h.Detail != "" {
			dup := false
			for _, w := range who[k] {
				dup = dup || w == h.Detail
			}
			if !dup {
				who[k] = append(who[k], h.Detail)
			}
		}
	}
	for _, k := range order {
		l := byLoc[k.loc]
		if l == nil {
			continue
		}
		var detail string
		switch k.reason {
		case apps.HeldNoEvidence:
			detail = fmt.Sprintf("%d held back: no container, scripts or saved-state entry shows that the id belonged to an app", count[k])
		case apps.HeldNoIDApp:
			detail = fmt.Sprintf("%d held back: the id looks like the data of an installed app that has no bundle id", count[k])
			if names := who[k]; len(names) > 0 {
				if len(names) > 5 {
					names = names[:5]
				}
				names = append([]string(nil), names...)
				for i := range names {
					names[i] = plainName(names[i])
				}
				detail += " (" + strings.Join(names, ", ") + ")"
			}
		default:
			detail = fmt.Sprintf("%d held back: %s", count[k], k.reason)
		}
		r.addNote(RuleNote{RuleID: RuleLeftover, Path: r.locPath(l.rel), Reason: k.reason, Detail: shorten(detail)})
	}
}

// permissionDenied reports whether the system refused the read for lack of
// permission.
func permissionDenied(err error) bool {
	return errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES)
}

// errReason words why a read failed without naming the container: the system's
// own text when there is one.
func errReason(err error) string {
	var en unix.Errno
	if errors.As(err, &en) {
		return en.Error()
	}
	if err == nil {
		return "unknown"
	}
	return "the file is not a usable property list"
}

// carriedBy counts, for every id (own or nested, lower case), how many bundles
// of the index carry it.
func carriedBy(list []apps.App) map[string]int {
	n := map[string]int{}
	for _, a := range list {
		seen := map[string]bool{}
		for _, id := range append([]string{a.BundleID}, a.NestedIDs...) {
			if k := strings.ToLower(id); id != "" && !seen[k] {
				seen[k] = true
				n[k]++
			}
		}
	}
	return n
}

// listingOf returns the entries listed for a location.
func listingOf(ls []apps.Listing, location string) []apps.Candidate {
	for _, l := range ls {
		if l.Location.Location == location {
			return l.Entries
		}
	}
	return nil
}

// locPath is the absolute path, as the person sees it, of components below the
// home.
func (r *run) locPath(rel []string) string {
	return filepath.Join(append([]string{r.plainHome}, rel...)...)
}

// elsewhere reports whether another module of this scan claims the path made
// of rel, by the catalogue's rules, and which module.
func (r *run) elsewhere(rel []string) (string, bool) {
	c, ok := r.cat.Claim(rel)
	// A module whose step ended without finishing does not own the path for
	// this session: nothing may be hidden behind it.
	if !ok || c.Module == appsModule {
		return "", false
	}
	if r.scanned[c.Module] && !r.unowned[c.Module] {
		return c.Module, true
	}
	// A carried module owns only what its carried items hold: the path or a
	// folder above it.
	if len(r.carriedPaths) > 0 {
		for i := len(rel); i > 0; i-- {
			if m, held := r.carriedPaths[r.locPath(rel[:i])]; held && m == c.Module {
				return m, true
			}
		}
	}
	return "", false
}

// holdsOf says what an item of the module holds that keeps it from being
// ticked: the first title of the never-auto entries that can match inside its
// folder, or, for a container part, "documents" when Data/Documents holds
// anything. neverAuto is true when the catalogue's answer made it never-auto.
func (r *run) holdsOf(rel []string, l *appLocation, name string, container bool) (holds string, neverAuto bool) {
	if titles := r.cat.HoldsNeverAuto("~/" + strings.Join(rel, "/")); len(titles) > 0 {
		return titles[0], true
	}
	if c, ok := r.cat.Claim(rel); ok && c.Risk == catalogue.RiskNeverAuto {
		// A rule of another module that owns this very folder and calls it
		// never-auto: the folder is never-auto here too.
		return c.Title, true
	}
	if container && holdsDocuments(l.dir, name) {
		return "documents", false
	}
	return "", false
}

// holdsDocuments reports whether Data/Documents inside the container called
// name exists and holds an entry. Everything is looked at through handles and
// no link is followed. Anything that cannot be looked at, and a link in the
// way, counts as holding documents: a wrong "yes" only means the part is not
// ticked with its app.
func holdsDocuments(parent *fsx.Dir, name string) bool {
	c, err := parent.OpenDir(name)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	defer c.Close()
	data, ok, hold := openBelow(c, "Data")
	if !ok {
		return hold
	}
	defer data.Close()
	docs, ok, hold := openBelow(data, "Documents")
	if !ok {
		return hold
	}
	defer docs.Close()
	names, err := docs.Names()
	if err != nil {
		return true
	}
	return len(names) > 0
}

// openBelow opens the folder called name inside d. ok is false when it cannot
// be opened, and then hold says whether that counts as holding documents: not
// when the name is simply not there.
func openBelow(d *fsx.Dir, name string) (sub *fsx.Dir, ok, hold bool) {
	id, _, err := d.Lstat(name)
	if err != nil {
		return nil, false, !errors.Is(err, fs.ErrNotExist)
	}
	if id.Type != unix.S_IFDIR {
		return nil, false, true // a link or a file where a folder belongs
	}
	sub, err = d.OpenDir(name)
	if err != nil {
		return nil, false, !errors.Is(err, fs.ErrNotExist)
	}
	return sub, true, false
}

// appEntry makes the stand-in entry for the common item code. The module has
// no catalogue entries, so the item's rule, group and risk are set here.
func appEntry(rule, group, name string, risk catalogue.Risk, typ uint32) catalogue.Entry {
	k := catalogue.KindFile
	if typ == unix.S_IFDIR {
		k = catalogue.KindDir
	}
	return catalogue.Entry{
		ID: rule, Module: appsModule, Group: group, Title: name,
		Risk: risk, Remove: catalogue.RemoveTrash, Kind: k,
	}
}

// lstatAs looks at the entry again and returns it when it is still the kind
// the listing saw.
func lstatAs(l *appLocation, name string) (fsx.Identity, unix.Stat_t, bool) {
	id, st, err := l.dir.Lstat(name)
	if err != nil || id.Type != l.types[name] {
		return fsx.Identity{}, unix.Stat_t{}, false
	}
	return id, st, true
}

// offerPart offers one part of one or more installed apps.
func (r *run) offerPart(l *appLocation, p apps.Part, list []apps.App, carried map[string]int) error {
	rel := append(append([]string(nil), l.rel...), p.Name)
	if m, skip := r.elsewhere(rel); skip {
		r.addNote(RuleNote{RuleID: RulePart, Path: r.locPath(rel), Reason: ReasonOfferedElsewhere,
			Detail: fmt.Sprintf("%s belongs to %s and is offered by module %s", r.locPath(rel), r.namesOf(p, list), m)})
		return nil
	}
	id, st, ok := lstatAs(l, p.Name)
	if !ok || (p.Part == catalogue.PartPreferences && id.Type != unix.S_IFREG) {
		return nil // gone or changed since the listing; a preference is a regular file
	}
	f := &appFields{part: p.Part, match: p.Match, shared: p.Shared || len(p.Apps) > 1}
	owners, protected := r.ownersOf(p.Apps, list, carried)
	if f.shared {
		for _, pos := range p.Apps {
			f.keys = append(f.keys, appKey(r.sess.id, pos))
		}
		f.app, f.name = p.ID, r.namesOf(p, list)
	} else {
		a := p.Apps[0]
		// A preference file is the app's own only when it is named for the app's
		// own id; a file named for a nested id is not offered, as the plan would
		// refuse it.
		if p.Part == catalogue.PartPreferences && !strings.EqualFold(p.ID, list[a].BundleID) {
			return nil
		}
		f.key = appKey(r.sess.id, a)
		f.app, f.name = list[a].BundleID, appName(list[a])
	}
	holds, never := r.holdsOf(rel, l, p.Name, p.Part == catalogue.PartContainer)
	f.holds = holds
	risk := catalogue.RiskReview
	if protected || never {
		risk = catalogue.RiskNeverAuto
	}
	e := appEntry(RulePart, GroupInstalledApps, p.Name, risk, id.Type)
	ext := &listedExt{label: f.name, owners: owners, app: f}
	return r.itemExt(e, l.dir, l.dev, rel, id, st, ext)
}

// ownersOf gives the owners of the items of the apps at the given positions of
// the index, and whether one of them is a protected kind of app. The app's own
// id always owns its parts. A nested id does only when it can be a bundle id,
// is not one that many apps ship, and no other bundle carries it: the framework
// or helper of another app that runs must not hold this one back.
func (r *run) ownersOf(positions []int, list []apps.App, carried map[string]int) (owners []string, protected bool) {
	seen := map[string]bool{}
	// Not nil even when empty: an app with no id has no owners, and must not get
	// the owner guessed from its file name.
	owners = []string{}
	addOwner := func(o string) {
		if k := strings.ToLower(o); !seen[k] {
			seen[k] = true
			owners = append(owners, o)
		}
	}
	for _, pos := range positions {
		a := list[pos]
		if bundleLike.MatchString(a.BundleID) {
			addOwner(a.BundleID)
		}
		for _, n := range a.NestedIDs {
			if bundleLike.MatchString(n) && !r.cat.GenericID(n) && carried[strings.ToLower(n)] == 1 {
				addOwner(n)
			}
		}
		if _, ok := r.cat.ProtectedApp(a.BundleID); ok {
			protected = true
		}
		for _, n := range a.NestedIDs {
			if _, ok := r.cat.ProtectedApp(n); ok {
				protected = true
			}
		}
	}
	return owners, protected
}

// namesOf joins the names of the apps that claim a part, without repeats.
func (r *run) namesOf(p apps.Part, list []apps.App) string {
	var out []string
	seen := map[string]bool{}
	for _, pos := range p.Apps {
		n := appName(list[pos])
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return strings.Join(out, ", ")
}

// offerLeftover offers one leftover, when nothing inside it changed in the
// last 30 days and it was measured in full. held is true when it was held
// back for that.
func (r *run) offerLeftover(l *appLocation, lo apps.Leftover) (held bool, err error) {
	rel := append(append([]string(nil), l.rel...), lo.Name)
	if m, skip := r.elsewhere(rel); skip {
		r.addNote(RuleNote{RuleID: RuleLeftover, Path: r.locPath(rel), Reason: ReasonOfferedElsewhere,
			Detail: fmt.Sprintf("%s is a leftover of %s and is offered by module %s", r.locPath(rel), lo.ID, m)})
		return false, nil
	}
	id, st, ok := lstatAs(l, lo.Name)
	if !ok || (lo.Part == catalogue.PartPreferences && id.Type != unix.S_IFREG) {
		return false, nil
	}
	holds, never := r.holdsOf(rel, l, lo.Name, lo.Part == catalogue.PartContainer)
	risk := catalogue.RiskReview
	if lo.Protected != "" || never {
		risk = catalogue.RiskNeverAuto
	}
	f := &appFields{app: lo.ID, name: lo.ID, part: lo.Part, holds: holds}
	e := appEntry(RuleLeftover, GroupLeftovers, lo.Name, risk, id.Type)
	ext := &listedExt{
		label:       lo.ID,
		owners:      []string{lo.ID},
		app:         f,
		quietBefore: r.sc.now().Add(-leftoverQuietDays * 24 * time.Hour),
	}
	if err := r.itemExt(e, l.dir, l.dev, rel, id, st, ext); err != nil {
		return false, err
	}
	return ext.heldBack, nil
}

// plainName makes a file name safe to show: a control character becomes a
// question mark, and a long name is cut.
func plainName(n string) string {
	n = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			return '?'
		}
		return r
	}, n)
	if rs := []rune(n); len(rs) > 60 {
		n = string(rs[:60]) + "..."
	}
	return n
}

// recordIndex keeps every app of the index in the session, with whether its
// bundle was offered as an item.
func (r *run) recordIndex(list []apps.App, refused map[string]int) {
	offered := map[string]bool{}
	for _, it := range r.sess.Items() {
		if it.Part == catalogue.PartBundle && it.AppKey != "" {
			offered[it.AppKey] = true
		}
	}
	out := make([]IndexApp, 0, len(list))
	for pos, a := range list {
		ia := IndexApp{Key: appKey(r.sess.id, pos), FileName: filepath.Base(a.Path), BundleName: a.BundleName,
			DisplayName: a.DisplayName, ID: a.BundleID, Path: a.Path}
		ia.FileName = strings.TrimSuffix(ia.FileName, ".app")
		ia.Offered = offered[ia.Key]
		if !ia.Offered {
			switch {
			case a.System:
				ia.Why = "an Apple system app"
			case a.FromLink:
				ia.Why = "reached through a link"
			case !a.Offerable:
				ia.Why = "not in a place where apps are offered"
			default:
				ia.Why = "the bundle could not be checked safely"
			}
		}
		out = append(out, ia)
	}
	r.sess.setIndex(out)
}
