package catalogue

import (
	"fmt"
	"path"
	"strings"
	"sync"
)

// buildFound checks the found_in_roots source of an entry and copies it into
// e. Such an entry is a plain delete of a safe folder: it has no paths, no
// list and none of the fields that change who owns, ages or preselects it, so
// a typo cannot turn a build folder rule into something wider.
func buildFound(file string, r rawEntry, e *Entry) error {
	if r.FoundInRoots == nil {
		return nil
	}
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s: entry %q: found_in_roots: %s", ErrField, file, e.ID, fmt.Sprintf(format, args...))
	}
	f := r.FoundInRoots
	switch {
	case len(r.Paths) > 0:
		return bad("an entry with found_in_roots has no paths")
	case r.List != nil:
		return bad("an entry with found_in_roots has no list")
	case e.Risk != RiskSafe:
		return bad("risk must be safe")
	case e.Remove != RemoveDelete:
		return bad("remove must be delete")
	case len(r.Owners) > 0 || len(r.Requires) > 0 || r.MinAgeDays != 0 || r.KeepNewest || r.Marker != "" ||
		r.Preselect != nil || r.OutsideRoot != "" || r.Kind != "":
		return bad("owners, requires, min_age_days, keep_newest, marker, preselect, outside_root and kind are not allowed")
	case len(f.Names) == 0:
		return bad("names is empty")
	}
	seen := map[string]bool{}
	for _, n := range f.Names {
		if !validFoundName(n, false) {
			return bad("name %q must be one plain path part, without * or /", n)
		}
		k := strings.ToLower(n)
		if seen[k] {
			return bad("name %q is listed twice", n)
		}
		seen[k] = true
	}
	switch {
	case len(f.Beside) > 0 && f.Inside != "":
		return bad("beside and inside cannot both be set")
	case len(f.Beside) == 0 && f.Inside == "":
		return bad("one of beside or inside is needed")
	}
	seen = map[string]bool{}
	for _, m := range f.Beside {
		if !validFoundName(m, true) {
			return bad("beside marker %q must be a plain name, or one suffix form such as *.xcodeproj", m)
		}
		k := strings.ToLower(m)
		if seen[k] {
			return bad("beside marker %q is listed twice", m)
		}
		seen[k] = true
	}
	if f.Inside != "" && !validFoundName(f.Inside, false) {
		return bad("inside marker %q must be a plain file name", f.Inside)
	}
	e.Found = &FoundRef{
		Names:  append([]string(nil), f.Names...),
		Beside: append([]string(nil), f.Beside...),
		Inside: f.Inside,
	}
	return nil
}

// validFoundName accepts one printable ASCII path part. With suffix set it
// also accepts a single leading * followed by a dot and at least one more
// character, such as *.xcodeproj.
func validFoundName(n string, suffix bool) bool {
	if suffix && strings.HasPrefix(n, "*") {
		rest := n[1:]
		if len(rest) < 2 || rest[0] != '.' {
			return false
		}
		n = rest
	}
	if n == "" || n == "." || n == ".." {
		return false
	}
	for _, r := range n {
		if r < 0x21 || r > 0x7e || r == '/' || r == '*' || r == '?' || r == '[' || r == '{' || r == '\\' {
			return false
		}
	}
	return true
}

// bundleSuffixes end the name of a folder that is a program or a plug-in. What
// is inside one belongs to it, whatever it looks like.
var bundleSuffixes = []string{".app", ".framework", ".bundle", ".plugin", ".appex", ".xpc", ".kext", ".prefpane"}

// BundleName reports whether a folder name ends in one of the bundle suffixes,
// ignoring case.
func BundleName(name string) bool {
	l := strings.ToLower(name)
	for _, s := range bundleSuffixes {
		if strings.HasSuffix(l, s) {
			return true
		}
	}
	return false
}

// FoundPathOK says, from the path alone, whether rel (the components below the
// home folder) may be a folder found by a found_in_roots entry, or a search
// folder for one. It is false for a path that:
//   - is empty or has a ., .. or empty component;
//   - starts in Library or Applications, or in a hidden folder directly under
//     the home (the home of a tool such as ~/.nvm);
//   - passes through a bundle (an .app, .framework and the like);
//   - has a node_modules folder above its last component.
//
// The scanner uses it, and so does the planner for each item of such an entry,
// so a plan refuses a path the scanner should not have offered.
func FoundPathOK(rel []string) bool {
	if len(rel) == 0 {
		return false
	}
	for _, c := range rel {
		if c == "" || c == "." || c == ".." || strings.ContainsAny(c, "/\x00") {
			return false
		}
		if BundleName(c) {
			return false
		}
	}
	first := rel[0]
	if strings.EqualFold(first, "Library") || strings.EqualFold(first, "Applications") || strings.HasPrefix(first, ".") {
		return false
	}
	for _, c := range rel[:len(rel)-1] {
		if strings.EqualFold(c, "node_modules") {
			return false
		}
	}
	return true
}

var (
	foundModulesOnce sync.Once
	foundModules     map[string]bool
)

// FoundModules returns the modules that have at least one entry with a
// found_in_roots source. Only modules like these have search folders. It reads
// the built-in entries, with checks that do not depend on the home folder.
func FoundModules() map[string]bool {
	foundModulesOnce.Do(func() {
		foundModules = map[string]bool{}
		c, err := Builtin(Options{
			Expand:      func(p string) (string, error) { return path.Join("/home/preen", strings.TrimPrefix(p, "~")), nil },
			CheckItem:   func(string) error { return nil },
			CheckParent: func(string) error { return nil },
		})
		if err != nil {
			return
		}
		for _, e := range c.Entries() {
			if e.Found != nil {
				foundModules[e.Module] = true
			}
		}
	})
	out := make(map[string]bool, len(foundModules))
	for k, v := range foundModules {
		out[k] = v
	}
	return out
}

// FoundRootOK is FoundPathOK for a search folder: the folder itself must not
// be a node_modules either.
func FoundRootOK(rel []string) bool {
	return FoundPathOK(rel) && !strings.EqualFold(rel[len(rel)-1], "node_modules")
}
