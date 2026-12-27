package store

// One session with its helpers, for a page with a timeline: the head and the
// requests, the lanes, the steps by page and one step in full.

import (
	"cmp"
	"context"
	"errors"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/agentlog/look"
	"github.com/iRavenIO/preen/core/agentlog/price"
)

const (
	// MaxMarks is the most marks of all lanes together.
	MaxMarks = 5000
	// working is how long after its last line a session still counts as at work.
	working = 2 * time.Minute
	// openWorks is how long an open action does so after the last line. An agent
	// that was ended in the middle never writes the result.
	openWorks = time.Hour
	// The longest title and line, in characters.
	maxTitle = 120
	maxRow   = 300
	// The most changes and bytes of text of one step.
	maxChanges   = 100
	maxStepBytes = 1 << 20
)

// The states of a session.
const (
	StateWorking = "working"
	StateEnded   = "ended"
)

// SessionKey names a session.
type SessionKey struct{ Agent, Session string }

// Span limits what is counted or shown. From is included, To is not; a zero
// one does not limit.
type Span struct{ From, To time.Time }

func (s Span) holds(key int64) bool {
	return (s.From.IsZero() || key >= nanos(s.From)) && (s.To.IsZero() || key < nanos(s.To))
}

func (s Span) zero() bool { return s.From.IsZero() && s.To.IsZero() }

// view is the order of the steps and the request of each.
type view struct {
	// key is the time each item is ordered by. One without a time takes that of
	// its neighbour in stored order. It is never shown.
	key []int64
	// req is the request of each step and call, -1 for the group before the
	// first.
	req []int32
	// steps are oldest first, and requests those of the person in the session.
	steps, requests, calls []int32
	// of holds the entries of each action, in stored order.
	of map[uint64][]int32
}

func (x *index) isStep(v *item) bool {
	return v.typ == lineAction[0] || v.typ == lineEntry[0] && v.link == 0
}

func (x *index) isRequest(v *item) bool {
	return v.typ == lineEntry[0] && v.link == 0 && v.kind == 0 && v.flags&flagPerson != 0 && v.sess == 0
}

// rank is 0 for a request with a time of its own.
func (x *index) rank(i int32) uint8 {
	if v := &x.items[i]; x.isRequest(v) && v.at != 0 {
		return 0
	}
	return 1
}

func (x *index) order() *view {
	x.once.Do(func() {
		w := &view{key: make([]int64, len(x.items)), req: make([]int32, len(x.items)), of: map[uint64][]int32{}}
		stored := func(a, b int32) int {
			p, q := x.items[a].first, x.items[b].first
			return cmp.Or(cmp.Compare(p.day, q.day), cmp.Compare(p.off, q.off))
		}
		all := make([]int32, 0, len(x.items))
		for i := range x.items {
			w.req[i] = -1
			if v := &x.items[i]; v.link != 0 {
				w.of[v.link] = append(w.of[v.link], int32(i))
			} else {
				all = append(all, int32(i))
			}
		}
		for _, list := range w.of {
			slices.SortFunc(list, stored)
		}
		slices.SortFunc(all, stored)
		// The neighbour before gives the time, at the start the one after.
		last := make([]int64, len(x.tree))
		waiting := make([][]int32, len(x.tree))
		for i := range last {
			last[i] = math.MinInt64
		}
		for _, i := range all {
			v := &x.items[i]
			switch {
			case v.at != 0:
				w.key[i], last[v.sess] = v.at, v.at
				for _, j := range waiting[v.sess] {
					w.key[j] = v.at
				}
				waiting[v.sess] = nil
			case last[v.sess] != math.MinInt64:
				w.key[i] = last[v.sess]
			default:
				w.key[i] = math.MinInt64
				waiting[v.sess] = append(waiting[v.sess], i)
			}
		}
		// At one time a request stands before the work that was done for it.
		slices.SortStableFunc(all, func(a, b int32) int {
			return cmp.Or(cmp.Compare(w.key[a], w.key[b]), cmp.Compare(x.rank(a), x.rank(b)))
		})
		current := int32(-1)
		for from := 0; from < len(all); {
			to := from
			timed := int32(-1) // the last request with a time of its own at this time
			for ; to < len(all) && w.key[all[to]] == w.key[all[from]]; to++ {
				if v := &x.items[all[to]]; x.isRequest(v) && v.at != 0 {
					timed = all[to]
				}
			}
			for _, i := range all[from:to] {
				v := &x.items[i]
				switch {
				case x.isRequest(v):
					current, w.req[i] = i, i
					w.requests = append(w.requests, i)
				case v.at != 0 && timed >= 0:
					w.req[i] = timed
				default:
					w.req[i] = current
				}
				if x.isStep(v) {
					w.steps = append(w.steps, i)
				} else if v.typ == lineUsage[0] {
					w.calls = append(w.calls, i)
				}
			}
			from = to
		}
		x.view = w
	})
	return x.view
}

