package helper

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/iRavenIO/preen/core/nethist"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/procs"
)

// The network of an AI agent's session is cut. The helper keeps which processes are
// cut and follows what they start; the network filter blocks their
// connections. Nothing here signals a process or changes anything of the Mac.
// A label names an agent and a session: neither goes to the log.

const (
	maxCutLabels       = 64
	maxCutProcsOfLabel = 4096
	// The labels above and these processes are for each user, so that one
	// person cannot use up what another needs.
	maxCutProcsOfUser = 1 << 14
	// maxCutProcsAll bounds the list the filter gets.
	maxCutProcsAll = 1 << 16
	// MaxCutProcsOfRequest keeps a net_cut under MaxMessage. A longer list goes
	// in several requests, which add up under one label.
	MaxCutProcsOfRequest = 1000
	maxCutLabelText      = 200
	// cutTick is how often the processes are read while something is cut.
	cutTick = 500 * time.Millisecond
	// cutSaveRetry is the least time between two tries after a failed write.
	cutSaveRetry = 30 * time.Second
	// cutSteps is how far up cut_check looks.
	cutSteps = 64
	// groupLate is how long after the last member of a group ended a process
	// of that group still counts as started under it.
	groupLate = time.Second
	// groupKept is how long an emptied group is remembered. It is longer than
	// groupLate and a look, so every process it can still name was seen.
	groupKept = 3 * time.Second
)

// CutProc is one process of a net_cut.
type CutProc struct {
	PID   int   `json:"pid"`
	Start int64 `json:"start"`
}

// CutLabel names what is cut.
type CutLabel struct {
	Agent   string `json:"agent"`
	Session string `json:"session"`
}

func (l CutLabel) ok() bool {
	for _, s := range []string{l.Agent, l.Session} {
		if s == "" || len(s) > maxCutLabelText || !datafile.IsCleanText(s) {
			return false
		}
	}
	return true
}

// CutSystem is what the cutter reads of the Mac.
type CutSystem struct {
	// Table is the processes of every user.
	Table func() ([]procs.Row, error)
	Ident func(pid int) (procs.Identity, error)
	// Parent reads the parent and the start of one process.
	Parent func(pid int) (ppid int, start int64, err error)
	Exe    func(pid int, start int64) (string, error)
	// Group reads the process group and the session of one process.
	Group func(pid int) (pgid, sid int, err error)
	// Boot names this start of the Mac.
	Boot func() (string, error)
	Self int
}

// MacCutSystem is the real one.
func MacCutSystem() CutSystem {
	return CutSystem{Table: procs.TableAll, Ident: procs.Version, Parent: procs.Parent, Exe: procs.ExeOf,
		Group: func(pid int) (int, int, error) {
			g, err := unix.Getpgid(pid)
			if err != nil {
				return 0, 0, err
			}
			s, err := unix.Getsid(pid)
			return g, s, err
		},
		Boot: func() (string, error) { return unix.Sysctl("kern.bootsessionuuid") }, Self: os.Getpid()}
}

// CutterConfig is what a Cutter needs.
type CutterConfig struct {
	System CutSystem
	// Store keeps the cuts over a restart of the helper; nil keeps none.
	Store CutStore
	// Filter gets the list; with none every cut is refused.
	Filter *FilterHub
	// Bundle is Preen's own, whose programs are never cut.
	Bundle string
	Log    func(string)
	Now    func() time.Time
	// After runs a function later; time.AfterFunc when nil.
	After func(time.Duration, func())
}

type cutKey struct {
	uid   uint32
	label CutLabel
}

type cutMember struct {
	pid     int
	start   int64
	version uint32
	// pgid and sid are kept also when it ended: what it left in them is found.
	pgid, sid int
}

// groupKey names a process group, or a session.
type groupKey struct {
	session bool
	id      int
}

type cutSet struct {
	since int64
	// members are by their unique number, which no other process gets.
	members map[uint64]*cutMember
	// ended are those that ended at the last look: a child they made right
	// before that is still found by them.
	ended []uint64
	// groups are those that hold processes of this set and of nothing else: 0
	// while a member lives in one, else when that was first seen to be over.
	groups map[groupKey]int64
	// unseen says that a member joined whose group no look has judged yet.
	unseen bool
}

