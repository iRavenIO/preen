//go:build preentest

package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/procs"
	"github.com/iRavenIO/preen/core/sharedlist"
)

func privacyHome(t *testing.T) (history string) {
	t.Helper()
	home := fakeHome(t)
	history = filepath.Join(home, "Library/Application Support/Microsoft Edge/Default/History")
	putText(t, history, "h")
	return history
}

func TestCleanPrivacyIsADryRunAndNeedsItsYes(t *testing.T) {
	history := privacyHome(t)
	res := runCmd(t, opts{terminal: true, stdin: "y\n"}, "clean", "--module", "privacy", "--item", history)
	if !exists(history) || !strings.Contains(res.stdout, "needs to be confirmed") {
		t.Errorf("dry run: %s\n%s", res.stdout, res.err)
	}
	res = runCmd(t, opts{terminal: true, stdin: "n\n"}, "clean", "--module", "privacy", "--item", history, "--apply")
	if !exists(history) || !strings.Contains(res.err, "Edge history of profile Default (1 file") {
		t.Errorf("no yes: %s\n%s", res.stdout, res.err)
	}
	res = runCmd(t, opts{terminal: true, stdin: "y\n"}, "clean", "--module", "privacy", "--item", history, "--apply")
	if exists(history) || !strings.Contains(res.err, "The Trash keeps it until you empty it.") ||
		!strings.Contains(res.err, "Also clears the list of downloads and the suggestions in the address bar.") {
		t.Errorf("yes: %d %s\n%s", res.code, res.stdout, res.err)
	}
}

func TestCleanPrivacyRefusesARunningBrowser(t *testing.T) {
	history := privacyHome(t)
	res := runCmd(t, opts{terminal: true, stdin: "y\n", running: map[string]string{"com.microsoft.edgemac": "Microsoft Edge"}},
		"clean", "--module", "privacy", "--item", history, "--apply")
	if !exists(history) || !strings.Contains(res.stdout, "quit Microsoft Edge to clean") {
		t.Errorf("%s\n%s", res.stdout, res.err)
	}
}

func TestCleanAllDoesNotReachPrivacy(t *testing.T) {
	history := privacyHome(t)
	res := runCmd(t, opts{terminal: true, stdin: strings.Repeat("y\n", 20)}, "clean", "--all", "--apply")
	if !exists(history) || strings.Contains(res.stdout+res.err, "Edge") {
		t.Errorf("%s\n%s", res.stdout, res.err)
	}
}

func TestCleanRecentItemsAndItsLineAboutTheService(t *testing.T) {
	home := fakeHome(t)
	dir := filepath.Join(home, "Library/Application Support/com.apple.sharedfilelist")
	list := filepath.Join(dir, "com.apple.LSSharedFileList.RecentDocuments.sfl3")
	favourite := filepath.Join(dir, "com.apple.LSSharedFileList.FavoriteItems.sfl3")
	putText(t, list, "l")
	putText(t, favourite, "f")
	// A service that does not end.
	signals := 0
	t.Cleanup(sharedlist.SetForTest(sharedlist.System{
		UID:  501,
		List: func() ([]int, error) { return []int{4242}, nil },
		Look: func(int, bool) (procs.Info, error) {
			return procs.Info{Exists: true, UID: 501, Start: 1, Path: sharedlist.Program}, nil
		},
		Vet:    func(string) error { return nil },
		Signal: func(int, unix.Signal) error { signals++; return nil },
		Wait:   10 * time.Millisecond, Pause: time.Millisecond,
	}))

	res := runCmd(t, opts{terminal: true, stdin: "y\n"}, "clean", "--module", "privacy", "--item", list)
	if !exists(list) || signals != 0 || strings.Contains(res.stdout, "Log out") {
		t.Errorf("dry run: %d %s\n%s", signals, res.stdout, res.err)
	}
	res = runCmd(t, opts{terminal: true, stdin: "y\n"}, "clean", "--all", "--apply")
	if !exists(list) || signals != 0 {
		t.Errorf("clean all: %s\n%s", res.stdout, res.err)
	}
	res = runCmd(t, opts{terminal: true, stdin: "y\n"}, "clean", "--module", "privacy", "--item", list, "--apply")
	if exists(list) || !exists(favourite) || signals != 1 || !strings.Contains(res.err, "Recent documents (1 file") ||
		!strings.Contains(res.stdout, "Log out and in again to see the change.") {
		t.Errorf("apply: %d %d %s\n%s", res.code, signals, res.stdout, res.err)
	}
}
