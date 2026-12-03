package catalogue

import (
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

// allowAll is a stub that accepts every path and expands ~ to /home.
func allowAll() Options {
	return Options{
		Expand:      func(s string) (string, error) { return "/home" + strings.TrimPrefix(s, "~"), nil },
		CheckItem:   func(string) error { return nil },
		CheckParent: func(string) error { return nil },
		// The user database of the tests: system accounts and one person.
		LookupUser: func(name string) (int, bool) {
			uid, ok := map[string]int{"root": 0, "daemon": 1, "nobody": -2, "_mdnsresponder": 65, "kousha": 501}[name]
			return uid, ok
		},
	}
}

var groupLineRE = regexp.MustCompile(`(?m)^\s*(?:- )?group:\s*"?([a-z0-9.-]+)"?\s*$`)

// one builds a file system from files. Unless the files bring their own
// modules.yaml, it adds one that describes the module cleanup and every group
// the entry files use.
func one(files map[string]string) fs.FS {
	m := fstest.MapFS{}
	seen := map[string]bool{}
	var desc strings.Builder
	desc.WriteString("modules:\n  - id: cleanup\n    title: Cleanup\n    summary: Test module.\ngroups:\n")
	for k, v := range files {
		m[k] = &fstest.MapFile{Data: []byte(v)}
		if !strings.HasSuffix(k, ".yaml") {
			continue
		}
		for _, g := range groupLineRE.FindAllStringSubmatch(v, -1) {
			if !seen[g[1]] {
				seen[g[1]] = true
				fmt.Fprintf(&desc, "  - id: %s\n    title: Title of %s\n    module: cleanup\n", g[1], g[1])
			}
		}
	}
	if _, own := files[descFile]; !own {
		m[descFile] = &fstest.MapFile{Data: []byte(desc.String())}
	}
	return m
}

// entry renders a valid entry; extra lines replace nothing, so tests build
// bad entries by writing their own text.
func entry(id string, paths ...string) string {
	q := make([]string, len(paths))
	for i, p := range paths {
		q[i] = fmt.Sprintf("%q", p)
	}
	return fmt.Sprintf(`- id: %s
  module: cleanup
  group: g
  title: T
  paths: [%s]
  risk: safe
  remove: delete
`, id, strings.Join(q, ", "))
}

func loadText(t *testing.T, text string) (*Catalogue, error) {
	t.Helper()
	return Load(one(map[string]string{"a.yaml": text}), allowAll())
}

func mustLoad(t *testing.T, text string) *Catalogue {
	t.Helper()
	c, err := loadText(t, text)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestFieldRefusals(t *testing.T) {
	base := entry("x.y", "~/Library/Logs/*")
	repl := func(old, new string) string { return strings.Replace(base, old, new, 1) }
	tests := map[string]string{
		"id uppercase":    repl("x.y", "X.y"),
		"id space":        repl("x.y", "x y"),
		"id empty":        repl("id: x.y", "id: \"\""),
		"unknown module":  repl("module: cleanup", "module: nope"),
		"empty module":    repl("module: cleanup", "module: \"\""),
		"empty group":     repl("group: g", "group: \"\""),
		"empty title":     repl("title: T", "title: \"\""),
		"no paths":        repl(`paths: ["~/Library/Logs/*"]`, "paths: []"),
		"bad risk":        repl("risk: safe", "risk: risky"),
		"bad remove":      repl("remove: delete", "remove: shred"),
		"missing remove":  repl("  remove: delete\n", ""),
		"bad kind":        base + "  kind: socket\n",
		"negative age":    base + "  min_age_days: -1\n",
		"owner no dot":    base + "  owners: [\"Chrome\"]\n",
		"owner relative":  base + "  owners: [\"bin/chrome\"]\n",
		"owner unclean":   base + "  owners: [\"/a/../b\"]\n",
		"requires abs":    base + "  requires: [\"/x\"]\n",
		"requires dotdot": base + "  requires: [\"../x\"]\n",
		"requires empty":  base + "  requires: [\"a//b\"]\n",
		"duplicate id":    base + base,
	}
	for name, text := range tests {
		t.Run(name, func(t *testing.T) {
			c, err := loadText(t, text)
			if !errors.Is(err, ErrField) || c != nil {
				t.Fatalf("got %v, %v; want ErrField and no catalogue", c, err)
			}
		})
	}
}

func TestFieldRefusalNamesEntry(t *testing.T) {
	_, err := loadText(t, strings.Replace(entry("my.entry", "~/a/b"), "risk: safe", "risk: nope", 1))
	if err == nil || !strings.Contains(err.Error(), `"my.entry"`) {
		t.Fatalf("error %v does not name the entry", err)
	}
}

func TestDuplicateIDAcrossFiles(t *testing.T) {
	_, err := Load(one(map[string]string{
		"a.yaml": entry("same", "~/a/b"),
		"b.yaml": entry("same", "~/c/d"),
	}), allowAll())
	if !errors.Is(err, ErrField) || !strings.Contains(err.Error(), "same") {
		t.Fatalf("got %v", err)
	}
}

func TestPatternRefusalInEntry(t *testing.T) {
	_, err := loadText(t, entry("bad.pat", "~/Library/**"))
	if !errors.Is(err, ErrPattern) || !strings.Contains(err.Error(), "bad.pat") {
		t.Fatalf("got %v", err)
	}
}

func TestDecodeRefusals(t *testing.T) {
	tests := map[string]string{
		"unknown field": entry("x", "~/a/b") + "  colour: red\n",
		"not a list":    "id: x\n",
		"bad yaml":      "- id: [\n",
		"two documents": entry("x", "~/a/b") + "---\n" + entry("y", "~/c/d"),
		"wrong type":    "- id: x\n  paths: 5\n",
	}
	for name, text := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := loadText(t, text); !errors.Is(err, ErrDecode) {
				t.Fatalf("got %v, want ErrDecode", err)
			}
		})
	}
}

