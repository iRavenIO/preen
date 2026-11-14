package catalogue

import (
	"errors"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

// appDesc describes the applications module the way the built-in catalogue
// does: groups and no entries.
const appDesc = `modules:
  - id: applications
    title: Applications
    summary: Test module.
    ready: false
groups:
  - id: installed-apps
    title: Installed apps
    module: applications
  - id: leftovers
    title: Leftovers
    module: applications
`

const goodLocations = `locations:
  - location: ~/Library/Application Support
    part: support
    forms: [{form: id}, {form: name}]
    leftovers: true
  - location: ~/Library/Caches
    part: caches
    forms: [{form: id}]
  - location: ~/Library/Saved Application State
    part: saved-state
    forms: [{form: id-suffix, suffix: .savedState}]
    leftovers: true
  - location: ~/Library/LaunchAgents
    part: launch-agent
    forms: [{form: id-suffix, suffix: .plist}]
    leftovers: false
`

const goodProtected = `protected:
  - {id: com.example.Vault, kind: password-manager}
  - {id: com.example.tunnel, kind: vpn}
never_leftover:
  ids: [org.example.Tool]
  prefixes: [com.apple., homebrew.mxcl.]
generic:
  ids: [com.github.Electron]
  prefixes: [com.example.]
`

// refuseMail is a CheckParent that refuses what the real rules refuse for the
// folders the tests name.
func refuseMail() Options {
	o := allowAll()
	o.CheckParent = func(p string) error {
		if l := strings.ToLower(p); strings.Contains(l, "/library/mail") || strings.Contains(l, "/library/preferences") {
			return errors.New("refused: protected")
		}
		return nil
	}
	return o
}

func loadApp(desc, locations, protected string) (*Catalogue, error) {
	m := fstest.MapFS{descFile: &fstest.MapFile{Data: []byte(desc)}}
	if locations != "" {
		m[appLocationsFile] = &fstest.MapFile{Data: []byte(locations)}
	}
	if protected != "" {
		m[protectedAppsFile] = &fstest.MapFile{Data: []byte(protected)}
	}
	return Load(m, refuseMail())
}

func TestAppTablesLoad(t *testing.T) {
	c, err := loadApp(appDesc, goodLocations, goodProtected)
	if err != nil {
		t.Fatal(err)
	}
	locs := c.AppLocations()
	if len(locs) != 4 {
		t.Fatalf("got %d locations", len(locs))
	}
	want := AppLocation{Location: "~/Library/Saved Application State", Part: PartSavedState,
		Forms: []AppForm{{Kind: FormIDSuffix, Suffix: ".savedState"}}, Leftovers: true}
	if !reflect.DeepEqual(locs[2], want) {
		t.Errorf("got %+v, want %+v", locs[2], want)
	}
	if locs[1].Leftovers || locs[3].Leftovers || !reflect.DeepEqual(locs[3].Forms, []AppForm{{Kind: FormIDSuffix, Suffix: ".plist"}}) {
		t.Errorf("rows %+v / %+v", locs[1], locs[3])
	}
	// The copies share nothing with the catalogue.
	locs[2].Forms[0].Suffix = "changed"
	if again := c.AppLocations(); again[2].Forms[0].Suffix != ".savedState" {
		t.Error("AppLocations returned shared storage")
	}
}

const preferencesRow = `  - location: ~/Library/Preferences
    part: preferences
    forms: [{form: id-suffix, suffix: .plist}]
    leftovers: true
`

// The preferences row is the one protected location the loader accepts, and
// only in exactly this shape. The test's CheckParent refuses the folder, as
// the real one does, so loading it shows the check is skipped for it.
func TestPreferencesRowIsTheOneException(t *testing.T) {
	c, err := loadApp(appDesc, goodLocations+preferencesRow, goodProtected)
	if err != nil {
		t.Fatal(err)
	}
	locs := c.AppLocations()
	got := locs[len(locs)-1]
	want := AppLocation{Location: PreferencesLocation, Part: PartPreferences,
		Forms: []AppForm{{Kind: FormIDSuffix, Suffix: ".plist"}}, Leftovers: true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	// The leftover flag is not part of the exception.
	off := strings.Replace(preferencesRow, "leftovers: true", "leftovers: false", 1)
	if _, err := loadApp(appDesc, goodLocations+off, goodProtected); err != nil {
		t.Errorf("leftovers false: %v", err)
	}
	// Any other protected location is still refused, with whatever part.
	for _, loc := range []string{"~/Library/Mail", "~/Library/Preferences/ByHost", "~/Library/preferences"} {
		for _, part := range []string{"support", "preferences"} {
			row := "locations:\n  - location: " + loc + "\n    part: " + part + "\n    forms: [{form: id-suffix, suffix: .plist}]\n"
			if c, err := loadApp(appDesc, row, ""); c != nil || !errors.Is(err, ErrApps) {
				t.Errorf("%s with part %s: got %v, %v; want a refusal", loc, part, c, err)
			}
		}
	}
}

func TestProtectedAndNeverLeftover(t *testing.T) {
	c, err := loadApp(appDesc, goodLocations, goodProtected)
	if err != nil {
		t.Fatal(err)
	}
	for id, kind := range map[string]string{"com.example.vault": "password-manager", "COM.EXAMPLE.TUNNEL": "vpn"} {
		if k, ok := c.ProtectedApp(id); !ok || k != kind {
			t.Errorf("ProtectedApp(%q) = %q, %v; want %q", id, k, ok, kind)
		}
	}
	if k, ok := c.ProtectedApp("com.example.other"); ok || k != "" {
		t.Errorf("unlisted id is protected: %q", k)
	}
	if got := c.ProtectedApps(); len(got) != 2 || got[0].ID != "com.example.Vault" {
		t.Errorf("ProtectedApps = %+v", got)
	}
	for id, want := range map[string]bool{
		"org.example.tool":         true,
		"ORG.EXAMPLE.TOOL":         true,
		"com.apple.Safari":         true,
		"COM.APPLE.dt.Xcode":       true,
		"homebrew.mxcl.postgresql": true,
		"com.applesauce.app":       false, // a prefix ends at a dot
		"com.apple":                false,
		"org.example.tool.extra":   false, // an exact id is not a prefix
		"com.example.vault":        false,
	} {
		if got := c.NeverLeftover(id); got != want {
			t.Errorf("NeverLeftover(%q) = %v, want %v", id, got, want)
		}
	}
}

func TestGenericID(t *testing.T) {
	c, err := loadApp(appDesc, goodLocations, goodProtected)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{
		"com.github.Electron":       true,
		"COM.GITHUB.ELECTRON":       true,
		"com.example.myapp":         true,
		"Com.Example.Other":         true,
		"com.github.Electron.extra": false, // an exact id is not a prefix
		"com.exampleco.app":         false, // a prefix ends at a dot
		"com.apple.Safari":          false,
	} {
		if got := c.GenericID(id); got != want {
			t.Errorf("GenericID(%q) = %v, want %v", id, got, want)
		}
	}
	// A list with only prefixes, or no ids key at all, loads.
	for _, body := range []string{"generic:\n  prefixes: [com.example.]\n", "generic:\n  ids: []\n", "generic: {}\n"} {
		if _, err := loadApp(appDesc, goodLocations, body); err != nil {
			t.Errorf("%q: %v", body, err)
		}
	}
}

func TestAppFilesAreOptional(t *testing.T) {
	// Without the files, the tables are empty and a described module that no
	// entry uses is still refused.
	c, err := Load(one(map[string]string{"a.yaml": entry("x.del", "~/a/b")}), allowAll())
	if err != nil {
		t.Fatal(err)
	}
	if len(c.AppLocations()) != 0 || len(c.ProtectedApps()) != 0 || c.NeverLeftover("com.apple.x") || c.GenericID("com.example.x") {
		t.Error("a catalogue without the files has app data")
	}
	// Only one of the two files.
	if _, err := loadApp(appDesc, goodLocations, ""); err != nil {
		t.Errorf("locations only: %v", err)
	}
	if _, err := loadApp(appDesc, "", goodProtected); err == nil || !errors.Is(err, ErrDescribe) {
		t.Errorf("groups without a table or entries: got %v, want ErrDescribe", err)
	}
}

func TestAppGroupsNeedNoEntriesOnlyWithATable(t *testing.T) {
	if _, err := loadApp(appDesc, goodLocations, ""); err != nil {
		t.Fatal(err)
	}
	// The exception is for the applications module alone.
	other := strings.ReplaceAll(appDesc, "applications", "other")
	if _, err := loadApp(other, goodLocations, ""); !errors.Is(err, ErrDescribe) {
		t.Errorf("got %v, want ErrDescribe", err)
	}
	// An empty table is no table.
	if _, err := loadApp(appDesc, "locations: []\n", ""); !errors.Is(err, ErrDescribe) {
		t.Errorf("empty table: got %v, want ErrDescribe", err)
	}
}

func badFixtures(t *testing.T, dir string, n int) []string {
	t.Helper()
	files, err := filepath.Glob("testdata/" + dir + "/*.yaml")
	if err != nil || len(files) != n {
		t.Fatalf("%d files in %s, want %d (%v)", len(files), dir, n, err)
	}
	return files
}

func TestBadAppLocationFiles(t *testing.T) {
	for _, f := range badFixtures(t, "bad-app-locations", 29) {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		t.Run(name, func(t *testing.T) {
			want := ErrApps
			if name == "unknown-key" {
				want = ErrDecode
			}
			c, err := loadApp(appDesc, readFile(t, "bad-app-locations/"+name+".yaml"), "")
			if c != nil || !errors.Is(err, want) {
				t.Fatalf("got %v, %v; want %v and no catalogue", c, err, want)
			}
		})
	}
}

func TestBadProtectedAppFiles(t *testing.T) {
	for _, f := range badFixtures(t, "bad-protected-apps", 17) {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		t.Run(name, func(t *testing.T) {
			want := ErrApps
			if strings.HasSuffix(name, "unknown-key") {
				want = ErrDecode
			}
			c, err := loadApp(appDesc, goodLocations, readFile(t, "bad-protected-apps/"+name+".yaml"))
			if c != nil || !errors.Is(err, want) {
				t.Fatalf("got %v, %v; want %v and no catalogue", c, err, want)
			}
		})
	}
}

func TestAppFilesAreNotEntryFiles(t *testing.T) {
	m := fstest.MapFS{
		descFile:          &fstest.MapFile{Data: []byte(appDesc)},
		appLocationsFile:  &fstest.MapFile{Data: []byte(goodLocations)},
		protectedAppsFile: &fstest.MapFile{Data: []byte(goodProtected)},
	}
	names, err := yamlNames(fs.FS(m))
	if err != nil || len(names) != 0 {
		t.Fatalf("yamlNames = %v, %v", names, err)
	}
}

func TestHoldsNeverAutoWildcards(t *testing.T) {
	mk := func(id, title, risk string, paths ...string) string {
		e := entry(id, paths...)
		e = strings.Replace(e, "title: T", "title: "+title, 1)
		return strings.Replace(e, "risk: safe\n  remove: delete", "risk: "+risk+"\n  remove: trash", 1)
	}
	text := mk("a.one", "Literal", "never-auto", "~/Library/Containers/com.a/Data/Big.raw") +
		mk("a.two", "Wild", "never-auto", "~/Library/Containers/*/Data/Models/*") +
		mk("a.three", "Wild tail", "never-auto", "~/Library/App*/Thing/*") +
		mk("a.four", "Deep", "never-auto", "~/.cache/m/*/x", "~/other/place/here") +
		mk("a.five", "Review only", "review", "~/Library/Containers/com.a/Data/Other") +
		mk("a.dup", "Wild", "never-auto", "~/Library/Containers/*/Data/Scratch/*")
	c := mustLoad(t, text)
	for rel, want := range map[string][]string{
		"~/Library/Containers/com.a":                  {"Literal", "Wild"},
		"~/Library/Containers/com.b":                  {"Wild"},
		"~/Library/Containers":                        {"Literal", "Wild"},
		"~/Library/Containers/com.a/Data":             {"Literal", "Wild"},
		"~/Library/Containers/com.a/Data/Models":      {"Wild"},
		"~/Library/Containers/com.a/Data/Models/m1":   nil, // the pattern's own depth
		"~/Library/Containers/com.a/Data/Models/m1/x": nil, // the pattern's own depth
		"~/Library/Containers/com.a/Data/Big.raw":     nil, // the item itself
		"~/Library/Application Support/Thing":         {"Wild tail"},
		"~/Library/Application Support/Other":         nil,
		"~/Library/Applications":                      {"Wild tail"},
		"~/.cache/m":                                  {"Deep"},
		"~/.cache/m/model1":                           {"Deep"},
		"~/other":                                     {"Deep"},
		"~/other/place/here":                          nil,
		"~/Documents":                                 nil,
		"~/Library/Containers/COM.A":                  {"Literal", "Wild"}, // case is ignored
	} {
		if got := c.HoldsNeverAuto(rel); !reflect.DeepEqual(got, want) && !(len(got) == 0 && len(want) == 0) {
			t.Errorf("HoldsNeverAuto(%q) = %v, want %v", rel, got, want)
		}
	}
	// A path that is not clean is treated as the whole home.
	want := []string{"Deep", "Literal", "Wild", "Wild tail"}
	for _, rel := range []string{"~", "/etc", "~/a/../b", "~/a//b", ""} {
		if got := c.HoldsNeverAuto(rel); !reflect.DeepEqual(got, want) {
			t.Errorf("HoldsNeverAuto(%q) = %v, want %v", rel, got, want)
		}
	}
	// Entries without path patterns are ignored.
	if got := (&Catalogue{}).HoldsNeverAuto("~/a/b"); len(got) != 0 {
		t.Errorf("empty catalogue: %v", got)
	}
}
