package helper

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/procs"
)

// The helper stands between an engine that follows AI agents and the Endpoint
// Security monitor. The engine names the processes of its person,
// the monitor tells what they start and do, and the helper gives each person
// only what the person's own tree holds. Root keeps it in memory only: nothing
// here is written to disk or to the log.

const (
	// MaxFollowProcs is the most processes of one agent_follow.
	MaxFollowProcs = 256
	// MaxFollowWait is the longest an agent_events waits, in seconds.
	MaxFollowWait = 20

	// followLife is how long a set lasts with no poll.
	followLife = time.Minute
	// The limits for each person.
	maxFollowPerSecond = 2000
	maxFollowWaiting   = 10_000
	// One event can be large and its program chooses the arguments, so the
	// queue is bounded in bytes too.
	maxFollowWaitingBytes = 16 << 20
	// maxFollowVersions bounds the versions kept of one process: each exec
	// gives a new one, as often as the program likes.
	maxFollowVersions = 8
	// maxFollowNodes bounds the tree of one person; ended ones leave first.
	maxFollowNodes = 10_000
	maxFollowPolls = 4
	// One reply of agent_events.
	maxFollowReply      = 1000
	maxFollowReplyBytes = MaxNetReplyBytes / 2
	// followPart is how many processes one "follow" message holds.
	followPart = 1000
)

type procVer struct {
	pid     int
	version uint32
}

type followNode struct {
	pid     int
	start   int64
	version uint32
	unique  uint64
	root    rowKey
	ended   bool
	// versions are the keys of byVer that may point to this node, oldest first.
	versions []uint32
}

type followUser struct {
	roots []rowKey
	byVer map[procVer]*followNode
	byRow map[rowKey]*followNode
	byUni map[uint64]*followNode
	// order is the nodes by age, to let the ended ones go first.
	order []*followNode
	// foreign are the programs of other users that were not told.
	foreign map[procVer]bool

	// queue holds the events not yet acknowledged; the first has seq first.
	queue []json.RawMessage
	// size is the bytes in queue.
	size    int
	first   uint64
	dropped uint64
	since   int64
	// told is what the last reply said, so that a change ends a wait.
	toldDropped uint64
	toldMonitor bool

	last    time.Time
	waiting int
	wake    chan struct{}
	second  time.Time
	count   int
}

func (u *followUser) stir() {
	close(u.wake)
	u.wake = make(chan struct{})
}

type follower struct {
	m *MonitorHub

	mu    sync.Mutex
	users map[uint32]*followUser
	// conn is the monitor that follows, nil while none does.
	conn *MonitorConn
	// seq is the number the next agent_events of the monitor has.
	seq      uint64
	revision uint64
	armed    bool
	holding  bool
}

func newFollower(m *MonitorHub) *follower {
	return &follower{m: m, users: map[uint32]*followUser{}}
}

func (f *follower) now() time.Time {
	if f.m.cfg.Now != nil {
		return f.m.cfg.Now()
	}
	return time.Now()
}

func (f *follower) usable() bool {
	s := f.m.cfg.System
	return s.Ident != nil && s.Parent != nil && s.Exe != nil && s.Self > 1
}

// onLocked says whether a monitor follows now. It does not look at the hub, so
// that no lock of the hub is taken under f.mu.
func (f *follower) onLocked() bool {
	return f.conn != nil && !f.conn.dead.Load() && !f.conn.blind.Load()
}

