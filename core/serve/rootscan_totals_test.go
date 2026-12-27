package serve

import (
	"io"
	"testing"

	"github.com/iRavenIO/preen/core/scanner"
)

// Found on the real Mac: a 320 MB live store of a system account, which can
// never be chosen, made the group "System caches" read 325 MB. An item blocked
// for its owner or by the lists is listed, and left out of every total.
func TestRootTotalsLeaveOutWhatCanNeverBeChosen(t *testing.T) {
	rs := newRootSession()
	rs.items["r1"] = &rootItem{id: "r1", group: "system-caches", size: 3_000_000}
	rs.items["r2"] = &rootItem{id: "r2", group: "system-caches", size: 320_000_000, blocked: scanner.BlockedOwnerUnexpected}
	rs.items["r3"] = &rootItem{id: "r3", group: "system-caches", size: 16_000, blocked: scanner.BlockedNotAllowed}
	// An owner that is running is cleanable later, so it still counts.
	rs.items["r4"] = &rootItem{id: "r4", group: "system-caches", size: 1_000, blocked: scanner.BlockedOwnerRunning}
	n, size := rs.totals()
	if n != 2 || size != 3_001_000 {
		t.Errorf("totals are %d items, %d bytes; want 2 items, 3001000 bytes", n, size)
	}
	for _, b := range []string{scanner.BlockedOwnerUnexpected, scanner.BlockedNotAllowed} {
		if !neverCleanable(b) {
			t.Errorf("%s counts as cleanable", b)
		}
	}
	if neverCleanable("") || neverCleanable(scanner.BlockedOwnerRunning) {
		t.Error("an item that can be chosen, now or later, is left out")
	}
}

// A helper's scan that ran out of time: no system group says "empty" or "ok",
// with items or without, and the list can still be planned.
func TestAPartOfARootScanSaysIncompleteInEveryGroup(t *testing.T) {
	s := newServer(&fakeEngine{}, "test", io.Discard, io.Discard)
	root := s.rootGroupsOf([]string{"cleanup"})
	if len(root) < 2 {
		t.Fatalf("root groups: %v", root)
	}
	sess := newRootSession()
	sess.items["r1"] = &rootItem{id: "r1", group: root[0].ID, size: 5}
	sess.order, sess.complete = []string{"r1"}, true
	// The person's scan already said "ok" of one of them.
	done := scanDoneEvent{Groups: []groupBody{{ID: root[1].ID, State: "ok"}}, Notes: []noteBody{}}
	s.mergeRoot(&done, []string{"cleanup"}, &rootScan{sess: sess}, rootScanOutcome{ok: true, partial: true}, false, false)
	for _, g := range done.Groups {
		if g.State != stateIncomplete {
			t.Errorf("%s says %q", g.ID, g.State)
		}
	}
	if len(done.Groups) != len(root) || done.Session == "" {
		t.Errorf("%d groups of %d, session %q", len(done.Groups), len(root), done.Session)
	}
}
