//go:build preentest

package helper

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/netview"
)

// fakeTimers records the timers made and fires them on demand.
type fakeTimers struct {
	mu      sync.Mutex
	fs      []func()
	ds      []time.Duration
	stopped int
}

type fakeTimer struct{ f *fakeTimers }

func (t fakeTimer) Stop() bool { t.f.mu.Lock(); t.f.stopped++; t.f.mu.Unlock(); return true }

func (f *fakeTimers) make(d time.Duration, fn func()) interface{ Stop() bool } {
	f.mu.Lock()
	f.fs, f.ds = append(f.fs, fn), append(f.ds, d)
	f.mu.Unlock()
	return fakeTimer{f}
}

func (f *fakeTimers) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.fs) }

func (f *fakeTimers) fireAll() {
	f.mu.Lock()
	fs := f.fs
	f.mu.Unlock()
	for _, fn := range fs {
		fn()
	}
}

func waitKick(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func TestKickPlanDropsWithinGap(t *testing.T) {
	var k kickPlan
	t0 := time.Unix(1000, 0)
	if !k.take(t0) {
		t.Fatal("first kick dropped")
	}
	if k.take(t0.Add(KickGap - time.Millisecond)) {
		t.Fatal("kick inside the gap taken")
	}
	if !k.take(t0.Add(KickGap)) {
		t.Fatal("kick after the gap dropped")
	}
	// a dropped kick does not move the gap
	if k.take(t0.Add(KickGap + KickGap/2)) {
		t.Fatal("inside the gap of the taken kick")
	}
}

func TestKickNeverBlocks(t *testing.T) {
	r := newHistRig(t, nil)
	done := make(chan struct{})
	go func() {
		for i := 0; i < 1000; i++ {
			r.h.Kick()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Kick blocked")
	}
}

func TestKickOnNilHistory(t *testing.T) {
	var h *History
	h.Kick()
}

func runKickRig(t *testing.T) (*histRig, *fakeTimers, *int, *sync.Mutex, context.CancelFunc, chan struct{}) {
	t.Helper()
	ft := &fakeTimers{}
	old := afterFunc
	afterFunc = ft.make
	t.Cleanup(func() { afterFunc = old })
	r := newHistRig(t, nil)
	var mu sync.Mutex
	calls := 0
	inner := r.h.src.Flows
	r.h.src.Flows = func(ctx context.Context) ([]netview.FlowRow, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return inner(ctx)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.h.Run(ctx, time.Hour); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return r, ft, &calls, &mu, cancel, done
}

func TestRunTicksAfterKick(t *testing.T) {
	r, ft, calls, mu, _, _ := runKickRig(t)
	get := func() int { mu.Lock(); defer mu.Unlock(); return *calls }
	waitKick(t, func() bool { return get() == 1 })
	r.h.Kick()
	waitKick(t, func() bool { return ft.count() == 2 })
	if ft.ds[0] != KickFirst || ft.ds[1] != KickSecond {
		t.Fatalf("%v", ft.ds)
	}
	// a second kick inside the gap adds no timers
	r.h.Kick()
	time.Sleep(20 * time.Millisecond)
	if ft.count() != 2 {
		t.Fatalf("timers %d", ft.count())
	}
	ft.fireAll()
	waitKick(t, func() bool { return get() >= 2 })
	time.Sleep(20 * time.Millisecond)
	if g := get(); g < 2 || g > 3 {
		t.Fatalf("flows calls %d", g)
	}
}

func TestRunStopsTimersOnCancel(t *testing.T) {
	r, ft, _, _, cancel, done := runKickRig(t)
	r.h.Kick()
	waitKick(t, func() bool { return ft.count() == 2 })
	cancel()
	<-done
	ft.mu.Lock()
	defer ft.mu.Unlock()
	if ft.stopped != 2 {
		t.Fatalf("stopped %d", ft.stopped)
	}
}
