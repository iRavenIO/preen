//go:build preentest

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/owed"
	"github.com/iRavenIO/preen/core/scanner"
)

// An owed app is opened when the clean is over, not before it.
func TestOwedAppsOpenAfterTheClean(t *testing.T) {
	home := fakeHome(t)
	old := filepath.Join(home, "Work", "old")
	put(t, filepath.Join(old, "a.bin"), 30)
	app := filepath.Join(home, "Applications", "Tool.app")
	if err := os.MkdirAll(app, 0o755); err != nil {
		t.Fatal(err)
	}
	record := owed.Record{Dir: filepath.Join(home, "Library", "Application Support", "preen", "reopen")}
	if err := record.Add("Tool", app, "com.example.tool", time.Now()); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(old)
	if err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(resolved, &st); err != nil {
		t.Fatal(err)
	}
	opened, movedFirst := 0, false
	defer engine.SetReopenForTest(func(context.Context, string, string) error {
		_, err := os.Lstat(old)
		opened, movedFirst = opened+1, os.IsNotExist(err)
		return nil
	})()
	r := runCmd(t, opts{terminal: true, stdin: "old\n", flush: func(io.Reader) {}}, "clean", "files", "--item",
		scanner.NodeID(resolved, uint64(uint32(st.Dev)), st.Ino), "--apply")
	if opened != 1 || !movedFirst || !strings.Contains(r.err, "Preen opened Tool again.") {
		t.Fatalf("opened %d, after the move %v\n%s%s", opened, movedFirst, r.stdout, r.err)
	}
}

// A name stored in two parts (e and an accent) is typed as one letter.
func TestConfirmFolderTakesEitherFormOfAName(t *testing.T) {
	it := scanner.Item{ID: "size-1", Path: "/h/Work/Cafe\u0301", Module: scanner.FilesModule, Risk: catalogue.RiskNeverAuto,
		Identity: fsx.Identity{Type: unix.S_IFDIR}}
	it.Node, it.NodeEntries, it.Newest = true, 1, time.Now()
	a := &app{stdin: strings.NewReader("Caf\u00e9\n"), stderr: &bytes.Buffer{}, isTerminal: func(io.Reader) bool { return true }}
	if got := a.confirm(func(string) (scanner.Item, bool) { return it, true }, []string{it.ID}, true, nil); !got[it.ID] {
		t.Error("the typed name was not taken")
	}
}