// set replaces the processes of the user uid. A process that is in the tree
// already stays also when it has ended, so that late events of its children
// still find it.
func (f *follower) set(uid uint32, client int, list []CutProc) (held, refused int, on bool) {
	f.mu.Lock()
	old := f.users[uid]
	var fresh []CutProc
	var kept []*followNode
	for _, p := range list {
		if old != nil {
			if n := old.byRow[rowKey{p.PID, p.Start}]; n != nil && n.root == (rowKey{p.PID, p.Start}) {
				kept = append(kept, n)
				continue
			}
		}
		fresh = append(fresh, p)
	}
	good, refused := ownProcs(f.m.cfg.System, f.m.cfg.Bundle, uid, client, fresh, nil)
	for _, g := range good {
		k := rowKey{g.pid, g.id.Start}
		kept = append(kept, &followNode{pid: g.pid, start: g.id.Start, version: g.id.IDVersion, unique: g.id.Unique, root: k})
	}
	if len(kept) == 0 {
		delete(f.users, uid)
		if old != nil {
			old.stir()
		}
		f.holdLocked()
		on = f.onLocked()
		f.pushLocked()
		f.mu.Unlock()
		f.m.held.flush()
		return 0, refused, on
	}
	u := old
	if u == nil {
		u = &followUser{byVer: map[procVer]*followNode{}, byRow: map[rowKey]*followNode{}, byUni: map[uint64]*followNode{},
			first: 1, wake: make(chan struct{})}
		if f.onLocked() {
			u.since = f.now().UnixNano()
		}
		f.users[uid] = u
	}
	u.last = f.now()
	roots := map[rowKey]bool{}
	var keys []rowKey
	for _, n := range kept {
		if !roots[n.root] {
			roots[n.root] = true
			keys = append(keys, n.root)
		}
	}
	slices.SortFunc(keys, func(a, b rowKey) int { return cmp.Or(a.pid-b.pid, cmp.Compare(a.start, b.start)) })
	changed := !slices.Equal(u.roots, keys)
	u.roots = keys
	// What hangs under a root that is not named any more goes.
	u.order = slices.DeleteFunc(u.order, func(n *followNode) bool {
		if roots[n.root] {
			return false
		}
		u.forget(n)
		return true
	})
	for _, n := range kept {
		if u.byRow[n.root] == nil {
			u.add(n)
		}
	}
	f.holdLocked()
	f.armLocked()
	on = f.onLocked()
	if changed {
		f.growLocked(map[uint32]*followUser{uid: u})
		f.pushLocked()
	}
	f.mu.Unlock()
	f.m.held.flush()
	return len(keys), refused, on
}

// see files the node under a version of its process and drops the oldest one
// above the limit.
func (u *followUser) see(n *followNode, v uint32) {
	u.byVer[procVer{n.pid, v}] = n
	if i := slices.Index(n.versions, v); i >= 0 {
		n.versions = slices.Delete(n.versions, i, i+1)
	}
	n.versions = append(n.versions, v)
	if len(n.versions) > maxFollowVersions {
		u.unfile(n, n.versions[0])
		n.versions = slices.Delete(n.versions, 0, 1)
	}
}

func (u *followUser) unfile(n *followNode, v uint32) {
	if k := (procVer{n.pid, v}); u.byVer[k] == n {
		delete(u.byVer, k)
	}
}

func (u *followUser) add(n *followNode) {
	u.see(n, n.version)
	u.byRow[rowKey{n.pid, n.start}] = n
	if n.unique != 0 {
		u.byUni[n.unique] = n
	}
	u.order = append(u.order, n)
}

func (u *followUser) forget(n *followNode) {
	for _, v := range n.versions {
		u.unfile(n, v)
	}
	delete(u.byRow, rowKey{n.pid, n.start})
	delete(u.byUni, n.unique)
}

// room makes space for one more node: the oldest quarter of the ended ones
// goes. A root stays.
func (u *followUser) room() bool {
	if len(u.order) < maxFollowNodes {
		return true
	}
	drop := map[*followNode]bool{}
	for _, n := range u.order {
		if n.ended && n.root != (rowKey{n.pid, n.start}) && len(drop) < maxFollowNodes/4 {
			drop[n] = true
		}
	}
	if len(drop) == 0 {
		return false
	}
	u.order = slices.DeleteFunc(u.order, func(n *followNode) bool {
		if drop[n] {
			u.forget(n)
		}
		return drop[n]
	})
	return true
}

func (f *follower) holdLocked() {
	i, on := f.m.cfg.Idle, len(f.users) > 0
	if i == nil || on == f.holding {
		return
	}
	f.holding = on
	if on {
		i.Enter()
	} else {
		i.Leave()
	}
}

func (f *follower) armLocked() {
	if f.armed || len(f.users) == 0 {
		return
	}
	f.armed = true
	later := f.m.cfg.Later
	if later == nil {
		later = func(d time.Duration, do func()) { time.AfterFunc(d, do) }
	}
	later(followLife/4, f.expire)
}

// expire ends the sets that nobody asked about for followLife.
func (f *follower) expire() {
	f.mu.Lock()
	f.armed = false
	gone := false
	for uid, u := range f.users {
		if u.waiting == 0 && f.now().Sub(u.last) >= followLife {
			delete(f.users, uid)
			gone = true
		}
	}
	f.holdLocked()
	f.armLocked()
	if gone {
		f.pushLocked()
	}
	f.mu.Unlock()
	f.m.held.flush()
}

