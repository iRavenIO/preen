package store

// The list of sessions: each run once, with its helpers counted inside it. Its
// form holds the actions and calls of all days as compact items, and of each
// session its times, its title and where its project stands. The title is the
// only word it holds.

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"math/bits"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
)

// shapeParts is in how many parts the time of a run is cut for its picture.
const shapeParts = 40

// Shape is a small picture of a run: in each lane, one digit for each part of
// its time, saying how many marks begin there.
type Shape struct {
	Model    string `json:"model"`
	Commands string `json:"commands"`
	Files    string `json:"files"`
	Look     string `json:"look"`
}

// Run is a session that no other one in the log started, summed with its
// helpers.
type Run struct {
	Agent, Session, Parent, Project string
	First, Last                     time.Time
	// Title is the first request of the person in the session itself.
	Title, State                  string
	Kinds                         map[agentlog.Kind]int
	Results                       map[agentlog.Result]int
	Tokens                        Tokens
	Models                        []ModelTokens
	Helpers, Failed, Marked, High int
	Shape                         Shape
}

// RunFilter chooses runs. A zero field chooses all. A run is chosen when it or
// a helper matches. Kind and Result are of one and the same action. The span
// is met when First to Last of the run overlaps it.
type RunFilter struct {
	Span
	Agent, Project, Session string
	Kind                    agentlog.Kind
	Result                  agentlog.Result
	NeedsLook               bool
	// Text is looked for in the title and the project. Case does not matter.
	Text string
}

// Runs is one page, the run with the latest line first.
type Runs struct {
	Runs []Run
	Next string
}

// request is the request that gives a session its title.
type request struct {
	id          uint64
	at          int64
	first, last place
	title       string
}

// before orders requests as the list of steps does. One without a time counts
// only when no other has one.
func (r *request) before(q *request) bool {
	if (r.at == 0) != (q.at == 0) {
		return q.at == 0
	}
	return r.at < q.at || r.at == q.at && r.first.before(q.first)
}

// placed is the newest line that names something.
type placed struct {
	at  place
	has bool
}

func (p *placed) take(at place) {
	if !p.has || p.at.before(at) {
		p.at, p.has = at, true
	}
}

// runSession is one session and what of it is not in an item.
type runSession struct {
	agent, name string
	// ext is that of the words, which have no item here.
	ext          extent
	seen         bool
	request      request
	action, call placed
	projects     []uint64
}

// runForm is the form of the list. The items are those of actions and calls,
// and sess of each is its place in sessions.
type runForm struct {
	index
	sessions []runSession
	numbers  map[SessionKey]int32
	agents   map[string]map[string]string // who started whom, of each agent

	built sync.Once
	rows  []runRow
}

// runRow is one run, but for the words that are read when it is shown.
type runRow struct {
	Run
	first, last int64
	project     placed
	projects    []uint64
	members     []memberState
	// did has a bit for each kind with each result.
	did uint64
}

type memberState struct {
	name string
	last int64
	open bool
}

func newRunForm(gen int64) *runForm {
	return &runForm{index: index{gen: gen, days: map[string]dayMark{}, at: map[uint64]int32{}},
		numbers: map[SessionKey]int32{}, agents: map[string]map[string]string{}}
}

func (x *runForm) size() int {
	n := len(x.items)*130 + len(x.uses)*48 + len(x.sessions)*800 + len(x.days)*64
	for _, m := range x.models {
		n += len(m) + 16
	}
	return n
}

func (x *runForm) clone() *runForm {
	y := &runForm{index: index{gen: x.gen, days: maps.Clone(x.days), items: slices.Clone(x.items), at: maps.Clone(x.at),
		uses: slices.Clone(x.uses), models: slices.Clone(x.models)},
		sessions: slices.Clone(x.sessions), numbers: maps.Clone(x.numbers), agents: map[string]map[string]string{}}
	for i := range y.sessions {
		y.sessions[i].projects = slices.Clone(y.sessions[i].projects)
	}
	for a, p := range x.agents {
		y.agents[a] = maps.Clone(p)
	}
	return y
}

// readLine is a decoded line.
type readLine struct {
	v                               item
	u                               *agentlog.Usage
	ok                              bool
	p                               place
	agent, session, parent, project string
	title                           string
}

