//go:build preentest

package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/catalogue/cattest"
	"gitlab.com/koushamad/preen/core/paths"
)

// fakeHome points the engine at an empty temporary home and stubs the
// Spotlight lookup, so no test reads the real home or depends on indexing.
func fakeHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Cleanup(paths.SetRootForTest(home))
	prev := lastUsedLookup
	lastUsedLookup = func(string) (time.Time, bool) { return time.Time{}, false }
	t.Cleanup(func() { lastUsedLookup = prev })
	return home
}

type spec struct {
	id, group, risk, remove, kind string
	minAge                        int
	owners, requires              []string
	paths                         []string
}

func (s spec) yaml() string {
	if s.group == "" {
		s.group = "g"
	}
	if s.risk == "" {
		s.risk = "safe"
	}
	if s.remove == "" {
		s.remove = "delete"
	}
	q := func(xs []string) string {
		var out []string
		for _, x := range xs {
			out = append(out, fmt.Sprintf("%q", x))
		}
		return "[" + strings.Join(out, ", ") + "]"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "- id: %s\n  module: cleanup\n  group: %s\n  title: Title of %s\n  paths: %s\n  risk: %s\n  remove: %s\n",
		s.id, s.group, s.id, q(s.paths), s.risk, s.remove)
	if s.kind != "" {
		fmt.Fprintf(&b, "  kind: %s\n", s.kind)
	}
	if s.minAge > 0 {
		fmt.Fprintf(&b, "  min_age_days: %d\n", s.minAge)
	}
	if len(s.owners) > 0 {
		fmt.Fprintf(&b, "  owners: %s\n", q(s.owners))
	}
	if len(s.requires) > 0 {
		fmt.Fprintf(&b, "  requires: %s\n", q(s.requires))
	}
	return b.String()
}

// load builds a catalogue from specs with the real protected-path options.
func load(t *testing.T, specs ...spec) *catalogue.Catalogue {
	t.Helper()
	return loadWith(t, catalogue.DefaultOptions(), specs...)
}

func loadWith(t *testing.T, opts catalogue.Options, specs ...spec) *catalogue.Catalogue {
	t.Helper()
	var b strings.Builder
	for _, s := range specs {
		b.WriteString(s.yaml())
	}
	c, err := catalogue.Load(cattest.FS(b.String()), opts)
	if err != nil {
		t.Fatalf("load catalogue: %v\n%s", err, b.String())
	}
	return c
}

// allowAll loads without the protected-path check, so a test can place a
// rule where the scan itself must refuse.
func allowAll() catalogue.Options {
	return catalogue.Options{
		Expand:      paths.Expand,
		CheckItem:   func(string) error { return nil },
		CheckParent: func(string) error { return nil },
	}
}

