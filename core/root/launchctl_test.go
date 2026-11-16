//go:build preentest

package root

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/apps"
)

// S2. Mutation caught: a label that is empty, has a foreign character, too few
// parts or too many bytes reaches the argument list of launchctl.
func TestLabelIsValidatedBeforeAnArgumentListIsBuilt(t *testing.T) {
	bad := []string{"", ".", "..", "a", "a.b", "com.foo", "com..foo", ".com.foo.bar", "com.foo.bar.", "com.foo/bar.x",
		"com.foo bar.x", "com.foo.bar\n", "com.foo.bar\x00", "system/com.foo.bar", "-x.y.z/", "com.föö.bar",
		"com.foo.bar;x", "com." + strings.Repeat("a", 200)}
	for _, l := range bad {
		if _, err := bootoutArgs(l); err == nil {
			t.Errorf("bootoutArgs accepted %q", l)
		}
		if _, err := printArgs(l); err == nil {
			t.Errorf("printArgs accepted %q", l)
		}
		if validLabel(l) == nil {
			t.Errorf("validLabel accepted %q", l)
		}
	}
	good := []string{"com.foo.bar", "com.foo-x.bar_y", "a.b.c", "com.example.Daemon.helper2", strings.Repeat("a", 66) + "." + strings.Repeat("b", 66) + "." + strings.Repeat("c", 66)}
	for _, l := range good {
		if validLabel(l) != nil {
			t.Errorf("validLabel refused %q", l)
		}
	}
	if validLabel(strings.Repeat("a.", 100)+"a") == nil {
		t.Error("a label over 200 bytes was accepted")
	}
	args, err := bootoutArgs("com.foo.bar")
	if err != nil || strings.Join(args, " ") != "bootout system/com.foo.bar" {
		t.Errorf("bootout argv %v %v", args, err)
	}
	args, err = printArgs("com.foo.bar")
	if err != nil || strings.Join(args, " ") != "print system/com.foo.bar" {
		t.Errorf("print argv %v %v", args, err)
	}
}

// Mutation caught: stop and the loaded check reach launchctl with a label that
// fails the rules.
func TestStopAndLoadedCheckRefuseABadLabel(t *testing.T) {
	w := newWorld(t)
	r := newRun(w.log, ActionStopDaemon, gone, "/x", "")
	r.res.Person = w.uid
	res, _ := r.stop(context.Background(), &target{label: ""})
	if res.State != StateRefused || res.Reason != ReasonLabel || w.bootCount() != 0 {
		t.Errorf("stop: %+v boots %d", res, w.bootCount())
	}
	if _, pr := loadedFromPlist(context.Background(), &target{label: "system/x"}); pr == nil || pr.reason != ReasonLabel {
		t.Errorf("loaded check: %v", pr)
	}
}

// The text of launchctl print below is written by hand to look like what it
// prints for a loaded daemon. It is NOT a recording from a real run.
const printLoaded = "system/com.example.daemon = {\n" +
	"\tactive count = 1\n" +
	"\tpath = /Library/LaunchDaemons/com.example.daemon.plist\n" +
	"\ttype = LaunchDaemon\n" +
	"\tstate = running\n" +
	"\n" +
	"\tprogram = /usr/local/bin/example\n" +
	"\targuments = {\n" +
	"\t\t/usr/local/bin/example\n" +
	"\t}\n" +
	"\n" +
	"\tendpoints = {\n" +
	"\t\t\"com.example.daemon\" = {\n" +
	"\t\t\tport = 0x1234\n" +
	"\t\t\tpath = /tmp/not-the-plist\n" +
	"\t\t}\n" +
	"\t}\n" +
	"}\n"

// Not a real recording either: a service that an app registered from inside its
// bundle (the path is the plist in the bundle).
const printFromBundle = "system/com.example.daemon = {\n" +
	"\tactive count = 1\n" +
	"\tpath = /Applications/Example.app/Contents/Library/LaunchDaemons/com.example.daemon.plist\n" +
	"\ttype = LaunchDaemon\n" +
	"}\n"

