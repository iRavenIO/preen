package scan

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/protect/rules"
)

// A release build's Options has no field that moves the scan or replaces its
// rules; the hooks are in the unexported seams type.
func TestOptionsHaveNoTestSeams(t *testing.T) {
	typ := reflect.TypeOf(Options{})
	var got []string
	for i := 0; i < typ.NumField(); i++ {
		got = append(got, typ.Field(i).Name)
	}
	want := []string{"Home", "Version", "Ignore", "Progress"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Options fields = %v, want %v", got, want)
	}
	if reflect.TypeOf(seams{}).PkgPath() == "" {
		t.Error("seams is exported")
	}
}

func needTagged(t *testing.T) {
	if !tagged {
		t.Skip("needs a test XProtect folder (test build)")
	}
}

func TestUnreadableFileIsNeverClean(t *testing.T) {
	needTagged(t)
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	x := newFx(t)
	x.put(testHome+"/Downloads/locked", macho("locked"), 0o000)
	t.Cleanup(func() { os.Chmod(x.disk(testHome+"/Downloads/locked"), 0o644) })
	r := x.scan(x.opts())
	if r.Verdict == VerdictClean || r.Counts.Unreadable != 1 {
		t.Errorf("verdict %s unreadable %d", r.Verdict, r.Counts.Unreadable)
	}
}

func TestTooDeepIsListedAndNeverClean(t *testing.T) {
	needTagged(t)
	x := newFx(t)
	p := testHome + "/Downloads"
	for i := 0; i < MaxDepth+2; i++ {
		p += "/d"
	}
	x.put(p+"/sample", macho("deep"), 0o644)
	r := x.scan(x.opts())
	if r.Verdict == VerdictClean {
		t.Error("clean")
	}
	deep := false
	for _, n := range r.NotRead {
		deep = deep || strings.Contains(n, "too deep")
	}
	if !deep {
		t.Errorf("not listed: %v", r.NotRead)
	}
}

func TestFileCapIsNeverClean(t *testing.T) {
	needTagged(t)
	old := maxFileEntries
	maxFileEntries = 2
	t.Cleanup(func() { maxFileEntries = old })
	x := newFx(t)
	for _, n := range []string{"a", "b", "c", "d"} {
		x.put(testHome+"/Downloads/"+n, []byte("text"), 0o644)
	}
	if r := x.scan(x.opts()); r.Verdict == VerdictClean {
		t.Error("clean after the file cap")
	}
}

func TestTooLargeProgramIsIncomplete(t *testing.T) {
	old := bigFile
	bigFile = 1024
	t.Cleanup(func() { bigFile = old })
	x := newFx(t)
	x.put(testHome+"/Downloads/big", macho(strings.Repeat("B", 2048)), 0o644)
	r := x.scan(x.opts())
	if len(r.Incomplete) != 1 {
		t.Errorf("incomplete = %v", r.Incomplete)
	}
}

func TestLaunchProgramBehindSystemLink(t *testing.T) {
	x := newFx(t)
	data := macho("var-sample")
	x.put("/private/var/db/evil", data, 0o755)
	if err := os.Symlink("private/var", x.disk("/var")); err != nil {
		t.Fatal(err)
	}
	x.put(testHome+"/Library/LaunchAgents/com.evil.plist", launchPlist("com.evil", "/var/db/evil", false), 0o644)
	r := x.scan(x.opts(hashRule("var", string(data))))
	f := find(r, "/var/db/evil") // shown as the item wrote it
	if f == nil || f.Group != GroupMalware {
		t.Fatalf("findings = %+v", r.Findings)
	}
}

// Only the real system links are mapped: a /var that points somewhere else is
// not followed.
func TestOtherLinkIsNotMapped(t *testing.T) {
	x := newFx(t)
	data := macho("var-sample2")
	x.put("/private/var/db/evil", data, 0o755)
	x.put("/elsewhere/db/evil", data, 0o755)
	if err := os.Symlink("elsewhere", x.disk("/var")); err != nil {
		t.Fatal(err)
	}
	x.put(testHome+"/Library/LaunchAgents/com.evil.plist", launchPlist("com.evil", "/var/db/evil", false), 0o644)
	r := x.scan(x.opts(hashRule("var", string(data))))
	if find(r, "/var/db/evil") != nil {
		t.Errorf("a link to another place was followed: %+v", r.Findings)
	}
	if r.Counts.Unreadable == 0 {
		t.Error("the unread program is not counted")
	}
}

