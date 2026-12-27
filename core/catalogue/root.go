package catalogue

import (
	"fmt"
	"os/user"
	"regexp"
	"strconv"
	"strings"

	"github.com/iRavenIO/preen/core/paths"
)

// The load checks for the entries of scope root.
// They are separate from the home checks: a root entry has absolute paths,
// which the home lists do not know, so it is held to the root allow-list and
// the root protected list of package paths, as data, in its own right.

// systemUserRE is a system account name: the underscore form macOS gives its
// service accounts, or one of the few older names.
var systemUserRE = regexp.MustCompile(`^(_[a-z][a-z0-9_-]*|daemon|nobody)$`)

// Tie says how code ties an item of a root entry of the applications module to
// an app. The entry's paths name a place, not an item:
// the root scanner offers an item only when its tie holds.
type Tie string

const (
	// TieAppBundle: the item is a bundle of the root engine's own app index.
	TieAppBundle Tie = "app-bundle"
	// TieAppID: the name is an id that exactly one installed app carries.
	TieAppID Tie = "app-id"
	// TieGoneID: the name is an id of an app that is gone, by the rules for leftovers in core/apps.
	TieGoneID Tie = "gone-id"
)

// Folders a tie of an id may name, with the owners their items may have.
var tieFolders = map[string][]string{
	"/Library/LaunchDaemons":         {"root"},
	"/Library/LaunchAgents":          {"root"},
	"/Library/PrivilegedHelperTools": {"root"},
	"/Library/Application Support":   {"any"},
}

// exclusiveTies reports whether two entries are tied by rules that no item can
// meet both of: an installed id and a gone id.
func exclusiveTies(a, b Entry) bool {
	return a.Scope == ScopeRoot && b.Scope == ScopeRoot &&
		(a.Tie == TieAppID && b.Tie == TieGoneID || a.Tie == TieGoneID && b.Tie == TieAppID)
}

// checkTie holds an entry with a tie to its rules, once its paths are parsed:
// one folder for the whole entry, the owners fixed for that folder, a name
// of an app or of a leftover in the one group that holds them, and no Apple
// name anywhere below the place.
func checkTie(file string, e Entry) error {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s: entry %q: %s", ErrRoot, file, e.ID, fmt.Sprintf(format, args...))
	}
	wantRisk, wantGroup := RiskReview, "installed-apps"
	if e.Tie == TieGoneID {
		wantRisk, wantGroup = RiskNeverAuto, "leftovers"
	}
	switch {
	case e.Risk != wantRisk:
		return fail("an entry with tie %s must be risk %s, not %s", e.Tie, wantRisk, e.Risk)
	case e.Group != wantGroup:
		return fail("an entry with tie %s belongs to group %s, not %s", e.Tie, wantGroup, e.Group)
	}
	place := ""
	for _, p := range e.Paths {
		comps := p.comps
		var folder string
		last := comps[len(comps)-1]
		if e.Tie == TieAppBundle {
			// The bundle is directly inside /Applications, or one folder down;
			// its name ends in a literal .app, which a bare * does not.
			folder = "/Applications"
			if len(comps) < 2 || len(comps) > 3 || comps[0] != "Applications" {
				return fail("%s is not one or two levels inside /Applications", p)
			}
			if !strings.HasSuffix(last, ".app") || len(last) == len(".app") {
				return fail("%s does not end in a literal .app", p)
			}
		} else {
			// The name is directly inside one of the four folders of an id.
			folder = "/" + strings.Join(comps[:len(comps)-1], "/")
			if _, ok := tieFolders[folder]; !ok {
				return fail("%s is not directly inside /Library/LaunchDaemons, /Library/LaunchAgents, /Library/PrivilegedHelperTools or /Library/Application Support", p)
			}
			if strings.HasPrefix(folder, "/Library/Launch") && (!strings.HasSuffix(last, ".plist") || len(last) == len(".plist")) {
				return fail("%s does not end in a literal .plist", p)
			}
		}
		if place != "" && place != folder {
			return fail("paths lie in more than one place (%s and %s)", place, folder)
		}
		place = folder
		for _, c := range comps[len(splitAbs(folder)):] {
			if strings.Contains(strings.ToLower(c), "apple") {
				return fail("%s has an Apple name below its place", p)
			}
		}
	}
	want := []string{"any"}
	if e.Tie != TieAppBundle {
		want = tieFolders[place]
	}
	if len(e.ExpectedOwners) != 1 || e.ExpectedOwners[0] != want[0] {
		return fail("expected_owners must be %v for %s, not %v", want, place, e.ExpectedOwners)
	}
	return nil
}

