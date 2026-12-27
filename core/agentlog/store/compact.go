package store

// The compact form of one session and its helpers: times, kinds, results,
// places in the day files and hashes. It holds no word of the person or of an
// agent; what is shown is read from the day files at its place. Reading anew
// and bringing a kept one up to date go through the same merge, so both give
// the same answers.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/agentlog"
)

const (
	// MaxHelpers is the most helpers of one session that are read.
	MaxHelpers = 1000
	// The kept forms: how many sessions, and how many bytes in all.
	maxKept      = 2
	maxKeptBytes = 64 << 20
)

// place is where one line stands. It does not change while its day is kept.
type place struct {
	day    int32 // days since 1970
	off, n uint32
}

func (p place) before(q place) bool { return p.day < q.day || p.day == q.day && p.off < q.off }

func dayNumber(name string) int32 { return int32(dayStart(name).Unix() / 86400) }

func numberName(n int32) string { return dayName(time.Unix(int64(n)*86400, 0)) }

// The kinds of a step, by their number in an item.
var stepKinds = []string{"request", "answer", "thought",
	string(agentlog.KindCommand), string(agentlog.KindFileRead), string(agentlog.KindFileChange),
	string(agentlog.KindWeb), string(agentlog.KindToolServer), string(agentlog.KindHelperAgent),
	string(agentlog.KindQuestion), string(agentlog.KindOther)}

// The kinds of the entries that are no step: they belong to an action.
const (
	kindOutput = 100 + iota
	kindChange
	kindCommandText
)

var stepResults = []string{"", string(agentlog.ResultOpen), string(agentlog.ResultDone),
	string(agentlog.ResultFailed), string(agentlog.ResultRefused)}

const (
	resultOpen   = 1
	resultFailed = 3
)

const (
	flagMarked = 1 << iota
	flagHigh
	flagPerson
	flagCompacted // a call after a compaction
	flagCut       // a change of which a text was cut
)

// item is one action, entry or call of a model.
type item struct {
	id, link    uint64 // link is the action of an entry
	first, last place
	at          int64 // for the order, from the first line; 0 is no time
	start, end  int64 // from the last line; 0 is none
	sess, use   int32
	// name is the path of a file action or of a change, and dir the project of
	// a file action: numbers in names, from 1.
	name, dir int32
	// removed and added are the lines of a change.
	removed, added int32
	typ, kind      uint8
	result, flags  uint8
}

type use struct {
	model                                      int32
	input, cacheRead, cacheWrite, output, hour int64
	window                                     int64
}

type dayMark struct {
	end int64 // where the last whole line that was read ended
	ino uint64
}

type index struct {
	agent, session string
	gen            int64
	days           map[string]dayMark
	// parents holds every session of the agent, with the one that started it.
	parents map[string]string
	// tree is the session, first, and its helpers.
	tree       []string
	inTree     map[string]int32
	helpersCut bool
	items      []item
	at         map[uint64]int32
	uses       []use
	models     []string
	// names holds each path once, nameAt its number.
	names     []string
	nameAt    map[string]int32
	nameBytes int
	// The places of the newest lines of the session itself that name a
	// project and a version.
	project, version       place
	hasProject, hasVersion bool

	once sync.Once
	view *view
}

func (x *index) size() int {
	// The items, their IDs in the map and the order made of them.
	n := len(x.items)*200 + len(x.uses)*56 + len(x.parents)*120 + len(x.days)*64 + x.nameBytes + len(x.names)*64
	for _, m := range x.models {
		n += len(m) + 16
	}
	return n
}

// clone is a copy that can grow while others still read the old one.
func (x *index) clone() *index {
	return &index{agent: x.agent, session: x.session, gen: x.gen, days: maps.Clone(x.days), parents: maps.Clone(x.parents),
		tree: x.tree, inTree: x.inTree, helpersCut: x.helpersCut, items: slices.Clone(x.items), at: maps.Clone(x.at),
		uses: slices.Clone(x.uses), models: slices.Clone(x.models),
		names: slices.Clone(x.names), nameAt: maps.Clone(x.nameAt), nameBytes: x.nameBytes,
		project: x.project, version: x.version, hasProject: x.hasProject, hasVersion: x.hasVersion}
}

