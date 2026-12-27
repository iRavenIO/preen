//go:build preentest

package root

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
)

const gone = "com.gone.app"

// An allowed form reaches the Trash by a rename.
func TestAllowedFormsMoveToTheTrash(t *testing.T) {
	forms := []struct{ folder, name string }{
		{"LaunchDaemons", gone + ".plist"},
		{"LaunchDaemons", gone + ".helper.plist"},
		{"LaunchAgents", gone + ".plist"},
		{"PrivilegedHelperTools", gone},
		{"PrivilegedHelperTools", gone + ".helper"},
		{"Application Support", gone},
	}
	for _, f := range forms {
		t.Run(f.folder+"/"+f.name, func(t *testing.T) {
			w := newWorld(t)
			p := w.lib(f.folder, f.name)
			if f.folder == "LaunchDaemons" {
				w.daemon(f.name, strings.TrimSuffix(f.name, ".plist"))
			} else if f.folder == "LaunchAgents" {
				w.write(p, plistXML("Label", gone))
			} else if f.folder == "Application Support" {
				w.write(filepath.Join(p, "data", "x.bin"), "payload")
			} else {
				w.write(p, "payload")
			}
			res := w.remove(gone, "/Library/"+f.folder+"/"+f.name)
			if res.State != StateDone {
				t.Fatalf("%+v", res)
			}
			if exists(p) {
				t.Error("the original is still there")
			}
			dest := filepath.Join(w.home, ".Trash", f.name)
			if res.TrashedTo != trashed(f.name) || !exists(dest) {
				t.Errorf("TrashedTo %q, exists %v", res.TrashedTo, exists(dest))
			}
			if f.folder == "Application Support" {
				b, err := os.ReadFile(filepath.Join(dest, "data", "x.bin"))
				if err != nil || string(b) != "payload" {
					t.Errorf("content: %q %v", b, err)
				}
			}
			if len(w.given) != 1 || w.given[0] != itoa(w.uid)+" "+itoa(w.gid) {
				t.Errorf("given = %v", w.given)
			}
		})
	}
}

// Every rule about the id is applied.
func TestIDRules(t *testing.T) {
	cases := []struct{ id, reason string }{
		{"com.foo", ReasonFewParts},
		{"foo", ReasonFewParts},
		{"com.apple.thing", ReasonApple},
		{"COM.APPLE.thing", ReasonApple},
		{"com.github.Electron", ReasonGeneric},
		{"com.example.thing", ReasonGeneric},
		{"homebrew.mxcl.postgres", ReasonSystemID},
		{"", ReasonBadID},
		{"com.foo.b/ar", ReasonBadID},
		{"com.foo.b ar", ReasonBadID},
		{"com..foo", ReasonFewParts},
		{"../com.foo.bar", ReasonBadID},
	}
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			w := newWorld(t)
			p := w.lib("Application Support", filepath.Base(c.id))
			if filepath.Base(c.id) != "" && filepath.Base(c.id) != ".." {
				w.mkdir(p)
			}
			res := w.remove(c.id, "/Library/Application Support/"+c.id)
			w.wantRefused(res, c.reason)
			if len(w.trashNames()) != 0 {
				t.Error("something reached the Trash")
			}
		})
	}
}