func mkfile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func scan(t *testing.T, c *catalogue.Catalogue, now time.Time) *Session {
	t.Helper()
	sc := &Scanner{Catalogue: c}
	if !now.IsZero() {
		sc.Now = func() time.Time { return now }
	}
	s, err := sc.Scan(context.Background(), []string{"cleanup"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.State() != Finished {
		t.Fatalf("state = %v", s.State())
	}
	return s
}

// rels returns the item paths relative to home, sorted.
func rels(home string, items []Item) []string {
	out := []string{}
	for _, it := range items {
		r, err := filepath.Rel(home, it.Path)
		if err != nil {
			panic(err)
		}
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

func byRel(t *testing.T, home string, s *Session, rel string) Item {
	t.Helper()
	for _, it := range s.Items() {
		if r, _ := filepath.Rel(home, it.Path); r == rel {
			return it
		}
	}
	t.Fatalf("no item %q in %v", rel, rels(home, s.Items()))
	return Item{}
}

func hasNote(s *Session, rule, reason string) bool {
	for _, n := range s.Notes() {
		if n.RuleID == rule && n.Reason == reason {
			return true
		}
	}
	return false
}

func cachesRule(extra ...spec) []spec {
	return append([]spec{{id: "caches", paths: []string{"~/Library/Caches/*"}}}, extra...)
}

func TestSparseFileAndHardLinkSizes(t *testing.T) {
	home := fakeHome(t)
	sp := filepath.Join(home, "Library/Caches/sparse/disk.img")
	mkfile(t, sp, 0)
	if err := os.Truncate(sp, 1<<30); err != nil {
		t.Fatal(err)
	}
	mkfile(t, filepath.Join(home, "Library/Caches/shared/a"), 40000)
	if err := os.Link(filepath.Join(home, "Library/Caches/shared/a"), filepath.Join(home, "elsewhere")); err != nil {
		t.Fatal(err)
	}
	mkfile(t, filepath.Join(home, "Library/Caches/inner/a"), 40000)
	if err := os.Link(filepath.Join(home, "Library/Caches/inner/a"), filepath.Join(home, "Library/Caches/inner/b")); err != nil {
		t.Fatal(err)
	}
	s := scan(t, load(t, cachesRule()...), time.Time{})

	sparse := byRel(t, home, s, "Library/Caches/sparse")
	if sparse.NominalSize != 1<<30 || sparse.SizeOnDisk >= 1<<20 {
		t.Errorf("sparse: on disk %d nominal %d", sparse.SizeOnDisk, sparse.NominalSize)
	}
	shared := byRel(t, home, s, "Library/Caches/shared")
	if shared.SizeOnDisk != 0 || shared.NominalSize != 40000 {
		t.Errorf("shared: on disk %d nominal %d, want 0 and 40000", shared.SizeOnDisk, shared.NominalSize)
	}
	inner := byRel(t, home, s, "Library/Caches/inner")
	if inner.SizeOnDisk == 0 || inner.NominalSize != 40000 {
		t.Errorf("inner: on disk %d nominal %d, want counted once", inner.SizeOnDisk, inner.NominalSize)
	}
}

func TestUnreadableSubfolderIsPartial(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Caches/app/ok/f"), 3000)
	mkfile(t, filepath.Join(home, "Library/Caches/app/locked/g"), 9000)
	locked := filepath.Join(home, "Library/Caches/app/locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	s := scan(t, load(t, cachesRule()...), time.Time{})
	it := byRel(t, home, s, "Library/Caches/app")
	if !it.Partial || it.NominalSize != 3000 {
		t.Errorf("partial %v nominal %d, want true and 3000", it.Partial, it.NominalSize)
	}
}

func TestRuleFolderThatIsALinkIsRefused(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "elsewhere/secret.txt"), 100)
	symlink(t, filepath.Join(home, "elsewhere"), filepath.Join(home, "Library/Caches"))
	s := scan(t, load(t, cachesRule()...), time.Time{})
	if n := len(s.Items()); n != 0 {
		t.Errorf("%d items offered: %v", n, rels(home, s.Items()))
	}
	if !hasNote(s, "caches", ReasonLink) {
		t.Errorf("no link note: %v", s.Notes())
	}
	for _, it := range s.Items() {
		if strings.Contains(it.Path, "secret") {
			t.Errorf("target listed: %s", it.Path)
		}
	}
}

func TestLinkInMiddleComponentIsRefused(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "elsewhere/Cache/secret.txt"), 100)
	// The rule folder itself sits below a link.
	symlink(t, filepath.Join(home, "elsewhere"), filepath.Join(home, "Library/Caches"))
	s := scan(t, load(t, spec{id: "deep", paths: []string{"~/Library/Caches/Cache/*"}}), time.Time{})
	if len(s.Items()) != 0 || !hasNote(s, "deep", ReasonLink) {
		t.Errorf("items %v notes %v", rels(home, s.Items()), s.Notes())
	}

	// A wildcard component that matches a link is not followed either.
	home2 := fakeHome(t)
	mkfile(t, filepath.Join(home2, "elsewhere/Cache/secret.txt"), 100)
	mkfile(t, filepath.Join(home2, "Library/Containers/real/Cache/ok.txt"), 100)
	symlink(t, filepath.Join(home2, "elsewhere"), filepath.Join(home2, "Library/Containers/linked"))
	s = scan(t, load(t, spec{id: "wild", paths: []string{"~/Library/Containers/*/Cache"}}), time.Time{})
	if got := rels(home2, s.Items()); !reflect.DeepEqual(got, []string{"Library/Containers/real/Cache"}) {
		t.Errorf("items = %v", got)
	}
	if !hasNote(s, "wild", ReasonLink) {
		t.Errorf("no link note: %v", s.Notes())
	}
}

func TestLinkInsideAnItemIsOnlyALink(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "big/huge"), 800000)
	mkfile(t, filepath.Join(home, "Library/Caches/app/f"), 1000)
	symlink(t, filepath.Join(home, "big"), filepath.Join(home, "Library/Caches/app/dirlink"))
	s := scan(t, load(t, cachesRule()...), time.Time{})
	it := byRel(t, home, s, "Library/Caches/app")
	if it.NominalSize >= 100000 {
		t.Errorf("nominal %d: the link target was measured", it.NominalSize)
	}
}

