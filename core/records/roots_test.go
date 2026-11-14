//go:build preentest

package records

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/paths"
)

// fakeHome makes a temporary home and points paths at it.
func fakeHome(t *testing.T) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(home))
	return home
}

func mkdir(t *testing.T, p string) string {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRootsAddRemoveList(t *testing.T) {
	home := fakeHome(t)
	s, dir := open(t)
	if got, err := s.Roots("developer"); err != nil || len(got) != 0 || got == nil {
		t.Fatalf("empty store: %#v %v", got, err)
	}
	b := mkdir(t, filepath.Join(home, "Sites", "b"))
	a := mkdir(t, filepath.Join(home, "Sites", "a"))
	for _, p := range []string{b, a} {
		if ok, err := s.AddRoot("developer", p); !ok || err != nil {
			t.Fatalf("add %s: %v %v", p, ok, err)
		}
	}
	if ok, err := s.AddRoot("developer", a); ok || err != nil {
		t.Fatalf("second add: %v %v", ok, err)
	}
	if ok, err := s.AddRoot("cleanup", a); ok || !errors.Is(err, ErrRoot) {
		t.Fatalf("a module with nothing to search for: %v %v", ok, err)
	}
	got, _ := s.Roots("developer")
	if want := []string{a, b}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Roots = %v, want %v", got, want)
	}
	// The roots live in a file of their own, not in the ignore lists.
	if ig, _ := s.Ignored("developer"); len(ig) != 0 {
		t.Errorf("ignore list changed: %v", ig)
	}
	if _, err := os.Stat(filepath.Join(dir, "roots.json")); err != nil {
		t.Errorf("roots.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ignore.json")); err == nil {
		t.Error("ignore.json was written by a roots call")
	}
	if ok, err := s.RemoveRoot("developer", b); !ok || err != nil {
		t.Fatalf("remove: %v %v", ok, err)
	}
	if ok, err := s.RemoveRoot("developer", b); ok || err != nil {
		t.Fatalf("second remove: %v %v", ok, err)
	}
	if got, _ := s.Roots("developer"); !reflect.DeepEqual(got, []string{a}) {
		t.Fatalf("after remove: %v", got)
	}
	// A folder that is gone can still be taken off the list.
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.RemoveRoot("developer", a); !ok || err != nil {
		t.Fatalf("remove of a vanished folder: %v %v", ok, err)
	}
	if _, err := s.RemoveRoot("developer", "relative"); !errors.Is(err, ErrRoot) {
		t.Errorf("relative remove: %v", err)
	}
	if _, err := s.Roots(""); err == nil {
		t.Error("empty module accepted")
	}
}

func TestRootsHomeItselfIsAllowed(t *testing.T) {
	home := fakeHome(t)
	s, _ := open(t)
	if ok, err := s.AddRoot("developer", home); !ok || err != nil {
		t.Fatalf("home: %v %v", ok, err)
	}
}

func TestRootsRefusals(t *testing.T) {
	home := fakeHome(t)
	s, _ := open(t)
	good := mkdir(t, filepath.Join(home, "Sites", "ok"))
	file := filepath.Join(home, "Sites", "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "Sites", "link")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	outside := mkdir(t, filepath.Join(filepath.Dir(home), "outside"))
	prot := mkdir(t, filepath.Join(home, ".ssh"))
	docs := mkdir(t, filepath.Join(home, "Documents"))
	lib := mkdir(t, filepath.Join(home, "Library", "x"))
	apps := mkdir(t, filepath.Join(home, "Applications", "tools"))
	hid := mkdir(t, filepath.Join(home, ".nvm", "versions"))
	bundle := mkdir(t, filepath.Join(home, "Sites", "Ed.app", "Contents"))
	pkg := mkdir(t, filepath.Join(home, "Sites", "ok", "node_modules", "npm"))
	_ = docs
	inLink := filepath.Join(link, "sub")
	mkdir(t, filepath.Join(good, "sub"))
	cases := map[string]string{
		"relative":            "Sites/ok",
		"outside the home":    outside,
		"the parent":          filepath.Dir(home),
		"protected":           prot,
		"missing":             filepath.Join(home, "Sites", "nope"),
		"a file":              file,
		"a link":              link,
		"below a link":        inLink,
		"not clean (..)":      good + "/../ok",
		"not clean (slash)":   good + "/",
		"not clean (dot)":     good + "/./",
		"empty":               "",
		"library":             lib,
		"applications":        apps,
		"hidden tool home":    hid,
		"inside a bundle":     bundle,
		"inside node_modules": pkg,
		"home sibling":        home + "2",
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			ok, err := s.AddRoot("developer", p)
			if ok || !errors.Is(err, ErrRoot) {
				t.Fatalf("AddRoot(%q) = %v, %v; want ErrRoot", p, ok, err)
			}
		})
	}
	if got, _ := s.Roots("developer"); len(got) != 0 {
		t.Errorf("a refused folder was stored: %v", got)
	}
	// A folder that is itself root-protected may be searched, and so may one
	// inside it: each item is checked on its own.
	if ok, err := s.AddRoot("developer", docs); !ok || err != nil {
		t.Errorf("Documents: %v %v", ok, err)
	}
	if ok, err := s.AddRoot("developer", mkdir(t, filepath.Join(docs, "work"))); !ok || err != nil {
		t.Errorf("inside Documents: %v %v", ok, err)
	}
}

func TestRootsDamagedFileIsKept(t *testing.T) {
	home := fakeHome(t)
	s, dir := open(t)
	path := filepath.Join(dir, "roots.json")
	for _, bad := range []string{`{`, `{"version":2,"modules":{}}`, `{"version":1,"modules":{"developer":["rel"]}}`,
		`{"version":1,"modules":{"developer":[]},"extra":1}`} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Roots("developer"); !errors.Is(err, ErrDamaged) || !strings.Contains(err.Error(), "roots.json") {
			t.Errorf("%s: Roots = %v", bad, err)
		}
		if _, err := s.AddRoot("developer", mkdir(t, filepath.Join(home, "x"))); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: AddRoot = %v", bad, err)
		}
		if b, _ := os.ReadFile(path); string(b) != bad {
			t.Errorf("%s: the file was changed to %q", bad, b)
		}
	}
}

func TestRootsFileWithAPathThatIsNotCleanIsDamaged(t *testing.T) {
	home := fakeHome(t)
	s, dir := open(t)
	path := filepath.Join(dir, "roots.json")
	for _, p := range []string{home + "/Sites/../Library/x", home + "/Sites/", home + "//Sites", home + "/./Sites"} {
		data := `{"version":1,"modules":{"developer":[` + strconv.Quote(p) + `]}}`
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Roots("developer"); !errors.Is(err, ErrDamaged) || !strings.Contains(err.Error(), "not clean") {
			t.Errorf("%s: Roots = %v", p, err)
		}
	}
}
