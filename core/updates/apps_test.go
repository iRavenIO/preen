package updates

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/codesig"
)

var key = base64.StdEncoding.EncodeToString(make([]byte, 32))

// signer says Apple signed every bundle whose path holds "Real".
type signer struct{}

func (signer) Bundle(path string) (codesig.Facts, error) {
	if strings.Contains(path, "Real") {
		return codesig.Facts{Kind: codesig.Apple, Valid: true}, nil
	}
	return codesig.Facts{Kind: codesig.DeveloperID, Valid: true}, nil
}

// mac is made folders of apps.
type mac struct {
	t          *testing.T
	apps, home string
}

func newMac(t *testing.T) *mac {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := &mac{t: t, apps: filepath.Join(dir, "Applications"), home: filepath.Join(dir, "home", "Applications")}
	m.mkdir(m.apps)
	m.mkdir(m.home)
	return m
}

func (m *mac) roots() []apps.Root {
	return []apps.Root{{Name: apps.RootApplications, Path: m.apps}, {Name: apps.RootHomeApplications, Path: m.home}}
}

func (m *mac) mkdir(p string) {
	if err := os.MkdirAll(p, 0o755); err != nil {
		m.t.Fatal(err)
	}
}

func (m *mac) write(p, s string) {
	m.mkdir(filepath.Dir(p))
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		m.t.Fatal(err)
	}
}

