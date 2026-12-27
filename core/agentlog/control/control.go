// Package control pauses, continues and stops one session of an AI agent with
// every program it started. See "Pause,
// Continue, Stop" in docs/how-preen-is-built.md. It takes an agent and a session, never a number, a path or a signal.
package control

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/agentlog/seen"
	"github.com/iRavenIO/preen/core/agentlog/store"
	"github.com/iRavenIO/preen/core/procs"
)

// The actions.
const (
	ActionPause    = "pause"
	ActionContinue = "continue"
	ActionStop     = "stop"
)

// The states of an answer.
const (
	StatePaused    = "paused"
	StateContinued = "continued"
	StateStopped   = "stopped"
	StatePartly    = "partly"
	StateRefused   = "refused"
)

// Why nothing was done.
const (
	ReasonOff        = "off"
	ReasonNotRunning = "not_running"
	ReasonShared     = "shared"
	ReasonUnknown    = "unknown"
	ReasonBusy       = "busy"
	ReasonChanged    = "changed"
)

// What became of a program. OutcomeWill is that of a plan.
const (
	OutcomeWill      = "will"
	OutcomePaused    = "paused"
	OutcomeContinued = "continued"
	OutcomeEnded     = "ended"
	OutcomeForced    = "forced"
	OutcomeStill     = "still_there"
	OutcomeGone      = "gone"
	OutcomeSpared    = "spared"
	OutcomeFailed    = "failed"
)

// Why a program is left alone.
const (
	SparedPreen     = "preen"
	SparedApp       = "app"
	SparedTerminal  = "terminal"
	SparedOtherUser = "other_user"
	SparedChanged   = "changed"
)

// MaxNamed is the most programs that an answer names.
const MaxNamed = 50

// Key names a session of an agent.
type Key struct{ Agent, Session string }

// System is what the control reads of the Mac. Signals are not in it: they
// have one place of their own.
type System struct {
	Reads seen.Reads
	Look  func(pid int) (procs.Info, error)
	// Parent reads the parent and the start of a process of any user.
	Parent func(pid int) (ppid int, start int64, err error)
	// Self is Preen's own process.
	Self int
	UID  uint32
}

// Mac reads this Mac.
func Mac() System {
	return System{Reads: seen.Mac(), Self: os.Getpid(), UID: uint32(os.Getuid()), Parent: procs.Parent,
		Look: func(pid int) (procs.Info, error) { return procs.Look(pid, false) }}
}

// Controller acts on sessions.
type Controller struct {
	Store *store.Store
	Sys   System
	// Watch is the watcher that follows the agents, when one runs. Without one
	// the controller makes its own, which does not know programs that cut
	// themselves loose before.
	Watch *seen.Watcher
}

// Program is one program of an answer.
type Program struct {
	Name    string `json:"name"`
	PID     int    `json:"pid"`
	Outcome string `json:"outcome"`
	// Reason says why it was spared.
	Reason string `json:"reason,omitempty"`
}

// Counts are the programs by outcome.
type Counts struct {
	Planned int `json:"planned,omitempty"`
	// Cut counts the programs whose network is cut.
	Cut       int `json:"cut,omitempty"`
	Paused    int `json:"paused"`
	Continued int `json:"continued"`
	Ended     int `json:"ended"`
	Forced    int `json:"forced"`
	Still     int `json:"still_there"`
	Gone      int `json:"gone"`
	Spared    int `json:"spared"`
	Failed    int `json:"failed"`
}

