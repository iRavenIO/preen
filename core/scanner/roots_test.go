//go:build preentest

package scanner

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/owner"
)

var rootsNow = time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)

// noLists keeps a scan of the developer module from running any real tool.
func noLists(context.Context, catalogue.Tool, string) ([]owner.Record, error) { return nil, nil }

func rootsScanner(t *testing.T, roots ...string) *Scanner {
	t.Helper()
	return &Scanner{
		Catalogue: builtin(t),
		Now:       func() time.Time { return rootsNow },
		List:      noLists,
		Roots: func(module string) ([]string, error) {
			if module != "developer" {
				t.Errorf("roots asked for module %q", module)
			}
			return roots, nil
		},
	}
}

func scanDeveloper(t *testing.T, sc *Scanner) *Session {
	t.Helper()
	return scanModules(t, sc, "developer")
}

// buildItems returns the items of the project build folder group, by path
// relative to the home.
func buildItems(home string, s *Session) map[string]Item {
	out := map[string]Item{}
	for _, it := range s.Items() {
		if it.Group == "project-build-folders" {
			r, _ := filepath.Rel(home, it.Path)
			out[r] = it
		}
	}
	return out
}

func keys(m map[string]Item) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ageTree gives a file or a whole folder tree one modification time, children
// first so that a parent keeps it.
func ageTree(t *testing.T, root string, at time.Time) {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		paths = append(paths, p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := len(paths) - 1; i >= 0; i-- {
		if err := os.Chtimes(paths[i], at, at); err != nil {
			t.Fatal(err)
		}
	}
}

func touchAt(t *testing.T, p string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
}

func daysAgo(d float64) time.Time {
	return rootsNow.Add(-time.Duration(d * 24 * float64(time.Hour)))
}

// projectsHome builds a fake home with one project of each kind and the
// look-alikes that must not be offered.
func projectsHome(t *testing.T) string {
	home := fakeHome(t)
	f := func(rel string, size int) { mkfile(t, filepath.Join(home, rel), size) }
	d := func(rel string) { mkdir(t, filepath.Join(home, rel)) }

	// node
	f("Sites/web/package.json", 10)
	f("Sites/web/package-lock.json", 10)
	f("Sites/web/node_modules/a/index.js", 5000)
	f("Sites/web/node_modules/pkg/package.json", 10)
	f("Sites/web/node_modules/pkg/node_modules/z/index.js", 10)
	f("Sites/loose/node_modules/readme.txt", 10) // no package.json beside it
	f("Sites/loose/node_modules/deep/package.json", 10)
	f("Sites/loose/node_modules/deep/node_modules/q/index.js", 10)
	// rust
	f("Sites/rs/Cargo.toml", 10)
	f("Sites/rs/target/debug/app", 4000)
	f("Sites/rs2/target/debug/app", 4000) // no Cargo.toml
	// python
	f("Sites/py/.venv/pyvenv.cfg", 10)
	f("Sites/py/.venv/lib/x.py", 3000)
	f("Sites/py2/venv/bin/python", 10) // no pyvenv.cfg
	f("Sites/py3/venv/pyvenv.cfg", 10)
	// swift
	f("Sites/sw/Package.swift", 10)
	f("Sites/sw/.build/debug/x", 3000)
	f("Sites/sw2/.build/debug/x", 3000) // no Package.swift
	// gradle
	f("Sites/gr/build.gradle.kts", 10)
	f("Sites/gr/build/classes/x", 3000)
	f("Sites/gr/.gradle/cache", 3000)
	f("Sites/gr2/build/x", 3000) // no gradle file: an ordinary folder called build
	// web build caches
	f("Sites/nx/package.json", 10)
	f("Sites/nx/.next/cache/x", 3000)
	f("Sites/nx/.turbo/x", 3000)
	// xcode
	d("Sites/ios/App.xcodeproj")
	f("Sites/ios/DerivedData/Build/x", 3000)
	f("Sites/ios2/DerivedData/Build/x", 3000)
	// not to be offered
	f("Library/proj/package.json", 10)
	f("Library/proj/node_modules/x", 3000)
	f(".hidden/proj/package.json", 10)
	f(".hidden/proj/node_modules/x", 3000)
	f("Sites/.cache/package.json", 10)
	f("Sites/.cache/node_modules/x", 3000)
	f("Documents/p/package.json", 10)
	f("Documents/p/node_modules/x", 3000)
	f("go/pkg/mod/lib@v1/package.json", 10) // inside another rule's folder
	f("go/pkg/mod/lib@v1/node_modules/x", 3000)
	// a link to a project is not followed
	symlink(t, filepath.Join(home, "Sites", "web"), filepath.Join(home, "Sites", "weblink"))
	symlink(t, filepath.Join(home, "Sites", "web", "node_modules"), filepath.Join(home, "Sites", "linkproj", "node_modules"))
	f("Sites/linkproj/package.json", 10)
	return home
}

func TestBuildFoldersAreFoundByTheirMarkers(t *testing.T) {
	home := projectsHome(t)
	var emitted []Item
	sc := rootsScanner(t, home)
	s, err := sc.Scan(context.Background(), []string{"developer"}, func(it Item) { emitted = append(emitted, it) })
	if err != nil {
		t.Fatal(err)
	}
	got := buildItems(home, s)
	want := []string{
		"Documents/p/node_modules",
		"Sites/gr/.gradle", "Sites/gr/build",
		"Sites/ios/DerivedData",
		"Sites/nx/.next", "Sites/nx/.turbo",
		"Sites/py/.venv", "Sites/py3/venv",
		"Sites/rs/target",
		"Sites/sw/.build",
		"Sites/web/node_modules",
	}
	if !reflect.DeepEqual(keys(got), want) {
		t.Fatalf("found\n%s\nwant\n%s", strings.Join(keys(got), "\n"), strings.Join(want, "\n"))
	}
	rules := map[string]string{
		"Sites/web/node_modules": "developer.build.node-modules",
		"Sites/rs/target":        "developer.build.cargo-target",
		"Sites/py/.venv":         "developer.build.python-venv",
		"Sites/sw/.build":        "developer.build.swift-build",
		"Sites/gr/build":         "developer.build.gradle",
		"Sites/gr/.gradle":       "developer.build.gradle",
		"Sites/nx/.next":         "developer.build.web-caches",
		"Sites/ios/DerivedData":  "developer.build.derived-data",
	}
	for rel, rule := range rules {
		it := got[rel]
		if it.RuleID != rule || it.Module != "developer" || it.Risk != catalogue.RiskSafe || it.Remove != catalogue.RemoveDelete {
			t.Errorf("%s: %+v", rel, it)
		}
		if it.SizeOnDisk <= 0 || it.NominalSize <= 0 || it.Identity.Ino == 0 || it.LastUsed.IsZero() {
			t.Errorf("%s: size, identity or last used missing: %+v", rel, it)
		}
	}
	web := got["Sites/web/node_modules"]
	if web.Title != "web build folder" || web.Label != "web" {
		t.Errorf("title %q, label %q", web.Title, web.Label)
	}
	if n := len(emitted); n != len(s.Items()) {
		t.Errorf("emitted %d, session holds %d", n, len(s.Items()))
	}
	// The nested node_modules of a package is part of its parent's item.
	for rel := range got {
		if strings.Contains(rel, "web/node_modules/") {
			t.Errorf("%s: a build folder inside a build folder", rel)
		}
	}
	// A root-protected folder such as Documents is walked, and its items are
	// checked one by one.
	for _, n := range s.Notes() {
		if n.Reason == ReasonProtected {
			t.Errorf("unexpected protected note %+v", n)
		}
	}
}

func TestBuildFoldersFromASubfolderRoot(t *testing.T) {
	home := projectsHome(t)
	s := scanDeveloper(t, rootsScanner(t, filepath.Join(home, "Sites", "web"), filepath.Join(home, "Sites", "rs")))
	if got, want := keys(buildItems(home, s)), []string{"Sites/rs/target", "Sites/web/node_modules"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("found %v, want %v", got, want)
	}
	// A root inside another root gives each folder once.
	s = scanDeveloper(t, rootsScanner(t, home, filepath.Join(home, "Sites", "web"), filepath.Join(home, "Sites")))
	n := 0
	for _, it := range s.Items() {
		if it.Path == filepath.Join(home, "Sites", "web", "node_modules") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("web node_modules offered %d times", n)
	}
	if len(notesOf(s, "developer.build.node-modules", ReasonDuplicate)) != 0 {
		t.Error("an overlapping root gave duplicate notes")
	}
}

func TestBuildFolderSevenDayRule(t *testing.T) {
	home := fakeHome(t)
	f := func(rel string) { mkfile(t, filepath.Join(home, "Sites", rel), 2000) }
	for _, p := range []string{"old", "lock", "marker", "inside", "edge", "just", "venv"} {
		f(p + "/package.json")
		f(p + "/package-lock.json")
		f(p + "/node_modules/a/x.js")
	}
	f("py/.venv/pyvenv.cfg")
	f("py/.venv/lib/x.py")
	f("py/uv.lock")
	old := daysAgo(30)
	for _, p := range []string{"old", "lock", "marker", "inside", "edge", "just", "venv", "py"} {
		ageTree(t, filepath.Join(home, "Sites", p), old)
	}
	recent := daysAgo(2)
	touchAt(t, filepath.Join(home, "Sites", "lock", "package-lock.json"), recent)
	touchAt(t, filepath.Join(home, "Sites", "marker", "package.json"), recent)
	// A file deep inside the folder was written lately.
	touchAt(t, filepath.Join(home, "Sites", "inside", "node_modules", "a", "x.js"), recent)
	// Exactly 7 days is not "more than 7 days".
	for _, rel := range []string{"package.json", "package-lock.json", "node_modules"} {
		touchAt(t, filepath.Join(home, "Sites", "edge", rel), daysAgo(7))
	}
	for _, rel := range []string{"package.json", "package-lock.json", "node_modules"} {
		touchAt(t, filepath.Join(home, "Sites", "just", rel), daysAgo(7).Add(-time.Hour))
	}
	touchAt(t, filepath.Join(home, "Sites", "venv"), old)
	// The lockfile of a Python project sits beside the environment.
	touchAt(t, filepath.Join(home, "Sites", "py", "uv.lock"), recent)

	s := scanDeveloper(t, rootsScanner(t, filepath.Join(home, "Sites")))
	got := buildItems(home, s)
	type want struct {
		pre  bool
		used time.Time
	}
	for rel, w := range map[string]want{
		"Sites/old/node_modules":    {true, old},
		"Sites/lock/node_modules":   {false, recent},
		"Sites/marker/node_modules": {false, recent},
		"Sites/inside/node_modules": {false, recent},
		"Sites/edge/node_modules":   {false, daysAgo(7)},
		"Sites/just/node_modules":   {true, daysAgo(7).Add(-time.Hour)},
		"Sites/venv/node_modules":   {true, old},
		"Sites/py/.venv":            {false, recent},
	} {
		it, ok := got[rel]
		if !ok {
			t.Errorf("%s: not listed", rel)
			continue
		}
		if it.Preselected != w.pre {
			t.Errorf("%s: preselected = %v, want %v (last used %v)", rel, it.Preselected, w.pre, it.LastUsed)
		}
		if !it.LastUsed.Equal(w.used) {
			t.Errorf("%s: last used %v, want %v", rel, it.LastUsed, w.used)
		}
	}
}

func TestBuildFolderPartialIsNeverPreselected(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Sites", "p", "package.json"), 10)
	mkfile(t, filepath.Join(home, "Sites", "p", "node_modules", "a", "x.js"), 10)
	ageTree(t, filepath.Join(home, "Sites", "p"), daysAgo(30))
	// A folder that cannot be read makes the measure partial.
	locked := filepath.Join(home, "Sites", "p", "node_modules", "a")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	s := scanDeveloper(t, rootsScanner(t, filepath.Join(home, "Sites")))
	it := buildItems(home, s)["Sites/p/node_modules"]
	if it.Path == "" || !it.Partial || it.Preselected {
		t.Errorf("partial item: %+v", it)
	}
}

func TestBuildFolderDepthLimit(t *testing.T) {
	home := fakeHome(t)
	deep := func(top string, levels int) string {
		p := filepath.Join(home, "Sites", top)
		for i := 1; i < levels; i++ {
			p = filepath.Join(p, "d"+string(rune('0'+i)))
		}
		return p
	}
	// The search folder is level 0. A build folder 8 levels down is found: the
	// top folder and 6 more make 7 levels, then node_modules is the 8th.
	ok := deep("ok", 7)
	mkfile(t, filepath.Join(ok, "package.json"), 10)
	mkfile(t, filepath.Join(ok, "node_modules", "x"), 10)
	tooDeep := deep("deep", 8)
	mkfile(t, filepath.Join(tooDeep, "package.json"), 10)
	mkfile(t, filepath.Join(tooDeep, "node_modules", "x"), 10)

	root := filepath.Join(home, "Sites")
	s := scanDeveloper(t, rootsScanner(t, root))
	got := keys(buildItems(home, s))
	if len(got) != 1 || !strings.HasPrefix(got[0], "Sites/ok/") {
		t.Fatalf("found %v", got)
	}
	notes := notesOf(s, "developer.build.cargo-target", ReasonDepthLimit)
	if len(notes) != 1 || notes[0].Path != root {
		t.Errorf("depth-limit notes: %+v", notes)
	}
	// A tree that fits gives no such note.
	s = scanDeveloper(t, rootsScanner(t, filepath.Join(home, "Sites", "ok")))
	for _, n := range s.Notes() {
		if n.Reason == ReasonDepthLimit {
			t.Errorf("unexpected note %+v", n)
		}
	}
}

func TestBuildFolderWalkCap(t *testing.T) {
	home := fakeHome(t)
	for i := 0; i < 12; i++ {
		mkdir(t, filepath.Join(home, "Sites", "d"+string(rune('a'+i))))
	}
	prev := maxRootFolders
	maxRootFolders = 5
	t.Cleanup(func() { maxRootFolders = prev })
	root := filepath.Join(home, "Sites")
	s := scanDeveloper(t, rootsScanner(t, root))
	notes := notesOf(s, "developer.build.cargo-target", ReasonWalkCap)
	if len(notes) != 1 || notes[0].Path != root {
		t.Fatalf("walk-cap notes: %+v", notes)
	}
	maxRootFolders = 100
	s = scanDeveloper(t, rootsScanner(t, root))
	if n := notesOf(s, "developer.build.cargo-target", ReasonWalkCap); len(n) != 0 {
		t.Errorf("a walk under the cap gave %+v", n)
	}
}

func TestNoRootsGivesOneNoteForTheGroup(t *testing.T) {
	fakeHome(t)
	for name, sc := range map[string]*Scanner{
		"empty list": rootsScanner(t),
		"no source":  {Catalogue: builtin(t), List: noLists},
	} {
		t.Run(name, func(t *testing.T) {
			s := scanDeveloper(t, sc)
			var got []RuleNote
			for _, n := range s.Notes() {
				if n.Reason == ReasonNoRoots {
					got = append(got, n)
				}
			}
			if len(got) != 1 || got[0].RuleID != "project-build-folders" || got[0].Path != "" || got[0].Detail == "" {
				t.Fatalf("no-roots notes: %+v", got)
			}
			if n := len(buildItems("", s)); n != 0 {
				t.Errorf("%d build items without a search folder", n)
			}
		})
	}
}

func TestRootsAreAskedOnlyForScannedModules(t *testing.T) {
	fakeHome(t)
	calls := 0
	sc := &Scanner{Catalogue: builtin(t), List: noLists, Roots: func(string) ([]string, error) { calls++; return nil, nil }}
	s := scanModules(t, sc, "cleanup")
	if calls != 0 {
		t.Errorf("roots asked %d times for a cleanup scan", calls)
	}
	for _, n := range s.Notes() {
		if n.Reason == ReasonNoRoots {
			t.Errorf("cleanup scan gave %+v", n)
		}
	}
}

func TestRootsThatCannotBeUsed(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Sites", "p", "package.json"), 10)
	mkfile(t, filepath.Join(home, "Sites", "p", "node_modules", "x"), 10)
	mkfile(t, filepath.Join(home, "Library", "x", "package.json"), 10)
	mkfile(t, filepath.Join(home, "Library", "x", "node_modules", "y"), 10)
	mkfile(t, filepath.Join(home, ".ssh", "package.json"), 10)
	mkfile(t, filepath.Join(home, ".ssh", "node_modules", "y"), 10)
	mkfile(t, filepath.Join(home, "file"), 10)
	symlink(t, filepath.Join(home, "Sites"), filepath.Join(home, "sitelink"))
	outside := t.TempDir()
	mkfile(t, filepath.Join(outside, "package.json"), 10)
	mkfile(t, filepath.Join(outside, "node_modules", "y"), 10)

	roots := []string{
		filepath.Join(home, "missing"),
		filepath.Join(home, "sitelink"),
		filepath.Join(home, "sitelink", "p"),
		filepath.Join(home, "file"),
		filepath.Join(home, "Library", "x"),
		filepath.Join(home, ".ssh"),
		outside,
		filepath.Join(home, "Sites"), // the one that works
	}
	s := scanDeveloper(t, rootsScanner(t, roots...))
	if got, want := keys(buildItems(home, s)), []string{"Sites/p/node_modules"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("found %v, want %v", got, want)
	}
	reasons := map[string]string{}
	for _, n := range s.Notes() {
		if strings.HasPrefix(n.RuleID, "developer.build.") {
			r, _ := filepath.Rel(home, n.Path)
			if strings.HasPrefix(r, "..") {
				r = "outside"
			}
			reasons[r] = n.Reason
		}
	}
	want := map[string]string{
		"missing":    ReasonNotFound,
		"sitelink":   ReasonLink,
		"sitelink/p": ReasonLink,
		"file":       ReasonNotFound,
		"Library/x":  ReasonProtected,
		".ssh":       ReasonProtected,
		"outside":    ReasonProtected,
	}
	for k, v := range want {
		if reasons[k] != v {
			t.Errorf("note for %s = %q, want %q (all: %v)", k, reasons[k], v, reasons)
		}
	}
}

func TestRootsErrorGivesANoteAndNoItems(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Sites", "p", "package.json"), 10)
	mkfile(t, filepath.Join(home, "Sites", "p", "node_modules", "x"), 10)
	sc := rootsScanner(t)
	sc.Roots = func(string) ([]string, error) { return nil, os.ErrPermission }
	s := scanDeveloper(t, sc)
	if n := len(buildItems(home, s)); n != 0 {
		t.Errorf("%d items from unreadable roots", n)
	}
	found := false
	for _, n := range s.Notes() {
		if n.Reason == ReasonUnreadable && strings.HasPrefix(n.RuleID, "developer.build.") {
			found = true
		}
	}
	if !found {
		t.Errorf("notes: %+v", s.Notes())
	}
}

func TestBuildFolderClaimedByAnotherRuleIsSkipped(t *testing.T) {
	home := fakeHome(t)
	// Derived data lives under a rule of its own.
	mkfile(t, filepath.Join(home, "Library", "Developer", "Xcode", "DerivedData", "App-x", "App.xcodeproj", "p"), 10)
	mkfile(t, filepath.Join(home, "go", "pkg", "mod", "lib", "package.json"), 10)
	mkfile(t, filepath.Join(home, "go", "pkg", "mod", "lib", "node_modules", "x"), 10)
	mkfile(t, filepath.Join(home, "Sites", "ok", "package.json"), 10)
	mkfile(t, filepath.Join(home, "Sites", "ok", "node_modules", "x"), 10)
	s := scanDeveloper(t, rootsScanner(t, home))
	if got, want := keys(buildItems(home, s)), []string{"Sites/ok/node_modules"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("found %v, want %v", got, want)
	}
	// The go module cache is still the other rule's item.
	if it := itemsOf(s, "developer.packages.go-modules"); len(it) != 1 {
		t.Errorf("go module cache items: %v", it)
	}
}

func TestBuildFolderScanIsCancellable(t *testing.T) {
	home := projectsHome(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sess, err := rootsScanner(t, home).Scan(ctx, []string{"developer"}, nil)
	if err == nil || sess == nil || sess.State() != Cancelled {
		t.Fatalf("state %v, err %v", sess, err)
	}
}

func found(t *testing.T, home string, roots ...string) map[string]Item {
	t.Helper()
	if len(roots) == 0 {
		roots = []string{home}
	}
	return buildItems(home, scanDeveloper(t, rootsScanner(t, roots...)))
}

func TestNothingIsOfferedInsideAppsOrPackageFolders(t *testing.T) {
	home := fakeHome(t)
	f := func(rel string) { mkfile(t, filepath.Join(home, rel), 10) }
	// An app that ships its own JavaScript, in both places apps live.
	f("Applications/Ed.app/Contents/Resources/app/package.json")
	f("Applications/Ed.app/Contents/Resources/app/node_modules/x")
	f("Sites/Tool.app/Contents/Resources/app/package.json")
	f("Sites/Tool.app/Contents/Resources/app/node_modules/x")
	for _, suffix := range []string{"framework", "bundle", "plugin", "appex", "xpc", "kext", "prefPane", "APP"} {
		f("Sites/z." + suffix + "/package.json")
		f("Sites/z." + suffix + "/node_modules/x")
	}
	// A global npm layout: packages inside node_modules have their own.
	f("Sites/prefix/lib/node_modules/npm/package.json")
	f("Sites/prefix/lib/node_modules/npm/node_modules/x")
	f("Sites/prefix/lib/node_modules/npm/node_modules/y/package.json")
	f("Sites/prefix/lib/node_modules/npm/node_modules/y/node_modules/z")
	// A loose node_modules with a project inside it is not walked either.
	f("Sites/loose/node_modules/deep/package.json")
	f("Sites/loose/node_modules/deep/node_modules/q")
	// The one real project.
	f("Sites/ok/package.json")
	f("Sites/ok/node_modules/x")
	got := found(t, home)
	if want := []string{"Sites/ok/node_modules"}; !reflect.DeepEqual(keys(got), want) {
		t.Fatalf("found %v, want %v", keys(got), want)
	}
	// Searching from inside an app or Applications finds nothing either.
	for _, root := range []string{
		filepath.Join(home, "Applications"),
		filepath.Join(home, "Sites", "Tool.app"),
		filepath.Join(home, "Sites", "prefix", "lib", "node_modules"),
	} {
		s := scanDeveloper(t, rootsScanner(t, root))
		if n := len(buildItems(home, s)); n != 0 {
			t.Errorf("root %s gave %d items", root, n)
		}
		if len(notesOf(s, "developer.build.cargo-target", ReasonProtected)) != 1 {
			t.Errorf("root %s: notes %+v", root, s.Notes())
		}
	}
}

func TestStoredRootsAreCheckedAgain(t *testing.T) {
	home := fakeHome(t)
	for _, rel := range []string{"Library/proj", ".nvm/v/lib", "Sites/ok"} {
		mkfile(t, filepath.Join(home, rel, "package.json"), 10)
		mkfile(t, filepath.Join(home, rel, "node_modules", "x"), 10)
	}
	mkdir(t, filepath.Join(home, "Sites", "sub"))
	roots := []string{
		home + "/Sites/../Library/proj",
		home + "/Sites/sub/../ok",
		filepath.Join(home, ".nvm"),
		filepath.Join(home, ".nvm", "v", "lib"),
		"relative/Sites",
	}
	s := scanDeveloper(t, rootsScanner(t, roots...))
	if n := len(buildItems(home, s)); n != 0 {
		t.Fatalf("%v offered from roots that must be refused", keys(buildItems(home, s)))
	}
	if n := len(notesOf(s, "developer.build.cargo-target", ReasonProtected)); n != len(roots) {
		t.Errorf("%d protected notes for %d roots: %+v", n, len(roots), s.Notes())
	}
}

func TestMarkersMustBeTheRightKindOfThing(t *testing.T) {
	home := fakeHome(t)
	site := func(rel string) string { return filepath.Join(home, "Sites", rel) }
	// package.json is a folder, then a link to a file.
	mkdir(t, site("dirmarker/package.json"))
	mkfile(t, site("dirmarker/node_modules/x"), 10)
	mkfile(t, site("linkmarker/real.json"), 10)
	symlink(t, site("linkmarker/real.json"), site("linkmarker/package.json"))
	mkfile(t, site("linkmarker/node_modules/x"), 10)
	// A virtual environment whose pyvenv.cfg is a link.
	mkfile(t, site("pyl/real.cfg"), 10)
	symlink(t, site("pyl/real.cfg"), site("pyl/.venv/pyvenv.cfg"))
	mkdir(t, site("pyd/.venv/pyvenv.cfg"))
	// An Xcode project that is a plain file, and one that is a link to a folder.
	mkfile(t, site("xf/App.xcodeproj"), 10)
	mkfile(t, site("xf/DerivedData/x"), 10)
	mkdir(t, site("xl/real.dir"))
	symlink(t, site("xl/real.dir"), site("xl/App.xcodeproj"))
	mkfile(t, site("xl/DerivedData/x"), 10)
	// The real thing for each.
	mkfile(t, site("ok/package.json"), 10)
	mkfile(t, site("ok/node_modules/x"), 10)
	mkfile(t, site("pyok/.venv/pyvenv.cfg"), 10)
	mkdir(t, site("xok/App.xcworkspace"))
	mkfile(t, site("xok/DerivedData/x"), 10)
	got := keys(found(t, home, filepath.Join(home, "Sites")))
	want := []string{"Sites/ok/node_modules", "Sites/pyok/.venv", "Sites/xok/DerivedData"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("found %v, want %v", got, want)
	}
}

func TestAProjectCalledBuildOrTargetIsNotOutput(t *testing.T) {
	home := fakeHome(t)
	site := func(rel string) string { return filepath.Join(home, "Sites", rel) }
	// Cargo.toml beside target, and inside it too: target is a project.
	mkfile(t, site("a/Cargo.toml"), 10)
	mkfile(t, site("a/target/Cargo.toml"), 10)
	mkfile(t, site("a/target/src/main.rs"), 10)
	// A repository inside build.
	mkfile(t, site("b/build.gradle"), 10)
	mkfile(t, site("b/build/.git/HEAD"), 10)
	mkfile(t, site("b/build/x"), 10)
	// Ordinary output.
	mkfile(t, site("c/Cargo.toml"), 10)
	mkfile(t, site("c/target/debug/x"), 10)
	got := keys(found(t, home, filepath.Join(home, "Sites")))
	if want := []string{"Sites/c/target"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("found %v, want %v", got, want)
	}
}

func TestFolderNamesMatchExactly(t *testing.T) {
	home := fakeHome(t)
	site := func(rel string) string { return filepath.Join(home, "Sites", rel) }
	mkfile(t, site("a/package.json"), 10)
	mkfile(t, site("a/Node_Modules/x"), 10)
	mkfile(t, site("b/Cargo.toml"), 10)
	mkfile(t, site("b/Target/x"), 10)
	// Markers may differ in case.
	mkfile(t, site("c/PACKAGE.JSON"), 10)
	mkfile(t, site("c/node_modules/x"), 10)
	got := keys(found(t, home, filepath.Join(home, "Sites")))
	if want := []string{"Sites/c/node_modules"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("found %v, want %v", got, want)
	}
}

func TestAHiddenFolderThatIsNotABuildFolderIsNotEntered(t *testing.T) {
	home := fakeHome(t)
	site := func(rel string) string { return filepath.Join(home, "Sites", rel) }
	// ~/.gradle-like: named like a build folder, has no marker beside it.
	mkfile(t, site(".gradle/wrapper/dists/x/package.json"), 10)
	mkfile(t, site(".gradle/wrapper/dists/x/node_modules/y"), 10)
	mkfile(t, site("p/.venv/lib/site/package.json"), 10)
	mkfile(t, site("p/.venv/lib/site/node_modules/y"), 10)
	mkfile(t, site("ok/package.json"), 10)
	mkfile(t, site("ok/node_modules/x"), 10)
	got := keys(found(t, home, filepath.Join(home, "Sites")))
	if want := []string{"Sites/ok/node_modules"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("found %v, want %v", got, want)
	}
}

func TestEveryLockfileCountsAsUse(t *testing.T) {
	home := fakeHome(t)
	old, recent := daysAgo(30), daysAgo(1)
	locks := []string{"package-lock.json", "yarn.lock", "pnpm-lock.yaml", "Cargo.lock", "Package.resolved", "uv.lock",
		"poetry.lock", "bun.lock", "bun.lockb", "Pipfile.lock", "Podfile.lock", "gradle.lockfile"}
	for i, lf := range locks {
		dir := filepath.Join(home, "Sites", "p"+string(rune('a'+i)))
		mkfile(t, filepath.Join(dir, "package.json"), 10)
		mkfile(t, filepath.Join(dir, "node_modules", "x"), 10)
		mkfile(t, filepath.Join(dir, lf), 10)
		ageTree(t, dir, old)
		touchAt(t, filepath.Join(dir, lf), recent)
	}
	got := found(t, home, filepath.Join(home, "Sites"))
	if len(got) != len(locks) {
		t.Fatalf("found %v", keys(got))
	}
	for i, lf := range locks {
		it := got["Sites/p"+string(rune('a'+i))+"/node_modules"]
		if it.Preselected || !it.LastUsed.Equal(recent) {
			t.Errorf("%s: preselected %v, last used %v", lf, it.Preselected, it.LastUsed)
		}
	}
}

func TestAFolderThatIsABundleWithoutItsSuffixIsNotSearched(t *testing.T) {
	home := fakeHome(t)
	f := func(rel string) { mkfile(t, filepath.Join(home, rel), 10) }
	// An app copied without its .app suffix.
	f("Downloads/tool/Contents/Info.plist")
	f("Downloads/tool/Contents/Resources/app/package.json")
	f("Downloads/tool/Contents/Resources/app/node_modules/x")
	// Contents without a plist, and a plist that is a link, are not bundles.
	f("Sites/notbundle/Contents/readme")
	f("Sites/notbundle/package.json")
	f("Sites/notbundle/node_modules/x")
	f("Sites/linked/Contents/real.plist")
	symlink(t, filepath.Join(home, "Sites", "linked", "Contents", "real.plist"), filepath.Join(home, "Sites", "linked", "Contents", "Info.plist"))
	f("Sites/linked/package.json")
	f("Sites/linked/node_modules/x")
	got := keys(found(t, home))
	want := []string{"Sites/linked/node_modules", "Sites/notbundle/node_modules"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("found %v, want %v", got, want)
	}
	// A search folder that is such a bundle gives a note and nothing else.
	root := filepath.Join(home, "Downloads", "tool")
	s := scanDeveloper(t, rootsScanner(t, root))
	if n := len(buildItems(home, s)); n != 0 {
		t.Errorf("%d items from a bundle root", n)
	}
	if len(notesOf(s, "developer.build.cargo-target", ReasonProtected)) != 1 {
		t.Errorf("notes %+v", s.Notes())
	}
}
