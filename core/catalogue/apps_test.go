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
    forms: [{form: id-suffix, suffix: .plist}, {form: id-dot-plist-prefix}]
    leftovers: true
`

const goodProtected = `protected:
  - {id: com.example.Vault, kind: password-manager}
  - {id: com.example.tunnel, kind: vpn}
never_leftover:
  ids: [org.example.Tool]
  prefixes: [com.apple., homebrew.mxcl.]
`

// refuseMail is a CheckParent that refuses what the real rules refuse for the
// folders the tests name.
func refuseMail() Options {
	o := allowAll()
	o.CheckParent = func(p string) error {
		if strings.Contains(p, "/Library/Mail") {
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
	if locs[1].Leftovers || !reflect.DeepEqual(locs[3].Forms, []AppForm{{Kind: FormIDSuffix, Suffix: ".plist"}, {Kind: FormIDDotPlistPrefix}}) {
		t.Errorf("rows %+v / %+v", locs[1], locs[3])
	}
	// The copies share nothing with the catalogue.
	locs[2].Forms[0].Suffix = "changed"
	if again := c.AppLocations(); again[2].Forms[0].Suffix != ".savedState" {
		t.Error("AppLocations returned shared storage")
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

func TestAppFilesAreOptional(t *testing.T) {
	// Without the files, the tables are empty and a described module that no
	// entry uses is still refused.
	c, err := Load(one(map[string]string{"a.yaml": entry("x.del", "~/a/b")}), allowAll())
	if err != nil {
		t.Fatal(err)
	}
	if len(c.AppLocations()) != 0 || len(c.ProtectedApps()) != 0 || c.NeverLeftover("com.apple.x") {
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
	for _, f := range badFixtures(t, "bad-app-locations", 18) {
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
	for _, f := range badFixtures(t, "bad-protected-apps", 11) {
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
