package store

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/agentlog/look"
)

const (
	// MaxPage is the most items of one page.
	MaxPage = 200
	// maxSessions bounds Sessions, newest first.
	maxSessions = 5000
	maxOpenList = 50
	openFor     = 10 * time.Minute
)

// ErrBadPage means a page size outside 1 to 200, or a token not made here.
var ErrBadPage = errors.New("agent log: the page is not valid")

// Filter chooses actions. A zero field chooses all.
type Filter struct {
	Agent, Project, Session string
	Kind                    agentlog.Kind
	Result                  agentlog.Result
	From, To                time.Time // From is included, To is not
	// Text is looked for in target, tool and detail, with InEntries also in the
	// entries of the action. Case does not matter.
	Text      string
	InEntries bool
	// NeedsLook keeps the actions a rule marked.
	NeedsLook bool
}

// Page asks for a part of a list. Size 0 is MaxPage.
type Page struct {
	Size  int
	Token string
}

// Actions is one page, newest first.
type Actions struct {
	Actions []Action
	// Next asks for the older ones; empty when there are none.
	Next string
	// Cut says that the time of a search ran out. The page is not full, and
	// Next goes on.
	Cut bool
	// Unreadable counts broken lines in the days that were read.
	Unreadable int
}

// pos is a place in the order of time. Ties go by the hash of the ID.
type pos struct {
	At int64  `json:"a"`
	ID uint64 `json:"i"`
}

func comparePos(a, b pos) int {
	return cmp.Or(cmp.Compare(a.At, b.At), cmp.Compare(a.ID, b.ID))
}

func token(v any) string {
	b, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(b)
}

func untoken(s string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(s) > 1<<14 || json.Unmarshal(b, v) != nil {
		return ErrBadPage
	}
	return nil
}

func (p Page) parse() (int, *pos, error) {
	if p.Size == 0 {
		p.Size = MaxPage
	}
	if p.Size < 1 || p.Size > MaxPage {
		return 0, nil, ErrBadPage
	}
	if p.Token == "" {
		return p.Size, nil, nil
	}
	var at pos
	return p.Size, &at, untoken(p.Token, &at)
}

// reading opens the folder for a query. With no folder there is nothing.
func (s *Store) reading() (*folder, []segment, error) {
	d, err := s.folder(false)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	segs, err := d.segments()
	if err != nil {
		d.Close()
		return nil, nil, err
	}
	return d, segs, nil
}

// spot is where the lines of one ID stand in a day.
type spot struct {
	pos
	off  int64
	n    int
	kind byte
}

// index places every ID of a day: its first time and its last line. A line must
// hold every one of want.
func (d *folder) index(ctx context.Context, name, kinds string, want [][]byte) ([]spot, int, error) {
	var out []spot
	at := map[uint64]int{}
	_, bad, err := d.scan(ctx, name, 0, func(l []byte, off int64, k byte, t int64, id []byte) bool {
		if strings.IndexByte(kinds, k) < 0 {
			return true
		}
		for _, w := range want {
			if !bytes.Contains(l, w) {
				return true
			}
		}
		h := hashOf(string(id))
		if k == lineUsage[0] {
			h = hashOf(lineUsage, string(id))
		}
		if i, ok := at[h]; ok {
			out[i].off, out[i].n = off, len(l)
			return true
		}
		at[h] = len(out)
		out = append(out, spot{pos{t, h}, off, len(l), k})
		return true
	})
	return out, bad, err
}

// day is an open segment, to decode the lines at its spots.
type day struct {
	f interface {
		ReadAt([]byte, int64) (int, error)
		Close() error
	}
	buf []byte
}

func (d *folder) day(name string) (*day, error) {
	f, err := d.open(name, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	return &day{f: f}, nil
}

func (y *day) line(s spot) (line, bool) {
	y.buf = slices.Grow(y.buf[:0], s.n)[:s.n]
	var l line
	if _, err := y.f.ReadAt(y.buf, s.off); err != nil || json.Unmarshal(y.buf, &l) != nil {
		return line{}, false
	}
	return l, true
}

// want gives the bytes a line of the agent and session must hold.
func want(pairs ...string) [][]byte {
	var out [][]byte
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			v, _ := json.Marshal(pairs[i+1])
			out = append(out, []byte(`"`+pairs[i]+`":`+string(v)))
		}
	}
	return out
}

