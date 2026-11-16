//go:build preentest

package engine

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/scanner"
)

// tenMB is the least a Files scan may ask for; a file a little above it is
// large for the scan. The tests write as few as they can.
const tenMB = 10 << 20

func bigFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte{7}, tenMB+4096), 0o644); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-400 * 24 * time.Hour)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

// noSpotlight keeps a test from asking the real Spotlight for dates.
func noSpotlight(t *testing.T) {
	t.Helper()
	t.Cleanup(scanner.SetLastUsedForTest(func(string) (time.Time, bool) { return time.Time{}, false }))
}

func scanOpts(folder string) scanner.ScanOptions {
	return scanner.ScanOptions{Files: scanner.FilesOptions{Folder: folder, MinSize: tenMB}}
}

// The Files module is not offered until it is ready: without the test switch the
// engine refuses it as an unknown module, as it does for any module that is not
// ready.
func TestFilesModuleIsRefusedWhileNotReady(t *testing.T) {
	fakeHome(t)
	e := newEngine(t, newFakes())
	_, err := e.ScanWith(context.Background(), []string{"files"}, scanner.ScanOptions{}, nil, nil)
	if !errors.Is(err, scanner.ErrUnknownModule) {
		t.Errorf("error %v", err)
	}
}

func TestEngineScansTheFolderPicked(t *testing.T) {
	defer SetAllowNotReadyForTest(true)()
	noSpotlight(t)
	home := fakeHome(t)
	bigFile(t, filepath.Join(home, "Movies", "film.mov"))
	bigFile(t, filepath.Join(home, "Music", "song.wav"))
	e := newEngine(t, newFakes())
	sess, err := e.ScanWith(context.Background(), []string{"files"}, scanOpts(filepath.Join(home, "Movies")), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	items := sess.Items()
	if len(items) != 1 || !strings.HasSuffix(items[0].Path, "Movies/film.mov") || items[0].Module != "files" {
		t.Fatalf("items %+v", items)
	}
	if got, ok := e.Session(sess.ID()); !ok || got != sess {
		t.Error("the session is not kept")
	}
	// The home is the default folder.
	sess, err = e.ScanWith(context.Background(), []string{"files"}, scanner.ScanOptions{Files: scanner.FilesOptions{MinSize: tenMB}}, nil, nil)
	if err != nil || len(sess.Items()) != 2 {
		t.Errorf("home: %d items, %v", len(sess.Items()), err)
	}
}

// A folder that the check of records refuses is an error before anything is
// scanned: no session, and the error says it is an option that was refused.
func TestEngineRefusesAFolderTheCheckRefuses(t *testing.T) {
	defer SetAllowNotReadyForTest(true)()
	noSpotlight(t)
	home := fakeHome(t)
	bigFile(t, filepath.Join(home, "ok", "a.bin"))
	bigFile(t, filepath.Join(home, ".hidden", "b.bin"))
	if err := os.Symlink(filepath.Join(home, "ok"), filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	e := newEngine(t, newFakes())
	for _, folder := range []string{
		"/", "/etc", home + "/Library", filepath.Join(home, ".hidden"), filepath.Join(home, "link"),
		filepath.Join(home, "missing"), "relative/path", filepath.Join(home, "ok", "a.bin"),
		filepath.Join(home, "X.app"), filepath.Join(home, "ok") + "/",
	} {
		sess, err := e.ScanWith(context.Background(), []string{"files"}, scanOpts(folder), nil, nil)
		if !errors.Is(err, scanner.ErrFilesOption) || sess != nil {
			t.Errorf("%q: session %v, error %v", folder, sess, err)
		}
	}
	// The same folder is no problem for a scan that does not cover the module.
	if _, err := e.ScanWith(context.Background(), []string{"cleanup"}, scanOpts("/etc"), nil, nil); err != nil {
		t.Errorf("a folder for a module that is not scanned: %v", err)
	}
}

// The Files scan refuses to run when the process policies could not be set, and
// says so in a note; another module scans as usual.
func TestFilesScanRefusesWhenTheProcessPoliciesFailed(t *testing.T) {
	defer SetAllowNotReadyForTest(true)()
	noSpotlight(t)
	restore := fsx.FailPolicyCallsForTest(errors.New("policy refused"))
	defer restore()
	home := fakeHome(t)
	bigFile(t, filepath.Join(home, "a.bin"))
	put(t, filepath.Join(home, "Library/Caches/plaincache/f"), "cache data")
	e, err := newWith(Options{RecordsDir: filepath.Join(t.TempDir(), "r")}, newFakes().seams())
	if err != nil {
		t.Fatal(err)
	}
	if e.PolicyError() == nil {
		t.Fatal("the policy error is not set")
	}
	sess, err := e.ScanWith(context.Background(), []string{"cleanup", "files"}, scanOpts(""), nil, nil)
	if err != nil || sess.State() != scanner.Finished {
		t.Fatalf("state %v, error %v", sess.State(), err)
	}
	cleanup := 0
	for _, it := range sess.Items() {
		switch it.Module {
		case "files":
			t.Errorf("the Files scan ran: %s", it.Path)
		case "cleanup":
			cleanup++
		}
	}
	if cleanup == 0 {
		t.Error("Cleanup did not run")
	}
	var note scanner.RuleNote
	for _, n := range sess.Notes() {
		if n.Reason == scanner.ReasonProcessPolicy {
			note = n
		}
	}
	if note.RuleID != scanner.RuleLargeOld || !strings.Contains(note.Detail, "policy refused") {
		t.Errorf("note %+v", note)
	}
}

// The engine asks the lookup of open files once for the scan, and the answer is
// on the item. With no lookup of the test's own, nothing is open and the real
// process list is never read.
func TestFilesScanAsksTheOpenLookup(t *testing.T) {
	defer SetAllowNotReadyForTest(true)()
	noSpotlight(t)
	home := fakeHome(t)
	bigFile(t, filepath.Join(home, "held.bin"))
	bigFile(t, filepath.Join(home, "free.bin"))
	e := newEngine(t, newFakes())
	sess, err := e.ScanWith(context.Background(), []string{"files"}, scanOpts(""), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range sess.Items() {
		if it.OpenBy != "" || it.OpenUnknown {
			t.Errorf("a test build says something is open: %+v", it.FilesFields)
		}
	}
	calls := 0
	defer SetOpenForTest(func(_ context.Context, targets []scanner.OpenTarget) []scanner.OpenState {
		calls++
		out := make([]scanner.OpenState, len(targets))
		for i, tg := range targets {
			if strings.HasSuffix(tg.Paths[0], "/held.bin") {
				out[i].By = "Preview"
			}
		}
		return out
	})()
	e = newEngine(t, newFakes())
	sess, err = e.ScanWith(context.Background(), []string{"files"}, scanOpts(""), nil, nil)
	if err != nil || calls != 1 {
		t.Fatalf("calls %d, error %v", calls, err)
	}
	for _, it := range sess.Items() {
		want := ""
		if strings.HasSuffix(it.Path, "held.bin") {
			want = "Preview"
		}
		if it.OpenBy != want {
			t.Errorf("%s: open by %q, want %q", it.Path, it.OpenBy, want)
		}
	}
}
