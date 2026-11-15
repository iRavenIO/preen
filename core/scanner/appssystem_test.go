//go:build preentest

package scanner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/root"
)

// sysPath is the fake place of a logical path under /Library.
func sysPath(t *testing.T, logical string) string {
	t.Helper()
	p, err := paths.SystemPath(logical)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func daemonPlist(label string) string {
	return `<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><string>` + label + `</string></dict></plist>`
}

// sysFile makes a file below the fake /Library.
func (f *appsFix) sysFile(logical, body string) string {
	f.t.Helper()
	p := sysPath(f.t, logical)
	putText(f.t, p, body)
	return p
}

// sysDir makes a folder with one file below the fake /Library.
func (f *appsFix) sysDir(logical string) string {
	f.t.Helper()
	p := sysPath(f.t, logical)
	mkfile(f.t, filepath.Join(p, "payload.bin"), 4096)
	ageTree(f.t, p, appsNow.Add(-60*24*time.Hour)) // quiet for 60 days, as a leftover must be
	return p
}

// sysDaemonOf makes a launch daemon plist that names a program.
func (f *appsFix) sysDaemonOf(id, program string) string {
	f.t.Helper()
	body := `<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><string>` + id +
		`</string><key>ProgramArguments</key><array><string>` + program + `</string></array></dict></plist>`
	return f.sysFile("/Library/LaunchDaemons/"+id+".plist", body)
}

// systemItems returns the system items of a session by path.
func systemItems(s *Session) map[string]Item {
	m := map[string]Item{}
	for _, it := range s.Items() {
		if it.Part == PartSystem {
			m[it.Path] = it
		}
	}
	return m
}

func (f *appsFix) systemNotes(s *Session) []string {
	var out []string
	for _, n := range s.Notes() {
		if n.Reason == ReasonSystemHeld || n.Reason == ReasonIndexIncomplete {
			out = append(out, n.Reason+": "+n.Detail)
		}
	}
	return out
}

func wantSystemFields(t *testing.T, it Item, words string) {
	t.Helper()
	switch {
	case it.Module != "applications", it.Part != PartSystem:
		t.Errorf("%s: module %q part %q", it.Path, it.Module, it.Part)
	case it.Risk != catalogue.RiskNeverAuto, it.Remove != catalogue.RemoveTrash:
		t.Errorf("%s: risk %q remove %q", it.Path, it.Risk, it.Remove)
	case it.Blocked != BlockedNeedsAdmin, it.BlockedBy != words:
		t.Errorf("%s: blocked %q by %q, want needs-admin by %q", it.Path, it.Blocked, it.BlockedBy, words)
	case it.Preselected, it.AppDefault:
		t.Errorf("%s: preselected %v app_default %v", it.Path, it.Preselected, it.AppDefault)
	case it.SizeOnDisk <= 0:
		t.Errorf("%s: no size", it.Path)
	}
}

func TestSystemFilesOfAnInstalledAppInEachFolderAndForm(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Foo", "com.foo.bar")
	dPlain := f.sysFile("/Library/LaunchDaemons/com.foo.bar.plist", daemonPlist("com.foo.bar"))
	dMore := f.sysFile("/Library/LaunchDaemons/com.foo.bar.helper.plist", daemonPlist("com.foo.bar.helper"))
	aPlain := f.sysFile("/Library/LaunchAgents/com.foo.bar.plist", daemonPlist("com.foo.bar"))
	hPlain := f.sysFile("/Library/PrivilegedHelperTools/com.foo.bar", strings.Repeat("x", 4096))
	hMore := f.sysFile("/Library/PrivilegedHelperTools/com.foo.bar.helper", strings.Repeat("x", 4096))
	sDir := f.sysDir("/Library/Application Support/com.foo.bar")
	// Forms the root engine refuses are not offered.
	f.sysFile("/Library/LaunchAgents/com.foo.bar.helper.plist", daemonPlist("com.foo.bar.helper"))
	f.sysDir("/Library/Application Support/com.foo.bar.extra")
	f.sysFile("/Library/LaunchDaemons/com.foo.bar.mismatch.plist", daemonPlist("com.other.label"))

	s := f.scan()
	sys := systemItems(s)
	key := bundles(s)["Foo.app"].AppKey
	if key == "" {
		t.Fatal("no bundle item")
	}
	want := map[string]string{
		dPlain: "a launch daemon", dMore: "a launch daemon", aPlain: "a launch agent",
		hPlain: "a privileged helper tool", hMore: "a privileged helper tool", sDir: "a support folder for all users",
	}
	if len(sys) != len(want) {
		var got []string
		for p := range sys {
			got = append(got, p)
		}
		t.Fatalf("got %d system items %v, want %d", len(sys), got, len(want))
	}
	for p, words := range want {
		it, ok := sys[p]
		if !ok {
			t.Errorf("no item at %s", p)
			continue
		}
		wantSystemFields(t, it, words)
		if it.RuleID != RulePart || it.Group != GroupInstalledApps || it.AppKey != key || it.App != "com.foo.bar" || it.AppName != "Foo" {
			t.Errorf("%s: rule %q group %q key %q app %q name %q", p, it.RuleID, it.Group, it.AppKey, it.App, it.AppName)
		}
	}
	if it := sys[dMore]; len(it.Owners) != 1 || it.Owners[0] != "com.foo.bar" {
		t.Errorf("owners of the more form = %v", it.Owners)
	}
	// The mismatched daemon is counted, not hidden.
	notes := strings.Join(f.systemNotes(s), "\n")
	if !strings.Contains(notes, "1 files under /Library held back: the Label of the property list is not its file name") {
		t.Errorf("notes: %q", notes)
	}
}

func TestSystemFileOfANestedIDBelongsToItsOneApp(t *testing.T) {
	f := newAppsFix(t)
	p := f.app("", "Foo", "com.foo.bar")
	f.nested(p, "Contents/Library/LoginItems/Helper.app", "com.foo.bar.loginhelper")
	sup := f.sysDir("/Library/Application Support/com.foo.bar.loginhelper")
	s := f.scan()
	it, ok := systemItems(s)[sup]
	if !ok {
		t.Fatalf("not offered; items %v", systemItems(s))
	}
	wantSystemFields(t, it, "a support folder for all users")
	if it.AppKey != bundles(s)["Foo.app"].AppKey || it.App != "com.foo.bar" || it.Group != GroupInstalledApps {
		t.Errorf("not under its app: %+v", it)
	}
	if len(it.Owners) != 1 || it.Owners[0] != "com.foo.bar.loginhelper" {
		t.Errorf("owners = %v", it.Owners)
	}
}

func TestSystemFileOfTwoAppsIsHeldBack(t *testing.T) {
	f := newAppsFix(t)
	a := f.app("", "Foo", "com.foo.bar")
	b := f.app("", "Baz", "com.baz.qux")
	f.nested(a, "Contents/Library/Helper.app", "com.shared.vendor.lib")
	f.nested(b, "Contents/Library/Helper.app", "com.shared.vendor.lib")
	f.sysDir("/Library/Application Support/com.shared.vendor.lib")
	s := f.scan()
	if got := systemItems(s); len(got) != 0 {
		t.Fatalf("offered %v", got)
	}
	notes := strings.Join(f.systemNotes(s), "\n")
	if !strings.Contains(notes, "1 files under /Library held back: the id belongs to more than one installed app") {
		t.Errorf("notes: %q", notes)
	}
}

func TestSystemFilesOfNoAppAreLeftoversInEachFolder(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Foo", "com.foo.bar") // an installed app, to show the leftovers are not its
	d := f.sysFile("/Library/LaunchDaemons/com.gone.tool.plist", daemonPlist("com.gone.tool"))
	a := f.sysFile("/Library/LaunchAgents/com.gone.tool.plist", daemonPlist("com.gone.tool"))
	h := f.sysFile("/Library/PrivilegedHelperTools/com.gone.tool", strings.Repeat("x", 4096))
	sd := f.sysDir("/Library/Application Support/com.gone.tool")
	s := f.scan()
	sys := systemItems(s)
	for p, words := range map[string]string{d: "a launch daemon", a: "a launch agent", h: "a privileged helper tool", sd: "a support folder for all users"} {
		it, ok := sys[p]
		if !ok {
			t.Errorf("no item at %s", p)
			continue
		}
		wantSystemFields(t, it, words)
		if it.RuleID != RuleLeftover || it.Group != GroupLeftovers || it.AppKey != "" || it.App != "com.gone.tool" ||
			len(it.Owners) != 1 || it.Owners[0] != "com.gone.tool" {
			t.Errorf("%s: rule %q group %q key %q app %q owners %v", p, it.RuleID, it.Group, it.AppKey, it.App, it.Owners)
		}
	}
	if len(sys) != 4 {
		t.Errorf("%d system items, want 4", len(sys))
	}
}

func TestSystemLeftoverRules(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Foo", "com.foo.bar")
	f.sysDir("/Library/Application Support/com.apple.something")      // Apple
	f.sysDir("/Library/Application Support/com.apple.something.else") // Apple
	f.sysDir("/Library/Application Support/Google")                   // not an id
	f.sysDir("/Library/Application Support/com.two")                  // two parts
	f.sysDir("/Library/Application Support/com.foo.bar.vendordata")   // starts with an installed id
	f.sysFile("/Library/LaunchDaemons/com.apple.xpc.thing.plist", daemonPlist("com.apple.xpc.thing"))
	ok := f.sysDir("/Library/Application Support/com.gone.tool")
	s := f.scan()
	sys := systemItems(s)
	if len(sys) != 1 || sys[ok].Path == "" {
		t.Fatalf("items %v", sys)
	}
}

func TestSystemLeftoverNotOfferedWhenLaunchServicesKnowsIt(t *testing.T) {
	f := newAppsFix(t)
	t.Cleanup(apps.SetLaunchServicesForTest(func(id string) (bool, error) {
		return id == "com.apple.finder" || id == "com.known.tool", nil
	}))
	f.sysDir("/Library/Application Support/com.known.tool")
	gone := f.sysDir("/Library/Application Support/com.gone.tool")
	s := f.scan()
	if sys := systemItems(s); len(sys) != 1 || sys[gone].Path == "" {
		t.Fatalf("items %v", sys)
	}
}

func TestSystemLeftoversNotOfferedWhenTheIndexIsIncomplete(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Foo", "com.foo.bar")
	under := f.sysDir("/Library/Application Support/com.foo.bar")
	f.sysDir("/Library/Application Support/com.gone.tool")
	f.sysDir("/Library/Application Support/com.gone.other")
	t.Cleanup(apps.SetLaunchServicesForTest(func(id string) (bool, error) {
		if id == "com.gone.tool" {
			return false, errors.New("launch services is down")
		}
		return id == "com.apple.finder", nil
	}))
	s := f.scan()
	sys := systemItems(s)
	if _, ok := sys[under]; !ok || len(sys) != 1 {
		t.Fatalf("want only the file of the installed app, got %v", sys)
	}
	var said bool
	for _, n := range s.Notes() {
		if n.Reason == ReasonIndexIncomplete && strings.Contains(n.Detail, "files of removed apps under /Library are not offered") {
			said = true
		}
	}
	if !said {
		t.Errorf("no note; notes %v", s.Notes())
	}
}

func TestSystemEntryThatIsALinkIsNotOffered(t *testing.T) {
	f := newAppsFix(t)
	target := filepath.Join(t.TempDir(), "elsewhere")
	mkfile(t, filepath.Join(target, "payload.bin"), 4096)
	link := sysPath(t, "/Library/Application Support/com.gone.tool")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	s := f.scan()
	if sys := systemItems(s); len(sys) != 0 {
		t.Fatalf("offered %v", sys)
	}
	if notes := strings.Join(f.systemNotes(s), "\n"); !strings.Contains(notes, "1 files under /Library held back: it is a link") {
		t.Errorf("notes: %q", notes)
	}
}

func TestSystemFolderThatIsALinkIsNotListed(t *testing.T) {
	f := newAppsFix(t)
	target := filepath.Join(t.TempDir(), "elsewhere")
	mkfile(t, filepath.Join(target, "com.gone.tool", "payload.bin"), 4096)
	link := sysPath(t, "/Library/Application Support")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	s := f.scan()
	if sys := systemItems(s); len(sys) != 0 {
		t.Fatalf("offered %v", sys)
	}
}

func TestSystemEntryFolderIsAPureCheckOfTheFourFolders(t *testing.T) {
	_ = newAppsFix(t)
	for _, folder := range root.SystemFolders() {
		p := sysPath(t, folder+"/com.foo.bar")
		if got, ok := SystemEntryFolder(p); !ok || got != folder {
			t.Errorf("%s: %q %v", p, got, ok)
		}
	}
	for _, bad := range []string{
		"", "relative/com.foo.bar", sysPath(t, "/Library"), sysPath(t, "/Library/Application Support"),
		sysPath(t, "/Library/Application Support/com.foo.bar/deeper"), sysPath(t, "/Library/Caches/com.foo.bar"),
		sysPath(t, "/Library/Application Support") + "/../com.foo.bar", "/Library/Application Support/com.foo.bar",
		sysPath(t, "/Library/Application Support") + "/",
	} {
		if folder, ok := SystemEntryFolder(bad); ok {
			t.Errorf("%q accepted as an entry of %s", bad, folder)
		}
	}
}

func TestSystemItemsAreDirectEntriesOfTheFolders(t *testing.T) {
	f := newAppsFix(t)
	f.sysDir("/Library/Application Support/com.gone.tool")
	s := f.scan()
	for _, it := range s.Items() {
		if it.Part == PartSystem && !IsSystemEntry(it.Path) {
			t.Errorf("%s is not an entry of a system folder", it.Path)
		}
	}
}

func heldNote(f *appsFix, s *Session) string { return strings.Join(f.systemNotes(s), "\n") }

func TestSystemLeftoverDaemonWhoseProgramIsThereIsHeldBack(t *testing.T) {
	f := newAppsFix(t)
	putText(t, sysPath(t, "/opt/homebrew/bin/cloudflared"), "binary")
	f.sysDaemonOf("com.cloudflare.cloudflared", "/opt/homebrew/bin/cloudflared")
	gone := f.sysDaemonOf("com.gone.tool", "/opt/homebrew/bin/removed-tool")
	s := f.scan()
	sys := systemItems(s)
	if len(sys) != 1 || sys[gone].Path == "" {
		t.Fatalf("items %v", sys)
	}
	n := heldNote(f, s)
	if !strings.Contains(n, "1 files under /Library held back: still in use (com.cloudflare.cloudflared.plist names /opt/homebrew/bin/cloudflared, which is still there") {
		t.Errorf("notes: %q", n)
	}
}

func TestSystemLeftoverHelperNamedByADaemonIsHeldBack(t *testing.T) {
	f := newAppsFix(t)
	putText(t, sysPath(t, "/Library/PrivilegedHelperTools/com.used.helper"), "bin")
	// Another daemon, of an app that is installed, names the helper.
	f.app("", "Foo", "com.foo.bar")
	f.sysDaemonOf("com.foo.bar", "/Library/PrivilegedHelperTools/com.used.helper")
	free := f.sysFile("/Library/PrivilegedHelperTools/com.free.helper", "bin")
	s := f.scan()
	sys := systemItems(s)
	if _, ok := sys[sysPath(t, "/Library/PrivilegedHelperTools/com.used.helper")]; ok {
		t.Error("a helper that a daemon names was offered")
	}
	if _, ok := sys[free]; !ok {
		t.Errorf("a helper no daemon names was not offered: %v", sys)
	}
	if n := heldNote(f, s); !strings.Contains(n, "still in use (com.used.helper: the launch daemon com.foo.bar.plist names") {
		t.Errorf("notes: %q", n)
	}
}

func TestSystemLeftoverSupportFolderChangedLatelyIsHeldBack(t *testing.T) {
	f := newAppsFix(t)
	old := f.sysDir("/Library/Application Support/com.old.tool")
	recent := f.sysDir("/Library/Application Support/com.recent.tool")
	ageTree(t, recent, appsNow.Add(-24*time.Hour))
	s := f.scan()
	sys := systemItems(s)
	if len(sys) != 1 || sys[old].Path == "" {
		t.Fatalf("items %v", sys)
	}
	if n := heldNote(f, s); !strings.Contains(n, "1 files under /Library held back: changed in the last 30 days (com.recent.tool changed on") {
		t.Errorf("notes: %q", n)
	}
}

func TestSystemFileOfAnInstalledAppIsListedWhateverTheEvidence(t *testing.T) {
	f := newAppsFix(t)
	f.app("", "Foo", "com.foo.bar")
	putText(t, sysPath(t, "/opt/foo/bin/foo"), "bin")
	d := f.sysDaemonOf("com.foo.bar", "/opt/foo/bin/foo")
	recent := f.sysDir("/Library/Application Support/com.foo.bar")
	ageTree(t, recent, appsNow.Add(-24*time.Hour))
	sys := systemItems(f.scan())
	if _, ok := sys[d]; !ok {
		t.Error("the daemon of an installed app is not listed")
	}
	if _, ok := sys[recent]; !ok {
		t.Error("the support folder of an installed app is not listed")
	}
}

// Mutation caught: the ids named by SMPrivilegedExecutables are not counted as
// carried by the app, so the helper tool of an installed app is listed as a
// leftover of nobody.
func TestSystemHelperNamedBySMPrivilegedExecutablesBelongsToItsApp(t *testing.T) {
	f := newAppsFix(t)
	p := f.app("", "Foo", "com.foo.bar")
	putText(t, filepath.Join(p, "Contents", "Info.plist"),
		`<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.foo.bar</string>`+
			`<key>CFBundleName</key><string>Foo</string><key>SMPrivilegedExecutables</key><dict>`+
			`<key>org.vendor.helperd</key><string>anchor apple</string></dict></dict></plist>`)
	h := f.sysFile("/Library/PrivilegedHelperTools/org.vendor.helperd", strings.Repeat("x", 4096))
	s := f.scan()
	sys := systemItems(s)
	it, ok := sys[h]
	if !ok {
		t.Fatalf("not offered; items %v", sys)
	}
	wantSystemFields(t, it, "a privileged helper tool")
	if it.RuleID != RulePart || it.Group != GroupInstalledApps || it.AppKey != bundles(s)["Foo.app"].AppKey || it.App != "com.foo.bar" {
		t.Errorf("not under its app: rule %q group %q key %q app %q", it.RuleID, it.Group, it.AppKey, it.App)
	}
	for _, it := range s.Items() {
		if it.Group == GroupLeftovers {
			t.Errorf("a leftover: %+v", it)
		}
	}
}
