//go:build preentest

package root

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/memory"
)

// Mutation caught: the gate is dropped or reads the wrong user, so an action
// runs without root.
func TestNotRootDoesNothing(t *testing.T) {
	w := newWorld(t)
	SetEffectiveUIDForTest(501)
	p := filepath.Join(w.lib("Application Support"), "com.gone.app")
	w.mkdir(p)
	before := w.snapshot()
	res := w.remove("com.gone.app", "/Library/Application Support/com.gone.app")
	w.wantRefused(res, ReasonNeedsRoot)
	if strings.Join(before, "\n") != strings.Join(w.snapshot(), "\n") {
		t.Error("the tree changed")
	}
	d := w.daemon("com.gone.app.plist", "com.gone.app")
	w.loaded["com.gone.app"] = true
	r2, _ := StopDaemon(context.Background(), w.log, "com.gone.app", "com.gone.app", Options{})
	w.wantRefused(r2, ReasonNeedsRoot)
	if w.bootCount() != 0 || !exists(d) {
		t.Error("a daemon was touched")
	}
}

// Mutation caught: SUDO_UID is trusted without checks (missing, root, not a
// number, unknown user, no home).
func TestPersonMustBeRealAndNotRoot(t *testing.T) {
	cases := map[string]func(w *world){
		"missing":      func(w *world) { SetSudoUIDForTest("", false) },
		"empty":        func(w *world) { SetSudoUIDForTest("", true) },
		"zero":         func(w *world) { SetSudoUIDForTest("0", true) },
		"not a number": func(w *world) { SetSudoUIDForTest("abc", true) },
		"negative":     func(w *world) { SetSudoUIDForTest("-5", true) },
		"too big":      func(w *world) { SetSudoUIDForTest("99999999999", true) },
		"unknown user": func(w *world) {
			SetPersonLookupForTest(func(uint32) (UserEntry, error) { return UserEntry{}, errors.New("no such user") })
		},
		"answer for root": func(w *world) {
			SetPersonLookupForTest(func(uint32) (UserEntry, error) { return UserEntry{UID: 0, Home: personHome}, nil })
		},
		"answer for another non-root user": func(w *world) {
			SetPersonLookupForTest(func(u uint32) (UserEntry, error) { return UserEntry{UID: u + 1, Home: personHome}, nil })
		},
		"user id below 501": func(w *world) {
			SetSudoUIDForTest("500", true)
			SetPersonLookupForTest(func(u uint32) (UserEntry, error) { return UserEntry{UID: u, Home: personHome}, nil })
		},
		"home not directly under Users": func(w *world) {
			w.mkdir(filepath.Join(w.sys, "var/x"))
			SetPersonLookupForTest(func(u uint32) (UserEntry, error) { return UserEntry{UID: u, Home: "/var/x"}, nil })
		},
		"home two levels under Users": func(w *world) {
			w.mkdir(filepath.Join(w.sys, "Users/a/b"))
			SetPersonLookupForTest(func(u uint32) (UserEntry, error) { return UserEntry{UID: u, Home: "/Users/a/b"}, nil })
		},
		"home is Users itself": func(w *world) {
			SetPersonLookupForTest(func(u uint32) (UserEntry, error) { return UserEntry{UID: u, Home: "/Users"}, nil })
		},
		"home is a link": func(w *world) {
			os.Rename(w.home, w.home+"-real")
			os.Symlink(w.home+"-real", w.home)
		},
		"home is a plain file": func(w *world) {
			os.RemoveAll(w.home)
			w.write(w.home, "x")
		},
		"home owned by another user": func(w *world) {
			// The user database names the next user id, who owns nothing here.
			SetSudoUIDForTest(itoa(w.uid+1), true)
			SetPersonLookupForTest(func(u uint32) (UserEntry, error) { return UserEntry{UID: u, Home: personHome}, nil })
		},
		"no home": func(w *world) {
			SetPersonLookupForTest(func(u uint32) (UserEntry, error) { return UserEntry{UID: u, Home: ""}, nil })
		},
		"relative home": func(w *world) {
			SetPersonLookupForTest(func(u uint32) (UserEntry, error) { return UserEntry{UID: u, Home: "x/y"}, nil })
		},
		"home missing": func(w *world) {
			SetPersonLookupForTest(func(u uint32) (UserEntry, error) { return UserEntry{UID: u, Home: "/Users/nope"}, nil })
		},
	}
	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.mkdir(w.lib("Application Support", "com.gone.app"))
			set(w)
			res := w.remove("com.gone.app", "/Library/Application Support/com.gone.app")
			w.wantRefused(res, ReasonNoPerson)
			if !exists(w.lib("Application Support", "com.gone.app")) {
				t.Error("the item was moved")
			}
		})
	}
}

