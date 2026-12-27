package catalogue

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fixture says which relative paths an entry must claim and which it must
// not. A "no" path maps to the id of the entry that does claim it, or to ""
// when nothing does. Every parent folder that some other entry claims must be
// listed, because the walk compares the full map.
type fixture struct {
	yes []string
	no  map[string]string
}

const (
	caches = "cleanup.user-caches"
	logs   = "cleanup.user-logs"
	mailDl = "Library/Containers/com.apple.mail/Data/Library/Mail Downloads"
	backup = "Library/Application Support/MobileSync/Backup"

	claudeDir = "Library/Application Support/Claude"
)

var fixtures = map[string]fixture{
	// Source entries claim no path: their items are found by code.
	"cleanup.mail-attachments":   {},
	"cleanup.language-files":     {},
	"cleanup.broken-preferences": {},
	"cleanup.photos-caches":      {},
	"cleanup.user-caches": {
		yes: []string{"Library/Caches/Google", "Library/Caches/JetBrains", "Library/Caches/com.apple.dt.Xcode", "Library/Caches/Homebrew", "Library/Caches/Mozilla"},
		no: map[string]string{
			"Library/Caches/Google/Chrome":              "browser.chrome-cache",
			"Library/Caches/Google/Chrome-headless":     "",
			"Library/Caches/com.apple.Safari":           "browser.safari-cache",
			"Library/Caches/Firefox":                    "browser.firefox-cache",
			"Library/Caches/JetBrains/Idea2024.1":       "cleanup.user-caches.jetbrains",
			"Library/Caches/Google/AndroidStudio2024.1": "cleanup.user-caches.android-studio",
			"Library/Caches/pypoetry":                   "cleanup.user-caches.poetry",
			"Library/Logs/x":                            logs,
			"Library/Mail/x":                            "",
		},
	},
	"cleanup.user-caches.jetbrains": {
		yes: []string{"Library/Caches/JetBrains/Idea2024.1", "Library/Caches/JetBrains/PyCharm2024.1"},
		no: map[string]string{
			"Library/Caches/JetBrains":                         caches,
			"Library/Caches/JetBrains/Idea2024.1/LocalHistory": "",
		},
	},
	"cleanup.user-caches.android-studio": {
		yes: []string{"Library/Caches/Google/AndroidStudio2024.1", "Library/Caches/Google/AndroidStudioPreview2025.1"},
		no:  map[string]string{"Library/Caches/Google": caches},
	},
	"cleanup.user-caches.poetry": {
		yes: []string{"Library/Caches/pypoetry"},
		no:  map[string]string{"Library/Caches/pypoetry/virtualenvs": ""},
	},
	"cleanup.user-logs": {
		yes: []string{"Library/Logs/Foo", "Library/Logs/DiagnosticReports", "Library/Logs/CrashReporter"},
		no: map[string]string{
			"Library/Logs/DiagnosticReports/a.ips":      "cleanup.crash-reports.diagnostic",
			"Library/Logs/CrashReporter/DiagnosticLogs": "cleanup.crash-reports.crashreporter",
			"Library/Logs/Foo/bar":                      "",
			"Library/Caches/x":                          caches,
		},
	},
	"cleanup.crash-reports.diagnostic": {
		yes: []string{"Library/Logs/DiagnosticReports/a.ips", "Library/Logs/DiagnosticReports/Retired"},
		no: map[string]string{
			"Library/Logs/DiagnosticReports":               logs,
			"Library/Logs/DiagnosticReports/Retired/b.ips": "",
			"Library/Logs/Other.ips":                       logs,
		},
	},
	"cleanup.crash-reports.crashreporter": {
		yes: []string{"Library/Logs/CrashReporter/DiagnosticLogs", "Library/Logs/CrashReporter/x.crash"},
		no: map[string]string{
			"Library/Logs/CrashReporter":                        logs,
			"Library/Logs/CrashReporter/DiagnosticLogs/y.crash": "",
		},
	},
	"browser.safari-cache": {
		yes: []string{"Library/Caches/com.apple.Safari"},
		no: map[string]string{
			"Library/Caches/com.apple.Safari.SafeBrowsing": caches,
			"Library/Caches/com.apple.Safari/x":            "",
		},
	},
	"browser.chrome-cache": {
		yes: []string{"Library/Caches/Google/Chrome"},
		no: map[string]string{
			"Library/Caches/Google":                 caches,
			"Library/Caches/Google/Chrome/Default":  "",
			"Library/Caches/Google/Chrome-headless": "",
		},
	},
	"browser.firefox-cache": {
		yes: []string{"Library/Caches/Firefox"},
		no: map[string]string{
			"Library/Caches/Firefox/Profiles": "",
			"Library/Caches/Mozilla":          caches,
		},
	},
	"browser.edge-cache": {
		yes: []string{"Library/Caches/Microsoft Edge"},
		no: map[string]string{
			"Library/Caches/Microsoft":              caches,
			"Library/Caches/Microsoft Edge/Default": "",
		},
	},
	"browser.brave-cache": {
		yes: []string{"Library/Caches/BraveSoftware/Brave-Browser"},
		no: map[string]string{
			"Library/Caches/BraveSoftware":                    caches,
			"Library/Caches/BraveSoftware/Brave-Browser-Beta": "",
		},
	},
	"browser.arc-cache": {
		yes: []string{"Library/Caches/company.thebrowser.Browser"},
		no: map[string]string{
			"Library/Caches/company.thebrowser.Browser.helper": caches,
			"Library/Caches/company.thebrowser.Browser/x":      "",
		},
	},
	"browser.vivaldi-cache": {
		yes: []string{"Library/Caches/Vivaldi"},
		no:  map[string]string{"Library/Caches/Vivaldi/Default": ""},
	},
	"browser.opera-cache": {
		yes: []string{"Library/Caches/com.operasoftware.Opera"},
		no:  map[string]string{"Library/Caches/com.operasoftware.OperaGX": caches},
	},
	"cleanup.trash": {
		yes: []string{".Trash/a.txt", ".Trash/old folder"},
		no:  map[string]string{".Trash/old folder/x": ""},
	},
	"cleanup.installers": {
		yes: []string{"Downloads/a.dmg", "Downloads/b.pkg", "Downloads/c.iso", "Downloads/d.xip", "Downloads/Setup.DMG"},
		no: map[string]string{
			"Downloads/a.pdf":      "",
			"Downloads/a.dmg.part": "",
			"Downloads/sub/a.dmg":  "",
			"Documents/a.dmg":      "",
		},
	},
	"cleanup.mail-downloads": {
		yes: []string{mailDl + "/x.pdf", mailDl + "/ABC"},
		no: map[string]string{
			mailDl + "/ABC/y.pdf": "",
			"Library/Containers/com.apple.mail/Data/Library/Other/x": "",
		},
	},
	"cleanup.user-caches.claude-app": {
		yes: []string{claudeDir + "/Cache.noindex", claudeDir + "/Code Cache", claudeDir + "/GPUCache", claudeDir + "/GraphiteDawnCache", claudeDir + "/Shared Dictionary"},
		no: map[string]string{
			claudeDir + "/Code Cache/js":          "",
			claudeDir + "/Local Storage":          "",
			claudeDir + "/Cookies":                "",
			claudeDir + "/claude-code-sessions/x": "",
		},
	},
	"cleanup.ios-backups": {
		yes: []string{backup + "/00008030-0001"},
		no: map[string]string{
			backup + "/00008030-0001/Info.plist":       "",
			"Library/Application Support/MobileSync/x": "",
		},
	},
}