// Not a real recording: no path line at all, and two path lines.
const printNoPath = "system/com.example.daemon = {\n\tactive count = 1\n\ttype = LaunchDaemon\n\tendpoints = {\n\t\tpath = /x\n\t}\n}\n"
const printTwoPaths = "system/com.example.daemon = {\n\tpath = /a.plist\n\tpath = /b.plist\n}\n"

// Mutation caught: the path of a nested block is taken for the plist, a line
// with another indentation is accepted, or an ambiguous answer is guessed.
func TestParsePrintPath(t *testing.T) {
	cases := []struct {
		name, text, want string
		ok               bool
	}{
		{"loaded daemon", printLoaded, "/Library/LaunchDaemons/com.example.daemon.plist", true},
		{"from a bundle", printFromBundle, "/Applications/Example.app/Contents/Library/LaunchDaemons/com.example.daemon.plist", true},
		{"no path at level one", printNoPath, "", false},
		{"two paths", printTwoPaths, "", false},
		{"empty", "", "", false},
		{"spaces for the tab", "system/x = {\n    path = /a.plist\n}\n", "", false},
		{"path with spaces", "system/x = {\n\tpath = /Library/Launch Daemons/a b.plist\n}\n", "/Library/Launch Daemons/a b.plist", true},
		{"empty path", "system/x = {\n\tpath = \n}\n", "", false},
		{"windows line ends", "system/x = {\r\n\tpath = /a.plist\r\n}\r\n", "/a.plist", true},
	}
	for _, c := range cases {
		got, ok := parsePrintPath(c.text)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got %q %v, want %q %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

// S3. Mutation caught: a service loaded from another plist is stopped, or an
// answer without a path is taken as "from our plist".
func TestLoadedFromElsewhereIsRefused(t *testing.T) {
	for name, path := range map[string]func(w *world) string{
		"another plist": func(w *world) string {
			return "/Applications/Example.app/Contents/Library/LaunchDaemons/" + gone + ".plist"
		},
		"no path":          func(w *world) string { return "" },
		"another spelling": func(w *world) string { return strings.ToUpper(w.lib("LaunchDaemons", gone+".plist")) },
		"the folder only":  func(w *world) string { return w.lib("LaunchDaemons") },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			p := w.daemon(gone+".plist", gone)
			w.loaded[gone] = true
			w.printPath = func(string) string { return path(w) }
			res := w.remove(gone, "/Library/LaunchDaemons/"+gone+".plist")
			w.wantRefused(res, ReasonLoadedElsewhere)
			if w.bootCount() != 0 || !exists(p) {
				t.Error("stopped or moved")
			}
			sres, _ := StopDaemon(context.Background(), w.log, gone, gone, Options{})
			w.wantRefused(sres, ReasonLoadedElsewhere)
			if w.bootCount() != 0 {
				t.Error("stop-daemon stopped it")
			}
		})
	}
	// Loaded from the plist that was checked: it goes ahead.
	w := newWorld(t)
	w.daemon(gone+".plist", gone)
	w.loaded[gone] = true
	if res := w.remove(gone, "/Library/LaunchDaemons/"+gone+".plist"); res.State != StateDone || !res.Stopped {
		t.Errorf("%+v", res)
	}
}

// Mutation caught: stop-daemon stops a service that is not loaded, or reports a
// failure for it.
func TestStopDaemonNotLoaded(t *testing.T) {
	w := newWorld(t)
	w.daemon(gone+".plist", gone)
	res, _ := StopDaemon(context.Background(), w.log, gone, gone, Options{})
	if res.State != StateDone || res.Stopped || w.bootCount() != 0 {
		t.Errorf("%+v boots %d", res, w.bootCount())
	}
}

