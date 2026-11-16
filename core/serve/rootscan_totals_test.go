package serve

import (
	"testing"

	"gitlab.com/koushamad/preen/core/scanner"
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