// Installed apps keep their files, and a failed check refuses.
func TestInstalledAppsKeepTheirFiles(t *testing.T) {
	cases := map[string]struct {
		prep   func(w *world)
		id     string
		name   string
		reason string
	}{
		"an app carries the id": {func(w *world) { w.install("Gone", gone) }, gone, gone, ReasonInstalled},
		"case differs":          {func(w *world) { w.install("Gone", "COM.Gone.App") }, gone, gone, ReasonInstalled},
		"nested app carries it": {func(w *world) {
			w.install("Outer", "com.outer.app")
			w.write(filepath.Join(w.sys, "Applications/Outer.app/Contents/PlugIns/X.appex/Contents/Info.plist"), plistXML("CFBundleIdentifier", gone))
		}, gone, gone, ReasonInstalled},
		"launch services knows it": {func(w *world) {
			apps.SetLaunchServicesForTest(func(id string) (bool, error) { return id == "com.apple.finder" || strings.EqualFold(id, gone), nil })
		}, gone, gone, ReasonInstalled},
		"installed id is a leading part":          {func(w *world) { w.install("A", "com.gone.app") }, gone + ".helper", gone + ".helper", ReasonInstalled},
		"id is a leading part of an installed id": {func(w *world) { w.install("A", gone+".helper") }, gone, gone, ReasonInstalled},
		"a running program has it": {func(w *world) {
			apps.SetRunningIDsForTest(func() ([]string, bool, error) { return []string{gone}, true, nil })
		}, gone, gone, ReasonInstalled},
		"the index is incomplete": {func(w *world) {
			apps.SetRunningIDsForTest(func() ([]string, bool, error) { return nil, false, nil })
		}, gone, gone, ReasonIndexUnsure},
		"the process list failed": {func(w *world) {
			apps.SetRunningIDsForTest(func() ([]string, bool, error) { return nil, true, errors.New("denied") })
		}, gone, gone, ReasonIndexUnsure},
		"launch services cannot answer": {func(w *world) {
			apps.SetLaunchServicesForTest(func(id string) (bool, error) {
				if id == "com.apple.finder" {
					return true, nil
				}
				return false, errors.New("down")
			})
		}, gone, gone, ReasonInstalled}, // a failing answer counts as "installed"
		"launch services does not know finder": {func(w *world) {
			apps.SetLaunchServicesForTest(func(id string) (bool, error) { return false, nil })
		}, gone, gone, ReasonIndexUnsure},
		"a required app folder is missing": {func(w *world) {
			os.Remove(filepath.Join(w.sys, "System/Applications"))
		}, gone, gone, ReasonIndexUnsure},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.mkdir(w.lib("Application Support", c.name))
			c.prep(w)
			res := w.remove(c.id, "/Library/Application Support/"+c.name)
			w.wantRefused(res, c.reason)
			if !exists(w.lib("Application Support", c.name)) || len(w.trashNames()) != 0 {
				t.Error("the item moved")
			}
		})
	}
}

