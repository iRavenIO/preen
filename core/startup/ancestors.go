package startup

// maxAncestors bounds the walk up the parent chain: a chain with more levels
// than this is not believed.
const maxAncestors = 64

// selfInfo is what the engine knows about itself.
type selfInfo struct {
	PID int
	Exe string
	// Ancestors are the pids above the engine, nearest first, up to and
	// including pid 1. ChainReadable is false when the chain could not be read
	// in full.
	Ancestors     []int
	ChainReadable bool
}

// walkAncestors lists the processes above start, nearest first, up to and
// including pid 1. parent gives the parent pid of a process. A failure there,
// a parent pid that is not a process, a loop, or more than maxAncestors levels
// make the chain unreadable (ok false).
func walkAncestors(start int, parent func(pid int) (int, error)) (chain []int, ok bool) {
	seen := map[int]bool{}
	pid := start
	for {
		if pid <= 0 || seen[pid] || len(chain) >= maxAncestors {
			return chain, false
		}
		seen[pid] = true
		chain = append(chain, pid)
		if pid == 1 {
			return chain, true
		}
		pp, err := parent(pid)
		if err != nil {
			return chain, false
		}
		pid = pp
	}
}