// checkRootEntry holds an entry to the rules of its scope. A person entry may
// not carry root's fields. A root entry must remove by trash only, may not
// take any of the other actions, and names the owners it expects. Its paths
// are checked one by one, once they are parsed (checkRootPattern).
func checkRootEntry(file string, r rawEntry, e Entry, opts Options) error {
	if e.Scope != ScopeRoot {
		if len(r.ExpectedOwners) > 0 {
			return fmt.Errorf("%w: %s: entry %q: expected_owners is only for entries of scope root", ErrField, file, e.ID)
		}
		if r.Tie != "" {
			return fmt.Errorf("%w: %s: entry %q: tie is only for entries of scope root", ErrField, file, e.ID)
		}
		return nil
	}
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s: entry %q: %s", ErrRoot, file, e.ID, fmt.Sprintf(format, args...))
	}
	// Root removes by moving to the person's Trash, never in any other way.
	if e.Remove != RemoveTrash {
		return fmt.Errorf("%w: %w: %s: entry %q: an entry of scope root may use remove: trash only, not %s",
			ErrRoot, ErrRemovePolicy, file, e.ID, e.Remove)
	}
	if r.CanDeletePermanently {
		return fmt.Errorf("%w: %w: %s: entry %q: an entry of scope root may not use can_delete_permanently",
			ErrRoot, ErrRemovePolicy, file, e.ID)
	}
	// The plug-ins have no paths: code finds them by their own table, and their
	// own check opens those folders for that kind of item only.
	if r.Source == SourcePlugins {
		if e.Module != "extensions" || e.Risk != RiskNeverAuto || len(r.Paths) > 0 || r.Tie != "" ||
			len(r.ExpectedOwners) != 1 || r.ExpectedOwners[0] != "any" {
			return fail("the plug-ins of the system are never-auto, of the extensions module, with expected_owners [any] and no paths or tie")
		}
		return nil
	}
	switch {
	case r.List != nil:
		return fail("an entry of scope root has paths, not a tool's list")
	case r.FoundInRoots != nil:
		return fail("an entry of scope root may not search the person's folders")
	case r.Tool != "" || len(r.Args) > 0 || r.ValueFrom != "" || r.ValuePattern != "" || r.NeedsRunning:
		return fail("an entry of scope root may not name a tool or a command")
	case r.OutsideRoot != "":
		return fail("outside_root is not for entries of scope root")
	case len(r.Paths) == 0:
		return fail("paths is empty")
	}
	// The tie: an entry of the applications module names a place, and code ties
	// each item to an app. No other module has a tie.
	switch Tie(r.Tie) {
	case "":
		if e.Module == appsModule {
			return fail("an entry of the applications module needs a tie (app-bundle, app-id or gone-id)")
		}
	case TieAppBundle, TieAppID, TieGoneID:
		if e.Module != appsModule {
			return fail("tie is only for the applications module, not %s", e.Module)
		}
	default:
		return fail("tie %q is not app-bundle, app-id or gone-id", r.Tie)
	}
	// The owners the items may have.
	if len(r.ExpectedOwners) == 0 {
		return fail("expected_owners is required: root, a system user, or any")
	}
	lookup := opts.LookupUser
	if lookup == nil {
		lookup = systemLookup
	}
	seen := map[string]bool{}
	for _, o := range r.ExpectedOwners {
		switch {
		case o != "root" && o != "any" && !systemUserRE.MatchString(o):
			return fail("expected owner %q is not root, a system user such as _mdnsresponder, or any", o)
		case seen[o]:
			return fail("expected owner %q is listed twice", o)
		}
		seen[o] = true
		if o == "any" {
			continue
		}
		// The name must be in the user database, and be an account of the
		// system: user id below 500. Another person's account (501 or more)
		// is never an expected owner.
		uid, ok := lookup(o)
		switch {
		case !ok:
			return fail("expected owner %q is not in the user database", o)
		case o == "root" && uid != 0:
			return fail("expected owner root has user id %d", uid)
		case uid >= 500:
			return fail("expected owner %q has user id %d: only accounts of the system (below 500) are expected owners", o, uid)
		}
	}
	if seen["any"] && len(r.ExpectedOwners) > 1 {
		return fail("expected owner any stands alone")
	}
	return nil
}