func TestRemovePolicy(t *testing.T) {
	mk := func(group, risk, remove string) string {
		return fmt.Sprintf("- id: p\n  module: cleanup\n  group: %s\n  title: T\n  paths: [\"~/a/b\"]\n  risk: %s\n  remove: %s\n", group, risk, remove)
	}
	refused := map[string]string{
		"review delete":       mk("g", "review", "delete"),
		"never-auto delete":   mk("g", "never-auto", "delete"),
		"never-auto in trash": mk("trash", "never-auto", "delete"),
		"safe in trash is ok": "",
	}
	delete(refused, "safe in trash is ok")
	for name, text := range refused {
		t.Run(name, func(t *testing.T) {
			if _, err := loadText(t, text); !errors.Is(err, ErrRemovePolicy) {
				t.Fatalf("got %v, want ErrRemovePolicy", err)
			}
		})
	}
	allowed := map[string]string{
		"safe delete":         mk("g", "safe", "delete"),
		"safe trash":          mk("g", "safe", "trash"),
		"review trash":        mk("g", "review", "trash"),
		"never-auto trash":    mk("g", "never-auto", "trash"),
		"review delete trash": mk("trash", "review", "delete"),
	}
	for name, text := range allowed {
		t.Run(name, func(t *testing.T) { mustLoad(t, text) })
	}
}

func TestBrowserCachesNeedOwners(t *testing.T) {
	text := strings.Replace(entry("b.c", "~/Library/Caches/Google/Chrome"), "group: g", "group: browser-caches", 1)
	_, err := loadText(t, text)
	if !errors.Is(err, ErrOwners) || !strings.Contains(err.Error(), "b.c") {
		t.Fatalf("got %v", err)
	}
	mustLoad(t, text+"  owners: [\"com.google.Chrome\"]\n")
}