// Every rule about the path is applied.
func TestPathRules(t *testing.T) {
	type c struct {
		name   string
		prep   func(w *world)
		path   string
		id     string
		reason string
	}
	cases := []c{
		{"wrong folder", func(w *world) { w.write(w.lib("Preferences", gone+".plist"), "x") }, "/Library/Preferences/" + gone + ".plist", gone, ReasonWrongFolder},
		{"folder itself", func(w *world) {}, "/Library/Application Support", gone, ReasonWrongFolder},
		{"outside Library", func(w *world) {}, "/Applications/" + gone, gone, ReasonWrongFolder},
		{"subfolder entry", func(w *world) { w.write(w.lib("Application Support", gone, "sub.plist"), "x") }, "/Library/Application Support/" + gone + "/sub.plist", gone, ReasonNotDirect},
		{"relative", func(w *world) {}, "Library/Application Support/" + gone, gone, ReasonBadPath},
		{"dot dot", func(w *world) {}, "/Library/Application Support/../Application Support/" + gone, gone, ReasonBadPath},
		{"trailing slash", func(w *world) { w.mkdir(w.lib("Application Support", gone)) }, "/Library/Application Support/" + gone + "/", gone, ReasonBadPath},
		{"double slash", func(w *world) {}, "/Library//Application Support/" + gone, gone, ReasonBadPath},
		{"name of another app", func(w *world) { w.mkdir(w.lib("Application Support", "com.other.app")) }, "/Library/Application Support/com.other.app", gone, ReasonWrongName},
		{"prefix without a dot", func(w *world) { w.mkdir(w.lib("Application Support", gone+"x")) }, "/Library/Application Support/" + gone + "x", gone, ReasonWrongName},
		{"support folder takes no extension", func(w *world) { w.mkdir(w.lib("Application Support", gone+".more")) }, "/Library/Application Support/" + gone + ".more", gone, ReasonWrongName},
		{"agent takes no extended form", func(w *world) { w.write(w.lib("LaunchAgents", gone+".more.plist"), "x") }, "/Library/LaunchAgents/" + gone + ".more.plist", gone, ReasonWrongName},
		{"plist without suffix in daemons", func(w *world) { w.write(w.lib("LaunchDaemons", gone), "x") }, "/Library/LaunchDaemons/" + gone, gone, ReasonWrongName},
		{"empty more", func(w *world) { w.write(w.lib("PrivilegedHelperTools", gone+"."), "x") }, "/Library/PrivilegedHelperTools/" + gone + ".", gone, ReasonWrongName},
		{"more with empty part", func(w *world) { w.write(w.lib("PrivilegedHelperTools", gone+"..x"), "x") }, "/Library/PrivilegedHelperTools/" + gone + "..x", gone, ReasonWrongName},
		{"other spelling on disk", func(w *world) { w.mkdir(w.lib("Application Support", "COM.gone.APP")) }, "/Library/Application Support/" + gone, gone, ReasonWrongName},
		{"not there", func(w *world) {}, "/Library/Application Support/" + gone, gone, ReasonGone},
		{"entry is a link", func(w *world) {
			w.mkdir(filepath.Join(w.home, "elsewhere"))
			os.Symlink(filepath.Join(w.home, "elsewhere"), w.lib("Application Support", gone))
		}, "/Library/Application Support/" + gone, gone, ReasonLink},
		{"daemon plist is a link", func(w *world) {
			w.write(filepath.Join(w.home, "real.plist"), plistXML("Label", gone))
			os.Symlink(filepath.Join(w.home, "real.plist"), w.lib("LaunchDaemons", gone+".plist"))
		}, "/Library/LaunchDaemons/" + gone + ".plist", gone, ReasonLink},
		{"entry is a named pipe", func(w *world) {
			unix.Mkfifo(w.lib("PrivilegedHelperTools", gone), 0o600)
		}, "/Library/PrivilegedHelperTools/" + gone, gone, ReasonKind},
		{"daemon entry is a folder", func(w *world) { w.mkdir(w.lib("LaunchDaemons", gone+".plist")) }, "/Library/LaunchDaemons/" + gone + ".plist", gone, ReasonKind},
		{"folder of the entry is a link", func(w *world) {
			os.RemoveAll(w.lib("Application Support"))
			w.mkdir(filepath.Join(w.home, "elsewhere", gone))
			os.Symlink(filepath.Join(w.home, "elsewhere"), w.lib("Application Support"))
		}, "/Library/Application Support/" + gone, gone, ReasonLink},
		{"Library is a link", func(w *world) {
			real := filepath.Join(w.home, "RealLib")
			os.Rename(w.lib(), real)
			os.Symlink(real, w.lib())
			w.mkdir(filepath.Join(real, "Application Support", gone))
		}, "/Library/Application Support/" + gone, gone, ReasonLink},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			c.prep(w)
			before := w.snapshot()
			res := w.remove(c.id, c.path)
			w.wantRefused(res, c.reason)
			if strings.Join(before, "\n") != strings.Join(w.snapshot(), "\n") {
				t.Error("the tree changed")
			}
		})
	}
}

// A daemon plist must parse and carry a label that fits.
func TestDaemonPlistRules(t *testing.T) {
	cases := map[string]struct {
		file, content, reason string
	}{
		"extended form, other Label": {gone + ".helper.plist", plistXML("Label", gone), ReasonLabel},
		"exact form, other Label":    {gone + ".plist", plistXML("Label", "com.apple.mDNSResponder"), ReasonLabel},
		"no Label key":               {gone + ".plist", plistXML("Other", gone), ReasonPlist},
		"not a plist":                {gone + ".plist", "this is not a plist", ReasonPlist},
		"empty":                      {gone + ".plist", "", ReasonPlist},
		"Label is not a string":      {gone + ".plist", `<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><integer>1</integer></dict></plist>`, ReasonPlist},
		"too large":                  {gone + ".plist", plistXML("Label", gone) + strings.Repeat(" ", 2<<20), ReasonPlist},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.write(w.lib("LaunchDaemons", c.file), c.content)
			w.loaded[gone] = true
			res := w.remove(gone, "/Library/LaunchDaemons/"+c.file)
			w.wantRefused(res, c.reason)
			if w.bootCount() != 0 || !exists(w.lib("LaunchDaemons", c.file)) {
				t.Error("something was done")
			}
		})
	}
}