func TestItemThatIsALink(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "target/huge"), 800000)
	mkdir(t, filepath.Join(home, "Library/Caches"))
	symlink(t, filepath.Join(home, "target"), filepath.Join(home, "Library/Caches/ln"))
	s := scan(t, load(t, cachesRule()...), time.Time{})
	it := byRel(t, home, s, "Library/Caches/ln")
	if !it.IsLink || it.NominalSize >= 4096 || it.SizeOnDisk >= 4096 {
		t.Errorf("IsLink %v on disk %d nominal %d", it.IsLink, it.SizeOnDisk, it.NominalSize)
	}
	if len(s.Items()) != 1 {
		t.Errorf("items = %v", rels(home, s.Items()))
	}
}

func TestExclusionSplit(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Caches/Google/Chrome/data"), 100)
	mkfile(t, filepath.Join(home, "Library/Caches/Google/Updater/data"), 100)
	mkfile(t, filepath.Join(home, "Library/Caches/Google/stray.txt"), 100)
	mkfile(t, filepath.Join(home, "Library/Caches/Plain/data"), 100)
	c := load(t, cachesRule(spec{id: "chrome", group: "browser-caches", owners: []string{"com.google.Chrome"},
		paths: []string{"~/Library/Caches/Google/Chrome"}})...)
	s := scan(t, c, time.Time{})

	var generic, chrome []Item
	for _, it := range s.Items() {
		if it.RuleID == "caches" {
			generic = append(generic, it)
		} else {
			chrome = append(chrome, it)
		}
	}
	want := []string{"Library/Caches/Google/Updater", "Library/Caches/Google/stray.txt", "Library/Caches/Plain"}
	if got := rels(home, generic); !reflect.DeepEqual(got, want) {
		t.Errorf("generic items = %v, want %v", got, want)
	}
	if got := rels(home, chrome); !reflect.DeepEqual(got, []string{"Library/Caches/Google/Chrome"}) {
		t.Errorf("chrome items = %v", got)
	}
	for _, it := range s.Items() {
		if strings.HasSuffix(it.Path, "/Google") {
			t.Errorf("the folder Google itself was offered")
		}
	}
}

func TestRefusedCandidatesAreNotOffered(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Mail/inbox"), 100)
	mkfile(t, filepath.Join(home, "Library/Keychains/k"), 100)
	mkfile(t, filepath.Join(home, "Library/Mine/x"), 100)
	mkfile(t, filepath.Join(home, "Library/Photos.photoslibrary/x"), 100)
	c := loadWith(t, allowAll(), spec{id: "lib", paths: []string{"~/Library/*"}})
	s := scan(t, c, time.Time{})
	if got := rels(home, s.Items()); !reflect.DeepEqual(got, []string{"Library/Mine"}) {
		t.Errorf("items = %v", got)
	}
}