// member reads a string of a line without decoding all of it. A quote inside a
// text is escaped, so the name with its quotes only stands where a field does.
func member(l []byte, name string) (string, bool) {
	i := bytes.Index(l, []byte(name))
	if i < 0 {
		return "", false
	}
	rest := l[i+len(name)-1:] // from the opening quote
	for j := 1; j < len(rest); j++ {
		switch rest[j] {
		case '\\':
			j++
		case '"':
			if bytes.IndexByte(rest[1:j], '\\') < 0 {
				return string(rest[1:j]), true
			}
			var s string
			return s, json.Unmarshal(rest[:j+1], &s) == nil
		}
	}
	return "", false
}

// link records who started a session. Of two names the smaller one holds, so
// that the order of the lines does not matter.
func link(parents map[string]string, session, parent string) (changed bool) {
	old, known := parents[session]
	if !known || parent != "" && (old == "" || parent < old) {
		parents[session] = parent
		return parent != old
	}
	return false
}

// childrenOf gives the sessions each one started, by name.
func childrenOf(parents map[string]string) map[string][]string {
	children := map[string][]string{}
	for s, p := range parents {
		if p != "" {
			children[p] = append(children[p], s)
		}
	}
	for _, l := range children {
		slices.Sort(l)
	}
	return children
}

// walk gives the session and all whose chain of parents leads to it, at most
// most helpers. A loop ends where it comes back.
func walk(children map[string][]string, session string, most int) (tree []string, cut bool) {
	tree = []string{session}
	seen := map[string]bool{session: true}
	for i := 0; i < len(tree); i++ {
		for _, s := range children[tree[i]] {
			if seen[s] {
				continue
			}
			if len(tree) > most {
				return tree, true
			}
			seen[s] = true
			tree = append(tree, s)
		}
	}
	return tree, false
}

// family gives a session with its helpers.
func family(parents map[string]string, session string) (tree []string, cut bool) {
	return walk(childrenOf(parents), session, MaxHelpers)
}

// nanos is a time as an item keeps it. One that is missing, or so far off that
// it cannot be a time of this log, is none.
func nanos(t time.Time) int64 {
	if t.IsZero() || t.Year() < 1971 || t.Year() > 2200 {
		return 0
	}
	return t.UnixNano()
}

func kindNumber(s string) uint8 {
	if i := slices.Index(stepKinds, s); i >= 3 {
		return uint8(i)
	}
	return uint8(len(stepKinds) - 1)
}

// itemOf is what a line holds, but for its session and places. u is set for a
// call of a model. A line of a kind that is not known gives nothing.
func itemOf(l *line) (v item, u *agentlog.Usage, ok bool) {
	var at time.Time
	switch {
	case l.K == lineAction && l.A != nil:
		a := l.A
		v = item{id: hashOf(lineAction, a.ID), typ: lineAction[0], kind: kindNumber(string(a.Kind)),
			start: nanos(a.Start), end: nanos(a.End), result: uint8(max(slices.Index(stepResults, string(a.Result)), 0))}
		for _, m := range a.Look {
			v.flags |= flagMarked
			if m.High {
				v.flags |= flagHigh
			}
		}
		if at = a.Start; nanos(at) == 0 {
			at = a.End
		}
	case l.K == lineEntry && l.E != nil:
		e := l.E
		v = item{id: hashOf(lineEntry, e.ID), typ: lineEntry[0], start: nanos(e.Time)}
		at = e.Time
		switch {
		case e.Action != "":
			v.link = hashOf(lineAction, e.Action)
			if e.Kind == agentlog.EntryChange {
				v.removed, v.added = changedLines(e.Removed, e.Added)
				if e.Cut {
					v.flags |= flagCut
				}
			}
			switch e.Kind {
			case agentlog.EntryOutput:
				v.kind = kindOutput
			case agentlog.EntryChange:
				v.kind = kindChange
			case agentlog.EntryCommand:
				v.kind = kindCommandText
			default:
				return v, nil, false
			}
		case e.Kind == agentlog.EntryRequest:
			v.kind = 0
			if e.By == agentlog.ByPerson {
				v.flags = flagPerson
			}
		case e.Kind == agentlog.EntryAnswer:
			v.kind = 1
		case e.Kind == agentlog.EntryThought:
			v.kind = 2
		default:
			return v, nil, false
		}
	case l.K == lineUsage && l.U != nil:
		u = l.U
		v = item{id: hashOf(lineUsage, u.ID), typ: lineUsage[0], start: nanos(u.Start), end: nanos(u.End)}
		if u.Compacted {
			v.flags |= flagCompacted
		}
		if at = u.Start; nanos(at) == 0 {
			at = u.End
		}
	default:
		return v, nil, false
	}
	v.at = nanos(at)
	return v, u, true
}

