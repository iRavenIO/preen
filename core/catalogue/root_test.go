package catalogue

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// The entries of scope root: one good file with an entry for each kind of
// place, and one bad file for each load check of design 6.4.
func TestGoodRootEntriesLoad(t *testing.T) {
	c, err := loadWith(readFile(t, "good-root.yaml"), readFile(t, "good-tools.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	roots, persons := 0, 0
	for _, e := range append(c.Entries(), c.RootEntries()...) {
		switch e.Scope {
		case ScopeRoot:
			roots++
			if !e.NoPreselect {
				t.Errorf("%s: a root item is preselected", e.ID)
			}
			if e.Remove != RemoveTrash {
				t.Errorf("%s removes by %s", e.ID, e.Remove)
			}
			if len(e.ExpectedOwners) == 0 {
				t.Errorf("%s has no expected owners", e.ID)
			}
			for _, p := range e.Paths {
				if !p.Absolute() || !strings.HasPrefix(p.String(), "/") {
					t.Errorf("%s: %s is not absolute", e.ID, p)
				}
			}
		case ScopePerson:
			persons++
			if e.ExpectedOwners != nil {
				t.Errorf("%s: a person entry has expected owners %v", e.ID, e.ExpectedOwners)
			}
			for _, p := range e.Paths {
				if p.Absolute() {
					t.Errorf("%s: %s is absolute", e.ID, p)
				}
			}
		default:
			t.Errorf("%s has scope %q", e.ID, e.Scope)
		}
	}
	if roots != 7 || persons != 1 {
		t.Errorf("%d root and %d person entries, want 7 and 1", roots, persons)
	}
	e, _ := c.RootEntry("x.root.caches")
	if got := fmt.Sprint(e.ExpectedOwners); got != "[root _mdnsresponder]" {
		t.Errorf("expected owners %s", got)
	}
	// A root path and a path below ~ with the same names do not overlap, and
	// the person's entry is untouched by the root entries beside it.
	p, _ := c.Entry("x.person.caches")
	if len(p.Excludes) != 0 || p.NoPreselect || p.Scope != ScopePerson {
		t.Errorf("person entry changed: %+v", p)
	}
	// The entry without scope is a person entry, with Entries as a copy.
	e.ExpectedOwners[0] = "changed"
	if again, _ := c.RootEntry("x.root.caches"); again.ExpectedOwners[0] != "root" {
		t.Error("Entry shares ExpectedOwners with the catalogue")
	}
}

func TestBadRootEntryFiles(t *testing.T) {
	// Each file fails for the reason written here, not for another.
	type bad struct {
		errs []error
		text string
	}
	want := map[string]bad{
		"scope-unknown":                  {[]error{ErrField}, `scope "both" is not person or root`},
		"expected-owners-on-person":      {[]error{ErrField}, "expected_owners is only for entries of scope root"},
		"no-expected-owners":             {[]error{ErrRoot}, "expected_owners is required"},
		"empty-expected-owners":          {[]error{ErrRoot}, "expected_owners is required"},
		"expected-owner-user":            {[]error{ErrRoot}, `expected owner "kousha" is not root, a system user`},
		"expected-owner-any-mixed":       {[]error{ErrRoot}, "expected owner any stands alone"},
		"expected-owner-twice":           {[]error{ErrRoot}, `"root" is listed twice`},
		"expected-owner-person-account":  {[]error{ErrRoot}, "is not root, a system user"},
		"expected-owner-unknown":         {[]error{ErrRoot}, `"_nosuchuser" is not in the user database`},
		"expected-owner-root-and-person": {[]error{ErrRoot}, "is not root, a system user"},
		"remove-delete":                  {[]error{ErrRoot, ErrRemovePolicy}, "remove: trash only, not delete"},
		"remove-command":                 {[]error{ErrRoot, ErrRemovePolicy}, "remove: trash only, not command"},
		"can-delete-permanently":         {[]error{ErrRoot, ErrRemovePolicy}, "may not use can_delete_permanently"},
		"tool-list":                      {[]error{ErrRoot}, "paths, not a tool's list"},
		"found-in-roots":                 {[]error{ErrRoot}, "may not search the person's folders"},
		"outside-root-field":             {[]error{ErrRoot}, "outside_root is not for entries of scope root"},
		"uses-tilde":                     {[]error{ErrPattern}, "a root path must start with /"},
		"relative-path":                  {[]error{ErrPattern}, "a root path must start with /"},
		"wildcard-first":                 {[]error{ErrPattern}, "first component after / must be literal"},
		"outside-opt":                    {[]error{ErrRoot}, "is outside the root allow-list"},
		"outside-fonts":                  {[]error{ErrRoot}, "is outside the root allow-list"},
		"place-itself":                   {[]error{ErrRoot}, "itself, not an item in it"},
		"item-is-a-place":                {[]error{ErrRoot}, "itself, not an item in it"},
		"too-deep":                       {[]error{ErrRoot}, "is deeper than /Library/Caches allows"},
		"applications-too-deep":          {[]error{ErrRoot}, "is deeper than /Applications allows"},
		"app-folder-is-a-bundle":         {[]error{ErrRoot}, "can not have the form /Applications allows (app)"},
		"not-an-app":                     {[]error{ErrRoot}, "can not have the form /Applications allows (app)"},
		"bare-star-apps":                 {[]error{ErrRoot}, "can not have the form /Applications allows (app)"},
		"not-a-plist":                    {[]error{ErrRoot}, "allows (plist)"},
		"bare-star-plist":                {[]error{ErrRoot}, "allows (plist)"},
		"apple-plist":                    {[]error{ErrRoot}, "allows (plist)"},
		"apple-wildcard-plist":           {[]error{ErrRoot}, "allows (plist)"},
		"apple-wildcard-prefix":          {[]error{ErrRoot}, "allows (id)"},
		"not-an-id":                      {[]error{ErrRoot}, "allows (id)"},
		"excluded-asl":                   {[]error{ErrRoot}, "which /private/var/log leaves out"},
		"protected-keychains":            {[]error{ErrRoot}, "can match /Library/Keychains, a protected root path"},
		"protected-ancestor-wildcard":    {[]error{ErrRoot}, "a protected root path or a neighbour of it"},
		"protected-system":               {[]error{ErrRoot}, "can match /System, a protected root path"},
		"protected-users":                {[]error{ErrRoot}, "can match /Users, a protected root path"},
		"protected-sip-usr":              {[]error{ErrRoot}, "can match /usr, a protected root path"},
		"protected-etc":                  {[]error{ErrRoot}, "can match /private/etc, a protected root path"},
		"protected-volumes":              {[]error{ErrRoot}, "can match /Volumes, a protected root path"},
		"protected-tmp":                  {[]error{ErrRoot}, "can match /tmp, a protected root path"},
		"protected-var-log":              {[]error{ErrRoot}, "can match /var, a protected root path"},
		"protected-private-var":          {[]error{ErrRoot}, "a protected root path or a neighbour of it"},
		"protected-preen-app":            {[]error{ErrRoot}, "names /Applications/Preen.app, a protected root path"},
		"protected-preen-support":        {[]error{ErrRoot}, "names /Library/Application Support/dev.koushamad.preen, a protected root path"},
		"read-only-tcc":                  {[]error{ErrRoot}, "which is read only"},
		"read-only-receipts":             {[]error{ErrRoot}, "which is read only"},
		"protected-var-db":               {[]error{ErrRoot}, "can match /private/var/db, a protected root path"},
	}
	files, err := filepath.Glob("testdata/bad-root/*.yaml")
	if err != nil || len(files) != len(want) {
		t.Fatalf("%d files, %d expectations (%v)", len(files), len(want), err)
	}
	tools := readFile(t, "good-tools.yaml")
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		t.Run(name, func(t *testing.T) {
			c, err := loadWith(readFile(t, "bad-root/"+name+".yaml"), tools)
			if c != nil || err == nil {
				t.Fatalf("loaded: %v, %v", c, err)
			}
			for _, w := range want[name].errs {
				if !errors.Is(err, w) {
					t.Errorf("error %v is not %v", err, w)
				}
			}
			if !strings.Contains(err.Error(), want[name].text) {
				t.Errorf("error %q does not say %q", err, want[name].text)
			}
			if !strings.Contains(err.Error(), "x.") {
				t.Errorf("error %v does not name the entry", err)
			}
		})
	}
}

// Wildcards that can only match what the load allows stay loadable: the
// executor refuses the one item that is Preen's or Apple's.
func TestRootWildcardsThatFitLoad(t *testing.T) {
	for _, p := range []string{
		"/Applications/*.app", "/Applications/*/*.app", "/Library/LaunchDaemons/com.vendor.*.plist",
		"/Library/LaunchDaemons/*.plist", "/Library/PrivilegedHelperTools/*", "/Library/Application Support/*",
		"/private/var/log/*.log", "/Library/Logs/*", "/Library/Logs/DiagnosticReports/*",
		"/Library/LaunchDaemons/*.apple.*.plist",
	} {
		e := fmt.Sprintf("- id: x.ok\n  module: dev\n  group: g\n  title: T\n  scope: root\n  paths: [%q]\n  risk: review\n  remove: trash\n  expected_owners: [root]\n", p)
		if c, err := loadWith(e, readFile(t, "good-tools.yaml")); err != nil || c == nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

// "any" is root, the system accounts and the person; the load takes the names
// from the user database and refuses another person's account. (The scan, R4,
// holds each item's owner to the same meaning.)
func TestRootExpectedOwnersAreSystemAccounts(t *testing.T) {
	ok := func(owners string) error {
		e := "- id: x.o\n  module: dev\n  group: g\n  title: T\n  scope: root\n  paths: [\"/Library/Caches/*\"]\n  risk: review\n  remove: trash\n  expected_owners: " + owners + "\n"
		_, err := loadWith(e, readFile(t, "good-tools.yaml"))
		return err
	}
	for _, o := range []string{"[root]", "[_mdnsresponder]", "[daemon]", "[nobody]", "[root, _mdnsresponder]", "[any]"} {
		if err := ok(o); err != nil {
			t.Errorf("%s: %v", o, err)
		}
	}
	if err := ok("[kousha]"); err == nil {
		t.Error("another person's account loads")
	}
	// The real user database is the default.
	opts := allowAll()
	opts.LookupUser = nil
	e := "- id: x.o\n  module: dev\n  group: g\n  title: T\n  scope: root\n  paths: [\"/Library/Caches/*\"]\n  risk: review\n  remove: trash\n  expected_owners: [_no_such_account_here]\n"
	m := fstest.MapFS{"e.yaml": &fstest.MapFile{Data: []byte(e)}, descFile: &fstest.MapFile{Data: []byte(devDesc)}, toolsFile: &fstest.MapFile{Data: []byte(readFile(t, "good-tools.yaml"))}}
	if c, err := Load(m, opts); c != nil || !errors.Is(err, ErrRoot) || !strings.Contains(err.Error(), "not in the user database") {
		t.Errorf("an unknown account with the real database: %v, %v", c, err)
	}
}

// Finding 2: the person's side of the catalogue never sees a root entry.
func TestPersonAccessorsNeverReturnARootEntry(t *testing.T) {
	c, err := loadWith(readFile(t, "good-root.yaml"), readFile(t, "good-tools.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range c.Entries() {
		if e.Scope == ScopeRoot {
			t.Errorf("Entries returned %s", e.ID)
		}
	}
	for _, e := range c.Module("dev") {
		if e.Scope == ScopeRoot {
			t.Errorf("Module returned %s", e.ID)
		}
	}
	if got := len(c.Module("dev")); got != 1 {
		t.Errorf("Module(dev) has %d entries, want the one person entry", got)
	}
	if _, ok := c.Entry("x.root.caches"); ok {
		t.Error("Entry found a root entry")
	}
	if _, ok := c.RootEntry("x.person.caches"); ok {
		t.Error("RootEntry found a person entry")
	}
	if got := len(c.RootEntries()); got != 7 {
		t.Errorf("%d root entries, want 7", got)
	}
	// Claim reads components below the home: a root entry's names are the same
	// names, and must not be claimed by it.
	if e, ok := c.Claim([]string{"Library", "Caches", "x"}); !ok || e.ID != "x.person.caches" {
		t.Errorf("claim of a cache below the home: %v %v", e.ID, ok)
	}
	if e, ok := c.Claim([]string{"Applications", "Foo.app"}); ok {
		t.Errorf("a root entry %s claims a path below the home", e.ID)
	}
	if e, ok := c.Claim([]string{"Library", "LaunchDaemons", "x.plist"}); ok {
		t.Errorf("a root entry %s claims a path below the home", e.ID)
	}
}

// The rule is about the load, not about one path: the same text with the scope
// of a person is read under the person's rules, so a root-only field is wrong
// there, and the root path is wrong there as well.
func TestRootPathIsNotAPersonPath(t *testing.T) {
	e := `- id: x.p
  module: dev
  group: g
  title: T
  paths: ["/Library/Caches/*"]
  risk: review
  remove: trash
`
	c, err := loadWith(e, readFile(t, "good-tools.yaml"))
	if c != nil || !errors.Is(err, ErrPattern) {
		t.Fatalf("got %v, %v", c, err)
	}
}

// Two root entries that match the same paths are told apart by the same rule
// as two person entries.
func TestRootEntriesOverlapLikePersonEntries(t *testing.T) {
	two := func(a, b string) string {
		mk := func(id, path string) string {
			return fmt.Sprintf("- id: x.%s\n  module: dev\n  group: g\n  title: T\n  scope: root\n  paths: [%q]\n  risk: review\n  remove: trash\n  expected_owners: [root]\n", id, path)
		}
		return mk("a", a) + mk("b", b)
	}
	tools := readFile(t, "good-tools.yaml")
	if c, err := loadWith(two("/Library/Caches/*", "/Library/Caches/*"), tools); c != nil || !errors.Is(err, ErrOverlap) {
		t.Errorf("the same pattern twice: %v, %v", c, err)
	}
	c, err := loadWith(two("/Library/Caches/*", "/Library/Caches/com.vendor.*"), tools)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := c.RootEntry("x.a")
	if len(a.Excludes) != 1 || a.Excludes[0].String() != "/Library/Caches/com.vendor.*" {
		t.Errorf("excludes %v", a.Excludes)
	}
}

func TestParseRoot(t *testing.T) {
	for _, s := range []string{"/Library/Caches/*", "/Library/Application Support/*", "/Applications/*.app"} {
		p, err := ParseRoot(s)
		if err != nil || !p.Absolute() || p.String() != s {
			t.Errorf("ParseRoot(%q) = %v, %v", s, p, err)
		}
	}
	for _, s := range []string{"", "~", "~/a/b", "a/b", "/", "/a", "/a/", "/a//b", "/a/../b", "/*/b", "/a/b**", "/a/b?", "/a/é", "/a/b\x00"} {
		if _, err := ParseRoot(s); !errors.Is(err, ErrPattern) {
			t.Errorf("ParseRoot(%q) = %v", s, err)
		}
	}
	// Parse is unchanged: a path below the home still starts with ~/.
	if _, err := Parse("/Library/Caches/x"); !errors.Is(err, ErrPattern) {
		t.Errorf("Parse accepts an absolute path: %v", err)
	}
	if p, err := Parse("~/a/b"); err != nil || p.Absolute() || p.String() != "~/a/b" {
		t.Errorf("Parse(~/a/b) = %v, %v", p, err)
	}
}

// Every pattern of every built-in entry is a person pattern: no root entry is
// in the catalogue yet, and nothing in it carries root's fields.
func TestBuiltinCatalogueHasNoRootEntry(t *testing.T) {
	c, err := Builtin(allowAll())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range c.Entries() {
		if e.Scope != ScopePerson || len(e.ExpectedOwners) != 0 {
			t.Errorf("%s: scope %q, expected owners %v", e.ID, e.Scope, e.ExpectedOwners)
		}
		for _, p := range e.Paths {
			if p.Absolute() {
				t.Errorf("%s: %s is absolute", e.ID, p)
			}
		}
	}
}