func newCutSet(since int64) *cutSet {
	return &cutSet{since: since, members: map[uint64]*cutMember{}, groups: map[groupKey]int64{}}
}

// holds says whether a process of the group or session, started at start, hangs
// under the set. A group number is used again: an emptied group counts only for
// what started before it was over.
func (s *cutSet) holds(start int64, pgid, sid int) bool {
	for _, k := range []groupKey{{false, pgid}, {true, sid}} {
		if gone, ok := s.groups[k]; ok && (gone == 0 || start <= gone+int64(groupLate)) {
			return true
		}
	}
	return false
}

type rowKey struct {
	pid   int
	start int64
}

// Cutter keeps the cuts. It is safe for concurrent use.
type Cutter struct {
	// ended are the latest cuts that are over; a time up to unsure may have had
	// one that is not among them. started is when this cutter began.
	ended           []endedCut
	unsure, started int64
	cfg             CutterConfig

	mu      sync.Mutex
	cuts    map[cutKey]*cutSet
	boot    string
	idle    *Idle
	holding bool
	ticking bool
	closed  bool
	dirty   bool
	// saveMu is taken before mu, never while mu is held.
	saveMu     sync.Mutex
	saveFailed bool
	failedAt   time.Time
	// stopping is set when the helper was told to exit.
	stopping bool
	// known are the identities read, so that each new process is read once.
	known map[rowKey]procs.Identity
	// followed gives the root under which the monitor's tree of a user has a
	// process.
	followed func(uid uint32, pid int, start int64, unique uint64) (rowKey, bool)
}

func (c *Cutter) setFollowed(f func(uint32, int, int64, uint64) (rowKey, bool)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.followed = f
}