func TestProtectedRuleFolderIsRefused(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, ".ssh/id_ed25519"), 100)
	c := loadWith(t, allowAll(), spec{id: "ssh", paths: []string{"~/.ssh/*"}})
	s := scan(t, c, time.Time{})
	if len(s.Items()) != 0 || !hasNote(s, "ssh", ReasonProtected) {
		t.Errorf("items %v notes %v", rels(home, s.Items()), s.Notes())
	}
}

func TestPhotoLibraryDeepInsideIsNotOffered(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Caches/app/a/b/c/X.photoslibrary/f"), 100)
	mkfile(t, filepath.Join(home, "Library/Caches/clean/f"), 100)
	s := scan(t, load(t, cachesRule()...), time.Time{})
	if got := rels(home, s.Items()); !reflect.DeepEqual(got, []string{"Library/Caches/clean"}) {
		t.Errorf("items = %v", got)
	}
	if !hasNote(s, "caches", ReasonProtected) {
		t.Errorf("no protected note: %v", s.Notes())
	}
}

func TestDetectors(t *testing.T) {
	home := fakeHome(t)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	age := func(path string, d time.Duration) {
		tm := now.Add(-d)
		if err := os.Chtimes(path, tm, tm); err != nil {
			t.Fatal(err)
		}
	}

	mkfile(t, filepath.Join(home, "Work/kf/a.txt"), 10)
	mkfile(t, filepath.Join(home, "Work/kf/dir/f"), 10)
	symlink(t, filepath.Join(home, "Work/kf/a.txt"), filepath.Join(home, "Work/kf/link"))
	mkfile(t, filepath.Join(home, "Work/kd/a.txt"), 10)
	mkfile(t, filepath.Join(home, "Work/kd/dir/f"), 10)

	mkfile(t, filepath.Join(home, "Work/req/has/marker/package.json"), 10)
	mkfile(t, filepath.Join(home, "Work/req/none/other"), 10)
	mkfile(t, filepath.Join(home, "Work/req/file"), 10)

	mkfile(t, filepath.Join(home, "Work/age/old"), 10)
	mkfile(t, filepath.Join(home, "Work/age/new"), 10)
	mkfile(t, filepath.Join(home, "Work/age/edge"), 10)
	age(filepath.Join(home, "Work/age/old"), 40*day)
	age(filepath.Join(home, "Work/age/new"), 10*day)
	age(filepath.Join(home, "Work/age/edge"), 30*day) // exactly the limit: not older

	c := load(t,
		spec{id: "kf", kind: "file", paths: []string{"~/Work/kf/*"}},
		spec{id: "kd", kind: "dir", paths: []string{"~/Work/kd/*"}},
		spec{id: "req", requires: []string{"marker/package.json"}, paths: []string{"~/Work/req/*"}},
		spec{id: "age", minAge: 30, paths: []string{"~/Work/age/*"}},
	)
	s := scan(t, c, now)
	want := []string{"Work/age/old", "Work/kd/dir", "Work/kf/a.txt", "Work/req/has"}
	if got := rels(home, s.Items()); !reflect.DeepEqual(got, want) {
		t.Errorf("items = %v, want %v", got, want)
	}
}

