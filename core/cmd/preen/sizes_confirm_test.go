package main

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/scanner"
)

// A folder is taken only when its name is typed; "y" is not a yes for it.
func TestConfirmFolderNeedsItsNameAndSaysWhenItChanged(t *testing.T) {
	it := scanner.Item{ID: "size-1", Path: "/h/Work/old", Module: scanner.FilesModule, Risk: catalogue.RiskNeverAuto,
		SizeOnDisk: 2_000_000, Identity: fsx.Identity{Type: unix.S_IFDIR}}
	it.Node, it.NodeEntries, it.Newest = true, 3, time.Now()
	for answer, want := range map[string]bool{"old\n": true, "y\n": false, "yes\n": false, "\n": false, "Old\n": false} {
		var out bytes.Buffer
		a := &app{stdin: strings.NewReader(answer), stderr: &out, isTerminal: func(io.Reader) bool { return true }}
		got := a.confirm(func(string) (scanner.Item, bool) { return it, true }, []string{it.ID}, true, nil)
		if got[it.ID] != want {
			t.Errorf("%q: %v", answer, got)
		}
		if !strings.Contains(out.String(), "Changed today") || !strings.Contains(out.String(), "3 files and folders") {
			t.Errorf("%s", out.String())
		}
	}
}