// NewCutter loads what was cut before this helper started, when the Mac was
// not restarted since.
func NewCutter(cfg CutterConfig) (*Cutter, error) {
	s := cfg.System
	if s.Table == nil || s.Ident == nil || s.Parent == nil || s.Exe == nil || s.Group == nil || s.Boot == nil || s.Self <= 1 {
		return nil, errors.New("helper: the cutter needs its reads of the system")
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.After == nil {
		cfg.After = func(d time.Duration, f func()) { time.AfterFunc(d, f) }
	}
	c := &Cutter{cfg: cfg, cuts: map[cutKey]*cutSet{}, known: map[rowKey]procs.Identity{}}
	c.started = cfg.Now().Unix()
	boot, err := s.Boot()
	if err != nil || boot == "" {
		// Without it an old file cannot be told from a new one.
		c.log("network cut: this start of the Mac has no name; the cuts are not kept")
		c.cfg.Store = nil
	}
	c.boot = boot
	defer c.save()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
	if len(c.cuts) > 0 {
		// What the ended members started joins before anything is told or
		// saved.
		c.look(false)
	}
	if cfg.Filter != nil {
		cfg.Filter.setCutter(c)
	}
	c.publish()
	return c, nil
}

func (c *Cutter) log(line string) {
	if c.cfg.Log != nil {
		c.cfg.Log(line)
		return
	}
	fmt.Fprintln(os.Stderr, "preen-helper:", line)
}

func (c *Cutter) load() {
	if c.cfg.Store == nil {
		return
	}
	b, err := c.cfg.Store.Load()
	if err == nil && b == nil {
		return
	}
	var f savedCuts
	if err == nil {
		f, err = parseCuts(b)
	}
	if err != nil {
		c.log("network cut: the saved cuts were not used: " + err.Error())
		c.dirty = true
		return
	}
	c.dirty = true
	// After a restart of the Mac all those processes are gone.
	if f.Boot != c.boot {
		return
	}
	for _, sc := range f.Cuts {
		set := newCutSet(sc.Since)
		for _, p := range sc.Procs {
			id, err := c.cfg.System.Ident(p.PID)
			if err == nil && id.Start == p.Start && id.Unique == p.Unique {
				set.members[p.Unique] = &cutMember{pid: p.PID, start: p.Start, version: id.IDVersion}
			} else {
				// A child it started after the last save is found by this.
				set.ended = append(set.ended, p.Unique)
			}
		}
		c.cuts[cutKey{sc.UID, CutLabel{sc.Agent, sc.Session}}] = set
	}
}

// save writes what changed. It takes c.mu only to make the bytes, so that
// cut_check never waits for the disk; saveMu keeps the writes in their order.
// The caller does not hold c.mu. After a failed write the next one waits
// cutSaveRetry, and only the first failure of a run is logged.
func (c *Cutter) save() {
	c.saveMu.Lock()
	defer c.saveMu.Unlock()
	c.mu.Lock()
	wait := c.saveFailed && c.cfg.Now().Sub(c.failedAt).Abs() < cutSaveRetry
	if !c.dirty || c.cfg.Store == nil || wait {
		c.mu.Unlock()
		return
	}
	f := savedCuts{Version: cutVersion, Boot: c.boot, Cuts: []savedCut{}}
	for k, set := range c.cuts {
		if len(set.members) == 0 {
			// The next look ends it; the file takes no empty label.
			continue
		}
		sc := savedCut{UID: k.uid, Agent: k.label.Agent, Session: k.label.Session, Since: set.since}
		for u, m := range set.members {
			sc.Procs = append(sc.Procs, savedProc{m.pid, m.start, u})
		}
		f.Cuts = append(f.Cuts, sc)
	}
	// A change made while the file is written sets it again.
	c.dirty = false
	c.mu.Unlock()
	b, err := json.Marshal(f)
	if err == nil {
		err = c.cfg.Store.Save(b)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		c.saveFailed = false
		return
	}
	if !c.saveFailed {
		c.log("network cut: the cuts could not be saved: " + err.Error())
	}
	c.dirty, c.saveFailed, c.failedAt = true, true, c.cfg.Now()
	// Also with nothing cut: the file must not keep a cut that was taken back.
	c.arm()
}

// publish holds or lets go of the helper, tells the filter and arms the next
// look. It writes nothing to disk. c.mu is held.
func (c *Cutter) publish() {
	on := len(c.cuts) > 0
	if c.idle != nil && on != c.holding {
		c.holding = on
		if on {
			c.idle.Enter()
		} else {
			c.idle.Leave()
		}
	}
	if c.cfg.Filter != nil {
		c.cfg.Filter.setCuts(c.list())
	}
	c.arm()
}

func (c *Cutter) setIdle(i *Idle) {
	defer c.save()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.idle = i
	c.publish()
}

func (c *Cutter) arm() {
	if c.ticking || c.closed || len(c.cuts) == 0 && !c.saveFailed {
		return
	}
	c.ticking = true
	c.cfg.After(cutTick, c.tick)
}

// stopIfIdle says whether nothing is cut. When so, no cut is taken any more,
// since the helper is about to leave.
func (c *Cutter) stopIfIdle() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cuts) > 0 {
		return false
	}
	c.stopping = true
	return true
}

// Close stops the looking.
func (c *Cutter) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
}

// filterCut is one process as the filter knows it.
type filterCut struct {
	PID     int    `json:"pid"`
	Version uint32 `json:"version"`
}

// list is every cut process once, in order.
func (c *Cutter) list() []filterCut {
	out := []filterCut{}
	for _, set := range c.cuts {
		for _, m := range set.members {
			out = append(out, filterCut{m.pid, m.version})
		}
	}
	slices.SortFunc(out, func(a, b filterCut) int {
		return cmp.Or(cmp.Compare(a.PID, b.PID), cmp.Compare(a.Version, b.Version))
	})
	out = slices.Compact(out)
	return out[:min(len(out), maxCutProcsAll)]
}

// spared says that a process is Preen's own: the helper, or a program of the
// bundle.
func (c *Cutter) spared(pid int, start int64) bool {
	return spared(c.cfg.System, c.cfg.Bundle, pid, start)
}

