// Package seen keeps which programs the AI agents on this Mac really started,
// from the list of processes. It only reads.
package seen

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/netmon"
	"github.com/iRavenIO/preen/core/procs"
)

const (
	maxPerRoot = 5000
	maxKnown   = 50000
	maxConns   = 200
	// maxOver is how many further connections of a program are counted.
	maxOver = 1000
)

// Reads are the reads of the system, so that a test can hand in its own.
type Reads struct {
	Table  func() ([]procs.Row, error)
	Path   func(pid int, start int64) (string, error)
	Args   func(pid int, start int64) (procs.Program, error)
	Folder func(pid int, start int64) (string, error)
	Conns  func(pids []int) ([]netmon.Conn, error)
}

// Mac reads this Mac.
func Mac() Reads {
	return Reads{
		Table: procs.Table, Path: procs.Path, Args: procs.Args, Folder: procs.Folder,
		Conns: func(pids []int) ([]netmon.Conn, error) { return netmon.Snapshot(pids) },
	}
}

// Conn is one remote end a program was seen to talk to.
type Conn struct {
	Proto       string
	Addr        netip.Addr
	Port        uint16
	First, Last time.Time
}

// Program is one program that ran in the tree of an agent.
type Program struct {
	ID      string // of the process's number, its start and how often it exec'd
	PID     int
	StartNS int64  // start of the process
	Parent  string // ID, empty for the topmost agent
	Root    string // ID of the topmost agent
	Agent   string // set when this program is an agent itself
	Path    string // masked, as Folder and Args are
	Folder  string
	Args    string // one line, masked and cut
	Masked  bool
	Cut     bool
	// SessionIDs are the ids of sessions that the arguments of an agent give to
	// a flag for a session. They are taken before the masks, which hide some id
	// forms, and only in the forms the agents use, so no secret comes with them.
	SessionIDs []string
	// Start is the start of the process, or for a program that a process
	// exec'd into the time it was first seen. End is the time of the tick that
	// missed it: it ended in the interval before.
	Start, End time.Time
	Early      bool // ran before the watch began
	Conns      []Conn
	// MoreConns counts the connections past the limit.
	MoreConns int
	// Told says that the monitor named it, Code is its exit code when the
	// monitor told its end.
	Told bool
	Code *int
	// was is the place of an ended program in its tree, for a child of it that
	// is told of after its end.
	was *node
}

// Changes is what one tick found.
type Changes struct {
	New   []Program
	Ended []Program
	Conns []Program // living ones with a new connection
	// LeftOut counts the programs that the limits left out in this tick.
	LeftOut int
	// Files are what the monitor told of files.
	Files []FileSeen
	// Covered is the span up to now in which the monitor was heard without a
	// loss; the zero times mean none.
	CoveredFrom, CoveredTo time.Time
}

type connKey struct {
	proto string
	addr  netip.AddrPort
}

// node is one living process. For a process outside every tree it holds only
// its start, parent, name and path.
type node struct {
	row    procs.Row
	path   string
	agent  string
	execs  int
	member bool
	left   bool // over a limit
	// Set for members.
	parent, root string
	depth        int
	prog         *Program
	conns        map[connKey]int
	over         map[connKey]bool
	visited      uint64
	// up is the node of the parent when this one was placed. It stays when
	// the parent ends, so that a program that cut itself loose is still known.
	up *node
	// args holds the arguments between two steps of one tick, for an agent or a
	// member only.
	args *procs.Program
	// told says that the monitor knows it running; fixed is the ID of a node
	// that stands for an ended program.
	told  bool
	fixed string
	// unread counts the looks at which the arguments of an interpreter could
	// not be read, so that it is not yet known whether it is an agent.
	unread int
}

// maxArgsTries is how often the arguments are asked for.
const maxArgsTries = 5

func (n *node) id() string {
	if n.fixed != "" {
		return n.fixed
	}
	return fmt.Sprintf("%d-%d-%d", n.row.PID, n.row.Start, n.execs)
}

type living struct {
	depth int
	Program
}

// Link is one process of a tree. Path is not masked: it is for checking who
// the process is and never leaves the engine.
type Link struct {
	PID   int
	Start int64
	Path  string
	Agent string
}