// match says whether an action passes the filter; found holds the actions with
// the text in an entry.
func (f *Filter) match(a *Action, at int64, low string, found map[uint64]bool) bool {
	switch {
	case f.Agent != "" && a.Agent != f.Agent, f.Project != "" && a.Project != f.Project,
		f.Session != "" && a.Session != f.Session, f.Kind != "" && a.Kind != f.Kind,
		f.Result != "" && a.Result != f.Result, f.NeedsLook && len(a.Look) == 0,
		!f.From.IsZero() && at < f.From.UnixNano(), !f.To.IsZero() && at >= f.To.UnixNano():
		return false
	}
	return low == "" || contains(low, a.Target, a.Tool, a.Detail) || found[hashOf(a.ID)]
}

// Matches says whether an action that Tail gave passes the filter. The entries
// are those that came with it: with InEntries the text is looked for there too.
func (f Filter) Matches(a Action, entries []agentlog.Entry) bool {
	low := strings.ToLower(f.Text)
	found := map[uint64]bool{}
	if low != "" && f.InEntries {
		for _, e := range entries {
			if e.Action != "" && contains(low, e.Text, e.Path, e.Removed, e.Added) {
				found[hashOf(e.Action)] = true
			}
		}
	}
	return f.match(&a, a.Start.UnixNano(), low, found)
}

func contains(low string, in ...string) bool {
	return slices.ContainsFunc(in, func(s string) bool { return strings.Contains(strings.ToLower(s), low) })
}

// outside says that a day holds nothing between From and To.
func (f *Filter) outside(name string) bool {
	start := dayStart(name)
	return !f.From.IsZero() && !start.AddDate(0, 0, 1).After(f.From) || !f.To.IsZero() && !start.Before(f.To)
}

// entryHits adds the actions that have the text in an entry of one day.
func (d *folder) entryHits(ctx context.Context, name, low string, found map[uint64]bool) error {
	_, _, err := d.scan(ctx, name, 0, func(b []byte, _ int64, kind byte, _ int64, _ []byte) bool {
		var l line
		if kind == lineEntry[0] && json.Unmarshal(b, &l) == nil && l.E != nil && l.E.Action != "" &&
			contains(low, l.E.Text, l.E.Path, l.E.Removed, l.E.Added) {
			found[hashOf(l.E.Action)] = true
		}
		return true
	})
	return err
}

// Actions gives one page, newest first. It reads day by day and stops when the
// page is full.
func (s *Store) Actions(ctx context.Context, f Filter, p Page) (Actions, error) {
	var out Actions
	size, after, err := p.parse()
	if err != nil {
		return out, err
	}
	d, segs, err := s.reading()
	if d == nil {
		return out, err
	}
	defer d.Close()
	low := strings.ToLower(f.Text)
	found := map[uint64]bool{}
	var deadline time.Time
	if low != "" {
		deadline = time.Now().Add(s.o.searchTime)
	}
	late := func(n int) bool { return !deadline.IsZero() && n > 0 && time.Now().After(deadline) }
	entriesOf := func(i int) error {
		if low == "" || !f.InEntries || i < 0 || i >= len(segs) {
			return nil
		}
		return d.entryHits(ctx, segs[i].name, low, found)
	}
	last := -1 // the newest day whose entries were searched
	examined := 0
	for i := len(segs) - 1; i >= 0; i-- {
		name := segs[i].name
		if f.outside(name) || after != nil && dayStart(name).UnixNano() > after.At {
			continue
		}
		// An output may stand in the day after its call.
		if last != i+1 {
			if err := entriesOf(i + 1); err != nil {
				return out, err
			}
		}
		if err := entriesOf(i); err != nil {
			return out, err
		}
		last = i
		spots, bad, err := d.index(ctx, name, lineAction, want("agent", f.Agent, "session", f.Session))
		if err != nil {
			return out, err
		}
		out.Unreadable += bad
		slices.SortFunc(spots, func(a, b spot) int { return comparePos(b.pos, a.pos) })
		y, err := d.day(name)
		if errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			return out, err
		}
		for _, sp := range spots {
			if after != nil && comparePos(sp.pos, *after) >= 0 {
				continue
			}
			examined++
			l, ok := y.line(sp)
			if ok && l.A != nil && f.match(l.A, sp.At, low, found) {
				if len(out.Actions) == size {
					// One more exists: the next page starts after the last one given.
					y.f.Close()
					return out, nil
				}
				out.Actions = append(out.Actions, *l.A)
				out.Next = token(sp.pos)
			}
			if examined%64 == 0 && late(examined) {
				y.f.Close()
				out.Next, out.Cut = token(sp.pos), true
				return out, nil
			}
		}
		y.f.Close()
		if i > 0 && late(examined) {
			out.Next, out.Cut = token(pos{At: dayStart(name).UnixNano()}), true
			return out, nil
		}
	}
	out.Next = ""
	return out, nil
}