// opened is a session ready to be asked: its form and the days that are open.
type opened struct {
	d     *folder
	x     *index
	w     *view
	days  map[int32]*day
	since time.Time // from when tokens are recorded
}

func (o *opened) close() {
	for _, y := range o.days {
		if y != nil {
			y.f.Close()
		}
	}
	o.d.Close()
}

// read gives the line at a place. A day that went meanwhile gives none.
func (o *opened) read(p place) (line, bool) {
	y, ok := o.days[p.day]
	if !ok {
		var err error
		if y, err = o.d.day(numberName(p.day)); err != nil {
			y = nil
		}
		o.days[p.day] = y
	}
	if y == nil {
		return line{}, false
	}
	return y.line(spot{off: int64(p.off), n: int(p.n)})
}

func (o *opened) action(i int32) (*Action, bool) {
	l, ok := o.read(o.x.items[i].last)
	return l.A, ok && l.A != nil && hashOf(lineAction, l.A.ID) == o.x.items[i].id
}

func (o *opened) entry(i int32) (*agentlog.Entry, bool) {
	l, ok := o.read(o.x.items[i].last)
	return l.E, ok && l.E != nil && hashOf(lineEntry, l.E.ID) == o.x.items[i].id
}

// name is the ID of an item, read from its line.
func (o *opened) name(i int32) string {
	l, ok := o.read(o.x.items[i].last)
	if !ok {
		return ""
	}
	return l.ID
}

func (s *Store) open(ctx context.Context, k SessionKey) (*opened, error) {
	if k.Agent == "" || k.Session == "" {
		return nil, ErrNoSession
	}
	d, segs, err := s.reading()
	if d == nil {
		return nil, cmp.Or(err, ErrNoSession)
	}
	c, err := d.cleared()
	var x *index
	if err == nil && s.o.Cache != nil {
		if have := s.o.Cache.get(s.dir, k.Agent, k.Session, c.Gen); have != nil {
			x, err = d.update(ctx, have, segs)
		}
	}
	if err == nil && x == nil {
		x, err = d.readIndex(ctx, segs, c.Gen, k.Agent, k.Session)
	}
	if err == nil && len(x.items) == 0 {
		err = ErrNoSession
	}
	if err != nil {
		d.Close()
		return nil, err
	}
	if s.o.Cache != nil {
		s.o.Cache.put(s.dir, x)
	}
	return &opened{d: d, x: x, w: x.order(), days: map[int32]*day{}, since: d.loadState().UsageSince}, nil
}

// AgentsWith gives the agents whose log has a session of this name.
func (s *Store) AgentsWith(ctx context.Context, session string) ([]string, error) {
	d, segs, err := s.reading()
	if d == nil {
		return nil, err
	}
	defer d.Close()
	found := map[string]bool{}
	for _, g := range segs {
		_, _, err := d.scan(ctx, g.name, 0, func(l []byte, _ int64, _ byte, _ int64, _ []byte) bool {
			if v, ok := member(l, `"session":"`); ok && v == session {
				if a, ok := member(l, `"agent":"`); ok {
					found[a] = true
				}
			}
			return true
		})
		if err != nil {
			return nil, err
		}
	}
	var out []string
	for a := range found {
		out = append(out, a)
	}
	slices.Sort(out)
	return out, nil
}

// Figures are the sums of a session, or of a span of it.
type Figures struct {
	Actions int                     `json:"actions"`
	Kinds   map[agentlog.Kind]int   `json:"kinds"`
	Results map[agentlog.Result]int `json:"results"`
	Marked  int                     `json:"marked"`
	High    int                     `json:"high"`
	Tokens  Tokens                  `json:"tokens"`
	Models  []ModelTokens           `json:"models,omitempty"`
	Helpers int                     `json:"helpers"`
	// Duration is from the first to the last time that is known.
	Duration int64 `json:"duration_ms"`
}

// Request is a request of the person and what was done until the next one. The
// group with no ID holds what came before the first, or all when no words are
// kept.
type Request struct {
	ID      string    `json:"id"`
	Start   time.Time `json:"start,omitzero"`
	End     time.Time `json:"end,omitzero"`
	Text    string    `json:"text"`
	Actions int       `json:"actions"`
	Failed  int       `json:"failed"`
	Marked  int       `json:"marked"`
	Tokens  Tokens    `json:"tokens"`
}