// A daemon is stopped before its file moves, and a failed stop moves nothing.
func TestDaemonStoppedBeforeMove(t *testing.T) {
	w := newWorld(t)
	p := w.daemon(gone+".plist", gone)
	w.loaded[gone] = true
	var stillThere bool
	w.onBoot = func() { stillThere = exists(p) }
	res := w.remove(gone, "/Library/LaunchDaemons/"+gone+".plist")
	if res.State != StateDone || !res.Stopped || w.bootCount() != 1 || w.boots[0] != gone || !stillThere {
		t.Fatalf("%+v boots %v stillThere %v", res, w.boots, stillThere)
	}
	if got := w.log.states(); got != "remove-system-file:asked,stop-daemon:asked,stop-daemon:done,remove-system-file:done" {
		t.Errorf("lines = %s", got)
	}
	if exists(p) {
		t.Error("the plist is still there")
	}
}

// A daemon that is not loaded is not stopped.
func TestNotLoadedDaemonIsNotStopped(t *testing.T) {
	w := newWorld(t)
	w.daemon(gone+".plist", gone)
	res := w.remove(gone, "/Library/LaunchDaemons/"+gone+".plist")
	if res.State != StateDone || res.Stopped || w.bootCount() != 0 {
		t.Errorf("%+v boots %d", res, w.bootCount())
	}
}

// A failed stop or an unknown load state keeps the file.
func TestStopFailureKeepsTheFile(t *testing.T) {
	cases := map[string]struct {
		set    func(w *world)
		reason string
	}{
		"exit status":        {func(w *world) { w.bootExit = 5 }, ReasonStopFailed},
		"run error":          {func(w *world) { w.bootErr = errors.New("cannot start") }, ReasonStopFailed},
		"load state unknown": {func(w *world) { w.loadErr = errors.New("cannot ask") }, ReasonLoadedUnknown},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			p := w.daemon(gone+".plist", gone)
			w.loaded[gone] = true
			c.set(w)
			res := w.remove(gone, "/Library/LaunchDaemons/"+gone+".plist")
			if c.reason == ReasonLoadedUnknown {
				w.wantRefused(res, c.reason)
			} else {
				w.wantFailed(res, c.reason)
			}
			if !exists(p) || len(w.trashNames()) != 0 {
				t.Error("the plist moved")
			}
		})
	}
}

// The identity is checked again right before the move.
func TestEntryReplacedBetweenCheckAndMove(t *testing.T) {
	swaps := map[string]func(w *world, p string){
		"new folder": func(w *world, p string) {
			os.RemoveAll(p)
			w.mkdir(p)
		},
		"link": func(w *world, p string) {
			os.RemoveAll(p)
			w.mkdir(filepath.Join(w.home, "elsewhere"))
			os.Symlink(filepath.Join(w.home, "elsewhere"), p)
		},
		"file for folder": func(w *world, p string) {
			os.RemoveAll(p)
			w.write(p, "x")
		},
		"removed": func(w *world, p string) { os.RemoveAll(p) },
	}
	for name, swap := range swaps {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			p := w.lib("Application Support", gone)
			w.write(filepath.Join(p, "a"), "x")
			t.Cleanup(SetBeforeMoveForTest(func() { swap(w, p) }))
			res := w.remove(gone, "/Library/Application Support/"+gone)
			w.wantRefused(res, ReasonChanged)
			if len(w.trashNames()) != 0 {
				t.Error("something reached the Trash")
			}
		})
	}
}

// A plist swapped while its daemon stops is not moved.
func TestDaemonPlistReplacedWhileStopping(t *testing.T) {
	w := newWorld(t)
	p := w.daemon(gone+".plist", gone)
	w.loaded[gone] = true
	w.onBoot = func() {
		os.Remove(p)
		w.write(p, plistXML("Label", gone))
	}
	res := w.remove(gone, "/Library/LaunchDaemons/"+gone+".plist")
	w.wantRefused(res, ReasonChanged)
	if len(w.trashNames()) != 0 {
		t.Error("moved")
	}
}