// followProc is one process as the monitor knows it.
type followProc struct {
	PID     int    `json:"pid"`
	Version uint32 `json:"version"`
}

type monitorFollowMsg struct {
	Type     string       `json:"type"`
	Revision uint64       `json:"revision"`
	Part     int          `json:"part"`
	Last     bool         `json:"last"`
	Procs    []followProc `json:"procs"`
}

// growLocked reads the processes once and puts every living one below a root
// into its person's tree: what ran before the monitor began, and what it starts
// from now on, is followed.
func (f *follower) growLocked(users map[uint32]*followUser) {
	sys := f.m.cfg.System
	if sys.Table == nil || len(users) == 0 {
		return
	}
	rows, err := sys.Table()
	if err != nil {
		// What runs below the roots already is not followed: say so.
		for _, u := range users {
			u.dropped++
			u.stir()
		}
		return
	}
	type one struct {
		pid int
		id  procs.Identity
	}
	var all []one
	living := map[rowKey]bool{}
	for _, r := range rows {
		if id, err := sys.Ident(r.PID); !r.Zombie && err == nil && id.Start == r.Start {
			all = append(all, one{r.PID, id})
			living[rowKey{r.PID, id.Start}] = true
		}
	}
	for uid, u := range users {
		for k, n := range u.byRow {
			n.ended = n.ended || !living[k]
		}
		for grew := true; grew; {
			grew = false
			for _, p := range all {
				if n := u.byRow[rowKey{p.pid, p.id.Start}]; n != nil {
					// It may have run exec while nothing was heard.
					n.version = p.id.IDVersion
					u.see(n, n.version)
					continue
				}
				parent := u.byUni[p.id.ParentUnique]
				if parent == nil || p.id.UID != uid && p.id.UID != 0 || parent.start > p.id.Start || !u.room() {
					continue
				}
				u.add(&followNode{pid: p.pid, start: p.id.Start, version: p.id.IDVersion, unique: p.id.Unique, root: parent.root})
				grew = true
			}
		}
	}
}

// rootOf gives the root under which the tree of the user uid has a process.
func (f *follower) rootOf(uid uint32, pid int, start int64, unique uint64) (rowKey, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u := f.users[uid]
	if u == nil {
		return rowKey{}, false
	}
	n := u.byRow[rowKey{pid, start}]
	if n == nil && unique != 0 {
		n = u.byUni[unique]
	}
	if n == nil {
		return rowKey{}, false
	}
	return n.root, true
}

// pushLocked puts every living process of every tree in line for the monitor.
// The caller flushes after it lets go of f.mu.
func (f *follower) pushLocked() {
	c := f.conn
	if c == nil {
		return
	}
	list := []followProc{}
	for _, u := range f.users {
		for _, n := range u.order {
			if !n.ended {
				list = append(list, followProc{n.pid, n.version})
			}
		}
	}
	slices.SortFunc(list, func(a, b followProc) int { return a.PID - b.PID })
	list = slices.Compact(list)
	f.revision++
	h := f.m.held
	h.mu.Lock()
	defer h.mu.Unlock()
	for part := 0; ; part++ {
		from := part * followPart
		to := min(from+followPart, len(list))
		h.queueLocked(marshal(monitorFollowMsg{Type: "follow", Revision: f.revision, Part: part, Last: to == len(list),
			Procs: list[from:to]}))
		if to == len(list) {
			return
		}
	}
}

// ready is follow_ready of a monitor.
func (f *follower) ready(c *MonitorConn) {
	f.mu.Lock()
	// Another monitor may have taken its place since the message was checked.
	if c.blind.Load() || c.dead.Load() {
		f.mu.Unlock()
		return
	}
	f.conn, f.seq = c, 1
	for _, u := range f.users {
		u.since = f.now().UnixNano()
		u.stir()
	}
	f.growLocked(f.users)
	f.pushLocked()
	f.mu.Unlock()
	f.m.held.flush()
}

// off is follow_ready with on false: the monitor of c stopped following, and
// what starts from now on is lost.
func (f *follower) off(c *MonitorConn) {
	f.mu.Lock()
	if f.conn == c {
		for _, u := range f.users {
			u.dropped++
		}
	}
	f.mu.Unlock()
	f.gone(c)
}