// Overview is the head of the page of a session.
type Overview struct {
	Agent   string    `json:"agent"`
	Session string    `json:"session"`
	Parent  string    `json:"parent_session,omitempty"`
	Title   string    `json:"title"`
	Version string    `json:"version,omitempty"`
	Project string    `json:"project,omitempty"`
	First   time.Time `json:"first,omitzero"`
	Last    time.Time `json:"last,omitzero"`
	State   string    `json:"state"`
	// Figures count the helpers too, Own only the session itself.
	Figures     Figures   `json:"figures"`
	Own         Figures   `json:"own"`
	TokensSince time.Time `json:"tokens_since,omitzero"`
	// HelpersCut says that there are more helpers than are read.
	HelpersCut bool      `json:"helpers_cut,omitempty"`
	Requests   []Request `json:"-"`
	// HelperList are the helpers inside the span, newest start first.
	HelperList []Helper `json:"-"`
}

func clock(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n).UTC()
}

// extent is the first and last time of items.
type extent struct{ first, last int64 }

func (e *extent) add(t ...int64) {
	for _, v := range t {
		if v == 0 {
			continue
		}
		if e.first == 0 || v < e.first {
			e.first = v
		}
		e.last = max(e.last, v)
	}
}

// states gives the times of each session of the family, and whether it works.
func (o *opened) states(now time.Time) ([]extent, []bool) {
	x := o.x
	ext := make([]extent, len(x.tree))
	busy := make([]bool, len(x.tree))
	for i := range x.items {
		v := &x.items[i]
		ext[v.sess].add(v.start, v.end)
		if v.typ == lineAction[0] && v.result == resultOpen {
			busy[v.sess] = true
		}
	}
	for i, e := range ext {
		busy[i] = atWork(e.last, busy[i], now)
	}
	return ext, busy
}

// atWork says whether a session works, by its newest time and whether an
// action of it has no result.
func atWork(last int64, open bool, now time.Time) bool {
	quiet := now.Sub(clock(last)).Abs()
	return last != 0 && (quiet <= working || open && quiet <= openWorks)
}

type summed struct {
	f       Figures
	t       tally
	ext     extent
	helpers map[int32]bool
}

func (s *summed) add(x *index, v *item) {
	s.ext.add(v.start, v.end)
	if v.sess > 0 {
		s.helpers[v.sess] = true
	}
	switch v.typ {
	case lineAction[0]:
		s.f.Actions++
		s.f.Kinds[agentlog.Kind(stepKinds[v.kind])]++
		s.f.Results[agentlog.Result(stepResults[v.result])]++
		if v.flags&flagMarked != 0 {
			s.f.Marked++
		}
		if v.flags&flagHigh != 0 {
			s.f.High++
		}
	case lineUsage[0]:
		u := x.usage(v)
		s.t.add(&u)
	}
}

func (s *summed) done() Figures {
	s.f.Models = s.t.list()
	s.f.Tokens = s.t.all
	s.f.Helpers = len(s.helpers)
	if s.ext.last > s.ext.first {
		s.f.Duration = (s.ext.last - s.ext.first) / int64(time.Millisecond)
	}
	return s.f
}

func newSummed() *summed {
	return &summed{helpers: map[int32]bool{},
		f: Figures{Kinds: map[agentlog.Kind]int{}, Results: map[agentlog.Result]int{}}}
}

func (x *index) usage(v *item) agentlog.Usage {
	u := x.uses[v.use]
	return agentlog.Usage{Model: x.models[u.model], Input: u.input, CacheRead: u.cacheRead,
		CacheWrite: u.cacheWrite, Output: u.output, CacheWriteHour: u.hour}
}

// oneLine gives the first line of a text with something in it, cut at a
// character, and whether that left something out.
func oneLine(s string, most int) (string, bool) {
	s = strings.TrimSpace(s)
	first, rest, _ := strings.Cut(s, "\n")
	first = strings.TrimSpace(strings.ReplaceAll(first, "\t", " "))
	cut := strings.TrimSpace(rest) != ""
	if utf8.RuneCountInString(first) > most {
		n := 0
		for i := range first {
			if n == most-1 {
				return first[:i] + "…", true
			}
			n++
		}
	}
	return first, cut
}

// pasteMark is what Claude Code writes around a text the person pasted. As a title it says nothing.
var pasteMark = regexp.MustCompile(`</?pasted_content(?: [^<>\n]{0,200})?>`)

// titleLine is a request as a title. The page of a session and the list of
// sessions take the first request with one.
func titleLine(text string) string {
	s, _ := oneLine(pasteMark.ReplaceAllString(text, "\n"), maxTitle)
	return s
}