// Member is a living process of a tree, with the processes above it, the
// topmost first, also those that have ended since.
type Member struct {
	Link
	Above []Link
}

// Watcher follows the agents. Its methods may be called from any goroutine.
type Watcher struct {
	// tick guards all below it: one read of the system at a time.
	tick sync.Mutex
	// pending is what Refresh found and no Tick has returned yet.
	pending Changes

	reads Reads
	nodes map[int]*node
	count map[string]int // living programs of each root
	known int
	ticks uint64
	// ended are programs that ended lately, for what the monitor tells late.
	ended map[rowID]*Program

	mu    sync.Mutex // guards live and alive, and is never held during a read
	live  []living
	alive map[string]bool
}

// New makes a watcher that has seen nothing.
func New(r Reads) *Watcher {
	return &Watcher{reads: r, nodes: map[int]*node{}, count: map[string]int{}}
}

// Tick reads the process table once and returns what changed. When the table
// cannot be read, nothing changes. A read of one process that fails leaves that
// fact empty.
//
// Paths are read for new processes only. A process that exec'd is noticed by
// its new name, which costs nothing; reading every path again would cost about
// 60 microseconds for each program. An exec into a program of the same name is
// not seen.
func (w *Watcher) Tick(now time.Time) (Changes, error) {
	w.tick.Lock()
	defer w.tick.Unlock()
	ch, err := w.read(now)
	if err != nil {
		return Changes{}, err
	}
	ch = w.pending.add(ch)
	w.pending = Changes{}
	return ch, nil
}

// Refresh is Tick for a caller that does not store what changed: the next Tick
// returns it too, so that nothing is lost for the one that does.
func (w *Watcher) Refresh(now time.Time) error {
	w.tick.Lock()
	defer w.tick.Unlock()
	ch, err := w.read(now)
	if err != nil {
		return err
	}
	// A caller that never ticks must not grow this without end.
	if len(w.pending.New)+len(w.pending.Ended)+len(w.pending.Conns) < maxKnown {
		w.pending = w.pending.add(ch)
	}
	return nil
}

func (c Changes) add(d Changes) Changes {
	return Changes{New: append(c.New, d.New...), Ended: append(c.Ended, d.Ended...),
		Conns: append(c.Conns, d.Conns...), LeftOut: c.LeftOut + d.LeftOut, Files: append(c.Files, d.Files...)}
}

// Members gives the process (pid, start) and every living process placed under
// it, parents first. It is empty when that process is not in a tree.
func (w *Watcher) Members(pid int, start int64) []Member {
	w.tick.Lock()
	defer w.tick.Unlock()
	var out []Member
	for _, n := range w.nodes {
		if !n.member {
			continue
		}
		m := Member{Link: n.link()}
		found := m.PID == pid && m.Start == start
		for p := n.up; p != nil; p = p.up {
			m.Above = append(m.Above, p.link())
			found = found || p.row.PID == pid && p.row.Start == start
		}
		if found {
			slices.Reverse(m.Above)
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b Member) int {
		return cmp.Or(cmp.Compare(len(a.Above), len(b.Above)), cmp.Compare(a.Start, b.Start), cmp.Compare(a.PID, b.PID))
	})
	return out
}

// Agents gives the living programs that are agents themselves.
func (w *Watcher) Agents() []Program {
	w.tick.Lock()
	defer w.tick.Unlock()
	var out []Program
	for _, n := range w.nodes {
		if n.prog != nil && n.agent != "" {
			out = append(out, n.copy())
		}
	}
	slices.SortFunc(out, func(a, b Program) int {
		return cmp.Or(cmp.Compare(a.StartNS, b.StartNS), cmp.Compare(a.PID, b.PID))
	})
	return out
}

func (n *node) link() Link {
	return Link{PID: n.row.PID, Start: n.row.Start, Path: n.path, Agent: n.agent}
}