// systemLookup reads the system's user database.
func systemLookup(name string) (int, bool) {
	u, err := user.Lookup(name)
	if err != nil {
		return 0, false
	}
	id, err := strconv.Atoi(u.Uid)
	if err != nil {
		return 0, false
	}
	return id, true
}

// checkRootPattern holds one parsed root path to the allow-list and the
// protected list. It reasons about everything the pattern could match, not
// only about what exists today: the pattern must sit inside a place that may
// be acted on, at a depth and with a last name that the place allows, and
// must not be able to match a protected path, an ancestor of one, or anything
// inside one. The executor checks every item again (paths.RootChecker).
func checkRootPattern(p Pattern) error {
	comps := p.comps
	// A literal pattern that is a place is the place, not an item of the place
	// above it (/Library/Logs/DiagnosticReports is not an item of
	// /Library/Logs). The executor refuses it; so does the load.
	if p.Literal() {
		for _, pl := range paths.RootPlaces() {
			if pl.ReadOnly {
				continue
			}
			if strings.Join(comps, "/") == strings.Trim(pl.Path, "/") {
				return fmt.Errorf("%s is the place %s itself, not an item in it", p, pl.Path)
			}
		}
	}
	for _, pr := range paths.RootProtectedList() {
		if excepted(comps, pr.Except) {
			continue
		}
		if itemRow(pr) {
			// A row that names one item of a place ("/Applications/Preen.app")
			// is met by a pattern that spells it out. A wildcard such as
			// /Applications/*.app can match it, as it matches every other app,
			// and the executor refuses that one item when it meets it.
			if spellsOut(comps, pr) {
				return fmt.Errorf("%s names %s, a protected root path", p, pr.Path)
			}
			continue
		}
		if canReach(comps, splitAbs(pr.Path), true) {
			return fmt.Errorf("%s can match %s, a protected root path or a neighbour of it", p, pr.Path)
		}
	}
	var why error
	for _, pl := range paths.RootPlaces() {
		pc := splitAbs(pl.Path)
		if len(comps) < len(pc) || !literalPrefix(comps, pc) {
			continue
		}
		if pl.ReadOnly {
			return fmt.Errorf("%s is in %s, which is read only", p, pl.Path)
		}
		depth := len(comps) - len(pc)
		switch {
		case depth == 0:
			why = fmt.Errorf("%s is the place %s itself, not an item in it", p, pl.Path)
			continue
		case depth > pl.MaxDepth:
			why = fmt.Errorf("%s is deeper than %s allows", p, pl.Path)
			continue
		case depth < pl.MinDepth:
			continue
		}
		last := comps[len(comps)-1]
		if !rootNameCan(pl, comps[len(pc):]) {
			why = fmt.Errorf("%s can not have the form %s allows (%s)", p, pl.Path, pl.Shape)
			continue
		}
		left := ""
		for _, ex := range pl.Exclude {
			if depth == 1 && strings.EqualFold(last, ex) {
				left = ex
			}
		}
		if left != "" {
			why = fmt.Errorf("%s is %s, which %s leaves out", p, left, pl.Path)
			continue
		}
		return nil
	}
	if why != nil {
		return why
	}
	return fmt.Errorf("%s is outside the root allow-list", p)
}

// itemRow reports whether a protected row names one item of a place of the
// allow-list: it sits directly inside a place that may be acted on.
func itemRow(pr paths.RootProtect) bool {
	dir := pr.Path[:strings.LastIndex(pr.Path, "/")]
	for _, pl := range paths.RootPlaces() {
		if !pl.ReadOnly && pl.Path == dir && pl.MinDepth <= 1 && pl.MaxDepth >= 1 {
			return true
		}
	}
	return false
}