// project is the one of the newest line of the session that names one.
func (o *opened) project() string {
	if o.x.hasProject {
		if l, ok := o.read(o.x.project); ok && l.A != nil {
			return l.A.Project
		}
	}
	return ""
}

// Overview gives the head of a session and its requests. The figures count the
// span only; the requests are always all of them.
func (s *Store) Overview(ctx context.Context, k SessionKey, span Span) (Overview, error) {
	o, err := s.open(ctx, k)
	if err != nil {
		return Overview{}, err
	}
	defer o.close()
	x, w := o.x, o.w
	out := Overview{Agent: k.Agent, Session: k.Session, Parent: x.parents[k.Session], State: StateEnded,
		TokensSince: o.since, HelpersCut: x.helpersCut, Requests: []Request{}}
	out.Project = o.project()
	if x.hasVersion {
		if l, ok := o.read(x.version); ok && l.A != nil {
			out.Version = l.A.Version
		}
	}
	ext, busy := o.states(s.o.Now())
	var whole extent
	for i, e := range ext {
		whole.add(e.first, e.last)
		if busy[i] {
			out.State = StateWorking
		}
	}
	out.First, out.Last = clock(whole.first), clock(whole.last)
	all, own := newSummed(), newSummed()
	type group struct {
		r Request
		t tally
		n int
	}
	groups := map[int32]*group{}
	of := func(i int32) *group {
		if groups[i] == nil {
			groups[i] = &group{}
		}
		return groups[i]
	}
	helpers := map[int32]*summed{}
	// In the order of the list, so that the sums of dollars come out the same
	// however the form was made.
	for _, i := range slices.Concat(w.steps, w.calls) {
		v := &x.items[i]
		if span.zero() || span.holds(w.key[i]) {
			all.add(x, v)
			if v.sess == 0 {
				own.add(x, v)
			} else {
				if helpers[v.sess] == nil {
					helpers[v.sess] = newSummed()
				}
				helpers[v.sess].add(x, v)
			}
		}
		g := of(w.req[i])
		g.n++
		switch v.typ {
		case lineAction[0]:
			g.r.Actions++
			if v.result == resultFailed {
				g.r.Failed++
			}
			if v.flags&flagMarked != 0 {
				g.r.Marked++
			}
		case lineUsage[0]:
			u := x.usage(v)
			g.t.add(&u)
		}
	}
	out.Figures, out.Own = all.done(), own.done()
	out.HelperList = o.helperList(helpers, ext, busy)
	ids := slices.Clone(w.requests)
	if groups[-1] != nil {
		ids = slices.Insert(ids, 0, -1)
	}
	for n, i := range ids {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		g := of(i)
		g.t.list()
		g.r.Tokens = g.t.all
		if i >= 0 {
			v := &x.items[i]
			g.r.Start = clock(v.start)
			if e, ok := o.entry(i); ok {
				g.r.ID = e.ID
				g.r.Text = titleLine(e.Text)
				if out.Title == "" {
					out.Title = g.r.Text
				}
			}
		} else {
			g.r.Start = out.First
		}
		if n+1 < len(ids) {
			g.r.End = clock(x.items[ids[n+1]].start)
		} else {
			g.r.End = out.Last
		}
		// An end that is not known stays absent; one before the start is the start.
		if !g.r.End.IsZero() && g.r.End.Before(g.r.Start) {
			g.r.End = g.r.Start
		}
		out.Requests = append(out.Requests, g.r)
	}
	return out, nil
}

// Mark is one thing of a lane, or N of them joined. It holds no text.
type Mark struct {
	Start time.Time `json:"start,omitzero"`
	// End is absent while it is open.
	End    time.Time `json:"end,omitzero"`
	Kind   string    `json:"kind"`
	Result string    `json:"result,omitempty"`
	ID     string    `json:"id"`
	High   bool      `json:"high,omitempty"`
	N      int       `json:"n,omitempty"`
}

// Lane is one line of the timeline.
type Lane struct {
	Lane  string `json:"lane"`
	Marks []Mark `json:"marks"`
}

// Lanes are the eight lanes, always in this order.
type Lanes struct {
	Lanes      []Lane
	HelpersCut bool
}

var laneNames = []string{"requests", "model", "commands", "files", "web", "servers", "helpers", "look"}

const (
	laneRequests = iota
	laneModel
	laneCommands
	laneFiles
	laneWeb
	laneServers
	laneHelpers
	laneLook
)

// raw is a mark before the joining: its ID is read only when it is shown.
type rawMark struct {
	start, end, key int64
	item            int32 // -1 for a helper, which is named by its session
	sess            int32
	kind, result    string
	high, open      bool
}

