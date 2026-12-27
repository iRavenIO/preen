package updates

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppUpdateFeed(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"generic": {"provider: generic\nurl: https://example.com/dl/\n", "https://example.com/dl/latest-mac.yml"},
		"github": {"owner: acme\nrepo: app\nprovider: github\nupdaterCacheDirName: app-updater\n",
			"https://github.com/acme/app/releases/latest/download/latest-mac.yml"},
		"http":         {"provider: generic\nurl: http://example.com\n", ""},
		"private repo": {"provider: github\nowner: a\nrepo: b\nprivate: true\n", ""},
		"other":        {"provider: s3\nbucket: x\n", ""},
		"unknown key":  {"provider: generic\nurl: https://example.com\ntoken: abc\n", ""},
		"anchor":       {"provider: &a generic\nurl: https://example.com\n", ""},
		"alias":        {"provider: generic\nurl: *a\n", ""},
		"nested":       {"provider: generic\nurl:\n  - https://example.com\n", ""},
		"twice":        {"provider: generic\nurl: https://a.com\nurl: https://b.com\n", ""},
		"user":         {"provider: generic\nurl: https://u:p@example.com\n", ""},
		"path escape":  {"provider: github\nowner: ..\nrepo: b\n", ""},
		"huge":         {"provider: generic\nurl: https://example.com\n#" + strings.Repeat("x", maxAppUpdate), ""},
	} {
		got, ok := appUpdateFeed([]byte(c.in))
		if got != c.want && ok || ok != (c.want != "") {
			t.Errorf("%s: %q %v", name, got, ok)
		}
	}
}

func TestElectronAppsAreToldAndNeverOfferedForInstall(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/new/latest-mac.yml":
			io.WriteString(w, "version: 2.0.0\npath: a.zip\nsha512: x\n")
		case "/old/latest-mac.yml":
			io.WriteString(w, "version: 1.0.0\n")
		case "/pre/latest-mac.yml":
			io.WriteString(w, "version: 2.0.0-beta.1\n")
		default:
			http.NotFound(w, r)
		}
	})
	m := newMac(t)
	add := func(name, feed string) {
		m.add(name+".app", "CFBundleIdentifier", "com.example."+name, "CFBundleShortVersionString", "1.0.0")
		m.write(filepath.Join(m.apps, name+".app", "Contents", "Resources", "app-update.yml"), "provider: generic\nurl: "+feed+"\n")
	}
	add("new", base+"/new")
	add("old", base+"/old")
	add("pre", base+"/pre")
	add("local", "https://127.0.0.1/x")
	m.sparkle("both", "9", base+"/none")
	m.write(filepath.Join(m.apps, "both.app", "Contents", "Resources", "app-update.yml"), "provider: generic\nurl: "+base+"/new\n")
	list, err := check(t.Context(), c, m.system(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]State{"new": StateOwnUpdater, "old": StateCurrent, "pre": StateFailed, "local": StateFailed, "both": StateFailed}
	for _, r := range list.Apps {
		if r.State != want[r.Name] {
			t.Errorf("%s: %s, want %s", r.Name, r.State, want[r.Name])
		}
		if r.Name == "both" && r.Source != SourceSparkle {
			t.Error("the Sparkle feed is the one that counts")
		}
		if r.Release != nil && (r.Release.Archive != "" || r.State == StateNewer) {
			t.Errorf("%s: something to install: %+v", r.Name, r.Release)
		}
	}
}
