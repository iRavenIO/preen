package store

// The programs of one session: which of the stored programs are its own, and
// which of them its own log explains.
//

import (
	"cmp"
	"context"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// maxShownPrograms is the most programs of one answer.
	maxShownPrograms = 5000
	// near is how long around a line of a session a program counts as its own.
	near = 2 * time.Minute
	// slack is how far the start of an action and that of its program, or its
	// end, may be apart. An action with no end explains only openBack back.
	slack    = 5 * time.Second
	openBack = 5 * time.Minute
)

// Program is one program of a session.
type Program struct {
	ID     string    `json:"id"`
	Parent string    `json:"parent,omitempty"`
	Name   string    `json:"name"`
	Path   string    `json:"path"`
	Args   string    `json:"args,omitempty"`
	Folder string    `json:"folder,omitempty"`
	PID    int       `json:"pid"`
	Start  time.Time `json:"start,omitzero"`
	End    time.Time `json:"end,omitzero"`
	// Running says that it lives now, EndUnknown that nobody saw it end.
	Running    bool `json:"running,omitempty"`
	EndUnknown bool `json:"end_unknown,omitempty"`
	Early      bool `json:"early,omitempty"`
	// Agent is set when the program is an agent itself.
	Agent string `json:"agent,omitempty"`
	// Action is the action of the session that explains it, Unlogged that none
	// does. An agent's own process has neither.
	Action   string `json:"action,omitempty"`
	Unlogged bool   `json:"unlogged,omitempty"`
	// Shared names the sessions that fit when more than one does.
	Shared    []string `json:"shared,omitempty"`
	Masked    bool     `json:"masked,omitempty"`
	Cut       bool     `json:"cut,omitempty"`
	Hosts     []Host   `json:"hosts,omitempty"`
	MoreHosts int      `json:"more_hosts,omitempty"`
	// Exit is the exit code, when the monitor told it. Short says that it ran
	// for under 2 seconds.
	Exit  *int `json:"exit,omitempty"`
	Short bool `json:"short,omitempty"`
}

// HostSum is a host that programs of the session reached.
type HostSum struct {
	Host
	Programs int `json:"programs"`
}

// Programs are the programs of a session, parents first.
type Programs struct {
	Programs []Program
	Hosts    []HostSum
	// Since is when programs were first watched, set only when that is later
	// than the start of the session.
	Since   time.Time
	LeftOut int
	Cut     bool
	Source  string
	// MonitorSince is set for SourceBoth when the monitor was heard without a
	// loss from then to the end of the session.
	MonitorSince time.Time
}

type logSession struct {
	extent
	projects map[string]bool
}

type logAction struct {
	id, session string
	kind        string
	start, end  int64
	open        bool
	// until is the latest start of a program that it can explain.
	until int64
}

type node struct {
	id       string
	p        *programLine
	children []*node
	// head is the nearest agent above it, itself included.
	head   *node
	owners []string
	want   bool
}

type facts struct {
	sessions map[string]*logSession
	parents  map[string]string
	actions  map[string]*logAction
	programs map[string]*node
	since    time.Time
	left     map[string]int
	mon      []period
	files    map[string]*fileLine
}

// period is a span in which the monitor was heard without a loss.
type period struct{ from, to time.Time }

// Where the programs of a session come from.
const (
	SourceList    = "list"
	SourceMonitor = "monitor"
	SourceBoth    = "both"
)

// source says how much of the span of a session the monitor covered.
func (f *facts) source(first, last time.Time) string {
	out := SourceList
	for _, p := range f.mon {
		if !p.from.After(first.Add(slack)) && !p.to.Before(last.Add(-slack)) {
			return SourceMonitor
		}
		if p.from.Before(last) && p.to.After(first) {
			out = SourceBoth
		}
	}
	return out
}

// monitorSince is the earliest start of a period of the monitor that reaches
// the end of a session, or zero. A gap before the end gives zero.
func (f *facts) monitorSince(first, last time.Time) time.Time {
	var out time.Time
	for _, p := range f.mon {
		if p.from.Before(last) && p.to.After(first) && !p.to.Before(last.Add(-slack)) &&
			(out.IsZero() || p.from.Before(out)) {
			out = p.from
		}
	}
	return out
}

// shortRun is how long a program runs at least to not count as short.
const shortRun = 2 * time.Second

func stamp(l []byte, name string) int64 {
	v, ok := member(l, name)
	if !ok {
		return 0
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return 0
	}
	return nanos(t)
}