// Lanes gives the marks of a span.
func (s *Store) Lanes(ctx context.Context, k SessionKey, span Span) (Lanes, error) {
	o, err := s.open(ctx, k)
	if err != nil {
		return Lanes{}, err
	}
	defer o.close()
	x, w := o.x, o.w
	ext, busy := o.states(s.o.Now())
	lanes := make([][]rawMark, len(laneNames))
	// shown says whether a mark reaches into the span.
	shown := func(m *rawMark) bool {
		switch {
		case span.zero():
			return true
		case m.start == 0:
			return span.holds(m.key)
		case !span.To.IsZero() && m.start >= nanos(span.To):
			return false
		}
		return span.From.IsZero() || m.open || m.end >= nanos(span.From)
	}
	add := func(lane int, m rawMark) {
		if !m.open {
			m.end = max(m.end, m.start)
		} else {
			m.end = 0
		}
		if shown(&m) {
			lanes[lane] = append(lanes[lane], m)
		}
	}
	for n, i := range w.requests {
		m := rawMark{item: i, key: w.key[i], start: x.items[i].start, kind: "request"}
		if n+1 < len(w.requests) {
			m.end = x.items[w.requests[n+1]].start
		} else {
			var whole extent
			working := false
			for j, e := range ext {
				whole.add(e.first, e.last)
				working = working || busy[j]
			}
			m.end, m.open = whole.last, working
		}
		add(laneRequests, m)
	}
	for _, i := range w.calls {
		v := &x.items[i]
		m := rawMark{item: i, key: w.key[i], kind: "model", start: v.start, end: v.end}
		if m.start == 0 {
			m.start = v.end
		}
		add(laneModel, m)
	}
	for _, i := range w.steps {
		v := &x.items[i]
		if v.typ != lineAction[0] {
			continue
		}
		m := rawMark{item: i, key: w.key[i], start: v.start, end: v.end, kind: stepKinds[v.kind],
			result: stepResults[v.result], high: v.flags&flagHigh != 0, open: v.result == resultOpen}
		if m.start == 0 {
			m.start = v.end
		}
		switch agentlog.Kind(m.kind) {
		case agentlog.KindCommand:
			add(laneCommands, m)
		case agentlog.KindFileRead, agentlog.KindFileChange:
			add(laneFiles, m)
		case agentlog.KindWeb:
			add(laneWeb, m)
		case agentlog.KindToolServer:
			add(laneServers, m)
		}
		if v.flags&flagMarked != 0 {
			add(laneLook, m)
		}
	}
	for j := 1; j < len(x.tree); j++ {
		e := ext[j]
		if e.first == 0 && !busy[j] {
			continue
		}
		add(laneHelpers, rawMark{item: -1, sess: int32(j), key: e.first, start: e.first, end: e.last, kind: "helper", open: busy[j]})
	}
	slices.SortStableFunc(lanes[laneHelpers], func(a, b rawMark) int { return cmp.Compare(a.start, b.start) })

	quota := quotas(lanes, MaxMarks)
	out := Lanes{HelpersCut: x.helpersCut}
	for n, list := range lanes {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		lane := Lane{Lane: laneNames[n], Marks: []Mark{}}
		for g := range quota[n] {
			part := list[g*len(list)/quota[n] : (g+1)*len(list)/quota[n]]
			m, show := join(part)
			v := Mark{Start: clock(m.start), End: clock(m.end), Kind: m.kind, Result: m.result, High: m.high}
			if len(part) > 1 {
				v.N = len(part)
			}
			if show.item < 0 {
				v.ID = x.tree[show.sess]
			} else {
				v.ID = o.name(show.item)
			}
			lane.Marks = append(lane.Marks, v)
		}
		out.Lanes = append(out.Lanes, lane)
	}
	return out, nil
}

// quotas says how many marks each lane may show of most in all. The requests
// are joined only when they alone leave no room. The others share what is left
// evenly, and what a short lane does not need goes to the longer ones: so the
// few helpers and marks of a rule stay whole, and the many commands are joined.
func quotas(lanes [][]rawMark, most int) []int {
	out := make([]int, len(lanes))
	var others []int
	for i, l := range lanes {
		if i != laneRequests && len(l) > 0 {
			others = append(others, i)
		}
	}
	out[laneRequests] = min(len(lanes[laneRequests]), most-len(others))
	room := most - out[laneRequests]
	slices.SortStableFunc(others, func(a, b int) int { return cmp.Compare(len(lanes[a]), len(lanes[b])) })
	for n, i := range others {
		out[i] = min(len(lanes[i]), room/(len(others)-n))
		room -= out[i]
	}
	return out
}