func spared(sys CutSystem, bundle string, pid int, start int64) bool {
	if pid <= 1 || pid == sys.Self {
		return true
	}
	if bundle == "" {
		return false
	}
	path, err := sys.Exe(pid, start)
	// A program whose file is gone does not get out by that.
	return err == nil && strings.HasPrefix(strings.ToLower(path), strings.ToLower(bundle)+"/")
}

// daemonPlaces are where macOS keeps what it runs for itself. The tools of
// /bin and /usr/bin are not among them: an agent starts those.
var daemonPlaces = []string{"/System/", "/usr/libexec/", "/usr/sbin/", "/sbin/"}

func daemonPlace(path string) bool {
	return slices.ContainsFunc(daemonPlaces, func(p string) bool { return strings.HasPrefix(path, p) })
}

// chain is pid and what is above it, each no younger than its child.
func (c *Cutter) chain(pid int) []rowKey { return chain(c.cfg.System, pid) }

func chain(sys CutSystem, pid int) []rowKey {
	var out []rowKey
	child := int64(1<<63 - 1)
	for pid > 1 && len(out) < cutSteps {
		ppid, start, err := sys.Parent(pid)
		if err != nil || start > child {
			break
		}
		out = append(out, rowKey{pid, start})
		pid, child = ppid, start
	}
	return out
}

type ownProc struct {
	id  procs.Identity
	pid int
}

// ownProcs are those of a list that a person may name: theirs, the same as
// named, not Preen's, not what runs the client, and not a daemon of the system.
// under says that a process of the set as it was lies above, when there is one.
func ownProcs(sys CutSystem, bundle string, uid uint32, client int, list []CutProc,
	under func(r rowKey, pid int) bool) (out []ownProc, refused int) {
	own := map[rowKey]bool{}
	if client > 1 {
		for _, r := range chain(sys, client) {
			own[r] = true
		}
	}
	type one struct {
		ownProc
		system bool
	}
	var good []one
	other := map[rowKey]bool{}
	for _, p := range list {
		id, err := sys.Ident(p.PID)
		if p.PID <= 1 || p.PID == client || err != nil || id.UID != uid || id.Start != p.Start ||
			own[rowKey{p.PID, p.Start}] || spared(sys, bundle, p.PID, p.Start) {
			refused++
			continue
		}
		path, err := sys.Exe(p.PID, p.Start)
		system := err != nil || daemonPlace(path)
		good = append(good, one{ownProc{id, p.PID}, system})
		if !system {
			other[rowKey{p.PID, id.Start}] = true
		}
	}
	for _, g := range good {
		// A program of the system counts only under one that is not: alone it is
		// a daemon of Apple's.
		if g.system && !slices.ContainsFunc(chain(sys, g.pid), func(r rowKey) bool {
			return other[r] || under != nil && under(r, g.pid)
		}) {
			refused++
			continue
		}
		out = append(out, g.ownProc)
	}
	return out, refused
}

// Cut adds processes of the user uid to a label. uid and client come from the
// connection. Of the list only those are taken that are of this user, are the
// same as named, and are not Preen's or the system's own. It gives how many the
// label holds now and how many of the list were refused.
func (c *Cutter) Cut(uid uint32, client int, label CutLabel, list []CutProc) (held, refused int, code string) {
	if c.cfg.Filter == nil || !c.cfg.Filter.cutsReady() {
		return 0, 0, CodeNoFilter
	}
	defer c.save()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopping {
		return 0, 0, CodeBusy
	}
	k := cutKey{uid, label}
	set := c.cuts[k]
	if set == nil {
		labels := 0
		for o := range c.cuts {
			if o.uid == uid {
				labels++
			}
		}
		if labels >= maxCutLabels {
			return 0, 0, CodeTooLarge
		}
		set = newCutSet(c.cfg.Now().Unix())
	}
	good, refused := ownProcs(c.cfg.System, c.cfg.Bundle, uid, client, list, func(r rowKey, pid int) bool {
		for _, m := range set.members {
			if m.pid == r.pid && m.start == r.start && m.pid != pid {
				return true
			}
		}
		return false
	})
	// The room is checked for all of them first: a refused request cuts
	// nothing.
	fresh := map[uint64]bool{}
	for _, g := range good {
		if _, have := set.members[g.id.Unique]; !have {
			fresh[g.id.Unique] = true
		}
	}
	if len(fresh) > 0 && len(fresh) > c.room(uid, set) {
		return len(set.members), refused, CodeTooLarge
	}
	for _, g := range good {
		m := &cutMember{pid: g.pid, start: g.id.Start, version: g.id.IDVersion}
		if old := set.members[g.id.Unique]; old != nil {
			m.pgid, m.sid = old.pgid, old.sid
		}
		set.members[g.id.Unique] = m
		c.dirty = true
	}
	if len(set.members) == 0 {
		return 0, refused, ""
	}
	c.cuts[k] = set
	// What they started before now joins at once.
	c.look(false)
	c.publish()
	if s := c.cuts[k]; s != nil {
		held = len(s.members)
	}
	return held, refused, ""
}