// M2. Mutation caught: the running programs counted are only some users'
// (the engine's own, the person's, root's), not every user's: another
// logged-in person or a service user may run the app.
func TestRunningProgramsOfEveryUserCount(t *testing.T) {
	w := newWorld(t)
	w.mkdir(w.lib("Application Support", gone))
	apps.SetRunningIDsForUsersForTest(func([]uint32) ([]string, bool, error) { return nil, true, nil })
	apps.SetRunningIDsForTest(func() ([]string, bool, error) { return nil, true, nil })
	apps.SetRunningIDsForEveryoneForTest(func() ([]string, bool, error) { return []string{gone}, true, nil })
	res := w.remove(gone, "/Library/Application Support/"+gone)
	w.wantRefused(res, ReasonInstalled)
	if !exists(w.lib("Application Support", gone)) {
		t.Error("moved")
	}
}

// Mutation caught: a process that cannot be read, or a process list that
// cannot be had, is ignored.
func TestUnreadableProcessRefuses(t *testing.T) {
	w := newWorld(t)
	w.mkdir(w.lib("Application Support", gone))
	apps.SetRunningIDsForEveryoneForTest(func() ([]string, bool, error) { return nil, false, nil })
	res := w.remove(gone, "/Library/Application Support/"+gone)
	w.wantRefused(res, ReasonIndexUnsure)
	apps.SetRunningIDsForEveryoneForTest(func() ([]string, bool, error) { return nil, true, os.ErrPermission })
	res = w.remove(gone, "/Library/Application Support/"+gone)
	w.wantRefused(res, ReasonIndexUnsure)
}

// Mutation caught: the person's own ~/Applications is not read.
func TestPersonsOwnApplicationsCount(t *testing.T) {
	w := newWorld(t)
	w.mkdir(w.lib("Application Support", gone))
	w.write(filepath.Join(w.home, "Applications", "Gone.app", "Contents", "Info.plist"), plistXML("CFBundleIdentifier", gone))
	res := w.remove(gone, "/Library/Application Support/"+gone)
	w.wantRefused(res, ReasonInstalled)
}

// Mutation caught: move() does not ask Launch Services again before the move.
func TestLaunchServicesAskedAgainBeforeTheMove(t *testing.T) {
	w := newWorld(t)
	p := w.lib("Application Support", gone)
	w.mkdir(p)
	appeared := false
	apps.SetLaunchServicesForTest(func(id string) (bool, error) {
		return id == "com.apple.finder" || (appeared && strings.EqualFold(id, gone)), nil
	})
	t.Cleanup(SetBeforeMoveForTest(func() { appeared = true }))
	res := w.remove(gone, "/Library/Application Support/"+gone)
	w.wantRefused(res, ReasonInstalled)
	if !exists(p) || len(w.trashNames()) != 0 {
		t.Error("moved")
	}
}

// Mutation caught: move() does not check that the Trash is the one that was
// checked (same name, another folder).
func TestTrashReplacedBetweenCheckAndMove(t *testing.T) {
	w := newWorld(t)
	p := w.lib("Application Support", gone)
	w.mkdir(p)
	trash := filepath.Join(w.home, ".Trash")
	t.Cleanup(SetBeforeMoveForTest(func() {
		os.Rename(trash, trash+"-old")
		os.Mkdir(trash, 0o700)
	}))
	res := w.remove(gone, "/Library/Application Support/"+gone)
	w.wantRefused(res, ReasonChanged)
	if !exists(p) {
		t.Error("moved")
	}
	if es, _ := os.ReadDir(trash); len(es) != 0 {
		t.Error("something reached the new Trash")
	}
}

// Mutation caught: the Trash owner is not compared with the person.
func TestTrashOwnerMustBeThePerson(t *testing.T) {
	w := newWorld(t)
	p := Person{uid: w.uid + 1, gid: w.gid, home: personHome, phys: w.home}
	fd, _, _, pr := openTrash(p, uint64(volumeIDOf(t, w.home)))
	if pr == nil || pr.reason != ReasonNoTrash {
		if fd > 0 {
			t.Error("the Trash of another user was opened")
		}
		t.Errorf("%v", pr)
	}
}