func TestProtectedChecks(t *testing.T) {
	deny := errors.New("protected")
	var items, parents []string
	opts := Options{
		Expand: func(s string) (string, error) { return "/home" + strings.TrimPrefix(s, "~"), nil },
		CheckItem: func(p string) error {
			items = append(items, p)
			if strings.Contains(p, "secret") {
				return deny
			}
			return nil
		},
		CheckParent: func(p string) error {
			parents = append(parents, p)
			if strings.Contains(p, "secret") {
				return deny
			}
			return nil
		},
	}
	text := entry("ok", "~/Library/Caches/Google/Chrome", "~/Library/Logs/*", "~/a/b*/c/*")
	if _, err := Load(one(map[string]string{"a.yaml": text}), opts); err != nil {
		t.Fatal(err)
	}
	if want := []string{"/home/Library/Caches/Google/Chrome"}; !reflect.DeepEqual(items, want) {
		t.Errorf("CheckItem saw %v, want %v", items, want)
	}
	if want := []string{"/home/Library/Logs", "/home/a"}; !reflect.DeepEqual(parents, want) {
		t.Errorf("CheckParent saw %v, want %v", parents, want)
	}

	for name, p := range map[string]string{
		"literal":         "~/secret/file",
		"wildcard prefix": "~/secret/dir/*",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(one(map[string]string{"a.yaml": entry("bad.path", p)}), opts)
			if !errors.Is(err, ErrProtected) || !strings.Contains(err.Error(), "bad.path") {
				t.Fatalf("got %v", err)
			}
		})
	}

	t.Run("expand failure", func(t *testing.T) {
		o := opts
		o.Expand = func(string) (string, error) { return "", errors.New("no home") }
		_, err := Load(one(map[string]string{"a.yaml": entry("x", "~/a/b")}), o)
		if !errors.Is(err, ErrProtected) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestNilOptionsRefused(t *testing.T) {
	good := one(map[string]string{"a.yaml": entry("x", "~/a/b")})
	for name, mutate := range map[string]func(*Options){
		"Expand":      func(o *Options) { o.Expand = nil },
		"CheckItem":   func(o *Options) { o.CheckItem = nil },
		"CheckParent": func(o *Options) { o.CheckParent = nil },
	} {
		t.Run(name, func(t *testing.T) {
			o := allowAll()
			mutate(&o)
			c, err := Load(good, o)
			if !errors.Is(err, ErrOptions) || c != nil {
				t.Fatalf("got %v, %v", c, err)
			}
			if _, err := Builtin(o); !errors.Is(err, ErrOptions) {
				t.Fatalf("Builtin: got %v", err)
			}
		})
	}
}

func excludes(e Entry) []string {
	var out []string
	for _, p := range e.Excludes {
		out = append(out, p.String())
	}
	return out
}

func TestOverlapSpecificBeatsGeneric(t *testing.T) {
	c := mustLoad(t, entry("generic", "~/Library/Caches/*/Cache")+entry("specific", "~/Library/Caches/Google/Cache"))
	g, _ := c.Entry("generic")
	s, _ := c.Entry("specific")
	if got, want := excludes(g), []string{"~/Library/Caches/Google/Cache"}; !reflect.DeepEqual(got, want) {
		t.Errorf("generic excludes %v, want %v", got, want)
	}
	if len(s.Excludes) != 0 {
		t.Errorf("specific excludes %v, want none", s.Excludes)
	}
}

func TestOverlapMoreLiteralCharsWins(t *testing.T) {
	c := mustLoad(t, entry("broad", "~/a/b/*")+entry("narrow", "~/a/b/com.apple.*"))
	b, _ := c.Entry("broad")
	if got, want := excludes(b), []string{"~/a/b/com.apple.*"}; !reflect.DeepEqual(got, want) {
		t.Errorf("broad excludes %v, want %v", got, want)
	}
}

func TestOverlapDisjointIsFine(t *testing.T) {
	c := mustLoad(t, entry("dmg", "~/Downloads/*.dmg")+entry("pkg", "~/Downloads/*.pkg"))
	for _, e := range c.Entries() {
		if len(e.Excludes) != 0 {
			t.Errorf("%s excludes %v", e.ID, e.Excludes)
		}
	}
}

func TestOverlapAncestorExclusion(t *testing.T) {
	c := mustLoad(t, entry("caches", "~/Library/Caches/*")+entry("chrome", "~/Library/Caches/Google/Chrome"))
	a, _ := c.Entry("caches")
	if got, want := excludes(a), []string{"~/Library/Caches/Google/Chrome"}; !reflect.DeepEqual(got, want) {
		t.Errorf("caches excludes %v, want %v", got, want)
	}
	d, _ := c.Entry("chrome")
	if len(d.Excludes) != 0 {
		t.Errorf("chrome excludes %v", d.Excludes)
	}
}

func TestOverlapAncestorNonOverlappingPrefix(t *testing.T) {
	c := mustLoad(t, entry("a", "~/Library/Caches/*")+entry("b", "~/Library/Logs/x/y"))
	for _, e := range c.Entries() {
		if len(e.Excludes) != 0 {
			t.Errorf("%s excludes %v", e.ID, e.Excludes)
		}
	}
}

func TestOverlapMutualAncestorsRefused(t *testing.T) {
	text := entry("x", "~/a/*", "~/b/c/d") + entry("y", "~/b/*", "~/a/c/d")
	_, err := loadText(t, text)
	if !errors.Is(err, ErrOverlap) || !strings.Contains(err.Error(), `"x"`) || !strings.Contains(err.Error(), `"y"`) {
		t.Fatalf("got %v", err)
	}
}

func TestOverlapUnresolvable(t *testing.T) {
	for name, text := range map[string]string{
		"identical":        entry("one", "~/a/b") + entry("two", "~/a/b"),
		"identical case":   entry("one", "~/a/b") + entry("two", "~/A/B"),
		"incomparable":     entry("one", "~/a/x*", "~/q/q") + entry("two", "~/a/*y"),
		"crossing columns": entry("one", "~/a/b/*") + entry("two", "~/a/*/c"),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := loadText(t, text)
			if !errors.Is(err, ErrOverlap) {
				t.Fatalf("got %v, want ErrOverlap", err)
			}
		})
	}
	_, err := loadText(t, entry("one", "~/a/b")+entry("two", "~/a/b"))
	if err == nil || !strings.Contains(err.Error(), `"one"`) || !strings.Contains(err.Error(), `"two"`) {
		t.Fatalf("error %v does not name both ids", err)
	}
}