// top is the session that no other one started, above s.
func (f *facts) top(s string) string {
	for i := 0; i < MaxHelpers && f.parents[s] != "" && f.sessions[f.parents[s]] != nil; i++ {
		s = f.parents[s]
	}
	return s
}

// atWork gives the sessions in folder with a line between from and to.
func (f *facts) inFolder(folder string, from, to time.Time) []string {
	if folder == "" {
		return nil
	}
	folder = filepath.Clean(folder)
	lo, hi := nanos(from.Add(-near)), nanos(to.Add(near))
	var out []string
	for name, s := range f.sessions {
		if s.projects[folder] && s.first != 0 && s.first <= hi && s.last >= lo {
			out = append(out, f.top(name))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// named gives the sessions that the arguments of an agent name by their ids.
func (f *facts) named(p *programLine) []string {
	words := strings.FieldsFunc(p.Args, func(r rune) bool {
		return !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	})
	var out []string
	for _, w := range append(words, p.SIDs...) {
		if f.sessions[w] != nil {
			out = append(out, f.top(w))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func byStart(a, b *node) int {
	return cmp.Or(a.p.Start.Compare(b.p.Start), cmp.Compare(a.p.PID, b.p.PID), cmp.Compare(a.id, b.id))
}

// explainer chooses the action that explains a program.
type explainer struct {
	list []*logAction // by start
	// most[i] is the latest until of list[:i+1], to end a search early.
	most []int64
}

func (f *facts) explainer(session string, now time.Time) explainer {
	var x explainer
	for _, a := range f.actions {
		if f.top(a.session) != session || a.start == 0 {
			continue
		}
		switch {
		case a.end != 0:
			a.until = a.end + int64(slack)
		case a.open && f.sessions[a.session] != nil && atWork(f.sessions[a.session].last, true, now):
			a.until = math.MaxInt64
		default:
			a.until = a.start + int64(openBack)
		}
		x.list = append(x.list, a)
	}
	slices.SortFunc(x.list, func(a, b *logAction) int { return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.id, b.id)) })
	most := int64(math.MinInt64)
	for _, a := range x.list {
		most = max(most, a.until)
		x.most = append(x.most, most)
	}
	return x
}

// of gives the action with the nearest start among those that fit a program
// that started at t, or "".
func (x *explainer) of(t int64) string {
	last := sort.Search(len(x.list), func(i int) bool { return x.list[i].start > t+int64(slack) })
	best, far := "", int64(math.MaxInt64)
	for i := last - 1; i >= 0 && x.most[i] >= t; i-- {
		a := x.list[i]
		if a.until >= t {
			if d := max(a.start-t, t-a.start); d < far {
				best, far = a.id, d
			}
		}
		if a.start <= t && best != "" {
			break // every one before it started earlier
		}
	}
	return best
}

// Programs gives the programs of a session with its helpers. live says whether
// a program lives now; without it no program is known to run. span chooses by
// the start of a program; the parents of a chosen one come with it.
func (s *Store) Programs(ctx context.Context, k SessionKey, span Span, live func(id string) bool) (Programs, error) {
	var out Programs
	d, segs, err := s.reading()
	if d == nil {
		return out, cmp.Or(err, ErrNoSession)
	}
	defer d.Close()
	f, err := s.facts(ctx, d, segs, k.Agent)
	if err != nil {
		return out, err
	}
	if k.Session == "" || f.sessions[k.Session] == nil {
		return out, ErrNoSession
	}
	session, now := f.top(k.Session), s.o.Now()
	first, last := clock(f.sessions[session].first), clock(f.sessions[session].last)
	out.Source = f.source(first, last)
	if out.Source == SourceBoth {
		out.MonitorSince = f.monitorSince(first, last)
	}
	if start := clock(f.sessions[session].first); f.since.After(start) {
		out.Since = f.since
	}
	for _, n := range f.left {
		out.LeftOut += n
	}

	for _, n := range f.programs {
		if up := f.programs[n.p.Parent]; up != nil {
			up.children = append(up.children, n)
		}
	}
	// Each tree from its top down: a program whose parent is not kept is left
	// out with all under it.
	var order []*node
	for _, n := range f.programs {
		if n.p.Parent == "" {
			order = append(order, n)
		}
	}
	for i := 0; i < len(order); i++ {
		n := order[i]
		slices.SortFunc(n.children, byStart)
		if n.p.Of != "" {
			n.head = n
		}
		for _, c := range n.children {
			c.head = n.head
			order = append(order, c)
		}
	}

	named := map[*node][]string{}
	parent := func(n *node) *node { return f.programs[n.p.Parent] }
	running := func(n *node) bool { return n.p.End.IsZero() && live != nil && live(n.id) }
	for _, n := range order {
		h := n.head
		if h == nil || h.p.Of != k.Agent {
			continue
		}
		if n == h {
			named[h] = f.named(h.p)
		}
		switch {
		case len(named[h]) > 0:
			n.owners = named[h]
		case n == h:
			end := n.p.End
			if end.IsZero() {
				end = n.p.Start
				if running(n) {
					end = now
				}
			}
			n.owners = f.inFolder(h.p.Folder, n.p.Start, end)
		default:
			n.owners = f.inFolder(h.p.Folder, n.p.Start, n.p.Start)
		}
		if slices.Contains(n.owners, session) && span.holds(nanos(n.p.Start)) {
			for up := n; up != nil && !up.want; up = parent(up) {
				up.want = true
				if up == h {
					break
				}
			}
		}
	}

	// A nested agent is a tree of its own here. The newest trees win, and within
	// one tree a parent is taken before its children.
	isTop := func(n *node) bool { p := parent(n); return n == n.head || p == nil || !p.want }
	var tops []*node
	for _, n := range order {
		if n.want && isTop(n) {
			tops = append(tops, n)
		}
	}
	slices.SortFunc(tops, func(a, b *node) int { return byStart(b, a) })
	taken := map[*node]bool{}
	for _, t := range tops {
		queue := []*node{t}
		for i := 0; i < len(queue); i++ {
			if len(taken) == maxShownPrograms {
				out.Cut = true
				break
			}
			taken[queue[i]] = true
			for _, c := range queue[i].children {
				if c.want && c != c.head {
					queue = append(queue, c)
				}
			}
		}
	}

	x := f.explainer(session, now)
	sums := map[string]*HostSum{}
	var emit func(n *node, up *node, action string)
	emit = func(n, up *node, action string) {
		p := n.p
		v := Program{ID: n.id, Name: filepath.Base(p.Path), Path: p.Path, Args: p.Args, Folder: p.Folder, PID: p.PID,
			Start: p.Start, End: p.End, Early: p.Early, Agent: p.Of, Masked: p.Masked, Cut: p.Cut,
			Hosts: p.Hosts, MoreHosts: p.MoreHosts, Exit: p.Exit}
		v.Short = !p.End.IsZero() && p.End.Sub(p.Start) < shortRun
		if up != nil {
			v.Parent = up.id
		}
		if p.End.IsZero() {
			v.Running = running(n)
			v.EndUnknown = !v.Running
		}
		if len(n.owners) > 1 && slices.Contains(n.owners, session) {
			v.Shared = n.owners
		}
		if n != n.head {
			if p.Parent == n.head.id {
				action = x.of(nanos(p.Start))
			}
			v.Action, v.Unlogged = action, action == ""
		}
		out.Programs = append(out.Programs, v)
		once := map[string]bool{}
		for _, h := range p.Hosts {
			key := h.Proto + " " + h.Address + " " + strconv.Itoa(int(h.Port))
			sum := sums[key]
			if sum == nil {
				sum = &HostSum{Host: h}
				sums[key] = sum
			}
			sum.Host.Host = cmp.Or(sum.Host.Host, h.Host)
			if h.First.Before(sum.First) {
				sum.First = h.First
			}
			if h.Last.After(sum.Last) {
				sum.Last = h.Last
			}
			if !once[key] {
				once[key] = true
				sum.Programs++
			}
		}
		for _, c := range n.children {
			if taken[c] && c != c.head {
				emit(c, n, v.Action)
			}
		}
	}
	// A nested agent keeps its parent when that one is shown.
	slices.SortFunc(tops, byStart)
	done := map[*node]bool{}
	for _, t := range tops {
		if !taken[t] || done[t] {
			continue
		}
		var up *node
		if p := parent(t); p != nil && taken[p] {
			up = p
		}
		done[t] = true
		emit(t, up, "")
	}
	for _, v := range sums {
		out.Hosts = append(out.Hosts, *v)
	}
	slices.SortFunc(out.Hosts, func(a, b HostSum) int {
		return cmp.Or(a.First.Compare(b.First), cmp.Compare(a.Address, b.Address), cmp.Compare(a.Port, b.Port), cmp.Compare(a.Proto, b.Proto))
	})
	return out, nil
}