func TestOwners(t *testing.T) {
	home := fakeHome(t)
	for _, n := range []string{"com.example.App", "plain", "a.b", ".hidden.dir", "trailing.", "has space.x", "x..y"} {
		mkfile(t, filepath.Join(home, "Library/Caches", n, "f"), 10)
	}
	s := scan(t, load(t, cachesRule()...), time.Time{})
	got := map[string][]string{}
	for _, it := range s.Items() {
		got[filepath.Base(it.Path)] = it.Owners
	}
	for name, want := range map[string][]string{
		"com.example.App": {"com.example.App"}, "a.b": {"a.b"},
		"plain": {}, ".hidden.dir": {}, "trailing.": {}, "has space.x": {}, "x..y": {},
	} {
		if !reflect.DeepEqual(append([]string{}, got[name]...), want) {
			t.Errorf("owners of %q = %v, want %v", name, got[name], want)
		}
	}

	home = fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Caches/com.example.App/f"), 10)
	c := load(t, spec{id: "own", owners: []string{"com.vendor.Real"}, paths: []string{"~/Library/Caches/*"}})
	s = scan(t, c, time.Time{})
	if got := s.Items()[0].Owners; !reflect.DeepEqual(got, []string{"com.vendor.Real"}) {
		t.Errorf("declared owners = %v", got)
	}
}

func TestFieldsOfAnItem(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Caches/a/f"), 10)
	mkfile(t, filepath.Join(home, "Work/r/a/f"), 10)
	c := load(t,
		spec{id: "safe", group: "gs", paths: []string{"~/Library/Caches/*"}},
		spec{id: "rev", group: "gr", risk: "review", remove: "trash", paths: []string{"~/Work/r/*"}},
	)
	s := scan(t, c, time.Time{})
	a := byRel(t, home, s, "Library/Caches/a")
	if !a.Preselected || a.Risk != catalogue.RiskSafe || a.Remove != catalogue.RemoveDelete ||
		a.Group != "gs" || a.Module != "cleanup" || a.RuleID != "safe" || a.Title != "Title of safe" || a.Session != s.ID() {
		t.Errorf("safe item = %+v", a)
	}
	r := byRel(t, home, s, "Work/r/a")
	if r.Preselected || r.Risk != catalogue.RiskReview || r.Remove != catalogue.RemoveTrash {
		t.Errorf("review item = %+v", r)
	}
}

func TestLastUsed(t *testing.T) {
	home := fakeHome(t)
	older := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	newer := time.Date(2024, 2, 3, 4, 5, 6, 0, time.UTC)
	recorded := time.Date(2025, 7, 8, 9, 10, 11, 0, time.UTC)
	mkfile(t, filepath.Join(home, "Library/Caches/folder/old"), 1)
	mkfile(t, filepath.Join(home, "Library/Caches/folder/new"), 1)
	mkfile(t, filepath.Join(home, "Library/Caches/plainfile"), 1)
	mkfile(t, filepath.Join(home, "Library/Caches/known"), 1)
	os.Chtimes(filepath.Join(home, "Library/Caches/folder/old"), older, older)
	os.Chtimes(filepath.Join(home, "Library/Caches/folder/new"), newer, newer)
	os.Chtimes(filepath.Join(home, "Library/Caches/folder"), older, older)
	os.Chtimes(filepath.Join(home, "Library/Caches/plainfile"), older, older)
	lastUsedLookup = func(p string) (time.Time, bool) {
		if filepath.Base(p) == "known" {
			return recorded, true
		}
		return time.Time{}, false
	}
	s := scan(t, load(t, cachesRule()...), time.Time{})
	for name, want := range map[string]time.Time{"folder": newer, "plainfile": older, "known": recorded} {
		if got := byRel(t, home, s, "Library/Caches/"+name).LastUsed; !got.Equal(want) {
			t.Errorf("%s LastUsed = %v, want %v", name, got, want)
		}
	}
}

func TestSystemLastUsedLookupIsSafe(t *testing.T) {
	// The real Spotlight call must fail quietly for what it cannot find.
	if _, ok := systemLastUsed("/nonexistent/path/for/preen"); ok {
		t.Error("a missing file has a last-used date")
	}
	if _, ok := systemLastUsed(""); ok {
		t.Error("empty path has a last-used date")
	}
	if _, ok := systemLastUsed("bad\x00path"); ok {
		t.Error("NUL path has a last-used date")
	}
	systemLastUsed(t.TempDir())
}