func TestOverlapWithinOneEntry(t *testing.T) {
	if _, err := loadText(t, entry("e", "~/a/b", "~/a/b")); !errors.Is(err, ErrOverlap) {
		t.Fatalf("identical duplicate: got %v", err)
	}
	// Overlapping patterns of one entry are the same rule, so nothing is excluded.
	c := mustLoad(t, entry("e", "~/a/*", "~/a/b"))
	e, _ := c.Entry("e")
	if got := excludes(e); len(got) != 0 {
		t.Errorf("excludes %v, want none", got)
	}
	c = mustLoad(t, entry("f", "~/a/b/*", "~/a/b/c/d"))
	f, _ := c.Entry("f")
	if got := excludes(f); len(got) != 0 {
		t.Errorf("ancestor within entry: excludes %v, want none", got)
	}
}

func TestExcludesSortedAndDeduplicated(t *testing.T) {
	text := entry("g", "~/a/*") + entry("z", "~/a/z") + entry("m", "~/a/m", "~/a/z2")
	for i := 0; i < 3; i++ {
		c := mustLoad(t, text)
		g, _ := c.Entry("g")
		want := []string{"~/a/m", "~/a/z", "~/a/z2"}
		if got := excludes(g); !reflect.DeepEqual(got, want) {
			t.Fatalf("excludes %v, want %v", got, want)
		}
	}
}