func decode(b []byte, p place) (readLine, bool) {
	var l line
	if json.Unmarshal(b, &l) != nil {
		return readLine{}, false
	}
	r := readLine{p: p}
	switch {
	case l.A != nil:
		r.agent, r.session, r.parent, r.project = l.A.Agent, l.A.Session, l.A.ParentSession, l.A.Project
	case l.E != nil:
		r.agent, r.session, r.parent = l.E.Agent, l.E.Session, l.E.ParentSession
	case l.U != nil:
		r.agent, r.session, r.parent, r.project = l.U.Agent, l.U.Session, l.U.ParentSession, l.U.Project
	}
	r.v, r.u, r.ok = itemOf(&l)
	if r.ok && r.v.typ == lineEntry[0] && r.v.link == 0 && r.v.kind == 0 && r.v.flags&flagPerson != 0 {
		r.title = titleLine(l.E.Text)
	}
	return r, r.agent != "" && r.session != ""
}

// add puts a line into the form. The order of the lines does not matter.
func (x *runForm) add(r *readLine) {
	if x.agents[r.agent] == nil {
		x.agents[r.agent] = map[string]string{}
	}
	link(x.agents[r.agent], r.session, r.parent)
	k := SessionKey{r.agent, r.session}
	n, known := x.numbers[k]
	if !known {
		n = int32(len(x.sessions))
		x.numbers[k] = n
		x.sessions = append(x.sessions, runSession{agent: r.agent, name: r.session})
	}
	if !r.ok {
		return
	}
	s := &x.sessions[n]
	s.seen = true
	if r.project != "" {
		if h := hashOf(r.project); !slices.Contains(s.projects, h) {
			s.projects = append(s.projects, h)
		}
		if r.v.typ == lineAction[0] {
			s.action.take(r.p)
		} else {
			s.call.take(r.p)
		}
	}
	if r.v.typ != lineEntry[0] {
		x.put(r.v, r.u, r.p, n)
		return
	}
	// Words never change, so their times are only added up.
	s.ext.add(r.v.start)
	if r.title == "" {
		return
	}
	q := request{r.v.id, r.v.at, r.p, r.p, r.title}
	switch old := &s.request; {
	case old.title != "" && old.id == q.id:
		if old.last.before(q.last) {
			old.last, old.title = q.last, q.title
		}
	case old.title == "" || q.before(old):
		*old = q
	}
}

// gain reads what the days hold and the form does not, a day at a time on each
// processor.
func (d *folder) gain(ctx context.Context, x *runForm, segs []segment) error {
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		fault error
	)
	free := make(chan struct{}, runtime.GOMAXPROCS(0))
	for _, g := range segs {
		mu.Lock()
		mark, ok := x.days[g.name]
		mu.Unlock()
		if ok && g.size == mark.end {
			continue
		}
		if !ok {
			mark.ino = inode(d, g.name)
		}
		free <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-free; wg.Done() }()
			day := dayNumber(g.name)
			batch := make([]readLine, 0, 256)
			flush := func() {
				mu.Lock()
				defer mu.Unlock()
				for i := range batch {
					x.add(&batch[i])
				}
				batch = batch[:0]
			}
			end, _, err := d.scan(ctx, g.name, mark.end, func(l []byte, off int64, kind byte, _ int64, _ []byte) bool {
				if kind == lineProgram[0] {
					return true
				}
				if r, ok := decode(l, place{day, uint32(off), uint32(len(l))}); ok {
					if batch = append(batch, r); len(batch) == cap(batch) {
						flush()
					}
				}
				return true
			})
			flush()
			mu.Lock()
			defer mu.Unlock()
			fault = cmp.Or(fault, err)
			mark.end = end
			x.days[g.name] = mark
		}()
	}
	wg.Wait()
	return fault
}

// runsOf gives the form of the list, kept or made now.
func (s *Store) runsOf(ctx context.Context, d *folder, segs []segment) (*runForm, error) {
	c, err := d.cleared()
	if err != nil {
		return nil, err
	}
	var x *runForm
	if s.o.Cache != nil {
		x = s.o.Cache.getRuns(s.dir, c.Gen)
	}
	if x != nil {
		switch kept, grown := d.gained(x.days, segs); {
		case !kept:
			x = nil
		case grown:
			x = x.clone()
			err = d.gain(ctx, x, segs)
		}
	}
	if x == nil {
		x = newRunForm(c.Gen)
		err = d.gain(ctx, x, segs)
	}
	if err != nil {
		return nil, err
	}
	if s.o.Cache != nil {
		s.o.Cache.putRuns(s.dir, x)
	}
	return x, nil
}

func (c *SessionCache) getRuns(dir string, gen int64) *runForm {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.runsDir != dir || c.runs == nil || c.runs.gen != gen {
		return nil
	}
	return c.runs
}

func (c *SessionCache) putRuns(dir string, x *runForm) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if x.size() > maxKeptBytes {
		x, dir = nil, ""
	}
	c.runs, c.runsDir = x, dir
}

