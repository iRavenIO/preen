//go:build preentest

package scanner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
)

// appsNow is the time every applications test scans at.
var appsNow = time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)

const containerMeta = ".com.apple.containermanagerd.metadata.plist"

// appsFix is a fake home with a fake system root beside it, the app folders
// made, every seam of the app index at its test default, and the built-in
// catalogue loaded against the fake home. No test of the module reads the real
// /Applications, Launch Services, Spotlight or the process list.
type appsFix struct {
	t    *testing.T
	home string
	root string // the fake /Applications
	sys  string // the fake /System/Applications
	cat  *catalogue.Catalogue
}

func newAppsFix(t *testing.T) *appsFix {
	t.Helper()
	home := fakeHome(t)
	t.Cleanup(paths.SetSystemRootForTest(t.TempDir()))
	t.Cleanup(apps.SetLaunchServicesForTest(nil))
	t.Cleanup(apps.SetLastOpenedForTest(nil))
	t.Cleanup(apps.SetRunningIDsForTest(nil))
	t.Cleanup(apps.SetWritableForTest(nil))
	t.Cleanup(apps.SetFileFlagsForTest(nil))
	t.Cleanup(apps.SetVolumeForTest(nil))
	rs, err := apps.Roots()
	if err != nil {
		t.Fatal(err)
	}
	f := &appsFix{t: t, home: home, cat: builtin(t)}
	for _, r := range rs {
		if err := os.MkdirAll(r.Path, 0o755); err != nil {
			t.Fatal(err)
		}
		switch r.Name {
		case apps.RootApplications:
			f.root = r.Path
		case apps.RootSystemApps:
			f.sys = r.Path
		}
	}
	return f
}

// plistXML is the Info.plist of a test bundle.
func plistXML(id, name string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>`)
	fmt.Fprintf(&b, "<key>CFBundleIdentifier</key><string>%s</string>", id)
	if name != "" {
		fmt.Fprintf(&b, "<key>CFBundleName</key><string>%s</string>", name)
	}
	b.WriteString("</dict></plist>\n")
	return b.String()
}

func putText(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// app makes the bundle name.app, whose own folder name is its name, below dir
// (the fake /Applications when dir is empty) and returns its path.
func (f *appsFix) app(dir, name, id string) string {
	f.t.Helper()
	if dir == "" {
		dir = f.root
	}
	p := filepath.Join(dir, name+".app")
	putText(f.t, filepath.Join(p, "Contents", "Info.plist"), plistXML(id, name))
	return p
}

// nested makes a bundle with an id inside an app.
func (f *appsFix) nested(appPath, rel, id string) {
	f.t.Helper()
	putText(f.t, filepath.Join(appPath, rel, "Contents", "Info.plist"), plistXML(id, ""))
}

// data makes a folder of the home with one small file in it.
func (f *appsFix) data(rel string) string {
	f.t.Helper()
	p := filepath.Join(f.home, rel)
	mkfile(f.t, filepath.Join(p, "data"), 4096)
	return p
}

// age gives a folder tree one modification time.
func (f *appsFix) age(rel string, daysAgo float64) {
	f.t.Helper()
	ageTree(f.t, filepath.Join(f.home, rel), appsNow.Add(-time.Duration(daysAgo*24*float64(time.Hour))))
}

// container makes a container folder whose metadata names id.
func (f *appsFix) container(name, id string) string {
	f.t.Helper()
	// The payload must not be called data: on a case-insensitive volume it
	// would be the container's Data folder.
	p := filepath.Join(f.home, "Library/Containers", name)
	mkfile(f.t, filepath.Join(p, "payload.bin"), 4096)
	putText(f.t, filepath.Join(p, containerMeta),
		`<?xml version="1.0"?><plist version="1.0"><dict><key>MCMMetadataIdentifier</key><string>`+id+`</string></dict></plist>`)
	return p
}

func (f *appsFix) scanner() *Scanner {
	return &Scanner{Catalogue: f.cat, Now: func() time.Time { return appsNow }, Apps: apps.Build}
}

// scan runs the scan of the named modules and checks that it finished.
func (f *appsFix) scan(modules ...string) *Session {
	f.t.Helper()
	return f.scanWith(f.scanner(), modules...)
}

func (f *appsFix) scanWith(sc *Scanner, modules ...string) *Session {
	f.t.Helper()
	if len(modules) == 0 {
		modules = []string{"applications"}
	}
	s, err := sc.Scan(context.Background(), modules, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	if s.State() != Finished {
		f.t.Fatalf("state = %v", s.State())
	}
	return s
}

// byPath returns the items of a session that lie in the home, by their path
// below it. The bundles outside the home are not in it; see bundles.
func (f *appsFix) byPath(s *Session) map[string]Item {
	m := map[string]Item{}
	for _, it := range s.Items() {
		if it.RuleID == apps.RuleBundle {
			continue
		}
		r, err := filepath.Rel(f.home, it.Path)
		if err != nil {
			f.t.Fatal(err)
		}
		m[r] = it
	}
	return m
}

// item returns the item at a path below the home, or fails.
func (f *appsFix) item(s *Session, rel string) Item {
	f.t.Helper()
	m := f.byPath(s)
	it, ok := m[rel]
	if !ok {
		f.t.Fatalf("no item at %s; have %v", rel, keysOf(m))
	}
	return it
}

func keysOf(m map[string]Item) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// evidence makes the Application Scripts entry that shows an id once belonged
// to an app, old enough to be a leftover of its own. Without one the matcher
// holds a leftover candidate back.
func (f *appsFix) evidence(id string) {
	f.t.Helper()
	rel := "Library/Application Scripts/" + id
	f.data(rel)
	f.age(rel, 90)
}

// pref makes a preference file of the fake home.
func (f *appsFix) pref(name string) string {
	f.t.Helper()
	p := filepath.Join(f.home, "Library/Preferences", name)
	mkfile(f.t, p, 300)
	return p
}

// ageFile gives one file a modification time.
func (f *appsFix) ageFile(rel string, daysAgo float64) {
	f.t.Helper()
	touchAt(f.t, filepath.Join(f.home, rel), appsNow.Add(-time.Duration(daysAgo*24*float64(time.Hour))))
}

// bundles returns the bundle items of a session by the bundle's file name.
func bundles(s *Session) map[string]Item {
	m := map[string]Item{}
	for _, it := range s.Items() {
		if it.RuleID == apps.RuleBundle {
			m[filepath.Base(it.Path)] = it
		}
	}
	return m
}

// appPath returns the path the index gives the app called name.
func appPath(t *testing.T, name string) string {
	t.Helper()
	ix, err := apps.Build(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range ix.Apps() {
		if a.Name == name {
			return a.Path
		}
	}
	t.Fatalf("no app %q in the index", name)
	return ""
}
