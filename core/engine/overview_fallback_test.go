//go:build preentest

package engine

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/overview"
	"github.com/iRavenIO/preen/core/owner"
	"github.com/iRavenIO/preen/core/scanner"
)

// fallEnv is an Overview engine whose Developer step has three items in the
// base and can be made to stop after its first item.
type fallEnv struct {
	*onlyEnv
	hang atomic.Bool
}

func newFallEnv(t *testing.T) *fallEnv {
	t.Helper()
	f := &fallEnv{}
	f.onlyEnv = &onlyEnv{}
	f.onlyEnv.ovEnv = newOvEnv(t, func(s *seams) {
		s.list = func(ctx context.Context, tl catalogue.Tool, name string) ([]owner.Record, error) {
			if tl.ID == "xcrun" {
				if f.hang.Load() {
					<-ctx.Done()
					return nil, ctx.Err()
				}
			}
			return nil, nil
		}
	})
	for _, p := range []string{"Two-def", "Three-ghi"} {
		put(t, filepath.Join(f.home, "Library/Developer/Xcode/DerivedData", p, "Build/x"), "build")
	}
	return f
}

func devFigures(f overview.Figures) overview.StorageFigures {
	if f.Storage == nil {
		return overview.StorageFigures{}
	}
	return *f.Storage
}

// itemCount counts the items of the storage modules that a result holds.
func itemCount(res *OverviewResult) int {
	n := 0
	for _, it := range res.Session.Items() {
		if slices.Contains(overview.StorageModules, it.Module) {
			n++
		}
	}
	return n
}

// totalsOf adds the three counts of the summary's storage part.
func totalsOf(res *OverviewResult) int {
	s := res.Summary.Storage
	return s.Ready.Items + s.Look.Items + s.Blocked.Items + s.Unreadable.Items + s.Unremovable.Items
}

// fellOnce runs a base, then a scan of the developer step that stops after its
// first item (by a skip) or at its limit. It returns the base,
// the result and the events.
func (f *fallEnv) fellOnce(how string) (*OverviewResult, *OverviewResult, *stepEvents) {
	f.t.Helper()
	base := f.mustRun()
	if n := len(itemsOf(base.Session, "developer")); n != 3 {
		f.t.Fatalf("the base holds %d developer items, want 3", n)
	}
	ctl := NewOverviewControl()
	ev := &stepEvents{}
	hooks := OverviewHooks{Step: ev.add}
	switch how {
	case "limit":
		f.hang.Store(true)
		f.t.Cleanup(SetOverviewLimitsForTest(300*time.Millisecond, time.Minute, time.Minute))
	case "skip":
		var seen atomic.Int32
		hooks.Item = func(it scanner.Item) {
			if it.Module == "developer" && seen.Add(1) == 1 {
				_ = ctl.Skip("developer")
			}
		}
	}
	res, err := f.e.Overview(context.Background(), OverviewOptions{Only: []string{"developer"}, Base: base.Session.ID(), Control: ctl}, hooks)
	if err != nil {
		f.t.Fatal(err)
	}
	return base, res, ev
}

func (f *fallEnv) checkFell(base, res *OverviewResult, ev *stepEvents, want scanner.StepState) {
	f.t.Helper()
	if st := recOf(res.Steps, "developer").State; st != want {
		f.t.Fatalf("developer ended %s, want %s", st, want)
	}
	b, n := itemsOf(base.Session, "developer"), itemsOf(res.Session, "developer")
	if len(n) != 3 {
		f.t.Errorf("the result lists %d developer items, want the base's 3", len(n))
	}
	for id := range b {
		if _, ok := n[id]; !ok {
			f.t.Errorf("base item %s is not listed", id)
		}
	}
	if len(itemsOf(res.Session, "developer")) != len(n) {
		f.t.Error("unexpected")
	}
	want3 := devFigures(figOf(base, "developer").(overview.Figures))
	if got := devFigures(figOf(res, "developer").(overview.Figures)); !reflect.DeepEqual(got, want3) {
		f.t.Errorf("summary figures of developer\n got %+v\nwant %+v", got, want3)
	}
	ev.mu.Lock()
	sent := devFigures(ev.figs["developer"])
	ev.mu.Unlock()
	if !reflect.DeepEqual(sent, want3) {
		f.t.Errorf("figures sent with the end event\n got %+v\nwant %+v", sent, want3)
	}
	if totalsOf(res) != itemCount(res) {
		f.t.Errorf("totals count %d, the result holds %d items", totalsOf(res), itemCount(res))
	}
}

