package seen

// What the Endpoint Security monitor tells, merged with what the list of
// processes shows. A process is one
// program for both: by its number and its start. While the monitor is heard,
// its start, end, exit code and arguments win, and the list does not end a
// program that it named. The list goes on as the check and for agents that
// start.

import (
	"slices"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/procs"
)

const (
	// samePrecision is how far the two sources may give one start apart.
	samePrecision = int64(time.Millisecond)
	// endedKept is how long an ended program still takes what the monitor tells
	// late, and maxEndedKept how many are remembered.
	endedKept    = 2 * time.Minute
	maxEndedKept = 10_000
)

// The kinds of an Event.
const (
	EventExec = "exec"
	EventExit = "exit"
	EventFile = "file"
)

// Event is one event of the monitor as the helper passes it on. Times are unix
// nanoseconds. Nothing of it is masked yet.
type Event struct {
	Kind        string   `json:"kind"`
	PID         int      `json:"pid"`
	PPID        int      `json:"ppid,omitempty"`
	Start       int64    `json:"start,omitempty"`
	ParentStart int64    `json:"parent_start,omitempty"`
	Time        int64    `json:"time"`
	Path        string   `json:"path,omitempty"`
	Folder      string   `json:"folder,omitempty"`
	Args        []string `json:"args,omitempty"`
	ArgsCut     bool     `json:"args_cut,omitempty"`
	Code        int      `json:"code,omitempty"`
	Op          string   `json:"op,omitempty"`
	To          string   `json:"to,omitempty"`
	Count       int      `json:"count,omitempty"`
}

// FileSeen is what a program did to a file. Path is masked.
type FileSeen struct {
	Program, Root string
	Path, Op      string
	Count         int
	At            time.Time
}

type rowID struct {
	pid   int
	start int64
}

func near(a, b int64) bool { return a-b <= samePrecision && b-a <= samePrecision }

// Tell takes events of the monitor, in their order, and returns what changed.
// An event of a process that no tree holds is dropped.
func (w *Watcher) Tell(now time.Time, events []Event) Changes {
	w.tick.Lock()
	defer w.tick.Unlock()
	var ch Changes
	changed := map[*node]bool{}
	for _, e := range events {
		switch e.Kind {
		case EventExec:
			if n := w.exec(e, &ch); n != nil {
				changed[n] = true
			}
		case EventExit:
			code := e.Code
			if n := w.living(e.PID, e.Start); n != nil {
				n.prog.Code, n.prog.End, n.prog.Told = &code, time.Unix(0, e.Time), true
				ch.Ended = append(ch.Ended, n.copy())
				delete(changed, n)
				w.close(n)
				delete(w.nodes, e.PID)
			} else if g := w.ended[rowID{e.PID, e.Start / samePrecision}]; g != nil {
				// The list missed it at a look; this is its real end.
				g.Code, g.End, g.Told = &code, time.Unix(0, e.Time), true
				ch.Ended = append(ch.Ended, *g)
			}
		case EventFile:
			var id, root string
			if n := w.living(e.PID, e.Start); n != nil {
				id, root = n.prog.ID, n.root
			} else if g := w.ended[rowID{e.PID, e.Start / samePrecision}]; g != nil {
				id, root = g.ID, g.Root
			} else {
				continue
			}
			paths := []string{e.Path}
			if e.To != "" {
				paths = append(paths, e.To)
			}
			for _, p := range paths {
				masked, _ := agentlog.Mask(p, true)
				ch.Files = append(ch.Files, FileSeen{Program: id, Root: root, Path: masked, Op: e.Op, Count: e.Count, At: time.Unix(0, e.Time)})
			}
		}
	}
	for n := range changed {
		ch.New = append(ch.New, n.copy())
	}
	slices.SortFunc(ch.New, func(a, b Program) int { return int(a.StartNS - b.StartNS) })
	w.publish()
	return ch
}

// Lose says that events were lost or that the monitor left: from now the list
// of processes alone says what runs.
func (w *Watcher) Lose() {
	w.tick.Lock()
	defer w.tick.Unlock()
	for _, n := range w.nodes {
		n.told = false
	}
}

// living is the node of the program of (pid, start).
func (w *Watcher) living(pid int, start int64) *node {
	if n := w.nodes[pid]; n != nil && n.prog != nil && near(n.row.Start, start) {
		return n
	}
	return nil
}