func plist(pairs ...string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><plist version="1.0"><dict>`)
	for i := 0; i < len(pairs); i += 2 {
		b.WriteString("<key>" + pairs[i] + "</key><string>")
		xml.EscapeText(&b, []byte(pairs[i+1]))
		b.WriteString("</string>")
	}
	b.WriteString("</dict></plist>")
	return b.String()
}

// add makes an app at rel below /Applications with the pairs in its plist.
func (m *mac) add(rel string, pairs ...string) string {
	p := filepath.Join(m.apps, rel)
	m.write(filepath.Join(p, "Contents", "Info.plist"), plist(pairs...))
	return p
}

func (m *mac) list() (map[string]App, bool) {
	m.t.Helper()
	found, cut, err := listApps(m.t.Context(), m.roots(), signer{})
	if err != nil {
		m.t.Fatal(err)
	}
	out := map[string]App{}
	for _, a := range found {
		rel, _ := filepath.Rel(filepath.Dir(m.apps), a.Path)
		out[rel] = a
	}
	return out, cut
}

func TestListApps(t *testing.T) {
	m := newMac(t)
	full := []string{"CFBundleIdentifier", "com.example.one", "CFBundleName", "One", "CFBundleShortVersionString", "1.2",
		"CFBundleVersion", "42", "SUFeedURL", "https://feed.example.com/one", "SUPublicEDKey", key}
	one := m.add("One.app", full...)
	m.add("Folder/Two.app", "CFBundleIdentifier", "com.example.two")
	m.add("Folder/Deeper/Three.app", "CFBundleIdentifier", "com.example.three")
	m.write(filepath.Join(m.home, "Four.app", "Contents", "Info.plist"), plist("SUFeedURL", "http://feed.example.com/", "SUPublicEDKey", "short"))
	m.write(filepath.Join(m.home, "Folder", "Five.app", "Contents", "Info.plist"), plist())
	m.add("One.app/Contents/Helper.app", "CFBundleIdentifier", "com.example.helper")
	m.add("Store.app", "SUFeedURL", "https://feed.example.com/", "CFBundleIdentifier", "com.example.store")
	m.write(filepath.Join(m.apps, "Store.app", "Contents", "_MASReceipt", "receipt"), "x")
	m.add("Real Apple.app", "CFBundleIdentifier", "com.apple.Real")
	m.add("Claims.app", "CFBundleIdentifier", "com.apple.claims")
	m.add("Preen.app", "CFBundleIdentifier", "dev.koushamad.preen")
	m.add("Monitor.app", "CFBundleIdentifier", "dev.koushamad.PREEN.monitor")
	m.mkdir(filepath.Join(m.apps, "Empty.app"))
	m.add(".Hidden.app", "CFBundleIdentifier", "com.example.hidden")

	// Links: an app, a folder of apps, Contents, Info.plist, a receipt.
	elsewhere := filepath.Join(filepath.Dir(m.apps), "elsewhere")
	m.write(filepath.Join(elsewhere, "Out.app", "Contents", "Info.plist"), plist(full...))
	m.mkdir(filepath.Join(m.apps, "LinkContents.app"))
	m.mkdir(filepath.Join(m.apps, "LinkPlist.app", "Contents"))
	for link, to := range map[string]string{
		"Link.app":                            one,
		"LinkFolder":                          elsewhere,
		"LinkContents.app/Contents":           filepath.Join(elsewhere, "Out.app", "Contents"),
		"LinkPlist.app/Contents/Info.plist":   filepath.Join(elsewhere, "Out.app", "Contents", "Info.plist"),
		"Folder/Two.app/Contents/_MASReceipt": elsewhere,
	} {
		if err := os.Symlink(to, filepath.Join(m.apps, link)); err != nil {
			t.Fatal(err)
		}
	}

	got, cut := m.list()
	want := map[string]Source{
		"Applications/One.app": SourceSparkle, "Applications/Folder/Two.app": SourceNone,
		"home/Applications/Four.app": SourceSparkle, "Applications/Store.app": SourceStore,
		"Applications/Claims.app": SourceNone, "Applications/Empty.app": SourceNone,
		"Applications/LinkContents.app": SourceNone, "Applications/LinkPlist.app": SourceNone,
	}
	for rel, src := range want {
		if got[rel].Source != src {
			t.Errorf("%s: %+v, want %s", rel, got[rel], src)
		}
	}
	if len(got) != len(want) || cut {
		t.Errorf("%d apps, want %d: %v", len(got), len(want), got)
	}
	a := got["Applications/One.app"]
	wantOne := App{Path: one, Name: "One", BundleID: "com.example.one", Version: "1.2", Build: "42",
		Feed: "https://feed.example.com/one", PublicKey: key, Source: SourceSparkle}
	if a != wantOne {
		t.Errorf("%+v", a)
	}
	if f := got["home/Applications/Four.app"]; f.PublicKey != "" || f.Feed != "http://feed.example.com/" || f.Name != "Four" {
		t.Errorf("%+v", f)
	}
	for _, rel := range []string{"Applications/Empty.app", "Applications/LinkPlist.app"} {
		if got[rel].Feed != "" || got[rel].BundleID != "" {
			t.Errorf("%s: %+v", rel, got[rel])
		}
	}
}

func TestHostileInfo(t *testing.T) {
	m := newMac(t)
	m.add("Hostile.app", "CFBundleName", "a\nb\u202ec"+strings.Repeat("x", 1000),
		"CFBundleIdentifier", strings.Repeat("i", 1000), "CFBundleVersion", strings.Repeat("9", 1000),
		"SUFeedURL", "https://feed.example.com/"+strings.Repeat("a", maxURL))
	m.add("Lines.app", "SUFeedURL", "https://feed.example.com/\na", "SUPublicEDKey", key+"!")
	m.write(filepath.Join(m.apps, "Big.app", "Contents", "Info.plist"), plist("SUFeedURL", "https://a/", "x", strings.Repeat("a", maxInfo)))
	m.write(filepath.Join(m.apps, "Broken.app", "Contents", "Info.plist"), "<plist><dict>")
	m.write(filepath.Join(m.apps, "Types.app", "Contents", "Info.plist"), `<plist><dict><key>SUFeedURL</key><integer>1</integer><key>CFBundleName</key><array/></dict></plist>`)
	got, _ := m.list()
	h := got["Applications/Hostile.app"]
	if strings.ContainsAny(h.Name, "\n\u202e") || len(h.Name) > maxName || len(h.BundleID) != maxID || len(h.Build) != maxVersion || h.Feed != "" || h.Source != SourceSparkle {
		t.Errorf("%+v", h)
	}
	if l := got["Applications/Lines.app"]; l.Feed != "" || l.PublicKey != "" {
		t.Errorf("%+v", l)
	}
	for _, n := range []string{"Big", "Broken", "Types"} {
		if a := got["Applications/"+n+".app"]; a.Source != SourceNone || a.Name != n {
			t.Errorf("%s: %+v", n, a)
		}
	}
}

func TestListBoundAndCancel(t *testing.T) {
	m := newMac(t)
	for i := range MaxApps + 1 {
		m.mkdir(filepath.Join(m.apps, "App"+strconv.Itoa(i)+".app"))
	}
	if got, cut := m.list(); len(got) != MaxApps || !cut {
		t.Error(len(got), cut)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := listApps(ctx, m.roots(), signer{}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}