// EntryQuery chooses the entries of a session or of one action.
type EntryQuery struct {
	Agent, Session, Action string
}

// Entries is one page, oldest first, as a talk is read.
type Entries struct {
	Entries []agentlog.Entry
	Next    string
}

// Entries gives one page of the entries of a session or an action.
func (s *Store) Entries(ctx context.Context, q EntryQuery, p Page) (Entries, error) {
	var out Entries
	size, after, err := p.parse()
	if err != nil || q.Session == "" && q.Action == "" {
		return out, ErrBadPage
	}
	d, segs, err := s.reading()
	if d == nil {
		return out, err
	}
	defer d.Close()
	for _, g := range segs {
		if after != nil && dayStart(g.name).AddDate(0, 0, 1).UnixNano() <= after.At {
			continue
		}
		spots, _, err := d.index(ctx, g.name, lineEntry, want("agent", q.Agent, "session", q.Session, "action", q.Action))
		if err != nil {
			return out, err
		}
		slices.SortStableFunc(spots, func(a, b spot) int { return cmp.Or(cmp.Compare(a.At, b.At), cmp.Compare(a.off, b.off)) })
		y, err := d.day(g.name)
		if errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			return out, err
		}
		// Entries of one time keep the order of the file, so the token is found
		// by its ID among them.
		start := 0
		if after != nil {
			start = len(spots)
			if i := slices.IndexFunc(spots, func(s spot) bool { return s.pos == *after }); i >= 0 {
				start = i + 1
			} else if i := slices.IndexFunc(spots, func(s spot) bool { return s.At > after.At }); i >= 0 {
				start = i
			}
		}
		for _, sp := range spots[start:] {
			l, ok := y.line(sp)
			if !ok || l.E == nil {
				continue
			}
			if len(out.Entries) == size {
				y.f.Close()
				return out, nil
			}
			out.Entries = append(out.Entries, *l.E)
			out.Next = token(sp.pos)
		}
		y.f.Close()
	}
	out.Next = ""
	return out, nil
}

// each calls do for the actions that pass the filter, oldest day first and in
// the order of time within a day.
func (s *Store) each(ctx context.Context, f Filter, do func(a *Action, at int64) error,
	used func(u *agentlog.Usage, at int64)) error {
	d, segs, err := s.reading()
	if d == nil {
		return err
	}
	defer d.Close()
	low := strings.ToLower(f.Text)
	found := map[uint64]bool{}
	for i, g := range segs {
		if f.outside(g.name) {
			continue
		}
		if low != "" && f.InEntries {
			for _, n := range segs[i:min(i+2, len(segs))] {
				if err := d.entryHits(ctx, n.name, low, found); err != nil {
					return err
				}
			}
		}
		kinds := lineAction
		if used != nil {
			kinds += lineUsage
		}
		spots, _, err := d.index(ctx, g.name, kinds, want("agent", f.Agent, "session", f.Session))
		if err != nil {
			return err
		}
		slices.SortFunc(spots, func(a, b spot) int { return comparePos(a.pos, b.pos) })
		y, err := d.day(g.name)
		if errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			return err
		}
		for _, sp := range spots {
			if err := ctx.Err(); err != nil {
				y.f.Close()
				return err
			}
			l, ok := y.line(sp)
			if ok && l.U != nil && used != nil {
				used(l.U, sp.At)
			}
			if ok && l.A != nil && f.match(l.A, sp.At, low, found) {
				if err := do(l.A, sp.At); err != nil {
					y.f.Close()
					return err
				}
			}
		}
		y.f.Close()
	}
	return nil
}

// Session sums up one session of an agent.
type Session struct {
	Agent, Session, Parent, Project string
	First, Last                     time.Time
	Kinds                           map[agentlog.Kind]int
	Results                         map[agentlog.Result]int
	// Tokens is what the calls of the model of this session took, by model too.
	Tokens Tokens
	Models []ModelTokens
}