// join makes one mark of neighbours. A failed or high one stays to be seen, and
// its ID is the one given.
func join(part []rawMark) (rawMark, rawMark) {
	m, show := part[0], part[0]
	found := 0
	for _, p := range part {
		weight := 0
		if p.result == string(agentlog.ResultFailed) {
			weight++
		}
		if p.high {
			weight += 2
		}
		if weight > found {
			found, show = weight, p
		}
		if p.start != 0 && (m.start == 0 || p.start < m.start) {
			m.start = p.start
		}
		m.end = max(m.end, p.end)
		m.open = m.open || p.open
		m.high = m.high || p.high
		m.result = worse(m.result, p.result)
		if p.kind == string(agentlog.KindFileChange) {
			m.kind = p.kind
		}
	}
	if m.open {
		m.end = 0
	}
	return m, show
}

func worse(a, b string) string {
	for _, r := range []agentlog.Result{agentlog.ResultFailed, agentlog.ResultRefused, agentlog.ResultOpen} {
		if a == string(r) || b == string(r) {
			return string(r)
		}
	}
	return a
}

// StepFilter chooses steps. A zero field chooses all, but for Helpers.
type StepFilter struct {
	Span
	// Kinds are request, answer, thought and the kinds of actions.
	Kinds  []string
	Failed bool
	Look   bool
	// Text is looked for in target, detail and words, with InOutput also in the
	// outputs. Case does not matter.
	Text     string
	InOutput bool
	// Helpers adds the steps of the helpers.
	Helpers bool
	// Path keeps the file actions on exactly that path, after cleaning, as the
	// files of the session name it.
	Path string
}

// StepKinds are the kinds a filter can name.
func StepKinds() []string { return slices.Clone(stepKinds) }

// Row is one step in the list.
type Row struct {
	ID        string `json:"id"`
	RequestID string `json:"request_id"`
	// Session is set for a step of a helper.
	Session string      `json:"session,omitempty"`
	Kind    string      `json:"kind"`
	By      string      `json:"by,omitempty"`
	Tool    string      `json:"tool,omitempty"`
	Time    time.Time   `json:"time,omitzero"`
	End     time.Time   `json:"end,omitzero"`
	Result  string      `json:"result,omitempty"`
	Line    string      `json:"line"`
	Look    []look.Mark `json:"look,omitempty"`
	Cut     bool        `json:"cut,omitempty"`
}

// Steps is one page, newest first.
type Steps struct {
	Steps []Row
	Next  string
	// Cut says that the time of a search ran out; Next goes on.
	Cut bool
}

// stepToken is the place of the last row given, in the order of the list.
type stepToken struct {
	Of   uint64 `json:"s"`
	Key  int64  `json:"a"`
	Day  int32  `json:"d"`
	Off  uint32 `json:"o"`
	Rank uint8  `json:"r"`
	Some bool   `json:"v"`
}

// older says whether the step stands below the token.
func (o *opened) older(i int32, t *stepToken) bool {
	p := o.x.items[i].first
	return cmp.Or(cmp.Compare(o.w.key[i], t.Key), cmp.Compare(o.x.rank(i), t.Rank),
		cmp.Compare(p.day, t.Day), cmp.Compare(p.off, t.Off)) < 0
}

func (o *opened) requestName(i int32) string {
	if r := o.w.req[i]; r >= 0 {
		if e, ok := o.entry(r); ok {
			return e.ID
		}
	}
	return ""
}

// row reads one step. ok is false when its line went.
func (o *opened) row(i int32) (Row, []string, bool) {
	v := &o.x.items[i]
	out := Row{Kind: stepKinds[v.kind]}
	if v.sess > 0 {
		out.Session = o.x.tree[v.sess]
	}
	if v.typ == lineEntry[0] {
		e, ok := o.entry(i)
		if !ok {
			return out, nil, false
		}
		out.ID, out.By, out.Time = e.ID, string(e.By), clock(v.start)
		out.Line, out.Cut = oneLine(e.Text, maxRow)
		out.Cut = out.Cut || e.Cut
		return out, []string{e.Text}, true
	}
	a, ok := o.action(i)
	if !ok {
		return out, nil, false
	}
	out.ID, out.Tool, out.Time, out.End, out.Result, out.Look = a.ID, a.Tool, clock(v.start), clock(v.end), stepResults[v.result], a.Look
	out.Line, out.Cut = oneLine(cmp.Or(a.Target, a.Tool), maxRow)
	return out, []string{a.Target, a.Detail}, true
}