func TestAppMainProgramFromInfoPlist(t *testing.T) {
	x := newFx(t)
	data := macho("app-sample")
	x.put("/Applications/Nice.app/Contents/Info.plist", []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.nice</string><key>CFBundleExecutable</key><string>runner</string></dict></plist>`), 0o644)
	x.put("/Applications/Nice.app/Contents/MacOS/runner", data, 0o755)
	x.put("/Applications/Nice.app/Contents/MacOS/helper", macho("helper"), 0o755)
	if r := x.scan(x.opts(hashRule("app", string(data)))); len(r.Findings) != 1 || r.Counts.Read != 1 {
		t.Fatalf("findings = %+v, read %d", r.Findings, r.Counts.Read)
	}
}

// With no usable name, every program in the folder is read.
func TestAppWithNoNamedProgramReadsAll(t *testing.T) {
	x := newFx(t)
	data := macho("app-sample2")
	x.put("/Applications/Odd.app/Contents/MacOS/one", macho("one"), 0o755)
	x.put("/Applications/Odd.app/Contents/MacOS/two", data, 0o755)
	if r := x.scan(x.opts(hashRule("app", string(data)))); len(r.Findings) != 1 {
		t.Fatalf("findings = %+v", r.Findings)
	}
}

func TestPathRuleOnNonProgram(t *testing.T) {
	x := newFx(t)
	x.put(testHome+"/Library/Application Support/EvilCo/config.json", []byte("{}"), 0o644)
	x.put(testHome+"/Library/Application Support/Fine/config.json", []byte("{}"), 0o644)
	r := x.scan(x.opts(rules.PreenEntry{ID: "p", Family: "F", Severity: "adware", Desc: "d", Path: "~/Library/Application Support/EvilCo/*"}))
	if len(r.Findings) != 1 || r.Findings[0].Path != testHome+"/Library/Application Support/EvilCo/config.json" {
		t.Fatalf("findings = %+v", r.Findings)
	}
}

func TestDataVolumeProcessIsJudged(t *testing.T) {
	x := newFx(t)
	data := macho("dv-sample")
	x.put("/System/Volumes/Data/Users/Shared/.x/evil", data, 0o755)
	o := x.opts(hashRule("dv", string(data)))
	o.Processes = func() ([]Proc, int, error) {
		return []Proc{{PID: 4242, PPID: 1, Exe: "/System/Volumes/Data/Users/Shared/.x/evil"}}, 0, nil
	}
	if r := x.scan(o); len(r.Findings) != 1 {
		t.Fatalf("findings = %+v", r.Findings)
	}
}

func TestTimedItemStartsByItself(t *testing.T) {
	x := newFx(t)
	x.put("/opt/t/prog", macho("timed"), 0o755)
	x.put(testHome+"/Library/LaunchAgents/timed.plist", timedPlist("com.test.timed", "/opt/t/prog"), 0o644)
	f := find(x.scan(x.opts()), "/opt/t/prog")
	if f == nil || !containsStr(f.Reasons, reasonLogin) {
		t.Fatalf("finding = %+v", f)
	}
}

func TestBundleProgramItemIsListed(t *testing.T) {
	x := newFx(t)
	x.put("/Library/LaunchDaemons/com.test.sm.plist", []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>Label</key><string>com.test.sm</string><key>BundleProgram</key><string>Contents/MacOS/helper</string></dict></plist>`), 0o644)
	r := x.scan(x.opts())
	if len(r.NotRead) != 1 || !strings.Contains(r.NotRead[0], "com.test.sm.plist") {
		t.Fatalf("not read = %v", r.NotRead)
	}
}

