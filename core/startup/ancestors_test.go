package startup

import (
	"errors"
	"testing"
)

func TestWalkAncestors(t *testing.T) {
	parents := map[int]int{300: 200, 200: 100, 100: 1}
	parent := func(pid int) (int, error) {
		if p, ok := parents[pid]; ok {
			return p, nil
		}
		return 0, errors.New("no such process")
	}
	chain, ok := walkAncestors(300, parent)
	if !ok || len(chain) != 4 || chain[0] != 300 || chain[3] != 1 {
		t.Errorf("%v %v", chain, ok)
	}
	// A parent that cannot be read, a loop, a pid of zero and a chain that is
	// too long are all unreadable.
	if _, ok := walkAncestors(999, parent); ok {
		t.Error("an unknown process")
	}
	if _, ok := walkAncestors(5, func(int) (int, error) { return 6, nil }); ok {
		t.Error("a loop of two")
	}
	if _, ok := walkAncestors(0, parent); ok {
		t.Error("pid 0")
	}
	n := 1
	if _, ok := walkAncestors(2, func(int) (int, error) { n++; return n + 1, nil }); ok {
		t.Error("a chain longer than the bound")
	}
}