func (w *Watcher) read(now time.Time) (Changes, error) {
	rows, err := w.reads.Table()
	if err != nil {
		return Changes{}, err
	}
	w.ticks++
	first := w.ticks == 1
	var ch Changes

	alive := make(map[int]procs.Row, len(rows))
	for _, r := range rows {
		if !r.Zombie {
			alive[r.PID] = r
		}
	}
	for pid, n := range w.nodes {
		r, ok := alive[pid]
		// The monitor tells the end of what it named; a read of the table that
		// was made before its start does not have it.
		if !ok && n.told {
			continue
		}
		if !ok || r.Start != n.row.Start && !(n.told && near(r.Start, n.row.Start)) {
			w.end(n, now, &ch)
			delete(w.nodes, pid)
		}
	}
	for pid, r := range alive {
		n := w.nodes[pid]
		switch {
		case n == nil:
			// The monitor told its end; this read was made before it.
			if g := w.ended[rowID{pid, r.Start / samePrecision}]; g != nil && g.Code != nil {
				continue
			}
			n = &node{row: r}
			w.nodes[pid] = n
			n.path, _ = w.reads.Path(pid, r.Start)
			w.identify(n)
		case n.row.Name != r.Name:
			// The start stays as it was first known: the ID holds it.
			r.Start = n.row.Start
			n.row = r
			path, err := w.reads.Path(pid, r.Start)
			if err != nil || path == n.path {
				continue
			}
			w.end(n, now, &ch)
			n.execs++
			n.path, n.agent = path, ""
			w.identify(n)
		default:
			r.Start = n.row.Start
			n.row = r
			if n.unread > 0 && n.unread < maxArgsTries && n.agent == "" {
				w.identify(n)
				if n.agent != "" && n.prog != nil {
					n.prog.Agent = n.agent
					if n.args != nil {
						n.prog.SessionIDs = sessionIDs(n.args.Args)
					}
				}
			}
		}
	}
	var opened []*node
	for _, n := range w.nodes {
		w.visit(n, now, first, &ch, &opened)
	}
	w.connections(now, opened, &ch)
	for _, n := range opened {
		ch.New = append(ch.New, n.copy())
	}
	byStart := func(a, b Program) int {
		return cmp.Or(cmp.Compare(a.StartNS, b.StartNS), cmp.Compare(a.PID, b.PID))
	}
	slices.SortFunc(ch.Ended, byStart)
	slices.SortFunc(ch.Conns, byStart)

	w.forgetOld(now)
	w.publish()
	return ch, nil
}

// publish gives the living programs to the readers that must not wait.
func (w *Watcher) publish() {
	var live []living
	for _, n := range w.nodes {
		n.args = nil
		if n.prog != nil {
			live = append(live, living{n.depth, n.copy()})
		}
	}
	slices.SortFunc(live, func(a, b living) int {
		return cmp.Or(cmp.Compare(a.depth, b.depth), cmp.Or(cmp.Compare(a.StartNS, b.StartNS), cmp.Compare(a.PID, b.PID)))
	})
	ids := make(map[string]bool, len(live))
	for _, l := range live {
		ids[l.ID] = true
	}
	w.mu.Lock()
	w.live, w.alive = live, ids
	w.mu.Unlock()
}

// identify says whether n is an agent. The arguments of node, bun and deno
// have to be read for that, the one case where the arguments of a process
// outside every tree are read. They are dropped here when it is no agent.
func (w *Watcher) identify(n *node) {
	if !interpreter(n.path) {
		n.agent, _ = AgentOf(n.path, nil)
		return
	}
	p, err := w.reads.Args(n.row.PID, n.row.Start)
	if err != nil {
		n.unread++
		return
	}
	n.unread = 0
	agent, ok := AgentOf(n.path, p.Args)
	n.agent = agent
	if ok || n.member {
		n.args = &p
	}
}