// roots gives the sessions of each run of one agent, the run's own first. A
// session is a run when it has no parent in the log. In a loop no one has
// that, so the smallest name of the loop is the run.
func roots(parents map[string]string) [][]string {
	children := childrenOf(parents)
	names := slices.Sorted(maps.Keys(parents))
	done := map[string]bool{}
	var out [][]string
	add := func(root string) {
		tree, _ := walk(children, root, len(parents))
		for _, s := range tree {
			done[s] = true
		}
		out = append(out, tree)
	}
	for _, s := range names {
		if _, known := parents[parents[s]]; parents[s] == "" || !known {
			add(s)
		}
	}
	// What is left hangs on a loop.
	for _, s := range names {
		if done[s] {
			continue
		}
		passed := map[string]bool{}
		for ; !passed[s]; s = parents[s] {
			passed[s] = true
		}
		least := s
		for t := parents[s]; t != s; t = parents[t] {
			least = min(least, t)
		}
		add(least)
	}
	return out
}

// digit puts a count on the scale of 1 to 9 up to most; 0 is nothing there.
func digit(n, most int) byte {
	if n == 0 {
		return '0'
	}
	return byte('0' + (n*9+most-1)/most)
}

// part is the part of the time from first to last that t falls in.
func part(t, first, last int64) int {
	if last <= first {
		return 0
	}
	hi, lo := bits.Mul64(uint64(t-first), shapeParts)
	q, _ := bits.Div64(hi, lo, uint64(last-first))
	return int(min(q, shapeParts-1))
}

// list makes the rows, newest first.
func (x *runForm) list() []runRow {
	x.built.Do(func() {
		var rows []runRow
		var sums []*summed
		runOf := make([]int32, len(x.sessions))
		for i := range runOf {
			runOf[i] = -1
		}
		for _, agent := range slices.Sorted(maps.Keys(x.agents)) {
			parents := x.agents[agent]
			for _, tree := range roots(parents) {
				root := &x.sessions[x.numbers[SessionKey{agent, tree[0]}]]
				r := runRow{Run: Run{Agent: agent, Session: tree[0], Parent: parents[tree[0]],
					Title: root.request.title, Helpers: len(tree) - 1}, project: root.action}
				if !r.project.has {
					r.project = root.call
				}
				sum, seen := newSummed(), false
				for _, name := range tree {
					n := x.numbers[SessionKey{agent, name}]
					s := &x.sessions[n]
					runOf[n] = int32(len(rows))
					seen = seen || s.seen
					sum.ext.add(s.ext.first, s.ext.last)
					r.projects = append(r.projects, s.projects...)
					r.members = append(r.members, memberState{name: name, last: s.ext.last})
				}
				if !seen {
					for _, name := range tree {
						runOf[x.numbers[SessionKey{agent, name}]] = -1
					}
					continue
				}
				rows, sums = append(rows, r), append(sums, sum)
			}
		}
		// In the order of the files, so that the sums of dollars come out the
		// same however the form was made.
		order := make([]int32, len(x.items))
		for i := range order {
			order[i] = int32(i)
		}
		slices.SortFunc(order, func(a, b int32) int {
			p, q := x.items[a].first, x.items[b].first
			return cmp.Or(cmp.Compare(p.day, q.day), cmp.Compare(p.off, q.off))
		})
		member := make([]int32, len(x.sessions))
		for i := range rows {
			for j, m := range rows[i].members {
				member[x.numbers[SessionKey{rows[i].Agent, m.name}]] = int32(j)
			}
		}
		for _, i := range order {
			v := &x.items[i]
			n := runOf[v.sess]
			if n < 0 {
				continue
			}
			r, m := &rows[n], &rows[n].members[member[v.sess]]
			sums[n].add(&x.index, v)
			m.last = max(m.last, v.start, v.end)
			if v.typ == lineAction[0] {
				m.open = m.open || v.result == resultOpen
				r.did |= 1 << (int(v.kind)*len(stepResults) + int(v.result))
				if v.result == resultFailed {
					r.Failed++
				}
			}
		}
		// The picture: four lanes, on one scale for the run.
		for i := range rows {
			rows[i].first, rows[i].last = sums[i].ext.first, sums[i].ext.last
		}
		lanes := make([][4][shapeParts]int, len(rows))
		for i := range x.items {
			v := &x.items[i]
			n, t := runOf[v.sess], cmp.Or(v.start, v.end)
			if n < 0 || t == 0 {
				continue
			}
			p := part(t, rows[n].first, rows[n].last)
			switch {
			case v.typ == lineUsage[0]:
				lanes[n][0][p]++
				continue
			case stepKinds[v.kind] == string(agentlog.KindCommand):
				lanes[n][1][p]++
			case stepKinds[v.kind] == string(agentlog.KindFileRead), stepKinds[v.kind] == string(agentlog.KindFileChange):
				lanes[n][2][p]++
			}
			if v.flags&flagMarked != 0 {
				lanes[n][3][p]++
			}
		}
		for i := range rows {
			r, f := &rows[i], sums[i].done()
			r.First, r.Last = clock(r.first), clock(r.last)
			r.Kinds, r.Results, r.Tokens, r.Models = f.Kinds, f.Results, f.Tokens, f.Models
			r.Marked, r.High = f.Marked, f.High
			most := 0
			for _, l := range lanes[i] {
				most = max(most, slices.Max(l[:]))
			}
			var text [4]string
			for k, l := range lanes[i] {
				b := make([]byte, shapeParts)
				for p, n := range l {
					b[p] = digit(n, most)
				}
				text[k] = string(b)
			}
			r.Shape = Shape{text[0], text[1], text[2], text[3]}
		}
		slices.SortFunc(rows, func(a, b runRow) int {
			return compareRuns(runToken{a.last, a.Agent, a.Session}, runToken{b.last, b.Agent, b.Session})
		})
		x.rows = rows
	})
	return x.rows
}

