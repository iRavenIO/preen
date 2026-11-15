//go:build preentest

package apps

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/catalogue"
)

// smPlist is an app Info.plist with SMPrivilegedExecutables naming the keys.
func smPlist(id string, keys ...string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>` + id + `</string>`)
	b.WriteString("<key>SMPrivilegedExecutables</key><dict>")
	for _, k := range keys {
		fmt.Fprintf(&b, "<key>%s</key><string>anchor apple</string>", k)
	}
	b.WriteString("</dict></dict></plist>\n")
	return b.String()
}

func jobPlist(label string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>Label</key><string>` + label + `</string></dict></plist>
`
}

func nestedSorted(a App) []string {
	out := append([]string(nil), a.NestedIDs...)
	sort.Strings(out)
	return out
}

func wantIDs(t *testing.T, a App, want ...string) {
	t.Helper()
	sort.Strings(want)
	if got := nestedSorted(a); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("carried ids %v, want %v", got, want)
	}
}

// Catches: SMPrivilegedExecutables is not read, so a helper of an installed
// app is taken for a leftover.
func TestCarriesSMPrivilegedExecutables(t *testing.T) {
	f := newFake(t)
	p := filepath.Join(f.apps, "Zoomish.app")
	write(t, filepath.Join(p, "Contents", "Info.plist"),
		smPlist("us.example.zoomish", "us.example.ZoomishDaemon", "us.example.ZoomishHelper", "not an id", "us.example.zoomishdaemon"))
	ix := f.build()
	a := find(t, ix, p)
	// "not an id" has no id shape and is ignored; the key that differs only in
	// case is a repeat.
	wantIDs(t, a, "us.example.ZoomishDaemon", "us.example.ZoomishHelper")
	if !ix.Complete() {
		t.Errorf("incomplete: %v", ix.Incomplete())
	}
	for _, id := range []string{"us.example.ZoomishDaemon", "US.EXAMPLE.ZOOMISHHELPER"} {
		if !ix.Installed(id) {
			t.Errorf("%s is not installed", id)
		}
	}
	if ix.Installed("not an id") {
		t.Error("a key without the shape of an id counts")
	}
}

// Catches: the wrapper form is not read for SMPrivilegedExecutables.
func TestCarriesSMPrivilegedExecutablesOfWrapperApp(t *testing.T) {
	f := newFake(t)
	p := filepath.Join(f.apps, "Phone Tool.app")
	write(t, filepath.Join(p, "Wrapper", "Phone Tool.app", "Info.plist"), smPlist("com.example.phonetool", "com.example.phonetool.helper"))
	ix := f.build()
	a := find(t, ix, p)
	if !a.Wrapper {
		t.Fatalf("not a wrapper app: %+v", a)
	}
	wantIDs(t, a, "com.example.phonetool.helper")
}

// Catches: the Label of a launchd plist, or its file name, is not taken.
func TestCarriesLaunchDaemonAndAgentLabelsAndNames(t *testing.T) {
	f := newFake(t)
	p := filepath.Join(f.apps, "Jobs.app")
	f.app(f.apps, "Jobs.app", "com.example.jobs")
	write(t, filepath.Join(p, "Contents", "Library", "LaunchDaemons", "com.example.jobs.file.plist"), jobPlist("com.example.jobs.label"))
	write(t, filepath.Join(p, "Contents", "Library", "LaunchAgents", "com.example.jobs.agent.plist"), jobPlist("com.example.jobs.agentlabel"))
	// Not directly in the folder, and not a plist: ignored.
	write(t, filepath.Join(p, "Contents", "Library", "LaunchDaemons", "sub", "com.example.jobs.deep.plist"), jobPlist("com.example.jobs.deeplabel"))
	write(t, filepath.Join(p, "Contents", "Library", "LaunchDaemons", "com.example.jobs.readme"), "text")
	ix := f.build()
	a := find(t, ix, p)
	wantIDs(t, a, "com.example.jobs.file", "com.example.jobs.label", "com.example.jobs.agent", "com.example.jobs.agentlabel")
	if !ix.Complete() {
		t.Errorf("incomplete: %v", ix.Incomplete())
	}
}