// Uncut takes back a cut of the user uid.
func (c *Cutter) Uncut(uid uint32, label CutLabel) {
	defer c.save()
	c.mu.Lock()
	defer c.mu.Unlock()
	k := cutKey{uid, label}
	if _, ok := c.cuts[k]; ok {
		c.forget(k)
		c.dirty = true
		c.publish()
	}
}

// endedCut is a cut that was taken back or ran out, remembered so that what it
// blocked can still be named when the filter's record of it arrives.
type endedCut struct {
	agent        string
	since, until int64
}

// cutEndLag is how many seconds the filter may learn of an end after the cutter.
const cutEndLag = 2

// maxEndedCuts is how many ended cuts are remembered.
const maxEndedCuts = 32

// forget removes a cut and remembers its agent and time. c.mu is held.
func (c *Cutter) forget(k cutKey) {
	if set, ok := c.cuts[k]; ok {
		c.ended = append(c.ended, endedCut{k.label.Agent, set.since, c.cfg.Now().Unix()})
		if n := len(c.ended) - maxEndedCuts; n > 0 {
			for _, e := range c.ended[:n] {
				c.unsure = max(c.unsure, e.until)
			}
			c.ended = c.ended[n:]
		}
	}
	delete(c.cuts, k)
}

// cutName is the label's agent as it is kept with a record.
func cutName(agent string) string {
	name := []rune(strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, strings.ToValidUTF8(agent, ""))))
	return string(name[:min(len(name), nethist.MaxBlockedAgent)])
}

// agentAt names the agent whose cut blocked a request of this time. It names
// one only when every cut of that time has the same agent; else, and for a time
// whose cuts are not all remembered, it gives "".
func (c *Cutter) agentAt(at int64) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if at < c.started || at <= c.unsure {
		return ""
	}
	names := map[string]bool{}
	for k, set := range c.cuts {
		if set.since <= at {
			names[cutName(k.label.Agent)] = true
		}
	}
	late := map[string]bool{}
	for _, e := range c.ended {
		switch {
		case e.since <= at && at <= e.until:
			names[cutName(e.agent)] = true
		case e.until < at && at <= e.until+cutEndLag:
			// The filter may still have blocked for this one: it cannot be
			// named, and no other agent can be named instead.
			late[cutName(e.agent)] = true
		}
	}
	for name := range late {
		if !names[name] {
			return ""
		}
	}
	if len(names) == 1 {
		for name := range names {
			return name
		}
	}
	return ""
}

// cutInfo is one cut as the person who made it is told it.
type cutInfo struct {
	Agent     string `json:"agent"`
	Session   string `json:"session"`
	Since     int64  `json:"since"`
	Processes int    `json:"processes"`
}

// Cuts are those of the user uid, the oldest first, and whether the filter
// blocks them now.
func (c *Cutter) Cuts(uid uint32) (filter bool, out []cutInfo) {
	filter = c.cfg.Filter != nil && c.cfg.Filter.cutsReady()
	c.mu.Lock()
	defer c.mu.Unlock()
	out = []cutInfo{}
	for k, set := range c.cuts {
		if k.uid == uid {
			out = append(out, cutInfo{k.label.Agent, k.label.Session, set.since, len(set.members)})
		}
	}
	slices.SortFunc(out, func(a, b cutInfo) int {
		return cmp.Or(cmp.Compare(a.Since, b.Since), cmp.Compare(a.Agent, b.Agent), cmp.Compare(a.Session, b.Session))
	})
	return filter, out
}