// gone says that the monitor of c follows no more.
func (f *follower) gone(c *MonitorConn) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.conn != c {
		return
	}
	f.conn = nil
	for _, u := range f.users {
		u.since = 0
		u.stir()
	}
}

// take routes one batch of the monitor. Each event goes to the persons whose
// tree holds its process, and to nobody else.
func (f *follower) take(c *MonitorConn, seq, dropped uint64, events []followEvent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.conn != c {
		return
	}
	gap := seq != f.seq
	if seq < f.seq {
		events = nil // said before
	} else {
		f.seq = seq + 1
	}
	if gap {
		dropped = max(dropped, 1)
	}
	if dropped > 0 {
		// With more than one person the count would tell one of another.
		if len(f.users) > 1 {
			dropped = 1
		}
		for _, u := range f.users {
			u.dropped += dropped
			u.stir()
		}
	}
	now := f.now()
	for uid, u := range f.users {
		added := false
		for _, e := range events {
			n, foreign := f.place(uid, u, e)
			if foreign {
				continue
			}
			// With one person a process that fits nowhere is a loss of
			// theirs. With more it could be another's.
			if n == nil {
				if len(f.users) == 1 {
					u.dropped++
					added = true
				}
				continue
			}
			if now.Sub(u.second) >= time.Second || now.Before(u.second) {
				u.second, u.count = now, 0
			}
			u.count++
			if u.count > maxFollowPerSecond || len(u.queue) >= maxFollowWaiting {
				u.dropped++
				added = true
				continue
			}
			e.Start = n.start
			if e.Kind == followExec {
				if p := u.byVer[procVer{e.PPID, e.PVersion}]; p != nil {
					e.ParentStart = p.start
				}
			}
			e.Version, e.PVersion, e.Unique, e.ParentUnique, e.UID = 0, 0, 0, 0, nil
			b, err := json.Marshal(e)
			if err != nil {
				continue
			}
			if u.size+len(b) > maxFollowWaitingBytes {
				u.dropped++
				added = true
				continue
			}
			u.size += len(b)
			u.queue = append(u.queue, b)
			added = true
		}
		if added {
			u.stir()
		}
	}
}

// place finds the process of an event in the tree of one person, and puts it
// there when the system or an earlier event says that it hangs under it. foreign
// says that it is another user's, which is never told; root's is.
func (f *follower) place(uid uint32, u *followUser, e followEvent) (node *followNode, foreign bool) {
	v := procVer{e.PID, e.Version}
	// The user of the exec is compared first: a process that ended cannot be
	// asked.
	if e.Kind == followExec && e.UID != nil && *e.UID != uid && *e.UID != 0 {
		if u.foreign == nil || len(u.foreign) >= maxFollowNodes {
			u.foreign = map[procVer]bool{}
		}
		u.foreign[v] = true
		return nil, true
	}
	if e.Kind != followExec && u.foreign[v] {
		return nil, true
	}
	if e.Kind == followExec {
		// An exec gives a process a new version; number and start stay.
		if n := u.byRow[rowKey{e.PID, e.Start}]; n != nil {
			n.version = e.Version
			u.see(n, e.Version)
			return n, false
		}
	}
	if n := u.byVer[v]; n != nil && (e.Kind != followExec || n.start == e.Start) {
		if e.Kind == followExit {
			n.ended = true
		}
		return n, false
	}
	sys := f.m.cfg.System
	id, err := sys.Ident(e.PID)
	lives := err == nil && id.IDVersion == e.Version && (e.Kind != followExec || id.Start == e.Start)
	if lives && id.UID != uid && id.UID != 0 {
		return nil, true
	}
	var parent *followNode
	start, unique := e.Start, e.Unique
	if lives {
		start, unique = id.Start, id.Unique
		parent = u.above(sys, e.PID, id)
	}
	if parent == nil && e.Kind == followExec {
		if parent = u.byVer[procVer{e.PPID, e.PVersion}]; parent == nil && e.ParentUnique != 0 {
			parent = u.byUni[e.ParentUnique]
		}
	}
	// A parent that started later is another process with a used number.
	if parent == nil || start == 0 || parent.start > start || !u.room() {
		return nil, false
	}
	n := &followNode{pid: e.PID, start: start, version: e.Version, unique: unique, root: parent.root, ended: e.Kind == followExit}
	u.add(n)
	return n, false
}