// Steps gives one page of the steps that pass the filter.
func (s *Store) Steps(ctx context.Context, k SessionKey, f StepFilter, p Page) (Steps, error) {
	out := Steps{Steps: []Row{}}
	size := cmp.Or(p.Size, MaxPage)
	if size < 1 || size > MaxPage {
		return out, ErrBadPage
	}
	of := hashOf(k.Agent, k.Session)
	var after *stepToken
	if p.Token != "" {
		after = &stepToken{}
		if err := untoken(p.Token, after); err != nil || !after.Some || after.Of != of {
			return out, ErrBadPage
		}
	}
	o, err := s.open(ctx, k)
	if err != nil {
		return out, err
	}
	defer o.close()
	x, w := o.x, o.w
	kinds := make([]bool, len(stepKinds))
	for _, name := range f.Kinds {
		if n := slices.Index(stepKinds, name); n >= 0 {
			kinds[n] = true
		}
	}
	path := ""
	if f.Path != "" {
		path = filepath.Clean(f.Path)
	}
	low := strings.ToLower(f.Text)
	var deadline time.Time
	if low != "" {
		deadline = time.Now().Add(s.o.searchTime)
	}
	n := len(w.steps)
	if after != nil {
		n, _ = slices.BinarySearchFunc(w.steps, after, func(i int32, t *stepToken) int {
			if o.older(i, t) {
				return -1
			}
			return 1
		})
	}
	examined := 0
	mark := func(i int32) string {
		p := x.items[i].first
		return token(stepToken{Of: of, Key: w.key[i], Day: p.day, Off: p.off, Rank: x.rank(i), Some: true})
	}
	for n--; n >= 0; n-- {
		i := w.steps[n]
		v := &x.items[i]
		switch {
		case !f.Helpers && v.sess > 0, len(f.Kinds) > 0 && !kinds[v.kind],
			f.Failed && (v.typ != lineAction[0] || v.result != resultFailed),
			f.Look && v.flags&flagMarked == 0, path != "" && !o.onFile(i, path),
			!f.Span.zero() && !f.Span.holds(w.key[i]):
			continue
		}
		if examined++; examined%64 == 0 {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			if !deadline.IsZero() && time.Now().After(deadline) {
				out.Next, out.Cut = mark(w.steps[n+1]), true
				return out, nil
			}
		}
		row, texts, ok := o.row(i)
		if !ok || low != "" && !contains(low, texts...) && !o.foundIn(i, low, f.InOutput) {
			continue
		}
		if len(out.Steps) == size {
			return out, nil
		}
		row.RequestID = o.requestName(i)
		out.Steps = append(out.Steps, row)
		out.Next = mark(i)
	}
	out.Next = ""
	return out, ctx.Err()
}

// foundIn looks in the entries of an action: the whole command always, the
// outputs when asked.
func (o *opened) foundIn(i int32, low string, output bool) bool {
	v := &o.x.items[i]
	if v.typ != lineAction[0] {
		return false
	}
	return slices.ContainsFunc(o.w.of[v.id], func(j int32) bool {
		if k := o.x.items[j].kind; k != kindCommandText && (k != kindOutput || !output) {
			return false
		}
		e, ok := o.entry(j)
		return ok && contains(low, e.Text)
	})
}

// Block is a stored text of a step with its length before any cut.
type Block struct {
	Text   string `json:"text"`
	Length int64  `json:"length"`
	Cut    bool   `json:"cut,omitempty"`
	Masked bool   `json:"masked,omitempty"`
}

// Edit is one change of a file.
type Edit struct {
	Path    string `json:"path"`
	Removed string `json:"removed"`
	Added   string `json:"added"`
	Length  int64  `json:"length"`
	Cut     bool   `json:"cut,omitempty"`
	Masked  bool   `json:"masked,omitempty"`
}

// CallTokens is what one call of a model took.
type CallTokens struct {
	Model      string `json:"model"`
	Input      int64  `json:"input"`
	CacheRead  int64  `json:"cache_read"`
	CacheWrite int64  `json:"cache_write"`
	Output     int64  `json:"output"`
	// Cost is absent when the model has no price.
	Cost *float64 `json:"cost,omitempty"`
}