// runToken is the place of a run in the list.
type runToken struct {
	Last    int64  `json:"l"`
	Agent   string `json:"g"`
	Session string `json:"s"`
}

func compareRuns(a, b runToken) int {
	return cmp.Or(cmp.Compare(b.Last, a.Last), strings.Compare(a.Agent, b.Agent), strings.Compare(a.Session, b.Session))
}

// match says whether a run passes the filter, but for its text.
func (f *RunFilter) match(r *runRow) bool {
	switch {
	case f.Agent != "" && r.Agent != f.Agent,
		f.NeedsLook && r.Marked == 0,
		!f.From.IsZero() && (r.last == 0 || r.last < nanos(f.From)),
		!f.To.IsZero() && (r.first == 0 || r.first >= nanos(f.To)),
		f.Project != "" && !slices.Contains(r.projects, hashOf(f.Project)),
		f.Session != "" && !slices.ContainsFunc(r.members, func(m memberState) bool { return m.name == f.Session }):
		return false
	}
	if f.Kind == "" && f.Result == "" {
		return true
	}
	for k, kind := range stepKinds {
		for n, result := range stepResults {
			if r.did&(1<<(k*len(stepResults)+n)) != 0 && (f.Kind == "" || kind == string(f.Kind)) &&
				(f.Result == "" || result == string(f.Result)) {
				return true
			}
		}
	}
	return false
}

// Runs gives one page of the sessions, each run once.
func (s *Store) Runs(ctx context.Context, f RunFilter, p Page) (Runs, error) {
	var out Runs
	if p.Size == 0 {
		p.Size = MaxPage
	}
	if p.Size < 1 || p.Size > MaxPage {
		return out, ErrBadPage
	}
	var after *runToken
	if p.Token != "" {
		after = &runToken{}
		if err := untoken(p.Token, after); err != nil || after.Agent == "" || after.Session == "" {
			return out, ErrBadPage
		}
	}
	d, segs, err := s.reading()
	if d == nil {
		return out, err
	}
	o := &opened{d: d, days: map[int32]*day{}}
	defer o.close()
	x, err := s.runsOf(ctx, d, segs)
	if err != nil {
		return out, err
	}
	project := func(r *runRow) string {
		if !r.project.has {
			return ""
		}
		l, ok := o.read(r.project.at)
		switch {
		case ok && l.A != nil:
			return l.A.Project
		case ok && l.U != nil:
			return l.U.Project
		}
		return ""
	}
	low, now := strings.ToLower(f.Text), s.o.Now()
	rows := x.list()
	for i := range rows {
		r := &rows[i]
		if after != nil && compareRuns(runToken{r.last, r.Agent, r.Session}, *after) <= 0 || !f.match(r) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return out, err
		}
		v := r.Run
		if low != "" {
			if v.Project = project(r); !contains(low, v.Title, v.Project) {
				continue
			}
		}
		if len(out.Runs) == p.Size {
			last := out.Runs[len(out.Runs)-1]
			out.Next = token(runToken{nanos(last.Last), last.Agent, last.Session})
			break
		}
		if low == "" {
			v.Project = project(r)
		}
		v.State = StateEnded
		if slices.ContainsFunc(r.members, func(m memberState) bool { return atWork(m.last, m.open, now) }) {
			v.State = StateWorking
		}
		out.Runs = append(out.Runs, v)
	}
	return out, nil
}
