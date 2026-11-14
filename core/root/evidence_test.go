//go:build preentest

package root

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// plistWith makes a launchd plist with a Label and the program keys given.
func plistWith(label, program string, args []string, bundleProgram string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>`)
	b.WriteString("<key>Label</key><string>" + label + "</string>")
	if program != "" {
		b.WriteString("<key>Program</key><string>" + program + "</string>")
	}
	if args != nil {
		b.WriteString("<key>ProgramArguments</key><array>")
		for _, a := range args {
			b.WriteString("<string>" + a + "</string>")
		}
		b.WriteString("</array>")
	}
	if bundleProgram != "" {
		b.WriteString("<key>BundleProgram</key><string>" + bundleProgram + "</string>")
	}
	b.WriteString("</dict></plist>")
	return b.String()
}

// S1 (a). Mutation caught: a plist whose program is still there is removed (any
// of the three keys is not looked at), or a missing or relative program blocks
// the removal, or a program that cannot be told apart from absent is taken as
// absent.
func TestProgramOfAPlistMustBeGone(t *testing.T) {
	cases := map[string]struct {
		content func(w *world) string
		reason  string // "" when the removal goes ahead
	}{
		"Program present": {func(w *world) string {
			w.write(filepath.Join(w.sys, "usr/local/bin/foo"), "x")
			return plistWith(gone, "/usr/local/bin/foo", nil, "")
		}, ReasonProgramPresent},
		"first argument present": {func(w *world) string {
			w.write(filepath.Join(w.sys, "usr/local/bin/foo"), "x")
			return plistWith(gone, "", []string{"/usr/local/bin/foo", "--run"}, "")
		}, ReasonProgramPresent},
		"a folder is present too": {func(w *world) string {
			w.mkdir(filepath.Join(w.sys, "opt/app.app"))
			return plistWith(gone, "/opt/app.app", nil, "")
		}, ReasonProgramPresent},
		"present as a link": {func(w *world) string {
			os.Symlink("/nowhere", filepath.Join(w.sys, "usr-link"))
			return plistWith(gone, "/usr-link", nil, "")
		}, ReasonProgramPresent},
		"link on the way": {func(w *world) string {
			w.mkdir(filepath.Join(w.home, "real"))
			os.Symlink(filepath.Join(w.home, "real"), filepath.Join(w.sys, "opt"))
			return plistWith(gone, "/opt/x", nil, "")
		}, ReasonProgramPresent},
		"dot dot cannot be told": {func(w *world) string {
			return plistWith(gone, "/usr/../usr/foo", nil, "")
		}, ReasonProgramPresent},
		"Program missing": {func(w *world) string {
			return plistWith(gone, "/usr/local/bin/foo", nil, "")
		}, ""},
		"folder on the way missing": {func(w *world) string {
			return plistWith(gone, "/nothing/here/foo", nil, "")
		}, ""},
		"a file on the way": {func(w *world) string {
			w.write(filepath.Join(w.sys, "usr/file"), "x")
			return plistWith(gone, "/usr/file/foo", nil, "")
		}, ""},
		// A name that is not an absolute path is looked up by launchd in a
		// search path or relative to a bundle, so whether it is there cannot
		// be told: it counts as present.
		"relative Program": {func(w *world) string {
			return plistWith(gone, "usr/local/bin/foo", nil, "")
		}, ReasonProgramPresent},
		"bare first argument": {func(w *world) string {
			return plistWith(gone, "", []string{"sh", "-c", "exec /usr/local/bin/foo"}, "")
		}, ReasonProgramPresent},
		"home-relative first argument": {func(w *world) string {
			return plistWith(gone, "", []string{"~/bin/x"}, "")
		}, ReasonProgramPresent},
		"relative BundleProgram": {func(w *world) string {
			return plistWith(gone, "", nil, "Contents/MacOS/foo")
		}, ReasonProgramPresent},
		"absolute Program missing, bare first argument": {func(w *world) string {
			return plistWith(gone, "/usr/local/bin/foo", []string{"foo"}, "")
		}, ReasonProgramPresent},
		// A program on a network share or another volume is not looked at:
		// that could mount a share or wait on one. It counts as present.
		"under /net": {func(w *world) string {
			return plistWith(gone, "/net/host/bin/foo", nil, "")
		}, ReasonProgramPresent},
		"under /Volumes": {func(w *world) string {
			return plistWith(gone, "", []string{"/Volumes/Backup/bin/foo"}, "")
		}, ReasonProgramPresent},
		"under /VOLUMES spelt otherwise": {func(w *world) string {
			return plistWith(gone, "/VOLUMES/Backup/bin/foo", nil, "")
		}, ReasonProgramPresent},
		"under /Network": {func(w *world) string {
			return plistWith(gone, "/Network/Servers/x/foo", nil, "")
		}, ReasonProgramPresent},
		"a folder that cannot be opened": {func(w *world) string {
			locked := filepath.Join(w.sys, "opt", "locked")
			w.mkdir(filepath.Join(locked, "bin"))
			os.Chmod(locked, 0)
			w.t.Cleanup(func() { os.Chmod(locked, 0o755) })
			return plistWith(gone, "/opt/locked/bin/foo", nil, "")
		}, ReasonProgramPresent},
		"no program keys": {func(w *world) string { return plistWith(gone, "", nil, "") }, ""},
	}
	for name, c := range cases {
		for _, folder := range []string{"LaunchDaemons", "LaunchAgents"} {
			t.Run(name+"/"+folder, func(t *testing.T) {
				w := newWorld(t)
				p := w.lib(folder, gone+".plist")
				w.write(p, c.content(w))
				w.loaded[gone] = true
				res := w.remove(gone, "/Library/"+folder+"/"+gone+".plist")
				if c.reason == "" {
					if res.State != StateDone {
						t.Fatalf("%+v", res)
					}
					return
				}
				w.wantRefused(res, c.reason)
				if !exists(p) || w.bootCount() != 0 {
					t.Error("the plist moved or the daemon was stopped")
				}
			})
		}
	}
}

// Mutation caught: a folder on the way of a program that is on another volume
// than the system's is looked into, so a missing program there counts as
// absent.
func TestProgramOnAnotherVolumeCountsAsPresent(t *testing.T) {
	w := newWorld(t)
	w.mkdir(filepath.Join(w.sys, "usr", "local", "bin"))
	w.write(w.lib("LaunchDaemons", gone+".plist"), plistWith(gone, "/usr/local/bin/foo", nil, ""))
	t.Cleanup(SetVolumeForTest(func(role string, dev uint64) uint64 {
		if role == "program" {
			return dev + 1
		}
		return dev
	}))
	res := w.remove(gone, "/Library/LaunchDaemons/"+gone+".plist")
	w.wantRefused(res, ReasonProgramPresent)
	if !exists(w.lib("LaunchDaemons", gone+".plist")) || w.bootCount() != 0 {
		t.Error("the plist moved or the daemon was stopped")
	}
}

// Mutation caught: stop-daemon does not make the program check.
func TestStopDaemonRefusesWhileTheProgramIsThere(t *testing.T) {
	w := newWorld(t)
	w.write(filepath.Join(w.sys, "usr/local/bin/foo"), "x")
	w.write(w.lib("LaunchDaemons", gone+".plist"), plistWith(gone, "", []string{"/usr/local/bin/foo"}, ""))
	w.loaded[gone] = true
	res, _ := StopDaemon(context.Background(), w.log, gone, gone, Options{})
	w.wantRefused(res, ReasonProgramPresent)
	if w.bootCount() != 0 {
		t.Error("launchctl was asked to stop it")
	}
	res, _ = StopDaemon(context.Background(), nil, gone, gone, Options{DryRun: true})
	w.wantRefused(res, ReasonProgramPresent)
}

// S1 (b). Mutation caught: a helper that a daemon names is moved; a plist
// that cannot be read is skipped; a different helper blocks the removal.
func TestHelperInUse(t *testing.T) {
	helper := "/Library/PrivilegedHelperTools/" + gone + ".helper"
	cases := map[string]struct {
		prep   func(w *world)
		reason string
	}{
		"Program names it": {func(w *world) {
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", helper, nil, ""))
		}, ReasonHelperInUse},
		"first argument names it": {func(w *world) {
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", "", []string{helper, "x"}, ""))
		}, ReasonHelperInUse},
		"another case of the name": {func(w *world) {
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", strings.ToUpper(helper), nil, ""))
		}, ReasonHelperInUse},
		"a plist that cannot be read": {func(w *world) {
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), "junk")
		}, ReasonHelperInUse},
		"a plist that is a link": {func(w *world) {
			w.write(filepath.Join(w.home, "x.plist"), plistWith("x", "", nil, ""))
			os.Symlink(filepath.Join(w.home, "x.plist"), w.lib("LaunchDaemons", "com.other.thing.plist"))
		}, ReasonHelperInUse},
		"a later argument names it": {func(w *world) {
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", "", []string{"/bin/sh", "-c", helper}, ""))
		}, ReasonHelperInUse},
		"inside a longer argument": {func(w *world) {
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", "", []string{"/bin/sh", "-c", "exec " + helper + " --run"}, ""))
		}, ReasonHelperInUse},
		"by the data volume's second name": {func(w *world) {
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", "/System/Volumes/Data"+helper, nil, ""))
		}, ReasonHelperInUse},
		"with doubled slashes": {func(w *world) {
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", "", []string{"/bin/sh", "-c", "//Library//PrivilegedHelperTools//" + gone + ".helper"}, ""))
		}, ReasonHelperInUse},
		"by its name from its folder": {func(w *world) {
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", "", []string{"/bin/sh", "-c", "cd /Library/PrivilegedHelperTools; ./" + gone + ".helper"}, ""))
		}, ReasonHelperInUse},
		"through a link to it": {func(w *world) {
			w.mkdir(filepath.Join(w.sys, "usr", "local", "bin"))
			os.Symlink(helper, filepath.Join(w.sys, "usr", "local", "bin", "h"))
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", "/usr/local/bin/h", nil, ""))
		}, ReasonHelperInUse},
		"through a relative link inside an argument": {func(w *world) {
			w.mkdir(filepath.Join(w.sys, "usr", "local", "bin"))
			os.Symlink("../../../Library/PrivilegedHelperTools/"+gone+".helper", filepath.Join(w.sys, "usr", "local", "bin", "h"))
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", "", []string{"/bin/sh", "-c", "/usr/local/bin/h --run"}, ""))
		}, ReasonHelperInUse},
		"through a link whose target goes up": {func(w *world) {
			w.mkdir(filepath.Join(w.sys, "usr", "local", "bin"))
			os.Symlink("/usr/local/bin/../../../Library/PrivilegedHelperTools/"+gone+".helper", filepath.Join(w.sys, "usr", "local", "bin", "h"))
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", "/usr/local/bin/h", nil, ""))
		}, ReasonHelperInUse},
		"through a hard link": {func(w *world) {
			w.mkdir(filepath.Join(w.sys, "opt"))
			os.Link(w.lib("PrivilegedHelperTools", gone+".helper"), filepath.Join(w.sys, "opt", "tool"))
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", "/opt/tool", nil, ""))
		}, ReasonHelperInUse},
		"arguments that are not a list of strings": {func(w *world) {
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), `<?xml version="1.0"?><plist version="1.0"><dict><key>Label</key><string>com.other.thing</string>`+
				`<key>ProgramArguments</key><array><string>/bin/sh</string><integer>1</integer></array></dict></plist>`)
		}, ReasonHelperInUse},
		"another helper": {func(w *world) {
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", "/Library/PrivilegedHelperTools/com.other.helper", nil, ""))
		}, ""},
		"a helper with a longer name": {func(w *world) {
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", helper+"x", nil, ""))
		}, ""},
		"a helper whose name only starts the same": {func(w *world) {
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", "", []string{"/bin/sh", "-c", helper + ".other --run"}, ""))
		}, ""},
		"a link to something else": {func(w *world) {
			w.write(filepath.Join(w.sys, "opt", "real"), "x")
			os.Symlink("/opt/real", filepath.Join(w.sys, "opt", "h"))
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", "/opt/h", []string{"/opt/h", "/Volumes/Backup/x"}, ""))
		}, ""},
		"another program runs": {func(w *world) {
			w.exes = []string{"/usr/libexec/other", "/Library/PrivilegedHelperTools/com.other.helper"}
		}, ""},
		"it runs": {func(w *world) {
			w.exes = []string{"/usr/libexec/other", helper}
		}, ReasonHelperRunning},
		"it runs under another spelling": {func(w *world) {
			w.exes = []string{strings.ToUpper("/System/Volumes/Data" + helper)}
		}, ReasonHelperRunning},
		"it runs by its place below the system root": {func(w *world) {
			w.exes = []string{w.lib("PrivilegedHelperTools", gone+".helper")}
		}, ReasonHelperRunning},
		"it runs through a hard link": {func(w *world) {
			w.mkdir(filepath.Join(w.sys, "opt"))
			os.Link(w.lib("PrivilegedHelperTools", gone+".helper"), filepath.Join(w.sys, "opt", "tool"))
			w.exes = []string{"/opt/tool"}
		}, ReasonHelperRunning},
		"a process cannot be inspected":  {func(w *world) { w.unreadable = 1 }, ReasonHelperRunning},
		"the processes cannot be listed": {func(w *world) { w.procErr = os.ErrPermission }, ReasonHelperRunning},
		"no daemons":                     {func(w *world) {}, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.write(w.lib("PrivilegedHelperTools", gone+".helper"), "bin")
			c.prep(w)
			res := w.remove(gone, helper)
			if c.reason == "" {
				if res.State != StateDone {
					t.Fatalf("%+v", res)
				}
				return
			}
			w.wantRefused(res, c.reason)
			if !exists(w.lib("PrivilegedHelperTools", gone+".helper")) {
				t.Error("the helper moved")
			}
		})
	}
}

// Mutation caught: a program inside a helper that is a folder is not matched,
// in a daemon's plist or as a running program.
func TestHelperFolderInUse(t *testing.T) {
	helper := "/Library/PrivilegedHelperTools/" + gone
	inside := helper + "/Contents/MacOS/tool"
	for name, prep := range map[string]func(w *world){
		"a plist names a program inside": func(w *world) {
			w.write(w.lib("LaunchDaemons", "com.other.thing.plist"), plistWith("com.other.thing", inside, nil, ""))
		},
		"a program inside runs": func(w *world) { w.exes = []string{inside} },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.write(w.lib("PrivilegedHelperTools", gone, "Contents", "MacOS", "tool"), "bin")
			prep(w)
			res := w.remove(gone, helper)
			if res.State != StateRefused || (res.Reason != ReasonHelperInUse && res.Reason != ReasonHelperRunning) {
				t.Fatalf("%+v", res)
			}
			if !exists(w.lib("PrivilegedHelperTools", gone)) {
				t.Error("the helper moved")
			}
		})
	}
	w := newWorld(t)
	w.write(w.lib("PrivilegedHelperTools", gone, "Contents", "MacOS", "tool"), "bin")
	if res := w.remove(gone, helper); res.State != StateDone {
		t.Errorf("nothing uses it: %+v", res)
	}
}

// S1 (c). Mutation caught: a folder that changed lately is moved, a change deep
// inside is not seen, or what cannot be measured counts as old.
func TestSupportFolderMustBeOld(t *testing.T) {
	recent := time.Now().Add(-2 * 24 * time.Hour)
	setup := func(w *world) string {
		d := w.lib("Application Support", gone)
		w.write(filepath.Join(d, "a", "b", "deep.bin"), "x")
		w.write(filepath.Join(d, "top.bin"), "x")
		return d
	}
	cases := map[string]func(t *testing.T, w *world, d string){
		"a file deep inside is recent": func(t *testing.T, w *world, d string) {
			os.Chtimes(filepath.Join(d, "a", "b", "deep.bin"), recent, recent)
		},
		"a file at the top is recent": func(t *testing.T, w *world, d string) {
			os.Chtimes(filepath.Join(d, "top.bin"), recent, recent)
		},
		"a folder inside is recent": func(t *testing.T, w *world, d string) {
			os.Chtimes(filepath.Join(d, "a"), recent, recent)
		},
		"the folder itself is recent": func(t *testing.T, w *world, d string) { os.Chtimes(d, recent, recent) },
		"an unreadable folder": func(t *testing.T, w *world, d string) {
			os.Chmod(filepath.Join(d, "a", "b"), 0)
			t.Cleanup(func() { os.Chmod(filepath.Join(d, "a", "b"), 0o755) })
		},
		"nested too deeply": func(t *testing.T, w *world, d string) {
			p := d
			for i := 0; i < maxWalkDepth+2; i++ {
				p = filepath.Join(p, "n")
			}
			os.MkdirAll(p, 0o755)
		},
		"too many entries": func(t *testing.T, w *world, d string) {
			prev := maxWalkEntries
			maxWalkEntries = 2
			t.Cleanup(func() { maxWalkEntries = prev })
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			d := setup(w)
			w.ageSupport()
			change(t, w, d)
			res, err := RemoveSystemFile(context.Background(), w.log, gone, "/Library/Application Support/"+gone, Options{})
			if err != nil {
				t.Fatal(err)
			}
			w.wantRefused(res, ReasonTooRecent)
			if !exists(d) {
				t.Error("moved")
			}
		})
	}
	t.Run("old", func(t *testing.T) {
		w := newWorld(t)
		setup(w)
		if res := w.remove(gone, "/Library/Application Support/"+gone); res.State != StateDone {
			t.Errorf("%+v", res)
		}
	})
	t.Run("a single recent file", func(t *testing.T) {
		w := newWorld(t)
		p := w.lib("Application Support", gone)
		w.write(p, "x")
		res, _ := RemoveSystemFile(context.Background(), w.log, gone, "/Library/Application Support/"+gone, Options{})
		w.wantRefused(res, ReasonTooRecent)
	})
}

// Mutation caught: the window is not 30 days (a change 29 days ago passes, 31
// days ago blocks).
func TestSupportWindowIsThirtyDays(t *testing.T) {
	for days, wantRefused := range map[int]bool{29: true, 31: false} {
		w := newWorld(t)
		d := w.lib("Application Support", gone)
		w.write(filepath.Join(d, "f"), "x")
		w.ageSupport()
		when := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
		os.Chtimes(filepath.Join(d, "f"), when, when)
		os.Chtimes(d, when, when)
		res, _ := RemoveSystemFile(context.Background(), w.log, gone, "/Library/Application Support/"+gone, Options{})
		if (res.State == StateRefused) != wantRefused {
			t.Errorf("%d days: %+v", days, res)
		}
	}
}