// Mutation caught: the action goes ahead when its asked line is not written.
func TestAskedLineMustBeWritten(t *testing.T) {
	w := newWorld(t)
	d := w.daemon("com.gone.app.plist", "com.gone.app")
	w.loaded["com.gone.app"] = true
	w.log.failOn = "asked"
	res, err := RemoveSystemFile(context.Background(), w.log, "com.gone.app", "/Library/LaunchDaemons/com.gone.app.plist", Options{})
	if !errors.Is(err, ErrLog) || res.State != StateFailed || res.Reason != ReasonLogFailed {
		t.Fatalf("res %+v err %v", res, err)
	}
	if !exists(d) || w.bootCount() != 0 || len(w.trashNames()) != 0 || len(w.log.lines) != 0 {
		t.Error("something was done without the asked line")
	}
	r2, err := StopDaemon(context.Background(), w.log, "com.gone.app", "com.gone.app", Options{})
	if !errors.Is(err, ErrLog) || r2.State != StateFailed || w.bootCount() != 0 {
		t.Errorf("stop: %+v %v boots %d", r2, err, w.bootCount())
	}
}

// Mutation caught: no outcome line, or an outcome line without the asked line.
func TestLinesAskedThenOutcome(t *testing.T) {
	w := newWorld(t)
	w.mkdir(w.lib("Application Support", "com.gone.app"))
	res := w.remove("com.gone.app", "/Library/Application Support/com.gone.app")
	if res.State != StateDone {
		t.Fatalf("%+v", res)
	}
	if got := w.log.states(); got != "remove-system-file:asked,remove-system-file:done" {
		t.Errorf("lines = %s", got)
	}
	l := w.log.lines[1]
	if l.Path != "/Library/Application Support/com.gone.app" || l.BundleID != "com.gone.app" ||
		l.TrashedTo != trashed("com.gone.app") || l.Person != w.uid {
		t.Errorf("outcome line = %+v", l)
	}
	// A refusal leaves both lines too.
	w.log.lines = nil
	w.remove("com.gone.app", "/Library/Application Support/com.gone.app")
	if got := w.log.states(); got != "remove-system-file:asked,remove-system-file:refused" {
		t.Errorf("lines = %s", got)
	}
}

// Mutation caught: a failing outcome line is swallowed.
func TestOutcomeLineFailureIsReported(t *testing.T) {
	w := newWorld(t)
	w.mkdir(w.lib("Application Support", "com.gone.app"))
	w.log.failOn = "done"
	w.ageSupport()
	res, err := RemoveSystemFile(context.Background(), w.log, "com.gone.app", "/Library/Application Support/com.gone.app", Options{})
	if !errors.Is(err, ErrLog) || res.State != StateDone || !strings.Contains(res.Detail, "operations log") {
		t.Errorf("res %+v err %v", res, err)
	}
}

func freeWorld(t *testing.T, w *world, ran *int) {
	meta := map[string]struct {
		mode os.FileMode
	}{"/usr/sbin/purge": {0o755}, "/usr/sbin": {os.ModeDir | 0o755}, "/usr": {os.ModeDir | 0o755}, "/": {os.ModeDir | 0o755}}
	t.Cleanup(memory.SetSelfForTest(100, 1, "/x/preen"))
	t.Cleanup(memory.SetUserForTest(0, 0))
	t.Cleanup(memory.SetFreePauseForTest(time.Millisecond))
	t.Cleanup(memory.SetFileMetaForTest(func(p string) (os.FileMode, uint32, error) {
		m, ok := meta[p]
		if !ok {
			return 0, 0, os.ErrNotExist
		}
		return m.mode, 0, nil
	}))
	t.Cleanup(memory.SetPurgeForTest(func(ctx context.Context) (int, string, error) {
		*ran++
		return 0, "", nil
	}))
}

// Mutation caught: free runs without root, or leaves no root line.
func TestFreeThroughTheGate(t *testing.T) {
	w := newWorld(t)
	ran := 0
	freeWorld(t, w, &ran)
	SetEffectiveUIDForTest(501)
	res, _ := Free(context.Background(), w.log, Options{})
	w.wantRefused(res, ReasonNeedsRoot)
	if ran != 0 {
		t.Fatal("purge ran without root")
	}
	SetEffectiveUIDForTest(0)
	SetSudoUIDForTest("", false)
	res, _ = Free(context.Background(), w.log, Options{})
	w.wantRefused(res, ReasonNoPerson)
	if ran != 0 {
		t.Fatal("purge ran without a person")
	}
	SetSudoUIDForTest(itoa(w.uid), true)
	w.log.lines = nil
	res, err := Free(context.Background(), w.log, Options{})
	if err != nil || res.State != StateDone || ran != 1 || res.Free == nil {
		t.Fatalf("res %+v err %v ran %d", res, err, ran)
	}
	if got := w.log.states(); got != "free:asked,free:done" {
		t.Errorf("lines = %s", got)
	}
	if len(w.log.frees) != 2 {
		t.Errorf("memory's own lines = %d", len(w.log.frees))
	}
	// The asked line gates it.
	ran = 0
	w.log.failOn = "asked"
	res, err = Free(context.Background(), w.log, Options{})
	if !errors.Is(err, ErrLog) || ran != 0 || res.State != StateFailed {
		t.Errorf("res %+v err %v ran %d", res, err, ran)
	}
}

// Mutation caught: a dry run of free acts or needs a log.
func TestFreeDryRunDoesNothing(t *testing.T) {
	w := newWorld(t)
	ran := 0
	freeWorld(t, w, &ran)
	SetEffectiveUIDForTest(501)
	res, err := Free(context.Background(), nil, Options{DryRun: true})
	if err != nil || res.State != StateWould || ran != 0 || len(res.Steps) != 1 {
		t.Errorf("res %+v err %v ran %d", res, err, ran)
	}
}