// A label changed in place is noticed.
func TestDaemonLabelChangedInPlace(t *testing.T) {
	w := newWorld(t)
	p := w.daemon(gone+".plist", gone)
	t.Cleanup(SetBeforeMoveForTest(func() {
		os.WriteFile(p, []byte(plistXML("Label", "com.other.thing")), 0o644)
	}))
	res := w.remove(gone, "/Library/LaunchDaemons/"+gone+".plist")
	if res.State != StateRefused || (res.Reason != ReasonChanged && res.Reason != ReasonLabel) {
		t.Errorf("%+v", res)
	}
}

// A move across volumes fails and never copies.
func TestOtherVolumeFails(t *testing.T) {
	w := newWorld(t)
	p := w.lib("Application Support", gone)
	w.mkdir(p)
	t.Cleanup(SetVolumeForTest(func(role string, dev uint64) uint64 {
		if role == "trash" {
			return dev + 1
		}
		return dev
	}))
	res := w.remove(gone, "/Library/Application Support/"+gone)
	w.wantFailed(res, ReasonOtherVolume)
	if !exists(p) || len(w.trashNames()) != 0 {
		t.Error("the item moved")
	}
}

func TestEntryOnAnotherVolumeThanItsFolder(t *testing.T) {
	w := newWorld(t)
	p := w.lib("Application Support", gone)
	w.mkdir(p)
	n := 0
	t.Cleanup(SetVolumeForTest(func(role string, dev uint64) uint64 {
		if role == "source" {
			n++
			if n == 1 {
				return dev + 7 // the entry's figure comes first
			}
		}
		return dev
	}))
	res := w.remove(gone, "/Library/Application Support/"+gone)
	w.wantFailed(res, ReasonOtherVolume)
	if !exists(p) {
		t.Error("moved")
	}
}

// Nothing in the Trash is overwritten.
func TestTrashNameCollisionKeepsBoth(t *testing.T) {
	w := newWorld(t)
	w.write(filepath.Join(w.home, ".Trash", gone), "older")
	w.mkdir(w.lib("Application Support", gone))
	res := w.remove(gone, "/Library/Application Support/"+gone)
	if res.State != StateDone || res.TrashedTo != trashed(gone+" 2") {
		t.Fatalf("%+v", res)
	}
	b, _ := os.ReadFile(filepath.Join(w.home, ".Trash", gone))
	if string(b) != "older" {
		t.Error("the older item was overwritten")
	}
}

// The Trash is used only when it is the person's own folder.
func TestTrashRules(t *testing.T) {
	cases := map[string]func(w *world){
		"missing": func(w *world) { os.Remove(filepath.Join(w.home, ".Trash")) },
		"a link": func(w *world) {
			os.Remove(filepath.Join(w.home, ".Trash"))
			w.mkdir(filepath.Join(w.home, "other"))
			os.Symlink(filepath.Join(w.home, "other"), filepath.Join(w.home, ".Trash"))
		},
		"a file": func(w *world) {
			os.Remove(filepath.Join(w.home, ".Trash"))
			w.write(filepath.Join(w.home, ".Trash"), "x")
		},
	}
	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			p := w.lib("Application Support", gone)
			w.mkdir(p)
			set(w)
			res := w.remove(gone, "/Library/Application Support/"+gone)
			w.wantRefused(res, ReasonNoTrash)
			if !exists(p) {
				t.Error("the item moved")
			}
			if name == "missing" && exists(filepath.Join(w.home, ".Trash")) {
				t.Error("the Trash was created")
			}
		})
	}
}

// A failed hand-over is a failure that says where the item is.
func TestGiveFailureIsReported(t *testing.T) {
	w := newWorld(t)
	w.mkdir(w.lib("Application Support", gone))
	t.Cleanup(SetGiveForTest(func(int, uint32, uint32) (int, error) { return 0, errors.New("not permitted") }))
	res := w.remove(gone, "/Library/Application Support/"+gone)
	w.wantFailed(res, ReasonNotGiven)
	if res.TrashedTo != trashed(gone) || !exists(filepath.Join(w.home, ".Trash", gone)) {
		t.Errorf("%+v", res)
	}
	if last := w.log.lines[len(w.log.lines)-1]; last.State != "failed" || last.TrashedTo == "" || last.Path == "" {
		t.Errorf("last line %+v", last)
	}
}