// exec opens or completes the program of an exec.
func (w *Watcher) exec(e Event, ch *Changes) *node {
	args, cut := e.Args, e.ArgsCut
	fill := func(g *Program, agent string) {
		var masked bool
		g.Path, g.Masked = agentlog.Mask(e.Path, true)
		if e.Folder != "" {
			g.Folder, masked = agentlog.Mask(e.Folder, true)
			g.Masked = g.Masked || masked
		}
		g.Args, masked, g.Cut = line(args, cut)
		g.Masked = g.Masked || masked
		g.Told = true
		if agent != "" {
			g.SessionIDs = sessionIDs(args)
		}
	}
	agent, _ := AgentOf(e.Path, args)
	n := w.nodes[e.PID]
	if n != nil && !near(n.row.Start, e.Start) {
		if n.row.Start > e.Start {
			// The number was used again since: this one is over.
			if g := w.ended[rowID{e.PID, e.Start / samePrecision}]; g != nil {
				fill(g, agent)
				ch.New = append(ch.New, *g)
			} else if g := w.newProgram(e, agent); g != nil {
				fill(g, agent)
				g.End = time.Unix(0, e.Time)
				if up := w.parentOf(e); up != nil {
					g.was = &node{up: up, path: e.Path, agent: agent, depth: up.depth + 1}
				}
				w.remember(*g, time.Unix(0, e.Time))
				ch.New = append(ch.New, *g)
			}
			return nil
		}
		w.close(n)
		delete(w.nodes, e.PID)
		n = nil
	}
	if n != nil && n.prog != nil {
		if n.path == e.Path {
			fill(n.prog, n.agent)
			n.told = true
			return n
		}
		// It became another program.
		n.prog.End = time.Unix(0, e.Time)
		ch.Ended = append(ch.Ended, n.copy())
		parent, root, depth, execs, up := n.parent, n.root, n.depth, n.execs+1, n.up
		w.close(n)
		n.execs, n.path, n.agent = execs, e.Path, agent
		n.parent, n.root, n.depth, n.up = parent, root, depth, up
		n.prog = &Program{ID: n.id(), PID: e.PID, StartNS: n.row.Start, Parent: parent, Root: root, Agent: agent, Start: time.Unix(0, e.Time)}
		fill(n.prog, agent)
		n.told = true
		w.count[root]++
		w.known++
		return n
	}
	if g := w.ended[rowID{e.PID, e.Start / samePrecision}]; g != nil && n == nil {
		fill(g, agent)
		g.Start = time.Unix(0, e.Start)
		ch.New = append(ch.New, *g)
		return nil
	}
	p := w.parentOf(e)
	if p == nil || w.count[p.root] >= maxPerRoot || w.known >= maxKnown {
		if p != nil {
			ch.LeftOut++
		}
		return nil
	}
	n = &node{row: procs.Row{PID: e.PID, PPID: e.PPID, Start: e.Start}, path: e.Path, agent: agent,
		member: true, parent: p.id(), root: p.root, depth: p.depth + 1, up: p, told: true}
	n.prog = &Program{ID: n.id(), PID: e.PID, StartNS: e.Start, Parent: n.parent, Root: n.root, Agent: agent, Start: time.Unix(0, e.Start)}
	fill(n.prog, agent)
	w.nodes[e.PID] = n
	w.count[n.root]++
	w.known++
	return n
}

// parentOf is the node above an exec, also when it has ended.
func (w *Watcher) parentOf(e Event) *node {
	if p := w.nodes[e.PPID]; p != nil && p.member && near(p.row.Start, e.ParentStart) {
		return p
	}
	if g := w.ended[rowID{e.PPID, e.ParentStart / samePrecision}]; g != nil {
		n := &node{row: procs.Row{PID: g.PID, Start: g.StartNS}, member: true, root: g.Root, depth: 1}
		if was := g.was; was != nil {
			// The chain to the agent goes on through it.
			n.up, n.path, n.agent, n.depth = was.up, was.path, was.agent, was.depth
		}
		// Its ID is that of the ended program.
		n.fixed = g.ID
		return n
	}
	return nil
}

// newProgram is a program whose number another process has by now.
func (w *Watcher) newProgram(e Event, agent string) *Program {
	p := w.parentOf(e)
	if p == nil {
		return nil
	}
	n := &node{row: procs.Row{PID: e.PID, Start: e.Start}}
	return &Program{ID: n.id(), PID: e.PID, StartNS: e.Start, Parent: p.id(), Root: p.root, Agent: agent, Start: time.Unix(0, e.Start)}
}

// close takes the program off a node and remembers it.
func (w *Watcher) close(n *node) {
	if n.prog == nil {
		return
	}
	g := n.copy()
	g.was = &node{up: n.up, path: n.path, agent: n.agent, depth: n.depth}
	w.remember(g, n.prog.End)
	n.prog, n.conns, n.over, n.told = nil, nil, nil, false
	w.known--
	if w.count[n.root]--; w.count[n.root] <= 0 {
		delete(w.count, n.root)
	}
}

func (w *Watcher) remember(g Program, at time.Time) {
	if len(w.ended) >= maxEndedKept {
		w.ended = nil
	}
	if w.ended == nil {
		w.ended = map[rowID]*Program{}
	}
	if g.End.IsZero() {
		g.End = at
	}
	w.ended[rowID{g.PID, g.StartNS / samePrecision}] = &g
}

// forgetOld drops the ended programs that nothing late is expected of.
func (w *Watcher) forgetOld(now time.Time) {
	for k, g := range w.ended {
		if now.Sub(g.End) > endedKept {
			delete(w.ended, k)
		}
	}
}