func (c *Cutter) tick() {
	defer c.save()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ticking = false
	if c.closed || len(c.cuts) == 0 && !c.saveFailed {
		return
	}
	c.look(false)
	c.publish()
}

// room is how many more processes the set of the user uid may take. The set
// need not be among the cuts yet.
func (c *Cutter) room(uid uint32, set *cutSet) int {
	all, user := 0, 0
	for k, s := range c.cuts {
		all += len(s.members)
		if k.uid == uid {
			user += len(s.members)
		}
	}
	return max(0, min(maxCutProcsOfLabel-len(set.members), maxCutProcsOfUser-user, maxCutProcsAll-all))
}

// orphan says that the parent of a process ended: it has the first process as
// parent, and was made by another one.
func orphan(ppid int, id procs.Identity, first uint64) bool {
	return ppid <= 1 && id.ParentUnique != 0 && id.ParentUnique != first
}

// underRoot says whether the monitor's tree has the process under a root that is
// a member of the set.
func (c *Cutter) underRoot(k cutKey, set *cutSet, pid int, id procs.Identity) bool {
	if c.followed == nil {
		return false
	}
	root, ok := c.followed(k.uid, pid, id.Start, id.Unique)
	if !ok {
		return false
	}
	for _, m := range set.members {
		if m.pid == root.pid && m.start == root.start {
			return true
		}
	}
	return false
}

type groupOf struct{ pgid, sid int }

// look reads the processes once: ended ones leave, children of cut ones join,
// and a label with nobody left ends. keep says that the ones that ended at the
// look before stay remembered, for a look between two ticks. c.mu is held.
func (c *Cutter) look(keep bool) {
	rows, err := c.cfg.System.Table()
	if err != nil {
		return
	}
	byPID := make(map[int]procs.Row, len(rows))
	known := make(map[rowKey]procs.Identity, len(rows))
	places := make(map[rowKey]groupOf, len(rows))
	var first uint64
	for _, r := range rows {
		if r.Zombie {
			continue
		}
		byPID[r.PID] = r
		k := rowKey{r.PID, r.Start}
		id, ok := c.known[k]
		if !ok {
			if id, err = c.cfg.System.Ident(r.PID); err != nil || id.Start != r.Start {
				continue
			}
		}
		known[k] = id
		if r.PID == 1 {
			first = id.Unique
		}
		if g, s, err := c.cfg.System.Group(r.PID); err == nil {
			places[k] = groupOf{g, s}
		}
	}
	c.known = known
	now := c.cfg.Now().UnixNano()
	for label, set := range c.cuts {
		parents := map[uint64]bool{}
		for _, u := range set.ended {
			parents[u] = true
		}
		var ended []uint64
		gone := map[uint64]bool{}
		for u, m := range set.members {
			parents[u] = true
			if r, ok := byPID[m.pid]; !ok || r.Start != m.start {
				ended, gone[u] = append(ended, u), true
				continue
			}
			if p, ok := places[rowKey{m.pid, m.start}]; ok {
				m.pgid, m.sid = p.pgid, p.sid
			}
			// An exec gives a new version.
			id, err := c.cfg.System.Ident(m.pid)
			switch {
			case err != nil:
			case id.Unique != u:
				ended, gone[u] = append(ended, u), true
			case id.IDVersion != m.version:
				m.version = id.IDVersion
			}
		}
		join := func(k rowKey, id procs.Identity) bool {
			if _, have := set.members[id.Unique]; have || c.spared(k.pid, k.start) || c.room(label.uid, set) == 0 {
				return false
			}
			p := places[k]
			set.members[id.Unique] = &cutMember{k.pid, k.start, id.IDVersion, p.pgid, p.sid}
			parents[id.Unique], c.dirty = true, true
			return true
		}
		for grew := true; grew; {
			grew = false
			for k, id := range known {
				if parents[id.ParentUnique] && join(k, id) {
					grew = true
				}
			}
			if grew {
				continue
			}
			// What is left has no parent that is known to be cut.
			loose := c.loose(label.uid, set, byPID, known, first)
			c.judge(set, gone, known, places, loose, now)
			for k, id := range known {
				if _, have := set.members[id.Unique]; have || !orphan(byPID[k.pid].PPID, id, first) {
					continue
				}
				p := places[k]
				if (loose[id.Unique] && set.holds(k.start, p.pgid, p.sid) || c.underRoot(label, set, k.pid, id)) && join(k, id) {
					grew = true
				}
			}
		}
		for _, u := range ended {
			delete(set.members, u)
			c.dirty = true
		}
		if keep {
			ended = append(set.ended, ended...)
		}
		set.ended, set.unseen = ended, false
		if len(set.members) == 0 {
			c.forget(label)
			c.dirty = true
		}
	}
}

