package memory

// maxAncestors bounds the walk up the parent chain: a chain with more levels
// than this is not believed.
const maxAncestors = 64

// walkAncestors lists the processes above start, nearest first, up to and
// including pid 1. parent gives the parent pid of a process; the kernel gives
// it to any user for any process, and a failure there, a parent pid that is
// not a process, a loop, or more than maxAncestors levels make the chain
// unreadable (ok false). exe gives the program of a process, or "" when it
// cannot be read, which is common for the root-owned processes near the top:
// that is no error. Such an ancestor is still protected by its pid, and only
// lacks the protection of the bundle that holds its program.
func walkAncestors(start int, parent func(pid int) (int, error), exe func(pid int) string) (chain []Ancestor, ok bool) {
	seen := map[int]bool{}
	pid := start
	for {
		if pid <= 0 || seen[pid] || len(chain) >= maxAncestors {
			return chain, false
		}
		seen[pid] = true
		chain = append(chain, Ancestor{PID: pid, Exe: exe(pid)})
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