// Sessions gives the sessions with actions that pass the filter, the latest
// first. A session with calls of a model and no action is one too, when the
// filter asks for nothing of an action.
func (s *Store) Sessions(ctx context.Context, f Filter) ([]Session, error) {
	all := map[[2]string]*Session{}
	of := func(agent, session, parent, project string, at int64) *Session {
		k := [2]string{agent, session}
		t := time.Unix(0, at).UTC()
		v := all[k]
		if v == nil {
			v = &Session{Agent: agent, Session: session, First: t, Last: t,
				Kinds: map[agentlog.Kind]int{}, Results: map[agentlog.Result]int{}}
			all[k] = v
		}
		v.Parent, v.Project = cmp.Or(parent, v.Parent), cmp.Or(project, v.Project)
		if t.Before(v.First) {
			v.First = t
		}
		if t.After(v.Last) {
			v.Last = t
		}
		return v
	}
	// One call can stand in two days: the newer line counts.
	used := map[string]timed{}
	err := s.each(ctx, f, func(a *Action, at int64) error {
		v := of(a.Agent, a.Session, a.ParentSession, a.Project, at)
		v.Kinds[a.Kind]++
		v.Results[a.Result]++
		return nil
	}, func(u *agentlog.Usage, at int64) {
		if f.matchUsage(u, at) {
			used[u.ID] = timed{*u, at}
		}
	})
	alone := f.Kind == "" && f.Result == "" && f.Text == "" && !f.NeedsLook
	sums := map[[2]string]*tally{}
	for _, c := range used {
		k := [2]string{c.u.Agent, c.u.Session}
		if all[k] == nil && !alone {
			continue
		}
		of(c.u.Agent, c.u.Session, c.u.ParentSession, c.u.Project, c.at)
		if sums[k] == nil {
			sums[k] = &tally{}
		}
		sums[k].add(&c.u)
	}
	out := make([]Session, 0, len(all))
	for k, v := range all {
		if t := sums[k]; t != nil {
			v.Tokens, v.Models = t.all, t.list()
		}
		out = append(out, *v)
	}
	slices.SortFunc(out, func(a, b Session) int {
		return cmp.Or(b.Last.Compare(a.Last), strings.Compare(a.Session, b.Session))
	})
	return out[:min(len(out), maxSessions)], err
}

// Activity is what one agent does now.
type Activity struct {
	Agent string
	// Last is its newest action.
	Last *Action
	// Today counts the actions of this day where the Mac is.
	Today int
	// Marked and High count the actions of today that need a look, and those
	// of them with a high mark.
	Marked, High int
	// Open are the calls of the last ten minutes with no result, at most 50.
	Open []Action
	// Tokens is what the calls of models of this day took, by model too.
	Tokens Tokens
	Models []ModelTokens
}

// Activity gives one row per agent that has actions, or calls of a model today;
// without an action Last is nil. zone is the time zone of
// the Mac, which says when today began.
func (s *Store) Activity(ctx context.Context, zone *time.Location) ([]Activity, error) {
	d, segs, err := s.reading()
	if d == nil {
		return nil, err
	}
	defer d.Close()
	now := s.o.Now()
	y, m, day := now.In(zone).Date()
	today := time.Date(y, m, day, 0, 0, 0, 0, zone)
	// Read today and the open window. The last action of an agent that did
	// nothing since is kept in the state: no older day is opened.
	oldest := today
	if o := now.Add(-openFor); o.Before(oldest) {
		oldest = o
	}
	c, err := d.cleared()
	if err != nil {
		return nil, err
	}
	from, _ := slices.BinarySearchFunc(segs, dayName(oldest), func(g segment, name string) int {
		return strings.Compare(g.name, name)
	})
	var all map[string]*Activity
	kept := false
	if s.o.Cache != nil {
		if all, kept, err = s.o.Cache.keptRows(ctx, d, s.dir, segs[from:], now, today, c.Gen); err != nil {
			return nil, err
		}
	}
	if !kept {
		if all, err = s.dayRows(ctx, d, segs[from:], now, today); err != nil {
			return nil, err
		}
	}
	st := s.stateNow(d)
	first := dayStart(dayName(now.AddDate(0, 0, -Days+1)))
	if st.Dropped.After(first) {
		first = st.Dropped
	}
	for name, a := range st.Agents {
		if a.Newest != nil && !a.Last.Before(first) && !a.Last.Before(c.At) {
			v := all[name]
			if v == nil {
				v = &Activity{Agent: name}
				all[name] = v
			}
			if v.Last == nil {
				v.Last = a.Newest
			}
		}
	}
	out := make([]Activity, 0, len(all))
	for _, v := range all {
		out = append(out, *v)
	}
	slices.SortFunc(out, func(a, b Activity) int { return strings.Compare(a.Agent, b.Agent) })
	return out, nil
}

