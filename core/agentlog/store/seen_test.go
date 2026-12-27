package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
)

// A collector that keeps the memory of duplicates stores what one that reads it
// each time stores: with a copied session, a run that was halted, a second
// process that wrote in between and a cleared log.
func TestKeptMemoryOfDuplicates(t *testing.T) {
	type side struct {
		*env
		f, other *fake
		second   *Store
	}
	var sides [2]side
	for i, c := range []*SessionCache{{}, nil} {
		f, other := newFake("A"), newFake("A")
		// The state is written each time: this is about the memory of duplicates alone.
		e := newEnv(t, Options{Cache: c, stateEvery: time.Nanosecond}, f).on()
		o := e.o
		o.Cache, o.Readers = nil, []agentlog.Reader{other}
		second, err := Open(e.dir, o)
		if err != nil {
			t.Fatal(err)
		}
		sides[i] = side{e, f, other, second}
	}
	both := func(step string, do func(s *side) Report) Report {
		t.Helper()
		a, b := do(&sides[0]), do(&sides[1])
		if a != b {
			t.Fatalf("%s: kept %+v, read %+v", step, a, b)
		}
		x, y := sides[0].all(Filter{}), sides[1].all(Filter{})
		if !reflect.DeepEqual(x, y) {
			t.Fatalf("%s: kept %q, read %q", step, calls(x), calls(y))
		}
		return a
	}
	add := func(file, session string, call ...string) func(s *side) Report {
		return func(s *side) Report {
			var list []agentlog.Action
			for _, c := range call {
				list = append(list, act("A", session, c, s.now))
			}
			s.f.add(file, news(list...))
			return s.collect()
		}
	}
	both("first", add("x", "s1", "1", "2"))
	if r := both("copied session", add("y", "s2", "1", "3")); r.Duplicates != 1 {
		t.Fatalf("copied: %+v", r)
	}
	both("halted", func(s *side) Report {
		s.o.fail = func(at string) error {
			if at == "before-segment" {
				return errors.New("halt")
			}
			return nil
		}
		s.f.add("x", news(act("A", "s1", "4", s.now)))
		if _, err := s.Collect(context.Background()); err == nil {
			t.Fatal("the run was not halted")
		}
		s.o.fail = nil
		return Report{}
	})
	// The call that was not written is free for another session.
	both("after the halt", add("z", "s3", "4"))
	both("second process", func(s *side) Report {
		s.other.add("w", news(act("A", "s4", "5", s.now)))
		r, err := s.second.Collect(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return r
	})
	if r := both("copy of what the second wrote", add("v", "s5", "5", "6")); r.Duplicates == 0 {
		t.Fatalf("after the second: %+v", r)
	}
	both("cleared", func(s *side) Report {
		if err := s.Clear(); err != nil {
			t.Fatal(err)
		}
		s.now = s.now.Add(time.Minute)
		return Report{}
	})
	if r := both("after the clear", add("u", "s6", "1", "6")); r.Actions == 0 {
		t.Fatalf("after the clear: %+v", r)
	}
}
