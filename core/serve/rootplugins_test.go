package serve

import (
	"io"
	"testing"

	"github.com/iRavenIO/preen/core/scanner"
)

// A row of the person's scan is held only for a plug-in of /Library that needs
// the helper, in a scan whose root part lists plug-ins.
func TestHeldPlugin(t *testing.T) {
	row := scanner.Item{Module: scanner.ExtensionsModule, NeedsHelper: true, Path: "/Library/QuickLook/A.qlgenerator"}
	rs := &rootScan{mods: []string{scanner.ExtensionsModule}}
	if !rs.heldPlugin(row, itemBody{}) || len(rs.plugins) != 1 {
		t.Fatal("not held")
	}
	mine := row
	mine.NeedsHelper, mine.Path = false, "/Users/x/Library/QuickLook/A.qlgenerator"
	if rs.heldPlugin(mine, itemBody{}) || (*rootScan)(nil).heldPlugin(row, itemBody{}) ||
		(&rootScan{mods: []string{"cleanup"}}).heldPlugin(row, itemBody{}) {
		t.Error("held")
	}
}

// The note about unreadable groups is drawn from the groups of apps the helper did not send. A scan that asked for no
// apps, such as the one of Extensions or of Junk Files, gets none either, and must not say so.
func TestTheNoteAboutGroupsNeedsAScanOfApps(t *testing.T) {
	s := newServer(&fakeEngine{}, "test", io.Discard, io.Discard)
	for _, c := range []struct {
		mods []string
		want int
	}{{[]string{scanner.ExtensionsModule}, 0}, {[]string{"cleanup"}, 0}, {[]string{"cleanup", applicationsModule}, 1}} {
		sess := newRootSession()
		sess.groups["system-caches"] = &hwGroup{Group: "system-caches"}
		notes := s.flushRootApps(t.Context(), &rootScan{s: s, mods: c.mods, sess: sess}, true)
		if len(notes) != c.want || c.want == 1 && notes[0].Reason != "app-groups" {
			t.Errorf("%v: %+v", c.mods, notes)
		}
	}
}