func TestLinkedPlistIsListed(t *testing.T) {
	x := newFx(t)
	x.put("/opt/real.plist", launchPlist("com.test.l", "/opt/none", true), 0o644)
	x.link(testHome+"/Library/LaunchAgents/linked.plist", x.disk("/opt/real.plist"))
	r := x.scan(x.opts())
	if len(r.NotRead) != 1 || !strings.Contains(r.NotRead[0], "linked.plist (a link, not followed)") {
		t.Fatalf("not read = %v", r.NotRead)
	}
	if r.Verdict == VerdictClean {
		t.Error("clean")
	}
}

// If the file changes between two reads, the finding keeps no hash, so a kept
// entry for the old file cannot hide the new one.
func TestChangedFileCannotBeKept(t *testing.T) {
	x := newFx(t)
	oldData, newData := macho("old-version"), macho("new-version")
	x.put("/opt/c/prog", oldData, 0o755)
	x.put(testHome+"/Library/LaunchAgents/a.plist", launchPlist("com.test.a", "/opt/c/prog", true), 0o644)
	x.put(testHome+"/Library/LaunchAgents/b.plist", launchPlist("com.test.b", "/opt/c/prog", true), 0o644)
	o := x.opts(hashRule("chg", string(newData)))
	swapped := false
	o.Signer = func(path string, bundle bool) (Sig, error) {
		if !swapped && strings.HasSuffix(path, "/opt/c/prog") {
			swapped = true // after the first read: the file is replaced
			if err := os.WriteFile(path, newData, 0o755); err != nil {
				t.Error(err)
			}
		}
		return unsig, nil
	}
	o.Ignore = fakeIgnore{{sum(oldData), "/opt/c/prog"}: true}
	r := x.scan(o)
	f := find(r, "/opt/c/prog")
	if f == nil || f.SHA256 != "" || r.Ignored != 0 {
		t.Fatalf("finding = %+v ignored %d", f, r.Ignored)
	}
}

func TestSummaryNamesKeptFindings(t *testing.T) {
	x := newFx(t)
	data := macho("kept-sample")
	x.put(testHome+"/Downloads/kept", data, 0o644)
	o := x.opts(hashRule("k", string(data)))
	o.Ignore = fakeIgnore{{sum(data), testHome + "/Downloads/kept"}: true}
	r := x.scan(o)
	if !strings.Contains(r.Summary, "1 finding was kept by you and not shown.") {
		t.Errorf("summary = %q", r.Summary)
	}
}

func TestProcessWithNoPathIsNamed(t *testing.T) {
	x := newFx(t)
	o := x.opts()
	o.Processes = func() ([]Proc, int, error) { return []Proc{{PID: 5, Exe: ""}}, 0, nil }
	r := x.scan(o)
	found := false
	for _, n := range r.Notes {
		found = found || strings.Contains(n, "no file path")
	}
	if !found {
		t.Errorf("notes = %v", r.Notes)
	}
}

// A hostile folder name reaches the lists of places only quoted.
func TestHostileNamesAreQuotedInLists(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	x := newFx(t)
	name := "a\x1b[2J\x1b[HNothing wrong was found.\n"
	x.dir("/private/tmp/" + name)
	if err := os.Chmod(x.disk("/private/tmp/"+name), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(x.disk("/private/tmp/"+name), 0o755) })
	r := x.scan(x.opts())
	if len(r.NotRead) != 1 || strings.ContainsAny(r.NotRead[0], "\x1b\n") || !strings.Contains(r.NotRead[0], `\x1b`) {
		t.Errorf("not read = %q", r.NotRead)
	}
}

// A main program that is a link is not followed, and it is listed.
func TestLinkedAppMainProgramIsListed(t *testing.T) {
	x := newFx(t)
	x.put("/opt/payload", macho("payload"), 0o755)
	x.put("/Applications/L.app/Contents/Info.plist", []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleExecutable</key><string>L</string></dict></plist>`), 0o644)
	x.dir("/Applications/L.app/Contents/MacOS")
	if err := os.Symlink(x.disk("/opt/payload"), x.disk("/Applications/L.app/Contents/MacOS/L")); err != nil {
		t.Fatal(err)
	}
	r := x.scan(x.opts())
	found := false
	for _, n := range r.NotRead {
		if strings.Contains(n, "L.app/Contents/MacOS/L") {
			found = true
		}
	}
	if !found {
		t.Fatalf("not read = %v", r.NotRead)
	}
}