func TestCancelFromEmitStopsTheScan(t *testing.T) {
	home := fakeHome(t)
	for i := 0; i < 300; i++ {
		mkfile(t, filepath.Join(home, "Library/Caches", fmt.Sprintf("app%03d", i), "f"), 10)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var emitted int
	sc := &Scanner{Catalogue: load(t, cachesRule()...)}
	s, err := sc.Scan(ctx, []string{"cleanup"}, func(Item) {
		emitted++
		if emitted == 3 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if s == nil || s.State() != Cancelled {
		t.Fatalf("session = %v", s)
	}
	if emitted != 3 || len(s.Items()) != 3 {
		t.Errorf("emitted %d, stored %d, want 3 each", emitted, len(s.Items()))
	}
	if s.EndedAt().IsZero() {
		t.Error("EndedAt not set")
	}
}

func TestAlreadyCancelled(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Caches/a/f"), 1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s, err := (&Scanner{Catalogue: load(t, cachesRule()...)}).Scan(ctx, []string{"cleanup"}, nil)
	if !errors.Is(err, context.Canceled) || s.State() != Cancelled || len(s.Items()) != 0 {
		t.Errorf("err %v state %v items %d", err, s.State(), len(s.Items()))
	}
}

func TestUnknownModuleIsAnError(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Caches/a/f"), 1)
	sc := &Scanner{Catalogue: load(t, cachesRule()...)}
	emitted := 0
	for _, mods := range [][]string{{"nope"}, {"cleanup", "nope"}, {}, nil} {
		s, err := sc.Scan(context.Background(), mods, func(Item) { emitted++ })
		if !errors.Is(err, ErrUnknownModule) || s != nil {
			t.Errorf("modules %v: session %v err %v", mods, s, err)
		}
	}
	if emitted != 0 {
		t.Errorf("%d items emitted before the error", emitted)
	}
}

func TestIDsAndRegistry(t *testing.T) {
	home := fakeHome(t)
	for i := 0; i < 20; i++ {
		mkfile(t, filepath.Join(home, "Library/Caches", fmt.Sprintf("a%d", i), "f"), 1)
	}
	c := load(t, cachesRule()...)
	s1, s2 := scan(t, c, time.Time{}), scan(t, c, time.Time{})
	hex := regexp.MustCompile(`^[0-9a-f]{32}$`)
	seen := map[string]bool{}
	for _, s := range []*Session{s1, s2} {
		if !hex.MatchString(s.ID()) || seen[s.ID()] {
			t.Errorf("session id %q", s.ID())
		}
		seen[s.ID()] = true
		for _, it := range s.Items() {
			if !hex.MatchString(it.ID) || seen[it.ID] {
				t.Errorf("item id %q", it.ID)
			}
			seen[it.ID] = true
			if it.Session != s.ID() {
				t.Errorf("item session %q, want %q", it.Session, s.ID())
			}
			if strings.Contains(it.ID, "a1") && strings.Contains(it.Path, it.ID) {
				t.Errorf("id carries the path")
			}
		}
	}
	if got, ok := s1.Item(s1.Items()[0].ID); !ok || got.ID != s1.Items()[0].ID {
		t.Error("Item lookup failed")
	}
	if _, ok := s1.Item(s2.Items()[0].ID); ok {
		t.Error("an item of another session was found")
	}
	if _, ok := s1.Item("nope"); ok {
		t.Error("unknown item id found")
	}
	if !reflect.DeepEqual(s1.Modules(), []string{"cleanup"}) {
		t.Errorf("Modules = %v", s1.Modules())
	}

	var reg Registry
	if _, ok := reg.Get(s1.ID()); ok {
		t.Error("empty registry returned a session")
	}
	reg.Add(s1)
	reg.Add(s2)
	if got, ok := reg.Get(s2.ID()); !ok || got != s2 {
		t.Error("Get after Add failed")
	}
	if _, ok := reg.Get("nope"); ok {
		t.Error("unknown session found")
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reg.Get(s1.ID())
			reg.Add(s1)
			s1.Items()
			s1.Notes()
			s1.State()
		}()
	}
	wg.Wait()
}

func TestSessionStates(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Caches/a/f"), 1)
	end := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	s := scan(t, load(t, cachesRule()...), end)
	if s.State() != Finished || !s.EndedAt().Equal(end) {
		t.Errorf("state %v ended %v", s.State(), s.EndedAt())
	}
	for st, want := range map[State]string{Running: "running", Finished: "finished", Cancelled: "cancelled", Failed: "failed"} {
		if st.String() != want {
			t.Errorf("State(%d) = %q", st, st.String())
		}
	}
}

func TestMissingRuleFolderIsSilent(t *testing.T) {
	fakeHome(t)
	s := scan(t, load(t, cachesRule()...), time.Time{})
	if len(s.Items()) != 0 || len(s.Notes()) != 0 {
		t.Errorf("items %v notes %v", s.Items(), s.Notes())
	}
}

func TestNestedPatternsOfOneEntryOfferOnlyTheOuter(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Work/n/a/b/f"), 10)
	s := scan(t, load(t, spec{id: "nested", paths: []string{"~/Work/n/a/b", "~/Work/n/a"}}), time.Time{})
	if got := rels(home, s.Items()); !reflect.DeepEqual(got, []string{"Work/n/a"}) {
		t.Errorf("items = %v", got)
	}
}

func TestScanChangesNothing(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Caches/com.foo.App/data"), 5000)
	mkfile(t, filepath.Join(home, "Library/Caches/Google/Chrome/data"), 5000)
	mkfile(t, filepath.Join(home, "Library/Caches/Google/Other/data"), 5000)
	mkfile(t, filepath.Join(home, "Library/Logs/app.log"), 300)
	mkfile(t, filepath.Join(home, "Library/Logs/DiagnosticReports/r.ips"), 300)
	mkfile(t, filepath.Join(home, "Downloads/old.dmg"), 300)
	old := time.Now().Add(-90 * 24 * time.Hour)
	os.Chtimes(filepath.Join(home, "Downloads/old.dmg"), old, old)
	mkfile(t, filepath.Join(home, ".Trash/x"), 10)
	mkfile(t, filepath.Join(home, "Library/Application Support/MobileSync/Backup/UDID/Info.plist"), 10)
	symlink(t, filepath.Join(home, "Downloads"), filepath.Join(home, "Library/Caches/ln"))

	before := snapshot(t, home)
	c, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	s := scan(t, c, time.Time{})
	if len(s.Items()) == 0 {
		t.Fatal("scan found nothing")
	}
	after := snapshot(t, home)
	if !reflect.DeepEqual(before, after) {
		t.Errorf("the scan changed the tree:\nbefore %v\nafter  %v", before, after)
	}
}

func snapshot(t *testing.T, home string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, fmt.Sprintf("%s %v %d %d", p, fi.Mode(), fi.Size(), fi.ModTime().UnixNano()))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestIdentityEqualsFreshLstat(t *testing.T) {
	home := fakeHome(t)
	mkfile(t, filepath.Join(home, "Library/Caches/dir/f"), 10)
	mkfile(t, filepath.Join(home, "Library/Caches/file"), 10)
	mkdir(t, filepath.Join(home, "Work"))
	symlink(t, filepath.Join(home, "Work"), filepath.Join(home, "Library/Caches/ln"))
	s := scan(t, load(t, cachesRule()...), time.Time{})
	if len(s.Items()) != 3 {
		t.Fatalf("items = %v", rels(home, s.Items()))
	}
	for _, it := range s.Items() {
		var st unix.Stat_t
		if err := unix.Lstat(it.Path, &st); err != nil {
			t.Fatal(err)
		}
		if it.Identity.Dev != uint64(uint32(st.Dev)) || it.Identity.Ino != st.Ino ||
			it.Identity.Type != uint32(st.Mode)&unix.S_IFMT ||
			!it.Identity.Birth.Equal(time.Unix(int64(st.Btim.Sec), int64(st.Btim.Nsec))) {
			t.Errorf("%s: identity %+v, lstat %+v", it.Path, it.Identity, st)
		}
	}
}

func TestDefaultCatalogueOnAFakeHome(t *testing.T) {
	home := fakeHome(t)
	old := time.Now().Add(-90 * 24 * time.Hour)
	mkfile(t, filepath.Join(home, "Library/Caches/com.foo.App/data"), 100)
	mkfile(t, filepath.Join(home, "Library/Caches/com.apple.Safari/data"), 100)
	mkfile(t, filepath.Join(home, "Library/Caches/Google/Chrome/data"), 100)
	mkfile(t, filepath.Join(home, "Library/Caches/Google/Other/data"), 100)
	mkfile(t, filepath.Join(home, "Library/Caches/Plain/data"), 100)
	mkfile(t, filepath.Join(home, "Library/Logs/app.log"), 100)
	mkfile(t, filepath.Join(home, "Library/Logs/DiagnosticReports/r.ips"), 100)
	mkfile(t, filepath.Join(home, "Library/Logs/CrashReporter/c.log"), 100)
	mkfile(t, filepath.Join(home, "Downloads/old.dmg"), 100)
	mkfile(t, filepath.Join(home, "Downloads/new.dmg"), 100)
	mkfile(t, filepath.Join(home, "Downloads/notes.txt"), 100)
	mkdir(t, filepath.Join(home, "Downloads/folder.dmg"))
	os.Chtimes(filepath.Join(home, "Downloads/old.dmg"), old, old)
	os.Chtimes(filepath.Join(home, "Downloads/notes.txt"), old, old)
	mkfile(t, filepath.Join(home, ".Trash/trashed"), 100)
	mkfile(t, filepath.Join(home, "Library/Application Support/MobileSync/Backup/UDID/Info.plist"), 100)
	mkfile(t, filepath.Join(home, "Library/Application Support/MobileSync/Backup/stray-file"), 100)

	c, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	s := scan(t, c, time.Time{})
	got := map[string][]string{}
	for _, it := range s.Items() {
		r, _ := filepath.Rel(home, it.Path)
		got[it.RuleID] = append(got[it.RuleID], r)
	}
	for _, v := range got {
		sort.Strings(v)
	}
	want := map[string][]string{
		"cleanup.user-caches": {
			"Library/Caches/Google/Other", "Library/Caches/Plain", "Library/Caches/com.foo.App",
		},
		"browser.chrome-cache":                {"Library/Caches/Google/Chrome"},
		"browser.safari-cache":                {"Library/Caches/com.apple.Safari"},
		"cleanup.user-logs":                   {"Library/Logs/app.log"},
		"cleanup.crash-reports.diagnostic":    {"Library/Logs/DiagnosticReports/r.ips"},
		"cleanup.crash-reports.crashreporter": {"Library/Logs/CrashReporter/c.log"},
		"cleanup.installers":                  {"Downloads/old.dmg"},
		"cleanup.trash":                       {".Trash/trashed"},
		"cleanup.ios-backups":                 {"Library/Application Support/MobileSync/Backup/UDID"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("items by rule:\n got %v\nwant %v", got, want)
	}
	for _, it := range s.Items() {
		// Only safe items and the Trash group are ticked.
		if it.Preselected != (it.Risk == catalogue.RiskSafe || it.Group == catalogue.GroupTrash) {
			t.Errorf("%s: preselected %v for risk %s", it.Path, it.Preselected, it.Risk)
		}
	}
}