// Result is the answer to one request.
type Result struct {
	Action string `json:"action"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	// Sessions are those that fit, for the reason shared.
	Sessions []string  `json:"sessions,omitempty"`
	Counts   Counts    `json:"counts"`
	Programs []Program `json:"names"`
	// NeedsFg says that the terminal has to take the agent to the front.
	NeedsFg bool `json:"needs_fg,omitempty"`
	// Incomplete says that new programs still came when the time ran out.
	Incomplete bool `json:"incomplete,omitempty"`
	Damaged    bool `json:"damaged,omitempty"`
}

// id is a process: its number and its start.
type id struct {
	pid   int
	start int64
}

type proc struct {
	id
	path  string
	depth int
	// noted is set for a stop of what is in our note: it may be ended although
	// its path cannot be read any more. unread says that it cannot be now.
	noted, unread bool
}

// tally keeps the last outcome of each program, in the order they came.
type tally struct {
	order []id
	of    map[id]Program
}

func (t *tally) set(p id, path, outcome, reason string) {
	if t.of == nil {
		t.of = map[id]Program{}
	}
	v, ok := t.of[p]
	if !ok {
		t.order = append(t.order, p)
		v = Program{PID: p.pid}
	}
	if path != "" {
		v.Name = filepath.Base(path)
	}
	v.Outcome, v.Reason = outcome, reason
	t.of[p] = v
}

func (t *tally) fill(r *Result) {
	r.Programs = []Program{}
	c := &r.Counts
	for _, p := range t.order {
		v := t.of[p]
		n := map[string]*int{OutcomeWill: &c.Planned, OutcomePaused: &c.Paused, OutcomeContinued: &c.Continued,
			OutcomeEnded: &c.Ended, OutcomeForced: &c.Forced, OutcomeStill: &c.Still, OutcomeGone: &c.Gone,
			OutcomeSpared: &c.Spared, OutcomeFailed: &c.Failed}[v.Outcome]
		if n == nil {
			continue
		}
		*n++
		if len(r.Programs) < MaxNamed {
			r.Programs = append(r.Programs, v)
		}
	}
}

// Present is why Pause cannot work for any session of the agent, or "". It
// reads no log.
func (c *Controller) Present(agent string) string {
	set, err := c.Store.Setting()
	if err != nil {
		return ReasonUnknown
	}
	if !set.On {
		return ReasonOff
	}
	w, err := c.watcher()
	if err != nil {
		return ReasonUnknown
	}
	if !slices.ContainsFunc(w.Agents(), func(p seen.Program) bool { return p.Agent == agent }) {
		return ReasonNotRunning
	}
	return ""
}

// refused is an answer for which nothing was done.
func refused(action, reason string) Result {
	return Result{Action: action, State: StateRefused, Reason: reason, Programs: []Program{}}
}

// target is what one request acts on.
type target struct {
	key   Key
	heads []id
}

func (c *Controller) watcher() (*seen.Watcher, error) {
	if c.Watch != nil {
		return c.Watch, c.Watch.Refresh(time.Now())
	}
	w := seen.New(c.Sys.Reads)
	for range 2 {
		if err := w.Refresh(time.Now()); err != nil {
			return nil, err
		}
	}
	c.Watch = w
	return w, nil
}

// find gives the agent processes of the session that live now. The reason is
// empty when there is one to act on.
func (c *Controller) find(ctx context.Context, k Key) (t target, reason string, sessions []string) {
	t.key = k
	set, err := c.Store.Setting()
	if err != nil {
		return t, ReasonUnknown, nil
	}
	if !set.On {
		return t, ReasonOff, nil
	}
	w, err := c.watcher()
	if err != nil {
		return t, ReasonUnknown, nil
	}
	agents := slices.DeleteFunc(w.Agents(), func(p seen.Program) bool { return p.Agent != k.Agent })
	got, err := c.Store.Living(ctx, store.SessionKey{Agent: k.Agent, Session: k.Session}, agents)
	if err != nil {
		return t, ReasonUnknown, nil
	}
	idOf := func(i int) id { return id{agents[i].PID, agents[i].StartNS} }
	shared := func() (target, string, []string) {
		all := append([]string{k.Session}, got.Rivals...)
		slices.Sort(all)
		return t, ReasonShared, slices.Compact(all)
	}
	if len(got.ByID) > 0 {
		if len(got.ByID) > 1 || len(got.Rivals) > 0 {
			return shared()
		}
		t.heads = []id{idOf(got.ByID[0])}
		return t, "", nil
	}
	// A process under another that fits is part of that one.
	under := map[id]bool{}
	for _, i := range got.Fits {
		for _, m := range w.Members(agents[i].PID, agents[i].StartNS) {
			if (id{m.PID, m.Start}) != idOf(i) {
				under[id{m.PID, m.Start}] = true
			}
		}
	}
	for _, i := range got.Fits {
		if !under[idOf(i)] {
			t.heads = append(t.heads, idOf(i))
		}
	}
	switch {
	case len(t.heads) == 0:
		return t, ReasonNotRunning, nil
	case len(t.heads) > 1 || len(got.Rivals) > 0:
		t.heads = nil
		return shared()
	}
	return t, "", nil
}

// multiplexers can hold other work of the person.
var multiplexers = []string{"tmux", "screen", "zellij"}

// bundle is the path up to the first app bundle in it, or "".
func bundle(path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts[:max(len(parts)-1, 0)] {
		if strings.HasSuffix(p, ".app") {
			return strings.Join(parts[:i+1], "/")
		}
	}
	return ""
}

type spared struct {
	id
	path, reason string
	// unread says that a read failed, which another look may not.
	unread bool
}

type table map[int]procs.Row

func (c *Controller) table() (table, error) {
	rows, err := c.Sys.Reads.Table()
	if err != nil {
		return nil, err
	}
	out := make(table, len(rows))
	for _, r := range rows {
		if !r.Zombie {
			out[r.PID] = r
		}
	}
	return out, nil
}

func (t table) has(p id) bool {
	r, ok := t[p.pid]
	return ok && r.Start == p.start
}

// maxAbove is the most processes walked upwards.
const maxAbove = 64

// above gives pid and the processes over it, of any user: the table holds those
// of the person only, and a parent of root (login, sudo) would break the chain.
// ok is false when the walk did not reach the first process: then nothing is
// known about what is above.
func (c *Controller) above(pid int) (out []int, ok bool) {
	child := int64(math.MaxInt64)
	for len(out) < maxAbove {
		if pid <= 1 {
			return out, true
		}
		ppid, start, err := c.Sys.Parent(pid)
		// A parent that started after its child is another process with a used
		// number.
		if err != nil || start > child {
			return out, false
		}
		out = append(out, pid)
		pid, child = ppid, start
	}
	return out, false
}

// members gives the living programs of the target that may be signalled,
// parents first, and those that are left alone. noted are the programs that
// Preen paused for the session before; ending says that they are to be ended.
func (c *Controller) members(t target, noted []entry, rows table, ending bool) ([]proc, []spared) {
	found := map[id]seen.Member{}
	add := func(p id) {
		if c.Watch == nil {
			return
		}
		for _, m := range c.Watch.Members(p.pid, p.start) {
			found[id{m.PID, m.Start}] = m
		}
	}
	for _, h := range t.heads {
		add(h)
	}
	for _, e := range noted {
		p := id{e.PID, e.Start}
		add(p)
		if _, ok := found[p]; !ok {
			found[p] = seen.Member{Link: seen.Link{PID: e.PID, Start: e.Start, Path: e.Path, Agent: t.key.Agent}}
		}
	}
	// What the list of processes shows under one of these now.
	for grew := true; grew; {
		grew = false
		for _, r := range rows {
			p := id{r.PID, r.Start}
			up, ok := rows[r.PPID]
			if _, have := found[p]; have || !ok || up.Start > r.Start {
				continue
			}
			if m, ok := found[id{up.PID, up.Start}]; ok {
				path, _ := c.Sys.Reads.Path(r.PID, r.Start)
				agent, _ := seen.AgentOf(path, nil)
				found[p] = seen.Member{Link: seen.Link{PID: r.PID, Start: r.Start, Path: path, Agent: agent},
					Above: append(slices.Clone(m.Above), m.Link)}
				grew = true
			}
		}
	}

	chainOfSelf, known := c.above(c.Sys.Self)
	mine := map[int]bool{}
	for _, pid := range chainOfSelf {
		mine[pid] = true
	}
	ours := func(p id) bool {
		return slices.ContainsFunc(noted, func(e entry) bool { return e.PID == p.pid && e.Start == p.start })
	}
	var out []proc
	var left []spared
	for p, m := range found {
		if p.pid <= 1 {
			continue
		}
		info, err := c.Sys.Look(p.pid)
		switch {
		case err != nil:
			left = append(left, spared{p, m.Path, SparedChanged, true})
			continue
		case !info.Exists || info.Zombie || info.Start != p.start:
			continue
		case info.UID != c.Sys.UID:
			left = append(left, spared{p, m.Path, SparedOtherUser, false})
			continue
		}
		blind := ending && ours(p)
		path, err := c.Sys.Reads.Path(p.pid, p.start)
		unread := err != nil || path == ""
		switch {
		case !unread:
			m.Path = path
		case blind:
			// The path that was noted stands for it.
			path = m.Path
		default:
			left = append(left, spared{p, m.Path, SparedChanged, true})
			continue
		}
		chain := append(slices.Clone(m.Above), m.Link)
		// What lies above the head is not looked at: the agent may run in tmux.
		from := slices.IndexFunc(chain, func(l seen.Link) bool {
			p := id{l.PID, l.Start}
			return slices.Contains(t.heads, p) ||
				slices.ContainsFunc(noted, func(e entry) bool { return e.PID == p.pid && e.Start == p.start })
		})
		if from < 0 {
			from = 0
		}
		up, whole := c.above(p.pid)
		if !known || !whole {
			// Whether Preen runs it cannot be told.
			left = append(left, spared{p, path, SparedChanged, true})
			continue
		}
		reason := ""
		if mine[p.pid] || slices.Contains(up, c.Sys.Self) ||
			slices.ContainsFunc(chain, func(l seen.Link) bool { return l.PID == c.Sys.Self }) {
			reason = SparedPreen
		}
		own := bundle(chain[from].Path)
		for _, l := range chain[from:] {
			if reason != "" {
				break
			}
			if slices.Contains(multiplexers, filepath.Base(l.Path)) {
				reason = SparedTerminal
			} else if b := bundle(l.Path); b != "" && b != own && l.Agent == "" {
				reason = SparedApp
			}
		}
		if reason != "" {
			left = append(left, spared{p, path, reason, false})
			continue
		}
		out = append(out, proc{p, path, len(chain) - 1, blind, unread})
	}
	order := func(a, b id) int {
		if a.start != b.start {
			if a.start < b.start {
				return -1
			}
			return 1
		}
		return a.pid - b.pid
	}
	slices.SortFunc(out, func(a, b proc) int {
		if a.depth != b.depth {
			return a.depth - b.depth
		}
		return order(a.id, b.id)
	})
	slices.SortFunc(left, func(a, b spared) int { return order(a.id, b.id) })
	return out, left
}

// frozen reads who the process is before it is let go on: number, start and
// user. The path is not asked for. A file that was deleted, moved or replaced
// would keep its program frozen for ever, and going on harms nobody.
func (c *Controller) frozen(p proc) (outcome, reason string) {
	info, err := c.Sys.Look(p.pid)
	switch {
	case err != nil:
		return OutcomeSpared, SparedChanged
	case !info.Exists || info.Zombie || info.Start != p.start:
		return OutcomeGone, ""
	case info.UID != c.Sys.UID:
		return OutcomeSpared, SparedOtherUser
	}
	return "", ""
}

// check reads who the process is right before it is stopped or ended. The
// empty outcome says that it is still the one that was listed.
func (c *Controller) check(p proc) (outcome, reason string) {
	if outcome, reason = c.frozen(p); outcome != "" {
		return outcome, reason
	}
	path, err := c.Sys.Reads.Path(p.pid, p.start)
	switch {
	case (err != nil || path == "") && p.noted:
		return "", ""
	case err != nil || path != p.path:
		return OutcomeSpared, SparedChanged
	}
	return "", ""
}

var errNoNote = errors.New("control: no note folder")

// openNote opens the folder beside the log.
func (c *Controller) openNote(create bool) (noteDir, error) {
	if c.Store == nil {
		return noteDir{}, errNoNote
	}
	return openNoteDir(filepath.Dir(c.Store.Dir()), create)
}