// merge puts one line of the session or of a helper into the form.
func (x *index) merge(b []byte, p place, sess int32) {
	var l line
	if json.Unmarshal(b, &l) != nil {
		return
	}
	v, u, ok := itemOf(&l)
	if !ok {
		return
	}
	if a := l.A; sess == 0 && v.typ == lineAction[0] {
		if a.Project != "" && (!x.hasProject || x.project.before(p)) {
			x.project, x.hasProject = p, true
		}
		if a.Version != "" && (!x.hasVersion || x.version.before(p)) {
			x.version, x.hasVersion = p, true
		}
	}
	switch {
	case l.K == lineAction && (l.A.Kind == agentlog.KindFileRead || l.A.Kind == agentlog.KindFileChange):
		v.name, v.dir = x.intern(l.A.Target), x.intern(l.A.Project)
	case v.typ == lineEntry[0] && v.kind == kindChange:
		v.name = x.intern(l.E.Path)
	}
	x.put(v, u, p, sess)
}

// intern gives the number of a path, 0 for none.
func (x *index) intern(s string) int32 {
	if s == "" {
		return 0
	}
	n, ok := x.nameAt[s]
	if !ok {
		x.names = append(x.names, s)
		n = int32(len(x.names))
		x.nameAt[s] = n
		x.nameBytes += 2 * len(s)
	}
	return n
}

// put adds an item or brings it up to date. The last line of an ID, by its
// place, gives what it is now; the first gives its order. So the order in which
// lines are put does not matter.
func (x *index) put(v item, u *agentlog.Usage, p place, sess int32) {
	v.sess, v.first, v.last = sess, p, p
	i, known := x.at[v.id]
	if known {
		// A call keeps its mark whichever of its lines is read.
		x.items[i].flags |= v.flags & flagCompacted
		v.flags |= x.items[i].flags & flagCompacted
		old := x.items[i]
		if old.first.before(p) {
			v.first, v.at = old.first, old.at
		}
		if p.before(old.last) {
			// An older line changes only where the item stands.
			old.first, old.at = v.first, v.at
			x.items[i] = old
			return
		}
		v.use = old.use
	}
	if u != nil {
		m := slices.Index(x.models, u.Model)
		if m < 0 {
			m = len(x.models)
			x.models = append(x.models, u.Model)
		}
		n := use{int32(m), u.Input, u.CacheRead, u.CacheWrite, u.Output, u.CacheWriteHour, u.Window}
		if known && x.items[i].typ == lineUsage[0] {
			x.uses[v.use] = n
		} else {
			v.use = int32(len(x.uses))
			x.uses = append(x.uses, n)
		}
	}
	if known {
		x.items[i] = v
		return
	}
	x.at[v.id] = int32(len(x.items))
	x.items = append(x.items, v)
}

func inode(d *folder, name string) uint64 {
	var st unix.Stat_t
	if unix.Fstatat(d.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return 0
	}
	return st.Ino
}

// readIndex makes the form of a session from all days.
func (d *folder) readIndex(ctx context.Context, segs []segment, gen int64, agent, session string) (*index, error) {
	x := &index{agent: agent, session: session, gen: gen, days: map[string]dayMark{}, parents: map[string]string{},
		at: map[uint64]int32{}, nameAt: map[string]int32{}, inTree: map[string]int32{}}
	of := want("agent", agent)[0]
	// First who started whom, then the lines of the family. The second pass
	// stops where the first did.
	for _, g := range segs {
		ino := inode(d, g.name)
		end, _, err := d.scan(ctx, g.name, 0, func(l []byte, _ int64, _ byte, _ int64, _ []byte) bool {
			if !bytes.Contains(l, of) {
				return true
			}
			if s, ok := member(l, `"session":"`); ok {
				p, _ := member(l, `"parent_session":"`)
				link(x.parents, s, p)
			}
			return true
		})
		if err != nil {
			return nil, err
		}
		x.days[g.name] = dayMark{end, ino}
	}
	x.tree, x.helpersCut = family(x.parents, session)
	for i, s := range x.tree {
		x.inTree[s] = int32(i)
	}
	for _, g := range segs {
		mark, day := x.days[g.name], dayNumber(g.name)
		_, _, err := d.scan(ctx, g.name, 0, func(l []byte, off int64, _ byte, _ int64, _ []byte) bool {
			if off >= mark.end {
				return false
			}
			if !bytes.Contains(l, of) {
				return true
			}
			if s, ok := member(l, `"session":"`); ok {
				if sess, ok := x.inTree[s]; ok {
					x.merge(l, place{day, uint32(off), uint32(len(l))}, sess)
				}
			}
			return true
		})
		if err != nil {
			return nil, err
		}
	}
	return x, nil
}