// dayRows reads the segments of the day in full.
func (s *Store) dayRows(ctx context.Context, d *folder, segs []segment, now, today time.Time) (map[string]*Activity, error) {
	all := map[string]*Activity{}
	sums := map[string]*tally{}
	counted := map[uint64]bool{} // a call in two days counts in the newer
	row := func(agent string) *Activity {
		v := all[agent]
		if v == nil {
			v = &Activity{Agent: agent}
			all[agent] = v
		}
		return v
	}
	for i := len(segs) - 1; i >= 0; i-- {
		spots, _, err := d.index(ctx, segs[i].name, lineAction+lineUsage, nil)
		if err != nil {
			return nil, err
		}
		slices.SortFunc(spots, func(a, b spot) int { return comparePos(b.pos, a.pos) })
		if s.o.opened != nil {
			s.o.opened(segs[i].name)
		}
		f, err := d.day(segs[i].name)
		if errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, sp := range spots {
			if sp.kind == lineUsage[0] {
				if sp.At < today.UnixNano() || counted[sp.ID] {
					continue
				}
				if l, ok := f.line(sp); ok && l.U != nil {
					counted[sp.ID] = true
					row(l.U.Agent)
					if sums[l.U.Agent] == nil {
						sums[l.U.Agent] = &tally{}
					}
					sums[l.U.Agent].add(l.U)
				}
				continue
			}
			l, ok := f.line(sp)
			if !ok || l.A == nil {
				continue
			}
			v := row(l.A.Agent)
			if v.Last == nil {
				v.Last = l.A
			}
			if sp.At >= today.UnixNano() {
				v.Today++
				if len(l.A.Look) > 0 {
					v.Marked++
				}
				if slices.ContainsFunc(l.A.Look, func(m look.Mark) bool { return m.High }) {
					v.High++
				}
			}
			if l.A.Result == agentlog.ResultOpen && sp.At >= now.Add(-openFor).UnixNano() && len(v.Open) < maxOpenList {
				v.Open = append(v.Open, *l.A)
			}
		}
		f.f.Close()
	}
	for agent, t := range sums {
		v := all[agent]
		v.Models = t.list() // first: it sets the sum of dollars
		v.Tokens = t.all
	}
	return all, nil
}

// Change is what was written after a token.
type Change struct {
	// Actions are new ones, or ones that ended: the ID says which.
	Actions []Action
	Entries []agentlog.Entry
	// Usages are calls of models, new or changed.
	Usages []agentlog.Usage
	// Token is for the next call.
	Token string
	// More says that the page was full.
	More bool
	// Reset says that the log was cleared since the token: drop what is shown.
	Reset bool
	// Programs says that programs were written since the token.
	Programs bool
	// Files says that programs were seen to change files.
	Files bool
}

type tailToken struct {
	Gen  int64            `json:"g"`
	Days map[string]int64 `json:"d"`
}

// Tail gives what came since the token, in the order it was written. An empty
// token gives nothing but the token of now.
func (s *Store) Tail(ctx context.Context, since string) (Change, error) {
	var out Change
	from := tailToken{Days: map[string]int64{}}
	if since != "" {
		if err := untoken(since, &from); err != nil {
			return out, err
		}
	}
	d, segs, err := s.reading()
	if d == nil {
		out.Token = token(tailToken{})
		return out, err
	}
	defer d.Close()
	c, err := d.cleared()
	if err != nil {
		return out, err
	}
	next := tailToken{Gen: c.Gen, Days: map[string]int64{}}
	if since != "" && from.Gen != c.Gen {
		out.Reset, from.Days = true, map[string]int64{}
	}
	n := 0
	for _, g := range segs {
		at := from.Days[g.name]
		switch {
		case since == "":
			next.Days[g.name] = g.size
			continue
		case at < 0 || at > g.size:
			at = 0
		}
		next.Days[g.name] = at
		if out.More || at == g.size {
			continue
		}
		end, _, err := d.scan(ctx, g.name, at, func(b []byte, off int64, kind byte, _ int64, id []byte) bool {
			// Lines of programs do not fill a page: that they came is enough.
			if kind == lineProgram[0] {
				out.Programs = out.Programs || !isMarker(string(id))
				out.Files = out.Files || strings.HasPrefix(string(id), markFile)
				return true
			}
			var l line
			if json.Unmarshal(b, &l) != nil {
				return true
			}
			switch {
			case l.A != nil:
				out.Actions = append(out.Actions, *l.A)
			case l.E != nil:
				out.Entries = append(out.Entries, *l.E)
			case l.U != nil:
				out.Usages = append(out.Usages, *l.U)
			}
			n++
			out.More = n >= MaxPage
			return !out.More
		})
		if err != nil {
			return out, err
		}
		next.Days[g.name] = end
	}
	out.Token = token(next)
	return out, nil
}