// spellsOut reports whether the pattern's leading components, with no wildcard
// among them, are the row or lie inside it (for a prefix row: begin as it does).
func spellsOut(comps []string, pr paths.RootProtect) bool {
	rc := splitAbs(pr.Path)
	if len(comps) < len(rc) {
		return false
	}
	for i, c := range rc {
		last := i == len(rc)-1
		if strings.Contains(comps[i], "*") {
			return false
		}
		if last && pr.Prefix {
			return strings.HasPrefix(strings.ToLower(comps[i]), strings.ToLower(c))
		}
		if !strings.EqualFold(comps[i], c) {
			return false
		}
	}
	return true
}

// rootNameCan reports whether the names below a place (a pattern's components)
// fit the place's form. The last name must say its form: a literal ending
// ".app" for an app and ".plist" for a launch item (a bare * does not), and
// for the forms of an id, a literal name must be one and no name may begin
// with the parts com.apple, wildcards included. A folder above an app is not a
// bundle.
func rootNameCan(pl paths.RootPlace, names []string) bool {
	for i, n := range names {
		if i < len(names)-1 {
			if pl.Shape == paths.RootShapeApp && strings.HasSuffix(n, ".app") {
				return false
			}
			continue
		}
		switch pl.Shape {
		case paths.RootShapeApp:
			if !strings.HasSuffix(n, ".app") || len(n) == len(".app") {
				return false
			}
		case paths.RootShapePlist:
			if !strings.HasSuffix(n, ".plist") || len(n) == len(".plist") || appleName(n) {
				return false
			}
		case paths.RootShapeID:
			if appleName(n) || (!strings.Contains(n, "*") && !literalShapeOK(pl.Shape, n)) {
				return false
			}
		}
	}
	return true
}

// literalShapeOK checks a name with no wildcard against the place's form.
func literalShapeOK(s paths.RootShape, name string) bool {
	switch s {
	case paths.RootShapeApp:
		return len(name) > len(".app") && strings.HasSuffix(name, ".app")
	case paths.RootShapePlist:
		return strings.HasSuffix(name, ".plist") && len(name) > len(".plist") && !appleName(name)
	case paths.RootShapeID:
		return len(strings.Split(name, ".")) >= 3 && !appleName(name)
	}
	return true
}

// appleName reports whether the dotted name, which may hold wildcards, begins
// a pair of parts that is com and apple: "com.apple.x", "com.apple*.plist",
// "com.apple.*.plist". A pair that begins with a wildcard ("*.apple.x") could be
// another vendor's and is left to the executor's check of every item.
func appleName(name string) bool {
	parts := strings.Split(name, ".")
	for i := 0; i+1 < len(parts); i++ {
		if globMatch("com", strings.ToLower(parts[i])) && !strings.Contains(parts[i], "*") &&
			globMatch(strings.ToLower(parts[i+1]), "apple") {
			return true
		}
	}
	return false
}

// splitAbs returns the components of an absolute path.
func splitAbs(p string) []string { return strings.Split(strings.Trim(p, "/"), "/") }

// literalPrefix reports whether the first len(prefix) components of the
// pattern have no wildcard and equal the prefix, spelled exactly.
func literalPrefix(comps, prefix []string) bool {
	for i, c := range prefix {
		if strings.Contains(comps[i], "*") || comps[i] != c {
			return false
		}
	}
	return true
}

// excepted reports whether the pattern's literal leading components lie inside
// one of the excepted folders.
func excepted(comps []string, except []string) bool {
	for _, ex := range except {
		ec := splitAbs(ex)
		if len(comps) >= len(ec) && literalPrefixFold(comps, ec) {
			return true
		}
	}
	return false
}

func literalPrefixFold(comps, prefix []string) bool {
	for i, c := range prefix {
		if strings.Contains(comps[i], "*") || !strings.EqualFold(comps[i], c) {
			return false
		}
	}
	return true
}