func TestAStepThatFellBackIsCountedFromTheBasesPart(t *testing.T) {
	// A step cannot be made to fail from here: the scanner's failure seam is
	// private to its package. A skip ends the step after its first item and
	// takes the same way back to the base's part.
	f := newFallEnv(t)
	base, res, ev := f.fellOnce("skip")
	f.checkFell(base, res, ev, scanner.StepSkipped)
}

func TestAStepSkippedByItsTimeLimitIsCountedFromTheBasesPart(t *testing.T) {
	f := newFallEnv(t)
	base, res, ev := f.fellOnce("limit")
	f.checkFell(base, res, ev, scanner.StepTimedOut)
}

func TestTotalsEqualTheItemsHeldAfterAFallBack(t *testing.T) {
	for _, how := range []string{"skip", "limit"} {
		t.Run(how, func(t *testing.T) {
			f := newFallEnv(t)
			base, res, _ := f.fellOnce(how)
			if totalsOf(res) != itemCount(res) {
				t.Errorf("totals count %d, the result holds %d items", totalsOf(res), itemCount(res))
			}
			if totalsOf(res) != totalsOf(base) {
				t.Errorf("totals %d, the base's %d", totalsOf(res), totalsOf(base))
			}
			var bytes int64
			for _, it := range res.Session.Items() {
				if slices.Contains(overview.StorageModules, it.Module) {
					bytes += it.SizeOnDisk
				}
			}
			s := res.Summary.Storage
			if got := s.Ready.Size + s.Look.Size + s.Blocked.Size + s.Unreadable.Size + s.Unremovable.Size; got != bytes {
				t.Errorf("totals count %d bytes, the items hold %d", got, bytes)
			}
		})
	}
}

func TestAStepThatEndedIsCountedFromItsOwnItems(t *testing.T) {
	f := newFallEnv(t)
	base := f.mustRun()
	// One project is gone, so the new scan finds fewer items than the base.
	if err := os.RemoveAll(filepath.Join(f.home, "Library/Developer/Xcode/DerivedData/Two-def")); err != nil {
		t.Fatal(err)
	}
	ev := &stepEvents{}
	res, err := f.e.Overview(context.Background(), OverviewOptions{Only: []string{"developer"}, Base: base.Session.ID()}, OverviewHooks{Step: ev.add})
	if err != nil {
		t.Fatal(err)
	}
	if st := recOf(res.Steps, "developer").State; st != scanner.StepDone {
		t.Fatalf("developer ended %s", st)
	}
	n := itemsOf(res.Session, "developer")
	if len(n) != 2 {
		t.Fatalf("developer holds %d items, want 2", len(n))
	}
	for id := range n {
		if _, ok := base.Session.Item(id); ok {
			t.Errorf("item %s is the base's", id)
		}
	}
	got := devFigures(figOf(res, "developer").(overview.Figures))
	if reflect.DeepEqual(got, devFigures(figOf(base, "developer").(overview.Figures))) {
		t.Error("the figures are the base's")
	}
	if cnt := got.Ready.Items + got.Look.Items + got.Blocked.Items + got.Unreadable.Items + got.Unremovable.Items; cnt != 2 {
		t.Errorf("the figures count %d items, want 2", cnt)
	}
	ev.mu.Lock()
	sent := devFigures(ev.figs["developer"])
	ev.mu.Unlock()
	if !reflect.DeepEqual(sent, got) {
		t.Errorf("end event %+v, summary %+v", sent, got)
	}
	if totalsOf(res) != itemCount(res) {
		t.Errorf("totals count %d, the result holds %d items", totalsOf(res), itemCount(res))
	}
}
