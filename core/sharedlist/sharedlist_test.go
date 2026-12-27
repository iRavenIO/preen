package sharedlist

import (
	"context"
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/procs"
)

type fake struct {
	info    procs.Info
	looks   int
	change  func(n int, i *procs.Info) // the process as the nth look sees it
	signals []unix.Signal
	sigErr  error
	ends    bool
	vetErr  error
}

func newFake() *fake {
	return &fake{info: procs.Info{Exists: true, UID: 501, Start: 7, Path: Program}, ends: true}
}

func (f *fake) system() System {
	return System{
		UID:  501,
		List: func() ([]int, error) { return []int{4242}, nil },
		Look: func(int, bool) (procs.Info, error) {
			f.looks++
			i := f.info
			if f.change != nil {
				f.change(f.looks, &i)
			}
			return i, nil
		},
		Vet: func(string) error { return f.vetErr },
		Signal: func(pid int, s unix.Signal) error {
			f.signals = append(f.signals, s)
			if f.sigErr == nil && f.ends {
				f.info.Exists = false
			}
			return f.sigErr
		},
		Wait:  50 * time.Millisecond,
		Pause: time.Millisecond,
	}
}

func TestEnd(t *testing.T) {
	for name, c := range map[string]struct {
		change  func(f *fake)
		done    bool
		signals int
	}{
		"ends":       {func(*fake) {}, true, 1},
		"other uid":  {func(f *fake) { f.info.UID = 0 }, true, 0},
		"other path": {func(f *fake) { f.info.Path = "/tmp/sharedfilelistd" }, true, 0},
		"start time changed": {func(f *fake) {
			f.change = func(n int, i *procs.Info) {
				if n > 1 {
					i.Start = 8
				}
			}
		}, true, 0},
		"path changed before the signal": {func(f *fake) {
			f.change = func(n int, i *procs.Info) {
				if n > 1 {
					i.Path = "/tmp/x"
				}
			}
		}, false, 0},
		"not sealed":         {func(f *fake) { f.vetErr = errors.New("no") }, false, 0},
		"signal fails":       {func(f *fake) { f.sigErr = unix.EPERM }, false, 1},
		"gone at the signal": {func(f *fake) { f.sigErr = unix.ESRCH }, true, 1},
		"does not end":       {func(f *fake) { f.ends = false }, false, 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake()
			c.change(f)
			if got := End(context.Background(), f.system()); got != c.done {
				t.Errorf("done = %v", got)
			}
			if len(f.signals) != c.signals {
				t.Errorf("signals = %v", f.signals)
			}
			for _, s := range f.signals {
				if s != unix.SIGTERM {
					t.Errorf("signal %v", s)
				}
			}
		})
	}
}

func TestEndWithNothingToEnd(t *testing.T) {
	f := newFake()
	s := f.system()
	s.List = func() ([]int, error) { return nil, nil }
	if !End(context.Background(), s) || len(f.signals) != 0 {
		t.Error("not running")
	}
	s.List = func() ([]int, error) { return nil, errors.New("no list") }
	if End(context.Background(), s) {
		t.Error("a list that failed counts as done")
	}
}

func TestEndNeverAsRoot(t *testing.T) {
	f := newFake()
	f.info.UID = 0
	s := f.system()
	s.UID = 0
	if End(context.Background(), s) || len(f.signals) != 0 {
		t.Errorf("signals = %v", f.signals)
	}
}