// gained says whether every day that was read is still there as the same file
// and no shorter, and whether there is more to read.
func (d *folder) gained(days map[string]dayMark, segs []segment) (kept, grown bool) {
	present := 0
	for _, g := range segs {
		m, ok := days[g.name]
		if ok {
			present++
			if inode(d, g.name) != m.ino || g.size < m.end {
				return false, false
			}
		}
		grown = grown || !ok || g.size > m.end
	}
	return present == len(days), grown
}

// update gives the form with what the days gained. Nil means that it cannot be
// brought up to date and must be read anew: a day went or was replaced, or a
// session got another parent.
func (d *folder) update(ctx context.Context, x *index, segs []segment) (*index, error) {
	kept, grown := d.gained(x.days, segs)
	if !kept {
		return nil, nil
	}
	if !grown {
		return x, nil
	}
	y := x.clone()
	of := want("agent", x.agent)[0]
	stale := false
	for _, g := range segs {
		mark, ok := y.days[g.name]
		if ok && g.size == mark.end {
			continue
		}
		if !ok {
			mark.ino = inode(d, g.name)
		}
		day := dayNumber(g.name)
		end, _, err := d.scan(ctx, g.name, mark.end, func(l []byte, off int64, _ byte, _ int64, _ []byte) bool {
			if !bytes.Contains(l, of) {
				return true
			}
			s, ok := member(l, `"session":"`)
			if !ok {
				return true
			}
			p, _ := member(l, `"parent_session":"`)
			// A new parent can bring lines of before into the family.
			if link(y.parents, s, p) {
				stale = true
				return false
			}
			if sess, ok := y.inTree[s]; ok {
				y.merge(l, place{day, uint32(off), uint32(len(l))}, sess)
			}
			return true
		})
		if err != nil || stale {
			return nil, err
		}
		mark.end = end
		y.days[g.name] = mark
	}
	return y, nil
}

// SessionCache keeps the compact forms of the sessions that were asked last,
// and that of the list of runs. One is shared by the stores of an engine.
type SessionCache struct {
	mu   sync.Mutex
	kept []keptIndex // the last asked first
	// runs is the form of the list, of the folder runsDir.
	runs    *runForm
	runsDir string
	// facts are the parts that the programs of a session are judged by.
	facts map[factKey]*factIndex
	// day are the sums of today for the live page, see activity.go.
	day dayCache
	// seen is the memory of duplicates of the collector, see seen.go.
	seen keptSeen
	// state is the state of the collector, at times ahead of the disk, see state.go.
	state keptState
}

type keptIndex struct {
	dir string
	x   *index
}

func (c *SessionCache) get(dir, agent, session string, gen int64) *index {
	c.mu.Lock()
	defer c.mu.Unlock()
	// A clearing drops all that was kept of the folder.
	c.kept = slices.DeleteFunc(c.kept, func(k keptIndex) bool { return k.dir == dir && k.x.gen != gen })
	for _, k := range c.kept {
		if k.dir == dir && k.x.agent == agent && k.x.session == session {
			return k.x
		}
	}
	return nil
}

func (c *SessionCache) put(dir string, x *index) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.kept = slices.DeleteFunc(c.kept, func(k keptIndex) bool {
		return k.dir == dir && k.x.agent == x.agent && k.x.session == x.session
	})
	c.kept = slices.Insert(c.kept, 0, keptIndex{dir, x})
	total := 0
	for i, k := range c.kept {
		total += k.x.size()
		if i == maxKept || total > maxKeptBytes {
			c.kept = slices.Delete(c.kept, i, len(c.kept))
			break
		}
	}
}

func (c *SessionCache) drop(dir string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.kept = slices.DeleteFunc(c.kept, func(k keptIndex) bool { return k.dir == dir })
	for k := range c.facts {
		if k.dir == dir {
			delete(c.facts, k)
		}
	}
	if c.runsDir == dir {
		c.runs, c.runsDir = nil, ""
	}
	c.day.drop(dir)
	c.seen.drop(dir)
	if c.state.dir == dir {
		c.state = keptState{}
	}
}

// ErrNoSession and ErrNoStep mean that the log does not hold what was asked.
var (
	ErrNoSession = errors.New("agent log: the session is not in the log")
	ErrNoStep    = errors.New("agent log: the step is not in the log")
)