// Catches: the entries of Contents/Library/LaunchServices are not taken.
func TestCarriesLaunchServicesToolNames(t *testing.T) {
	f := newFake(t)
	p := f.app(f.apps, "Tools.app", "com.example.tools")
	write(t, filepath.Join(p, "Contents", "Library", "LaunchServices", "com.example.tools.helper"), "binary")
	write(t, filepath.Join(p, "Contents", "Library", "LaunchServices", "has space"), "binary")
	ix := f.build()
	wantIDs(t, find(t, ix, p), "com.example.tools.helper")
	if !ix.Complete() {
		t.Errorf("incomplete: %v", ix.Incomplete())
	}
}

// Catches: a plist that cannot be parsed is skipped without a word.
func TestUnusableCarriedPlistMakesIndexIncomplete(t *testing.T) {
	cases := map[string]func(t *testing.T, p string){
		"garbage daemon plist": func(t *testing.T, p string) {
			write(t, filepath.Join(p, "Contents", "Library", "LaunchDaemons", "com.example.bad.plist"), "garbage")
		},
		"garbage agent plist": func(t *testing.T, p string) {
			write(t, filepath.Join(p, "Contents", "Library", "LaunchAgents", "com.example.bad.plist"), "garbage")
		},
		"linked daemon plist": func(t *testing.T, p string) {
			write(t, filepath.Join(p, "elsewhere.plist"), jobPlist("com.example.elsewhere"))
			mkdir(t, filepath.Join(p, "Contents", "Library", "LaunchDaemons"))
			symlink(t, filepath.Join(p, "elsewhere.plist"), filepath.Join(p, "Contents", "Library", "LaunchDaemons", "com.example.link.plist"))
		},
		"SMPrivilegedExecutables is not a dictionary": func(t *testing.T, p string) {
			write(t, filepath.Join(p, "Contents", "Info.plist"),
				`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.example.bad</string><key>SMPrivilegedExecutables</key><string>x</string></dict></plist>`)
		},
		"linked LaunchServices folder": func(t *testing.T, p string) {
			mkdir(t, filepath.Join(p, "real"))
			mkdir(t, filepath.Join(p, "Contents", "Library"))
			symlink(t, filepath.Join(p, "real"), filepath.Join(p, "Contents", "Library", "LaunchServices"))
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			p := f.app(f.apps, "Bad.app", "com.example.bad")
			setup(t, p)
			ix := f.build()
			if ix.Complete() || !strings.Contains(reasons(ix), "Bad.app") {
				t.Errorf("reasons: %v", ix.Incomplete())
			}
		})
	}
}

// Catches: a helper id named by two apps is owned by one of them only, which
// would let the shared rule treat it as unshared.
func TestHelperNamedByTwoAppsIsShared(t *testing.T) {
	f := newFake(t)
	a := filepath.Join(f.apps, "One.app")
	b := filepath.Join(f.apps, "Two.app")
	write(t, filepath.Join(a, "Contents", "Info.plist"), smPlist("com.example.one", "com.example.shared.helper"))
	write(t, filepath.Join(b, "Contents", "Info.plist"), smPlist("com.example.two", "com.example.shared.helper"))
	ix := f.build()
	wantIDs(t, find(t, ix, a), "com.example.shared.helper")
	wantIDs(t, find(t, ix, b), "com.example.shared.helper")
	cat, err := catalogue.Default()
	if err != nil {
		t.Fatal(err)
	}
	m := newMatcher(ix, cat)
	if got := len(m.carriers("com.example.shared.helper")); got != 2 {
		t.Errorf("carriers of the shared helper: %d, want 2", got)
	}
}
