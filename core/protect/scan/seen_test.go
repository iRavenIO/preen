package scan

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// seenNow is what a scan must have noted of the object at p, unchanged.
func (x *fx) seenNow(p string) Seen {
	x.t.Helper()
	var st unix.Stat_t
	if err := unix.Lstat(x.disk(p), &st); err != nil {
		x.t.Fatal(err)
	}
	return SeenOf(&st)
}

func (x *fx) mustFind(o topts, p string) Finding {
	x.t.Helper()
	f := find(x.scan(o), p)
	if f == nil {
		x.t.Fatalf("no finding for %s", p)
	}
	return *f
}

// Every finding says which object it is about, and which file its hash is of.
func TestAFindingNamesTheHashedFileAndTheObjectSeen(t *testing.T) {
	x := newFx(t)
	file := testHome + "/Downloads/tool"
	x.put(file, macho("sample"), 0o644)
	plist := testHome + "/Library/LaunchAgents/com.test.q.plist"
	body := launchPlist("com.test.q", "/usr/bin/true", true)
	x.put(plist, body, 0o644)
	chrome := support + "/Google/Chrome/Default/Extensions/" + extID1
	x.put(chrome+"/1.0_0/manifest.json", manifest(`"X"`), 0o644)
	appex := "/Applications/Host.app/Contents/PlugIns/Ext.appex"
	x.put(appex+"/Contents/Info.plist", appexPlist("com.apple.Safari.web-extension", "com.host.safari", "P"), 0o644)
	x.put(appex+"/Contents/MacOS/P", macho("safari"), 0o755)
	o := x.opts(hashRule("h", string(macho("sample"))), hashRule("p", string(body)), nameRule(extID1), nameRule("com.host.safari"))
	for _, c := range []struct{ path, hashOf, sha string }{
		{file, "", sum(macho("sample"))},
		{plist, "", sum(body)},
		{chrome, chrome + "/1.0_0/manifest.json", sum(manifest(`"X"`))},
		{appex, appex + "/Contents/MacOS/P", sum(macho("safari"))},
	} {
		f := x.mustFind(o, c.path)
		if f.SHA256 != c.sha || f.HashOf != c.hashOf || f.Seen != x.seenNow(c.path) {
			t.Errorf("%s: hash %s of %q, seen %+v", c.path, f.SHA256, f.HashOf, f.Seen)
		}
		// Neither goes into a message.
		b, err := json.Marshal(f)
		if err != nil || strings.Contains(string(b), "HashOf") || strings.Contains(string(b), "Seen") {
			t.Errorf("%s %v", b, err)
		}
	}
}

// A finding with no hash still names its object: an extension known by its id,
// a program nobody may read, and a bundle.
func TestAFindingWithNoHashNamesItsObject(t *testing.T) {
	x := newFx(t)
	appex := "/Applications/Host.app/Contents/PlugIns/Ext.appex"
	x.put(appex+"/Contents/Info.plist", appexPlist("com.apple.Safari.web-extension", "com.host.safari", "P"), 0o644)
	chrome := support + "/Google/Chrome/Default/Extensions/" + extID1
	x.dir(chrome)
	hidden := testHome + "/.cache/run"
	x.put(hidden, macho("hidden"), 0)
	x.put(testHome+"/Library/LaunchAgents/a.plist", launchPlist("com.apple.fake", hidden, true), 0o644)
	bundle := testHome + "/.cache/Run.app"
	x.put(bundle+"/Contents/MacOS/Run", macho("run"), 0o755)
	x.put(testHome+"/Library/LaunchAgents/b.plist", launchPlist("com.apple.fake2", bundle, true), 0o644)
	r := x.scan(x.opts(nameRule("com.host.safari"), nameRule(extID1)))
	for _, p := range []string{appex, chrome, hidden, bundle} {
		f := find(r, p)
		if f == nil {
			t.Errorf("no finding for %s in %+v", p, r.Findings)
			continue
		}
		if f.SHA256 != "" || f.HashOf != "" || f.Seen != x.seenNow(p) {
			t.Errorf("%+v", *f)
		}
	}
}

// changing makes the scan's own clock, which every read of a file asks, change
// a file once: in the middle of its read.
func changing(t *testing.T, path string, data []byte) {
	t.Helper()
	old, done := clock, false
	clock = func() time.Time {
		if !done {
			done = true
			if err := os.WriteFile(path, data, 0o755); err != nil {
				t.Error(err)
			}
		}
		return old()
	}
	t.Cleanup(func() { clock = old })
}

func TestAFileThatChangesDuringItsReadKeepsNeitherHashNorObject(t *testing.T) {
	x := newFx(t)
	appex := "/Applications/Host.app/Contents/PlugIns/Ext.appex"
	x.put(appex+"/Contents/Info.plist", appexPlist("com.apple.Safari.web-extension", "com.host.safari", "P"), 0o644)
	x.put(appex+"/Contents/MacOS/P", macho("safari"), 0o755)
	o := x.opts(nameRule("com.host.safari"))
	// Without the walk of the app, the read of the extension is the first one.
	s, err := newScanner(o.Options, o.seams)
	if err != nil {
		t.Fatal(err)
	}
	s.ctx = context.Background()
	s.loadRules()
	changing(t, x.disk(appex+"/Contents/MacOS/P"), macho("another and longer one"))
	s.scanSafari("/Applications")
	fs := s.findings()
	if len(fs) != 1 || fs[0].SHA256 != "" || fs[0].HashOf != "" || fs[0].Seen != (Seen{}) {
		t.Fatalf("%+v", fs)
	}
}

// Two reads of one program that do not agree leave neither.
func TestAProgramThatChangesBetweenTwoReadsKeepsNeither(t *testing.T) {
	x := newFx(t)
	was, is := macho("old-version"), macho("new-version")
	x.put("/opt/c/prog", was, 0o755)
	x.put(testHome+"/Library/LaunchAgents/a.plist", launchPlist("com.test.a", "/opt/c/prog", true), 0o644)
	x.put(testHome+"/Library/LaunchAgents/b.plist", launchPlist("com.test.b", "/opt/c/prog", true), 0o644)
	o := x.opts(hashRule("chg", string(is)))
	swapped := false
	o.Signer = func(path string, _ bool) (Sig, error) {
		if !swapped && strings.HasSuffix(path, "/opt/c/prog") {
			swapped = true
			if err := os.WriteFile(path, is, 0o755); err != nil {
				t.Error(err)
			}
		}
		return unsig, nil
	}
	if f := x.mustFind(o, "/opt/c/prog"); f.SHA256 != "" || f.Seen != (Seen{}) {
		t.Fatalf("%+v", f)
	}
}