// visit puts n into its tree when it belongs to one, its parent first, and
// opens the record of its program. A process whose parent ended before it was
// ever seen has parent 1 and is not placed by guessing.
func (w *Watcher) visit(n *node, now time.Time, first bool, ch *Changes, opened *[]*node) {
	if n.visited == w.ticks {
		return
	}
	n.visited = w.ticks
	var p *node
	// A parent that started later is another process with a used number.
	if q := w.nodes[n.row.PPID]; n.row.PPID > 1 && q != nil && q != n && q.row.Start <= n.row.Start {
		p = q
		w.visit(p, now, first, ch, opened)
	}
	if n.prog != nil || n.left {
		return
	}
	if !n.member {
		switch {
		case p != nil && p.member:
			n.parent, n.root, n.depth = p.id(), p.root, p.depth+1
			n.up = p
		case n.agent != "":
			n.root = n.id()
		default:
			return
		}
		n.member = true
	}
	if w.count[n.root] >= maxPerRoot || w.known >= maxKnown {
		n.left = true
		ch.LeftOut++
		return
	}
	w.count[n.root]++
	w.known++
	w.open(n, now, first)
	*opened = append(*opened, n)
}

func (w *Watcher) open(n *node, now time.Time, first bool) {
	pid, start := n.row.PID, n.row.Start
	g := &Program{
		ID: n.id(), PID: pid, StartNS: start, Parent: n.parent, Root: n.root, Agent: n.agent,
		Start: time.Unix(0, start), Early: first,
	}
	if n.execs > 0 {
		g.Start = now
	}
	var masked bool
	g.Path, masked = agentlog.Mask(n.path, true)
	g.Masked = masked
	if folder, err := w.reads.Folder(pid, start); err == nil {
		g.Folder, masked = agentlog.Mask(folder, true)
		g.Masked = g.Masked || masked
	}
	args := n.args
	if args == nil {
		if p, err := w.reads.Args(pid, start); err == nil {
			args = &p
		}
	}
	if args != nil {
		g.Args, masked, g.Cut = line(args.Args, args.Cut)
		g.Masked = g.Masked || masked
		if n.agent != "" {
			g.SessionIDs = sessionIDs(args.Args)
		}
	}
	n.args, n.prog = nil, g
}

// end closes the record of n's program, if it has one.
func (w *Watcher) end(n *node, now time.Time, ch *Changes) {
	if n.prog == nil {
		return
	}
	n.prog.End = now
	ch.Ended = append(ch.Ended, n.copy())
	w.close(n)
}

func (n *node) copy() Program {
	g := *n.prog
	g.Conns = slices.Clone(g.Conns)
	return g
}

func (w *Watcher) connections(now time.Time, opened []*node, ch *Changes) {
	var pids []int
	for pid, n := range w.nodes {
		if n.prog != nil {
			pids = append(pids, pid)
		}
	}
	if len(pids) == 0 {
		return
	}
	conns, err := w.reads.Conns(pids)
	if err != nil {
		return
	}
	changed := map[*node]bool{}
	for _, c := range conns {
		n := w.nodes[c.PID]
		addr := c.RemoteIP.Unmap()
		if n == nil || n.prog == nil || c.State == "listen" || c.RemotePort == 0 ||
			!addr.IsValid() || addr.IsUnspecified() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
			continue
		}
		k := connKey{c.Proto, netip.AddrPortFrom(addr, c.RemotePort)}
		if i, ok := n.conns[k]; ok {
			n.prog.Conns[i].Last = now
			continue
		}
		if len(n.prog.Conns) >= maxConns {
			if !n.over[k] && len(n.over) < maxOver {
				if n.over == nil {
					n.over = map[connKey]bool{}
				}
				n.over[k] = true
				n.prog.MoreConns++
				changed[n] = true
			}
			continue
		}
		if n.conns == nil {
			n.conns = map[connKey]int{}
		}
		n.conns[k] = len(n.prog.Conns)
		n.prog.Conns = append(n.prog.Conns, Conn{Proto: c.Proto, Addr: addr, Port: c.RemotePort, First: now, Last: now})
		changed[n] = true
	}
	for _, n := range opened {
		delete(changed, n)
	}
	for n := range changed {
		ch.Conns = append(ch.Conns, n.copy())
	}
}

// Alive says whether the program lived at the last tick.
func (w *Watcher) Alive(id string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.alive[id]
}

// Tree gives the programs of one root that lived at the last tick, parents
// first.
func (w *Watcher) Tree(root string) []Program {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []Program
	for _, l := range w.live {
		if l.Root == root {
			g := l.Program
			g.Conns = slices.Clone(g.Conns)
			out = append(out, g)
		}
	}
	return out
}
