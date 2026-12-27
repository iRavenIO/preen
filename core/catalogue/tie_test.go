package catalogue

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// tieDesc describes the applications module with its two groups, and a module
// with no tie.
const tieDesc = `modules:
  - id: applications
    title: Applications
    summary: Test module.
  - id: dev
    title: Dev
    summary: Test module.
    ready: false
groups:
  - id: installed-apps
    title: Installed apps
    module: applications
  - id: leftovers
    title: Leftovers
    module: applications
  - id: g
    title: Group G
    module: dev
`

func loadTie(entries string) (*Catalogue, error) {
	m := fstest.MapFS{
		"e.yaml": &fstest.MapFile{Data: []byte(entries)},
		descFile: &fstest.MapFile{Data: []byte(tieDesc)},
	}
	return Load(m, allowAll())
}

// One good file: an entry of each tie, and a root entry with no tie in a module
// that has none. The accessors keep them apart.
func TestGoodTieEntriesLoad(t *testing.T) {
	c, err := loadTie(readFile(t, "good-tie.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	tied := map[string]Tie{}
	for _, e := range c.TiedRootEntries() {
		tied[e.ID] = e.Tie
		if !e.NoPreselect || e.Remove != RemoveTrash || e.Scope != ScopeRoot || e.Risk == RiskSafe {
			t.Errorf("%s: preselect %v remove %s risk %s", e.ID, !e.NoPreselect, e.Remove, e.Risk)
		}
	}
	want := map[string]Tie{"x.bundle": TieAppBundle, "x.part.daemon": TieAppID, "x.part.support": TieAppID, "x.gone.daemon": TieGoneID, "x.gone.support": TieGoneID}
	if fmt.Sprint(tied) != fmt.Sprint(want) {
		t.Errorf("tied entries %v, want %v", tied, want)
	}
	// An installed id and a gone id may name the same place: no id is both.
	for _, e := range c.TiedRootEntries() {
		if len(e.Excludes) != 0 {
			t.Errorf("%s: excludes %v", e.ID, e.Excludes)
		}
	}
	// The generic accessors never return an entry that needs a tie.
	for _, e := range c.RootEntries() {
		if e.Tie != "" {
			t.Errorf("RootEntries returned %s", e.ID)
		}
	}
	if got := c.RootEntries(); len(got) != 1 || got[0].ID != "x.root.logs" {
		t.Errorf("RootEntries: %v", got)
	}
	for _, e := range c.Entries() {
		if e.Scope != ScopePerson || e.Tie != "" {
			t.Errorf("Entries returned %s", e.ID)
		}
	}
	if _, ok := c.Entry("x.bundle"); ok {
		t.Error("Entry found a tied root entry")
	}
	if e, ok := c.RootEntry("x.bundle"); !ok || e.Tie != TieAppBundle {
		t.Errorf("RootEntry: %v %v", e.ID, ok)
	}
	if len(c.Module("applications")) != 0 {
		t.Errorf("Module returned %d entries for the person", len(c.Module("applications")))
	}
	// A tied root entry is not claimed for a path below the home.
	if e, ok := c.Claim([]string{"Applications", "Foo.app"}); ok {
		t.Errorf("%s claims a path below the home", e.ID)
	}
	// The copy does not share its slices.
	e, _ := c.RootEntry("x.bundle")
	e.ExpectedOwners[0] = "changed"
	if again, _ := c.RootEntry("x.bundle"); again.ExpectedOwners[0] != "any" {
		t.Error("RootEntry shares ExpectedOwners")
	}
}

// Each file fails for the reason written here, not for another, and the
// message names the entry.
func TestBadTieEntryFiles(t *testing.T) {
	type bad struct {
		errs []error
		text string
	}
	want := map[string]bad{
		"tie-missing":                 {[]error{ErrRoot}, "an entry of the applications module needs a tie"},
		"tie-unknown-value":           {[]error{ErrRoot}, `tie "app-path" is not app-bundle, app-id or gone-id`},
		"tie-outside-module":          {[]error{ErrRoot}, "tie is only for the applications module, not dev"},
		"tie-on-person":               {[]error{ErrField}, "tie is only for entries of scope root"},
		"tie-preselect":               {[]error{ErrField}, "preselect may only be false"},
		"tie-remove-delete":           {[]error{ErrRoot, ErrRemovePolicy}, "remove: trash only, not delete"},
		"tie-no-expected-owners":      {[]error{ErrRoot}, "expected_owners is required"},
		"bundle-bare-star":            {[]error{ErrRoot}, "can not have the form /Applications allows (app)"},
		"bundle-outside-applications": {[]error{ErrRoot}, "is not one or two levels inside /Applications"},
		"bundle-too-deep":             {[]error{ErrRoot}, "is deeper than /Applications allows"},
		"bundle-owner-root":           {[]error{ErrRoot}, "expected_owners must be [any] for /Applications"},
		"bundle-risk-safe":            {[]error{ErrRoot}, "must be risk review, not safe"},
		"bundle-risk-never-auto":      {[]error{ErrRoot}, "must be risk review, not never-auto"},
		"bundle-wrong-group":          {[]error{ErrRoot}, "belongs to group installed-apps, not leftovers"},
		"bundle-apple-name":           {[]error{ErrRoot}, "has an Apple name below its place"},
		"bundle-names-safari":         {[]error{ErrRoot}, "names /Applications/Safari.app, a protected root path"},
		"id-in-applications":          {[]error{ErrRoot}, "is not directly inside /Library/LaunchDaemons"},
		"id-two-places":               {[]error{ErrRoot}, "paths lie in more than one place"},
		"id-too-deep":                 {[]error{ErrRoot}, "is deeper than /Library/Application Support allows"},
		"id-plist-no-literal-ending":  {[]error{ErrRoot}, "allows (plist)"},
		"id-daemon-owner-any":         {[]error{ErrRoot}, "expected_owners must be [root] for /Library/LaunchDaemons"},
		"id-helper-owner-any":         {[]error{ErrRoot}, "expected_owners must be [root] for /Library/PrivilegedHelperTools"},
		"id-support-owner-root":       {[]error{ErrRoot}, "expected_owners must be [any] for /Library/Application Support"},
		"id-apple-wildcard-support":   {[]error{ErrRoot}, "allows (id)"},
		"id-apple-wildcard-middle":    {[]error{ErrRoot}, "allows (id)"},
		"id-apple-inside-wildcard":    {[]error{ErrRoot}, "has an Apple name below its place"},
		"id-names-apple-folder":       {[]error{ErrRoot}, "names /Library/Application Support/Apple, a protected root path"},
		"id-names-apple-daemon":       {[]error{ErrRoot}, "names /Library/LaunchDaemons/com.apple., a protected root path"},
		"id-risk-never-auto":          {[]error{ErrRoot}, "must be risk review, not never-auto"},
		"id-wrong-group":              {[]error{ErrRoot}, "belongs to group installed-apps, not leftovers"},
		"gone-risk-review":            {[]error{ErrRoot}, "must be risk never-auto, not review"},
		"gone-wrong-group":            {[]error{ErrRoot}, "belongs to group leftovers, not installed-apps"},
		"gone-places-itself":          {[]error{ErrRoot}, "itself, not an item in it"},
	}
	files, err := filepath.Glob("testdata/bad-tie/*.yaml")
	if err != nil || len(files) != len(want) {
		t.Fatalf("%d files, %d expectations (%v)", len(files), len(want), err)
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		t.Run(name, func(t *testing.T) {
			c, err := loadTie(readFile(t, "bad-tie/"+name+".yaml"))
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
			if !strings.Contains(err.Error(), "x.t") {
				t.Errorf("error %v does not name the entry", err)
			}
		})
	}
}

// Two entries of the same tie, or one tied and one not, may not name the same
// paths: only an installed id and a gone id may share a place.
func TestTieOverlap(t *testing.T) {
	mk := func(id, group, risk, tie string) string {
		return fmt.Sprintf("- id: x.%s\n  module: applications\n  group: %s\n  title: T\n  scope: root\n  paths: [\"/Library/LaunchDaemons/*.plist\"]\n  risk: %s\n  remove: trash\n  expected_owners: [root]\n  tie: %s\n", id, group, risk, tie)
	}
	// Every described group must be used, so each file carries a filler.
	filler := "- id: x.fill1\n  module: applications\n  group: installed-apps\n  title: T\n  scope: root\n  paths: [\"/Applications/*.app\"]\n  risk: review\n  remove: trash\n  expected_owners: [any]\n  tie: app-bundle\n" +
		"- id: x.fill2\n  module: applications\n  group: leftovers\n  title: T\n  scope: root\n  paths: [\"/Library/Application Support/*\"]\n  risk: never-auto\n  remove: trash\n  expected_owners: [any]\n  tie: gone-id\n" +
		"- id: x.fill3\n  module: dev\n  group: g\n  title: T\n  scope: root\n  paths: [\"/Library/Caches/*\"]\n  risk: review\n  remove: trash\n  expected_owners: [root]\n"
	two := func(a, b string) string { return a + b + filler }
	if _, err := loadTie(two(mk("a", "installed-apps", "review", "app-id"), mk("b", "installed-apps", "review", "app-id"))); !errors.Is(err, ErrOverlap) {
		t.Errorf("app-id twice: %v", err)
	}
	if _, err := loadTie(two(mk("a", "leftovers", "never-auto", "gone-id"), mk("b", "leftovers", "never-auto", "gone-id"))); !errors.Is(err, ErrOverlap) {
		t.Errorf("gone-id twice: %v", err)
	}
	if _, err := loadTie(two(mk("a", "installed-apps", "review", "app-id"), mk("b", "leftovers", "never-auto", "gone-id"))); err != nil {
		t.Errorf("an installed id and a gone id: %v", err)
	}
	plain := "- id: x.c\n  module: dev\n  group: g\n  title: T\n  scope: root\n  paths: [\"/Library/LaunchDaemons/*.plist\"]\n  risk: review\n  remove: trash\n  expected_owners: [root]\n"
	if _, err := loadTie(two(mk("a", "installed-apps", "review", "app-id"), plain)); !errors.Is(err, ErrOverlap) {
		t.Errorf("a tied and an untied entry: %v", err)
	}
}
