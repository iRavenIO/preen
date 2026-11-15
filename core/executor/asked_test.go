//go:build preentest

package executor

import (
	"errors"
	"path/filepath"
	"testing"

	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/records"
)

// An asked line is written after every check and before each real delete,
// then the outcome line follows. The review item goes to the Trash and has
// no asked line.
func TestAskedLineComesBeforeEachRealDelete(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/a1/f"), "cache")
	put(t, filepath.Join(home, ".Trash/old/f"), "old")
	put(t, filepath.Join(home, "Downloads/installer"), "review")
	items := scanAll(t, home)
	h := newHarness(t)

	// When an asked line is written the item must still be on disk.
	var seen []string
	h.tweak = func(d *Deps) {
		inner := d.Log
		d.Log = func(r records.Record) error {
			if r.State == records.Asked {
				if !exists(r.Path) {
					t.Errorf("asked line written after %s was removed", r.Path)
				}
				seen = append(seen, r.Path)
			}
			return inner(r)
		}
	}

	p := accept(items["Library/Caches/a1"], items[".Trash/old"], items["Downloads/installer"])
	if _, _, err := h.run(p, false); err != nil {
		t.Fatal(err)
	}
	var asked, others int
	for i, l := range h.logged {
		if l.State != records.Asked {
			others++
			continue
		}
		asked++
		if i+1 >= len(h.logged) {
			t.Fatalf("asked line %+v has no line after it", l)
		}
		next := h.logged[i+1]
		if next.State != records.Deleted || next.Path != l.Path || next.Item != l.Item {
			t.Errorf("asked line %+v is followed by %+v", l, next)
		}
		if l.Action != string(plan.ActionDelete) || l.Plan != "plan-1" || l.Session == "" ||
			l.Bytes == 0 || !l.Time.Equal(h.now) || l.DryRun || l.Reason != "" {
			t.Errorf("asked line = %+v", l)
		}
	}
	if asked != 2 || others != 3 {
		t.Errorf("asked %d, other lines %d; log %+v", asked, others, h.logged)
	}
	if len(seen) != 2 {
		t.Errorf("asked lines for %v", seen)
	}
}

func TestNoAskedLineInADryRunOrForASkippedItem(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/a1/f"), "cache")
	put(t, filepath.Join(home, "Library/Caches/b2/f"), "cache")
	items := scanAll(t, home)

	h := newHarness(t)
	if _, _, err := h.run(accept(items["Library/Caches/a1"]), true); err != nil {
		t.Fatal(err)
	}
	if len(h.logged) != 1 || h.logged[0].State != records.Deleted || !h.logged[0].DryRun {
		t.Errorf("dry run log = %+v", h.logged)
	}

	// An item that is gone is skipped before any delete begins.
	h = newHarness(t)
	gone := items["Library/Caches/b2"]
	if err := removeAll(filepath.Join(home, "Library/Caches/b2")); err != nil {
		t.Fatal(err)
	}
	res, _, err := h.run(accept(gone), false)
	if err != nil {
		t.Fatal(err)
	}
	want(t, only(t, res), Skipped, ReasonGone)
	if len(h.logged) != 1 || h.logged[0].State != records.Skipped {
		t.Errorf("log = %+v", h.logged)
	}
}

// If the asked line cannot be written nothing is deleted, the item is
// skipped as log-failed, the run stops and no outcome line is attempted.
func TestFailingAskedWriteDeletesNothingAndStopsTheRun(t *testing.T) {
	home := fakeHome(t)
	for _, n := range []string{"a1", "b2", "c3"} {
		put(t, filepath.Join(home, "Library/Caches", n, "f"), n)
	}
	items := scanAll(t, home)
	h := newHarness(t)
	h.logErr = func(n int) error {
		// Calls: asked a1, outcome a1, asked b2 (fails).
		if n == 3 {
			return errors.New("disk full")
		}
		return nil
	}
	res, sum, err := h.run(accept(items["Library/Caches/a1"], items["Library/Caches/b2"], items["Library/Caches/c3"]), false)
	if err == nil {
		t.Fatal("no error from a failed asked write")
	}
	want(t, res[0], Deleted, "")
	want(t, res[1], Skipped, ReasonLogFailed)
	want(t, res[2], Skipped, ReasonLogFailed)
	if sum.Deleted != 1 || sum.Skipped != 2 {
		t.Errorf("summary = %+v", sum)
	}
	for _, n := range []string{"b2", "c3"} {
		if !exists(filepath.Join(home, "Library/Caches", n, "f")) {
			t.Errorf("%s was removed although its asked line failed", n)
		}
	}
	if exists(filepath.Join(home, "Library/Caches/a1")) {
		t.Error("a1 was not deleted")
	}
	if len(h.logged) != 2 {
		t.Errorf("log = %+v", h.logged)
	}
}

func TestFailingAskedWriteOnTheFirstItemDeletesNothing(t *testing.T) {
	home := fakeHome(t)
	put(t, filepath.Join(home, "Library/Caches/a1/f"), "a")
	it := scanAll(t, home)["Library/Caches/a1"]
	h := newHarness(t)
	h.logErr = func(int) error { return errors.New("read-only") }
	res, _, err := h.run(accept(it), false)
	if err == nil {
		t.Fatal("no error")
	}
	want(t, only(t, res), Skipped, ReasonLogFailed)
	if !exists(filepath.Join(home, "Library/Caches/a1/f")) {
		t.Error("item removed")
	}
	if len(h.logged) != 0 {
		t.Errorf("log = %+v", h.logged)
	}
}