// above walks up from a living process to one of the tree.
func (u *followUser) above(sys CutSystem, pid int, id procs.Identity) *followNode {
	if n := u.byUni[id.Unique]; n != nil {
		return n
	}
	at := pid
	for range cutSteps {
		if n := u.byUni[id.ParentUnique]; n != nil {
			return n
		}
		ppid, start, err := sys.Parent(at)
		if err != nil || start != id.Start || ppid <= 1 {
			return nil
		}
		up, err := sys.Ident(ppid)
		if err != nil || up.Start > id.Start {
			return nil
		}
		at, id = ppid, up
	}
	return nil
}

type agentFollowDoneMsg struct {
	head
	Processes int  `json:"processes"`
	Refused   int  `json:"refused"`
	Monitor   bool `json:"monitor"`
}

type agentEventsMsg struct {
	head
	Events  []json.RawMessage `json:"events"`
	Next    uint64            `json:"next"`
	Dropped uint64            `json:"dropped"`
	Monitor bool              `json:"monitor"`
	// Since is when the monitor began to follow this set, in unix
	// nanoseconds; 0 when there is no set or no monitor.
	Since int64 `json:"since"`
}

// poll answers agent_events. It waits until there is something to say.
func (f *follower) poll(ctx context.Context, id string, uid uint32, after uint64, wait int) []byte {
	out := agentEventsMsg{head: head{ID: id, Type: OpAgentEvents}, Events: []json.RawMessage{}, Next: after}
	f.mu.Lock()
	defer func() { f.mu.Unlock() }()
	u := f.users[uid]
	if u == nil {
		out.Monitor = f.onLocked()
		return marshal(out)
	}
	u.last = f.now()
	// What the engine has is freed.
	if after >= u.first {
		n := min(after-u.first+1, uint64(len(u.queue)))
		for _, b := range u.queue[:n] {
			u.size -= len(b)
		}
		u.queue = u.queue[n:]
		u.first += n
	}
	if len(u.queue) == 0 && wait > 0 && u.dropped == u.toldDropped && f.onLocked() == u.toldMonitor {
		if u.waiting >= maxFollowPolls {
			return errReply(id, CodeBusy, "too many polls wait already")
		}
		u.waiting++
		wake := u.wake
		f.mu.Unlock()
		t := time.NewTimer(time.Duration(wait) * time.Second)
		select {
		case <-wake:
		case <-t.C:
		case <-ctx.Done():
		}
		t.Stop()
		f.mu.Lock()
		u.waiting--
		u.last = f.now()
		if f.users[uid] != u {
			out.Monitor = f.onLocked()
			return marshal(out)
		}
	}
	size := 0
	for _, e := range u.queue {
		if len(out.Events) == maxFollowReply || size+len(e) > maxFollowReplyBytes {
			break
		}
		size += len(e) + 1
		out.Events = append(out.Events, e)
	}
	if len(out.Events) > 0 {
		out.Next = u.first + uint64(len(out.Events)) - 1
	} else {
		out.Next = u.first - 1
	}
	out.Dropped, out.Monitor = u.dropped, f.onLocked()
	if out.Monitor {
		out.Since = u.since
	}
	u.toldDropped, u.toldMonitor = out.Dropped, out.Monitor
	return marshal(out)
}

// agentFollow answers agent_follow and agent_events. As net_cut they need a
// signed client and a person, and no administrator: a person may follow their
// own programs. The user is that of the connection.
func (h *Handler) agentFollow(c *Conn, req Request) []byte {
	id := req.ID
	if h.cfg.Floor.Older {
		return errReply(id, CodeOlderThanBefore, "this build is older than one that ran before")
	}
	p, e := h.person(c.peer)
	if e != nil {
		return errOf(id, e)
	}
	m := h.cfg.Monitor
	if m == nil || !m.follow.usable() {
		return errReply(id, CodeUnsupported, "this helper cannot follow")
	}
	if req.Op == OpAgentEvents {
		return m.follow.poll(c.ctx, id, p.UID(), req.After, req.Wait)
	}
	held, refused, on := m.follow.set(p.UID(), int(c.peer.PID), req.Procs)
	return marshal(agentFollowDoneMsg{head: head{ID: id, Type: "agent_follow_done"}, Processes: held, Refused: refused, Monitor: on})
}