func builtin(t *testing.T) *Catalogue {
	t.Helper()
	c, err := Builtin(allowAll())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (f fixture) expected(id string) map[string]string {
	m := map[string]string{}
	for _, p := range f.yes {
		m[p] = id
	}
	for p, who := range f.no {
		if who != "" {
			m[p] = who
		}
	}
	return m
}

// build creates the paths as files under root; a path with something below it
// becomes a folder.
func build(t *testing.T, root string, rels []string) {
	t.Helper()
	dirs := map[string]bool{}
	for _, r := range rels {
		for d := filepath.ToSlash(filepath.Dir(r)); d != "."; d = filepath.ToSlash(filepath.Dir(d)) {
			dirs[d] = true
		}
	}
	for _, r := range rels {
		full := filepath.Join(root, filepath.FromSlash(r))
		if dirs[r] {
			if err := os.MkdirAll(full, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// walkClaims walks root and returns path to claiming entry id.
func walkClaims(t *testing.T, c *Catalogue, root string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if rel == "." {
			return nil
		}
		if e, ok := c.Claim(strings.Split(filepath.ToSlash(rel), "/")); ok {
			got[filepath.ToSlash(rel)] = e.ID
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func keys(f fixture) []string {
	out := append([]string(nil), f.yes...)
	for p := range f.no {
		out = append(out, p)
	}
	return out
}

func TestBuiltinCoversGroups(t *testing.T) {
	c := builtin(t)
	groups := map[string]bool{}
	for _, e := range c.Module("cleanup") {
		groups[e.Group] = true
	}
	for _, g := range []string{"user-caches", "user-logs", "crash-reports", "browser-caches", "trash", "installers", "mail-downloads", "ios-backups"} {
		if !groups[g] {
			t.Errorf("group %q has no entry", g)
		}
	}
}

func TestEveryEntryHasFixture(t *testing.T) {
	c := builtin(t)
	// The fixtures are Cleanup's. The entries of the later modules are covered
	// by TestToolModuleEntriesClaimTheirOwnPaths.
	for _, e := range c.Module("cleanup") {
		if _, ok := fixtures[e.ID]; !ok {
			t.Errorf("entry %q has no fixture", e.ID)
		}
	}
	for id := range fixtures {
		if _, ok := c.Entry(id); !ok {
			t.Errorf("fixture %q has no entry", id)
		}
	}
}

func TestEntryFixturesClaim(t *testing.T) {
	c := builtin(t)
	for id, f := range fixtures {
		t.Run(id, func(t *testing.T) {
			for _, p := range f.yes {
				e, ok := c.Claim(strings.Split(p, "/"))
				if !ok || e.ID != id {
					t.Errorf("%s: claimed by %q (%v), want %q", p, e.ID, ok, id)
				}
			}
			for p, who := range f.no {
				e, ok := c.Claim(strings.Split(p, "/"))
				if who == "" && ok {
					t.Errorf("%s: claimed by %q, want nobody", p, e.ID)
				}
				if who != "" && (!ok || e.ID != who) {
					t.Errorf("%s: claimed by %q (%v), want %q", p, e.ID, ok, who)
				}
				if ok && e.ID == id {
					t.Errorf("%s: must not be claimed by %q", p, id)
				}
			}
		})
	}
}

func TestEntryFixtureTrees(t *testing.T) {
	c := builtin(t)
	for id, f := range fixtures {
		t.Run(id, func(t *testing.T) {
			root := t.TempDir()
			build(t, root, keys(f))
			got := walkClaims(t, c, root)
			if want := f.expected(id); !reflect.DeepEqual(got, want) {
				t.Errorf("claims differ\n got: %v\nwant: %v", got, want)
			}
		})
	}
}

// All fixtures in one tree: no entry may grab a path that belongs to another.
func TestFixtureTreesTogether(t *testing.T) {
	c := builtin(t)
	root := t.TempDir()
	want := map[string]string{}
	var rels []string
	for id, f := range fixtures {
		rels = append(rels, keys(f)...)
		for p, who := range f.expected(id) {
			if prev, dup := want[p]; dup && prev != who {
				t.Fatalf("fixtures disagree on %s: %s and %s", p, prev, who)
			}
			want[p] = who
		}
	}
	build(t, root, rels)
	if got := walkClaims(t, c, root); !reflect.DeepEqual(got, want) {
		t.Errorf("claims differ\n got: %v\nwant: %v", got, want)
	}
}

func TestNeverClaimed(t *testing.T) {
	c := builtin(t)
	for _, p := range []string{
		"Library/Mail/x", "Library/Mail/V10/x", ".ssh/id_ed25519", "Documents/a.dmg",
		"Library/Keychains/login.keychain-db", "Library/Preferences/a.plist",
		"Pictures/Photos Library.photoslibrary/x", "Library/Application Support/preen/x",
	} {
		if e, ok := c.Claim(strings.Split(p, "/")); ok {
			t.Errorf("%s is claimed by %q", p, e.ID)
		}
	}
}

func TestClaimIgnoresCase(t *testing.T) {
	c := builtin(t)
	for p, id := range map[string]string{
		"library/caches/google/chrome": "browser.chrome-cache",
		"Downloads/SETUP.DMG":          "cleanup.installers",
		"LIBRARY/CACHES/Homebrew":      caches,
	} {
		if e, ok := c.Claim(strings.Split(p, "/")); !ok || e.ID != id {
			t.Errorf("%s: claimed by %q (%v), want %q", p, e.ID, ok, id)
		}
	}
}

func TestBuiltinPolicy(t *testing.T) {
	c := builtin(t)
	for _, e := range c.Entries() {
		switch e.Group {
		case "browser-caches":
			if len(e.Owners) == 0 || e.Risk != RiskSafe {
				t.Errorf("%s: browser entry needs owners and risk safe", e.ID)
			}
		case "installers":
			if e.Kind != KindFile || e.MinAgeDays != 30 || e.Remove != RemoveTrash {
				t.Errorf("%s: installers must be old files moved to the Trash", e.ID)
			}
		case "ios-backups":
			if e.Kind != KindDir || e.Risk != RiskNeverAuto {
				t.Errorf("%s: backups must be never-auto folders", e.ID)
			}
		}
	}
	fx, _ := c.Entry("browser.firefox-cache")
	if !reflect.DeepEqual(fx.Owners, []string{"org.mozilla.firefox", "org.mozilla.firefoxdeveloperedition", "org.mozilla.nightly"}) {
		t.Errorf("firefox owners = %v", fx.Owners)
	}
}