// Step is one step in full.
type Step struct {
	ID        string    `json:"id"`
	RequestID string    `json:"request_id"`
	Session   string    `json:"session,omitempty"`
	Kind      string    `json:"kind"`
	By        string    `json:"by,omitempty"`
	Tool      string    `json:"tool,omitempty"`
	Time      time.Time `json:"time,omitzero"`
	End       time.Time `json:"end,omitzero"`
	Result    string    `json:"result,omitempty"`
	RefusedBy string    `json:"refused_by,omitempty"`
	Folder    string    `json:"folder,omitempty"`
	Version   string    `json:"version,omitempty"`
	// Text is the words, or the target of an action.
	Text   string `json:"text"`
	Detail string `json:"detail,omitempty"`
	Length int64  `json:"length"`
	Cut    bool   `json:"cut,omitempty"`
	Masked bool   `json:"masked,omitempty"`
	// Command is the whole command when Text leaves something out.
	Command *Block `json:"command,omitempty"`
	Output  *Block `json:"output,omitempty"`
	Changes []Edit `json:"changes,omitempty"`
	// ChangesLeft counts the changes that are not given.
	ChangesLeft int         `json:"changes_left,omitempty"`
	Look        []look.Mark `json:"look,omitempty"`
	// Tokens is set only when the call of the model is certain.
	Tokens *CallTokens `json:"tokens,omitempty"`
	// Previous is the older step of the same session, Next the newer one.
	Previous string `json:"previous,omitempty"`
	Next     string `json:"next,omitempty"`
}

// Step gives one step of a session or of one of its helpers.
func (s *Store) Step(ctx context.Context, k SessionKey, id string) (Step, error) {
	var out Step
	o, err := s.open(ctx, k)
	if errors.Is(err, ErrNoSession) {
		return out, ErrNoStep
	}
	if err != nil {
		return out, err
	}
	defer o.close()
	x, w := o.x, o.w
	i, ok := x.at[hashOf(lineAction, id)]
	if !ok {
		i, ok = x.at[hashOf(lineEntry, id)]
	}
	if !ok || !x.isStep(&x.items[i]) {
		return out, ErrNoStep
	}
	v := &x.items[i]
	row, _, ok := o.row(i)
	if !ok || row.ID != id {
		return out, ErrNoStep
	}
	out = Step{ID: id, RequestID: o.requestName(i), Session: row.Session, Kind: row.Kind, By: row.By, Tool: row.Tool,
		Time: row.Time, End: row.End, Result: row.Result, Look: row.Look}
	left := maxStepBytes
	// room cuts a text to what is left of the step.
	room := func(s string, cut *bool) string {
		if len(s) > left {
			n := left
			for n > 0 && !utf8.RuneStart(s[n]) {
				n--
			}
			s, *cut = s[:n], true
		}
		left -= len(s)
		return s
	}
	if v.typ == lineEntry[0] {
		e, ok := o.entry(i)
		if !ok {
			return out, ErrNoStep
		}
		out.Length, out.Cut, out.Masked = e.Length, e.Cut, e.Masked
		out.Text = room(e.Text, &out.Cut)
	} else {
		a, ok := o.action(i)
		if !ok {
			return out, ErrNoStep
		}
		out.Folder, out.Version, out.RefusedBy, out.Masked = a.Project, a.Version, string(a.RefusedBy), a.Masked
		out.Length = int64(len(a.Target))
		out.Text, out.Detail = room(a.Target, &out.Cut), room(a.Detail, &out.Cut)
		for _, j := range w.of[v.id] {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			kind := x.items[j].kind
			if kind == kindChange && len(out.Changes) == maxChanges {
				out.ChangesLeft++
				continue
			}
			e, ok := o.entry(j)
			if !ok {
				continue
			}
			switch kind {
			case kindChange:
				c := Edit{Path: e.Path, Length: e.Length, Cut: e.Cut, Masked: e.Masked}
				c.Removed, c.Added = room(e.Removed, &c.Cut), room(e.Added, &c.Cut)
				out.Changes = append(out.Changes, c)
			case kindOutput, kindCommandText:
				b := &Block{Length: e.Length, Cut: e.Cut, Masked: e.Masked}
				b.Text = room(e.Text, &b.Cut)
				if kind == kindOutput {
					out.Output = b
				} else {
					out.Command = b
				}
			}
		}
	}
	// A call is certain when it alone of its session ended at the time of the
	// step, or ran across it.
	if at := v.start; at != 0 {
		var found []int32
		for _, j := range w.calls {
			c := &x.items[j]
			if c.sess == v.sess && (c.end == at || c.start != 0 && c.start < at && at < c.end) {
				found = append(found, j)
			}
		}
		if len(found) == 1 {
			u := x.usage(&x.items[found[0]])
			t := &CallTokens{Model: u.Model, Input: u.Input, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, Output: u.Output}
			if cost, ok := price.Cost(u.Model, u); ok {
				t.Cost = &cost
			}
			out.Tokens = t
		}
	}
	at := slices.Index(w.steps, i)
	for n := at - 1; n >= 0; n-- {
		if x.items[w.steps[n]].sess == v.sess {
			out.Previous = o.name(w.steps[n])
			break
		}
	}
	for n := at + 1; n < len(w.steps); n++ {
		if x.items[w.steps[n]].sess == v.sess {
			out.Next = o.name(w.steps[n])
			break
		}
	}
	return out, nil
}