func TestAccessorsCopyAndSort(t *testing.T) {
	text := entry("b", "~/a/b") + entry("a", "~/c/d") +
		strings.Replace(entry("c", "~/e/f"), "module: cleanup", "module: cleanup", 1)
	c := mustLoad(t, text)
	var ids []string
	for _, e := range c.Entries() {
		ids = append(ids, e.ID)
	}
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("ids %v, want %v", ids, want)
	}
	if len(c.Module("cleanup")) != 3 || len(c.Module("other")) != 0 {
		t.Error("Module filter wrong")
	}
	if _, ok := c.Entry("missing"); ok {
		t.Error("Entry found a missing id")
	}
	all := c.Entries()
	all[0].ID = "mutated"
	all[0].Paths[0] = Pattern{}
	again, _ := c.Entry("a")
	if again.ID != "a" || again.Paths[0].String() != "~/c/d" {
		t.Error("Entries exposes internal state")
	}
}

func TestEntryDefaultsAndOptionalFields(t *testing.T) {
	text := entry("full", "~/a/b") + "  owners: [\"com.example.App\", \"/usr/bin/tool\"]\n  kind: dir\n  requires: [\"Marker.file\", \"sub/x\"]\n  min_age_days: 30\n"
	e, _ := mustLoad(t, text).Entry("full")
	if e.Kind != KindDir || e.MinAgeDays != 30 || len(e.Owners) != 2 || !reflect.DeepEqual(e.Requires, []string{"Marker.file", "sub/x"}) {
		t.Errorf("unexpected entry %+v", e)
	}
	d, _ := mustLoad(t, entry("plain", "~/a/b")).Entry("plain")
	if d.Kind != KindAny || d.Risk != RiskSafe || d.Remove != RemoveDelete {
		t.Errorf("defaults wrong: %+v", d)
	}
}

func TestSeveralEntriesInOneFileAndFileOrder(t *testing.T) {
	c, err := Load(one(map[string]string{
		"b.yaml":   entry("two", "~/c/d"),
		"a.yaml":   entry("one", "~/a/b") + entry("one-b", "~/e/f"),
		"skip.txt": "not yaml: [",
		"empty":    "",
	}), allowAll())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(c.Entries()); n != 3 {
		t.Fatalf("got %d entries, want 3", n)
	}
}

func TestEmptyYAMLFile(t *testing.T) {
	c, err := Load(one(map[string]string{"a.yaml": ""}), allowAll())
	if err != nil || len(c.Entries()) != 0 {
		t.Fatalf("got %v, %v", c, err)
	}
}

func TestBuiltinLoads(t *testing.T) {
	c, err := Builtin(allowAll())
	if err != nil {
		t.Fatal(err)
	}
	e, ok := c.Entry("cleanup.user-logs")
	if !ok {
		t.Fatal("cleanup.user-logs missing")
	}
	if e.Risk != RiskSafe || e.Remove != RemoveDelete || e.Group != "user-logs" || e.Paths[0].String() != "~/Library/Logs/*" {
		t.Errorf("unexpected entry %+v", e)
	}
	// The same checks run on the built-in set: the policy rules hold for
	// every entry, whatever step 4 adds.
	for _, e := range c.Entries() {
		if e.Remove == RemoveDelete && e.Risk != RiskSafe && !(e.Risk == RiskReview && e.Group == GroupTrash) {
			t.Errorf("%s: delete not allowed", e.ID)
		}
		if e.Group == GroupBrowserCaches && len(e.Owners) == 0 {
			t.Errorf("%s: no owners", e.ID)
		}
	}
}

// withDesc loads the entries of one file with the given modules.yaml.
func withDesc(desc, entries string) (*Catalogue, error) {
	return Load(one(map[string]string{"a.yaml": entries, descFile: desc}), allowAll())
}

const goodDesc = `modules:
  - id: cleanup
    title: Cleanup
    summary: Test module.
groups:
  - id: g
    title: Group G
    module: cleanup
`