// loose are the processes that could be what a set left behind: orphans of its
// user that started after the cut, and what those started.
func (c *Cutter) loose(uid uint32, set *cutSet, byPID map[int]procs.Row, known map[rowKey]procs.Identity,
	first uint64) map[uint64]bool {
	out := map[uint64]bool{}
	for k, id := range known {
		if _, have := set.members[id.Unique]; !have && id.UID == uid && k.start >= set.since*int64(time.Second) &&
			orphan(byPID[k.pid].PPID, id, first) && !c.spared(k.pid, k.start) {
			out[id.Unique] = true
		}
	}
	for grew := len(out) > 0; grew; {
		grew = false
		for _, id := range known {
			if !out[id.Unique] && out[id.ParentUnique] {
				out[id.Unique], grew = true, true
			}
		}
	}
	return out
}

// judge says which groups and sessions belong to the set: those of its members,
// also of ended ones, that hold no process from outside it.
func (c *Cutter) judge(set *cutSet, gone map[uint64]bool, known map[rowKey]procs.Identity,
	places map[rowKey]groupOf, loose map[uint64]bool, now int64) {
	lives, shared := map[groupKey]bool{}, map[groupKey]bool{}
	for u, m := range set.members {
		for _, k := range []groupKey{{false, m.pgid}, {true, m.sid}} {
			if k.id <= 1 {
				continue
			}
			if _, ok := set.groups[k]; !ok {
				set.groups[k] = 0
			}
			lives[k] = lives[k] || !gone[u]
		}
	}
	for r, p := range places {
		id := known[r]
		if _, have := set.members[id.Unique]; !have && !loose[id.Unique] {
			shared[groupKey{false, p.pgid}], shared[groupKey{true, p.sid}] = true, true
		}
	}
	for k, over := range set.groups {
		switch {
		case shared[k]:
			delete(set.groups, k)
		case lives[k]:
			set.groups[k] = 0
		case over == 0:
			set.groups[k] = now
		case now-over > int64(groupKept):
			delete(set.groups, k)
		}
	}
}

// Check answers cut_check with a fresh look at the process and what is above
// it. A process that is unknown or gone is not cut. The version asked about is
// not compared: an exec gives a new one while the open connection stays, so the
// process there now decides. A number used again gives at worst a block for a
// connection whose process ended. It writes nothing to disk:
// the next tick does, so that no answer waits for it.
func (c *Cutter) Check(pid int, _ uint32) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cuts) == 0 || pid <= 1 {
		return false
	}
	first, err := c.cfg.System.Ident(pid)
	if err != nil || c.spared(pid, first.Start) {
		return false
	}
	at, id := pid, first
	for range cutSteps {
		ppid, start, perr := c.cfg.System.Parent(at)
		found := c.over(id)
		if found == nil && perr == nil && start == id.Start && ppid <= 1 {
			found = c.adopter(at, id)
		}
		if found != nil {
			// The member keeps the version the process has now.
			version := first.IDVersion
			m, have := found.members[first.Unique]
			switch {
			case have && m.version != version:
				m.version = version
				c.publish()
			case !have && len(found.members) < maxCutProcsOfLabel && c.roomFor(found) > 0:
				m = &cutMember{pid: pid, start: first.Start, version: version}
				m.pgid, m.sid, _ = c.cfg.System.Group(pid)
				found.members[first.Unique] = m
				found.unseen, c.dirty = true, true
				c.publish()
			}
			return true
		}
		if perr != nil || start != id.Start || ppid <= 1 {
			return false
		}
		up, err := c.cfg.System.Ident(ppid)
		// A parent younger than its child is a number used again. Preen's own
		// processes end the walk, as they end the following of a look.
		if err != nil || up.Start > id.Start || c.spared(ppid, up.Start) {
			return false
		}
		at, id = ppid, up
	}
	return false
}

