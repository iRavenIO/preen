package memory

import (
	"errors"
	"testing"
)

// table builds the lookups of a fake process tree: parent pids by pid, and the
// programs that can be read.
func table(parents map[int]int, exes map[int]string) (func(int) (int, error), func(int) string) {
	return func(pid int) (int, error) {
			pp, ok := parents[pid]
			if !ok {
				return 0, errors.New("no parent")
			}
			return pp, nil
		}, func(pid int) string {
			return exes[pid]
		}
}

func pids(c []Ancestor) []int {
	var out []int
	for _, a := range c {
		out = append(out, a.PID)
	}
	return out
}

func sameInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The upper ancestors are root's and have no readable program: the chain is
// still whole.
func TestWalkWithUnreadablePrograms(t *testing.T) {
	parent, exe := table(
		map[int]int{50: 40, 40: 30, 30: 20, 20: 1, 1: 0},
		map[int]string{50: "/bin/zsh", 40: "/Applications/Term.app/Contents/MacOS/term", 1: "/sbin/launchd"}, // 30 and 20 are root's
	)
	chain, ok := walkAncestors(50, parent, exe)
	if !ok || !sameInts(pids(chain), []int{50, 40, 30, 20, 1}) {
		t.Fatalf("chain %v ok %v", chain, ok)
	}
	if chain[2].Exe != "" || chain[3].Exe != "" || chain[1].Exe == "" {
		t.Errorf("programs = %+v", chain)
	}
}

func TestWalkStartingAtPid1(t *testing.T) {
	parent, exe := table(map[int]int{1: 0}, nil)
	if chain, ok := walkAncestors(1, parent, exe); !ok || !sameInts(pids(chain), []int{1}) {
		t.Errorf("chain %v ok %v", chain, ok)
	}
}

func TestWalkParentCannotBeObtained(t *testing.T) {
	parent, exe := table(map[int]int{50: 40, 40: 30}, nil) // 30 has no answer
	if _, ok := walkAncestors(50, parent, exe); ok {
		t.Error("a missing parent pid was taken as a whole chain")
	}
	// A parent pid of 0 before pid 1 is reached is not a chain either.
	parent, exe = table(map[int]int{50: 40, 40: 0}, nil)
	if _, ok := walkAncestors(50, parent, exe); ok {
		t.Error("a chain that ends at 0 before pid 1 was accepted")
	}
	// Nor is a negative pid.
	parent, exe = table(map[int]int{50: -3}, nil)
	if _, ok := walkAncestors(50, parent, exe); ok {
		t.Error("a negative parent pid was accepted")
	}
}

func TestWalkLoop(t *testing.T) {
	parent, exe := table(map[int]int{50: 40, 40: 30, 30: 40}, nil)
	if _, ok := walkAncestors(50, parent, exe); ok {
		t.Error("a loop was accepted")
	}
	parent, exe = table(map[int]int{50: 50}, nil)
	if _, ok := walkAncestors(50, parent, exe); ok {
		t.Error("a process that is its own parent was accepted")
	}
}

func TestWalkDepthLimit(t *testing.T) {
	// n levels: pids n+1 ... 2, then 1.
	build := func(n int) (func(int) (int, error), func(int) string) {
		parents := map[int]int{1: 0}
		for p := 2; p <= n; p++ {
			parents[p] = p - 1
		}
		return table(parents, nil)
	}
	parent, exe := build(maxAncestors)
	if chain, ok := walkAncestors(maxAncestors, parent, exe); !ok || len(chain) != maxAncestors {
		t.Errorf("a chain of %d levels: %d ok %v", maxAncestors, len(chain), ok)
	}
	parent, exe = build(maxAncestors + 1)
	if _, ok := walkAncestors(maxAncestors+1, parent, exe); ok {
		t.Errorf("a chain of %d levels was accepted", maxAncestors+1)
	}
}

// What the rows make of such a chain: ancestors without a readable program
// are protected by their pid, those with one also protect their bundle, and
// everything else stays quittable.
func TestRowsWithAChainOfUnreadableAncestors(t *testing.T) {
	const term = "/Applications/Term.app"
	parent, exe := table(
		map[int]int{900: 700, 700: 600, 600: 500, 500: 1, 1: 0},
		map[int]string{700: term + "/Contents/MacOS/term", 1: "/sbin/launchd"}, // 600 and 500 are unreadable
	)
	chain, ok := walkAncestors(700, parent, exe)
	if !ok {
		t.Fatal("chain not readable")
	}
	procs := []Process{
		p(700, term+"/Contents/MacOS/term", 10),
		p(600, "/Applications/Hidden.app/Contents/MacOS/hidden", 10), // its own program cannot be read as an ancestor
		p(800, "/Applications/Free.app/Contents/MacOS/free", 10),
		p(900, "/usr/local/bin/preen-engine", 10),
	}
	ids := map[string]string{term: "a", "/Applications/Hidden.app": "b", "/Applications/Free.app": "c"}
	kinds := map[int][2]bool{700: {true, true}, 600: {true, true}, 800: {true, true}}
	e := testEnv(ids, kinds, self{PID: 900, PPID: 700, Exe: "/usr/local/bin/preen-engine", Ancestors: chain, AncestorsUnreadable: !ok})
	rows := buildRows(procs, 1<<30, e)
	for key, want := range map[string]string{
		term: WhyPreen, "/Applications/Hidden.app": WhyPreen, "/Applications/Free.app": "",
	} {
		if r := rowByKey(t, rows, key); r.WhyNot != want || r.Quittable != (want == "") {
			t.Errorf("%s: %+v", key, r)
		}
	}
}

// A parent that cannot be obtained: nothing is quittable.
func TestRowsWithAChainThatCannotBeWalked(t *testing.T) {
	parent, exe := table(map[int]int{700: 600}, nil)
	chain, ok := walkAncestors(700, parent, exe)
	if ok {
		t.Fatal("chain readable")
	}
	procs := []Process{p(800, "/Applications/Free.app/Contents/MacOS/free", 10)}
	e := testEnv(map[string]string{"/Applications/Free.app": "c"}, map[int][2]bool{800: {true, true}},
		self{PID: 900, PPID: 700, Ancestors: chain, AncestorsUnreadable: !ok})
	if r := buildRows(procs, 1<<30, e)[0]; r.Quittable || r.WhyNot != WhyUnknown {
		t.Errorf("row = %+v", r)
	}
}