func TestDescriptionChecks(t *testing.T) {
	entries := entry("x", "~/a/b")
	tests := map[string]struct{ desc, want string }{
		"group without title": {
			"modules:\n  - id: cleanup\n    title: Cleanup\n    summary: S\n", "has no title"},
		"group with empty title": {
			strings.Replace(goodDesc, "title: Group G", "title: \"\"", 1), "title is empty"},
		"described group not used": {
			goodDesc + "  - id: unused\n    title: Unused\n    module: cleanup\n", "no entry uses it"},
		"duplicate group": {
			goodDesc + "  - id: g\n    title: Again\n    module: cleanup\n", "described twice"},
		"duplicate module": {
			strings.Replace(goodDesc, "groups:", "  - id: cleanup\n    title: C2\n    summary: S\ngroups:", 1), "described twice"},
		"group of unknown module": {
			strings.Replace(goodDesc, "module: cleanup\n", "module: other\n", 1), "is not described"},
		"module without summary": {
			strings.Replace(goodDesc, "summary: Test module.", "summary: \"\"", 1), "summary is empty"},
		"module without title": {
			strings.Replace(goodDesc, "title: Cleanup", "title: \"\"", 1), "title is empty"},
		"bad group id": {
			strings.Replace(goodDesc, "id: g\n", "id: G\n", 1), "must match"},
		"unknown field": {
			goodDesc + "extra: 1\n", ""},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			c, err := withDesc(tc.desc, entries)
			if c != nil || err == nil {
				t.Fatalf("got %v, %v", c, err)
			}
			if tc.want == "" {
				if !errors.Is(err, ErrDecode) {
					t.Fatalf("got %v, want ErrDecode", err)
				}
				return
			}
			if !errors.Is(err, ErrDescribe) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want ErrDescribe containing %q", err, tc.want)
			}
		})
	}
}

func TestDescriptionFileMissing(t *testing.T) {
	m := fstest.MapFS{"a.yaml": &fstest.MapFile{Data: []byte(entry("x", "~/a/b"))}}
	if _, err := Load(m, allowAll()); !errors.Is(err, ErrDescribe) {
		t.Fatalf("got %v, want ErrDescribe", err)
	}
}

func TestDescriptionGroupInOtherModule(t *testing.T) {
	desc := "modules:\n  - id: cleanup\n    title: Cleanup\n    summary: S\n  - id: other\n    title: Other\n    summary: S\ngroups:\n  - id: g\n    title: G\n    module: other\n"
	_, err := withDesc(desc, entry("x", "~/a/b"))
	if !errors.Is(err, ErrDescribe) || !strings.Contains(err.Error(), "belongs to module") {
		t.Fatalf("got %v", err)
	}
}

func TestModulesAndGroupAccessors(t *testing.T) {
	desc := goodDesc + "  - id: h\n    title: Group H\n    module: cleanup\n"
	c, err := withDesc(desc, entry("x", "~/a/b")+strings.Replace(entry("y", "~/c/d"), "group: g", "group: h", 1))
	if err != nil {
		t.Fatal(err)
	}
	mods := c.Modules()
	if len(mods) != 1 || mods[0].ID != "cleanup" || mods[0].Title != "Cleanup" || mods[0].Summary != "Test module." {
		t.Fatalf("modules %+v", mods)
	}
	want := []Group{{"g", "Group G", "cleanup"}, {"h", "Group H", "cleanup"}}
	if !reflect.DeepEqual(mods[0].Groups, want) {
		t.Fatalf("groups %+v", mods[0].Groups)
	}
	mods[0].Groups[0].Title = "changed"
	if c.Modules()[0].Groups[0].Title != "Group G" {
		t.Error("Modules returned shared storage")
	}
	if c.GroupTitle("h") != "Group H" || c.GroupTitle("nope") != "nope" {
		t.Error("GroupTitle")
	}
	if g, ok := c.Group("g"); !ok || g.Module != "cleanup" {
		t.Errorf("Group: %+v %v", g, ok)
	}
}

func TestBuiltinDescriptions(t *testing.T) {
	c, err := Builtin(allowAll())
	if err != nil {
		t.Fatal(err)
	}
	mods := c.Modules()
	if len(mods) != 5 || mods[0].ID != "cleanup" || mods[0].Title != "Cleanup" || mods[0].Summary == "" {
		t.Fatalf("modules %+v", mods)
	}
	if len(mods[0].Groups) != 12 || mods[0].Groups[0].ID != "user-caches" {
		t.Errorf("groups %+v", mods[0].Groups)
	}
}