// over is the set that holds the process or its parent.
func (c *Cutter) over(id procs.Identity) *cutSet {
	for _, set := range c.cuts {
		_, self := set.members[id.Unique]
		_, parent := set.members[id.ParentUnique]
		if self || parent || slices.Contains(set.ended, id.ParentUnique) {
			return set
		}
	}
	return nil
}

func (c *Cutter) roomFor(set *cutSet) int {
	for k, s := range c.cuts {
		if s == set {
			return c.room(k.uid, set)
		}
	}
	return 0
}

// adopter is the set that takes a process whose parent may have ended: by its
// group or session, or by the monitor's tree.
func (c *Cutter) adopter(pid int, id procs.Identity) *cutSet {
	var one uint64
	if first, err := c.cfg.System.Ident(1); err == nil {
		one = first.Unique
	}
	if !orphan(1, id, one) {
		return nil
	}
	pgid, sid, gerr := c.cfg.System.Group(pid)
	unseen := false
	for k, set := range c.cuts {
		if c.underRoot(k, set, pid, id) {
			return set
		}
		if k.uid != id.UID || id.Start < set.since*int64(time.Second) {
			continue
		}
		if gerr == nil && set.holds(id.Start, pgid, sid) {
			return set
		}
		unseen = unseen || set.unseen
	}
	if !unseen {
		return nil
	}
	// A member that joined since the last look may have made the group.
	c.look(true)
	c.publish()
	return c.over(id)
}

// The answers of the client's ops.
type netCutDoneMsg struct {
	head
	Processes int `json:"processes"`
	Refused   int `json:"refused"`
}

type netCutsMsg struct {
	head
	Filter bool      `json:"filter"`
	Cuts   []cutInfo `json:"cuts"`
}

var cutRefusals = map[string]string{
	CodeNoFilter: "no network filter that can cut is running",
	CodeTooLarge: "too much is cut already",
	CodeBusy:     "the helper is stopping",
}

// netCut answers net_cut, net_uncut and net_cuts. They need a signed client and
// a person, and no administrator: a person may cut their own programs. The user
// is that of the connection.
func (h *Handler) netCut(c *Conn, req Request) []byte {
	id := req.ID
	if h.cfg.Floor.Older {
		return errReply(id, CodeOlderThanBefore, "this build is older than one that ran before")
	}
	p, e := h.person(c.peer)
	if e != nil {
		return errOf(id, e)
	}
	cuts := h.cfg.Cuts
	if cuts == nil {
		return errReply(id, CodeUnsupported, "this helper cannot cut")
	}
	switch req.Op {
	case OpNetCut:
		held, refused, code := cuts.Cut(p.UID(), int(c.peer.PID), req.Label, req.Procs)
		if code != "" {
			return errReply(id, code, cutRefusals[code])
		}
		return marshal(netCutDoneMsg{head: head{ID: id, Type: "net_cut_done"}, Processes: held, Refused: refused})
	case OpNetUncut:
		cuts.Uncut(p.UID(), req.Label)
		return marshal(head{ID: id, Type: "ok"})
	}
	filter, list := cuts.Cuts(p.UID())
	return marshal(netCutsMsg{head: head{ID: id, Type: OpNetCuts}, Filter: filter, Cuts: list})
}