// A dry run checks everything and changes nothing.
func TestDryRunChangesNothing(t *testing.T) {
	w := newWorld(t)
	SetEffectiveUIDForTest(501)
	d := w.daemon(gone+".plist", gone)
	w.loaded[gone] = true
	w.write(w.lib("Application Support", gone, "a"), "x")
	w.ageSupport()
	before := w.snapshot()
	check := func(res Result, err error, state string) {
		t.Helper()
		if err != nil || res.State != state {
			t.Fatalf("%+v %v", res, err)
		}
		if strings.Join(before, "\n") != strings.Join(w.snapshot(), "\n") {
			t.Error("the tree changed")
		}
		if len(w.log.lines) != 0 || w.bootCount() != 0 || len(w.given) != 0 {
			t.Error("a line, a launchctl call or a hand-over")
		}
	}
	res, err := RemoveSystemFile(context.Background(), nil, gone, "/Library/LaunchDaemons/"+gone+".plist", Options{DryRun: true})
	check(res, err, StateWould)
	if len(res.Steps) != 2 || !strings.Contains(res.Steps[0], "stop the launch daemon") {
		t.Errorf("steps %v", res.Steps)
	}
	res, err = RemoveSystemFile(context.Background(), nil, gone, "/Library/Application Support/"+gone, Options{DryRun: true})
	check(res, err, StateWould)
	res, err = StopDaemon(context.Background(), nil, gone, gone, Options{DryRun: true})
	check(res, err, StateWould)
	// A dry run makes the checks too.
	res, err = RemoveSystemFile(context.Background(), nil, "com.apple.thing", "/Library/Application Support/com.apple.thing", Options{DryRun: true})
	check(res, err, StateRefused)
	w.install("Gone", gone)
	before = w.snapshot()
	res, err = RemoveSystemFile(context.Background(), nil, gone, "/Library/Application Support/"+gone, Options{DryRun: true})
	check(res, err, StateRefused)
	if res.Reason != ReasonInstalled || !exists(d) {
		t.Errorf("%+v", res)
	}
}

// A dry run as root also changes nothing.
func TestDryRunAsRootAlsoChangesNothing(t *testing.T) {
	w := newWorld(t)
	w.write(w.lib("Application Support", gone, "a"), "x")
	w.ageSupport()
	before := w.snapshot()
	res, _ := RemoveSystemFile(context.Background(), w.log, gone, "/Library/Application Support/"+gone, Options{DryRun: true})
	if res.State != StateWould || len(w.log.lines) != 0 || strings.Join(before, "\n") != strings.Join(w.snapshot(), "\n") {
		t.Errorf("%+v", res)
	}
}

func itoa(u uint32) string {
	const d = "0123456789"
	if u == 0 {
		return "0"
	}
	var b []byte
	for ; u > 0; u /= 10 {
		b = append([]byte{d[u%10]}, b...)
	}
	return string(b)
}

// What is in the item at the check is what may be given, as with every move.
func TestRemoveSystemFileRefusesAHardLinkInTheItem(t *testing.T) {
	w := newWorld(t)
	p := w.lib("Application Support", gone)
	w.write(filepath.Join(p, "a"), "x")
	if err := os.Link(filepath.Join(p, "a"), p+".other"); err != nil {
		t.Fatal(err)
	}
	res := w.remove(gone, "/Library/Application Support/"+gone)
	w.wantRefused(res, ReasonHardLinks)
	if !exists(p) || len(w.given) != 0 {
		t.Errorf("given %v", w.given)
	}
}

func TestRemoveSystemFileDoesNotGiveWhatCameAfterTheSurvey(t *testing.T) {
	w := newWorld(t)
	p := w.lib("Application Support", gone)
	w.write(filepath.Join(p, "a"), "x")
	var planted fileKey
	onRename(t, func() {
		w.write(filepath.Join(p, "planted"), "y")
		st := statOf(t, filepath.Join(p, "planted"))
		planted = keyOf(&st)
	})
	if res := w.remove(gone, "/Library/Application Support/"+gone); res.State != StateDone {
		t.Fatalf("%+v", res)
	}
	seamMu.Lock()
	ids := giveIDs
	seamMu.Unlock()
	if _, ok := ids[planted]; ok || len(ids) != 2 {
		t.Errorf("the hand-over was told %d entries, the planted one among them: %v", len(ids), ok)
	}
}
