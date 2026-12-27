package store

// The live page asks for the day again and again. With a cache the sums of the
// day are kept, by segment and by how far each was read, so that a question
// costs what is new since the last one. Without a cache, query.go reads the day
// in full. Both give the same answer.

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/agentlog/look"
	"github.com/iRavenIO/preen/core/agentlog/price"
)

// tailCheck is how many bytes before the end of what was read are compared, so
// that a file that was written anew is not read from the middle.
const tailCheck = 64

// What an action adds to the row of its agent.
const (
	addToday uint8 = 1 << iota
	addMarked
	addHigh
	// addValid says that the last line of the ID could be read.
	addValid
)

type keptAction struct {
	at    int64 // of the first line of the ID in its day
	flags uint8
}

type keptUsage struct {
	at  int64 // of the first line of the ID in the day of seg
	off int64 // of the line that is counted
	n   int32
	seg int32
	on  bool // it is in the sums
}

type keptSeg struct {
	name     string
	dev, ino uint64
	off      int64 // read up to here
	tail     []byte
	actions  map[uint64]keptAction
}

type openKey struct {
	seg int32
	id  uint64
}

type keptOpen struct {
	pos
	a *Action
}

// money is a sum of dollars in millionths of a millionth, so that a price can
// be taken out of a sum again with no error that grows.
type money struct {
	input, cacheRead, cacheWrite, output int64
	calls, unpriced                      int
	cost                                 int64
}

func (m *money) add(u *agentlog.Usage, sign int) {
	m.input += int64(sign) * u.Input
	m.cacheRead += int64(sign) * u.CacheRead
	m.cacheWrite += int64(sign) * u.CacheWrite
	m.output += int64(sign) * u.Output
	m.calls += sign
	if cost, ok := price.Cost(u.Model, *u); ok {
		m.cost += int64(sign) * int64(math.Round(cost*1e12))
	} else {
		m.unpriced += sign
	}
}

type keptLast struct {
	seg string
	pos pos
	a   *Action
}

type keptRow struct {
	today, marked, high int
	last                *keptLast
	models              map[string]*money
}

// keptDay is what is kept of the day of one folder.
type keptDay struct {
	dir  string
	day  int64 // when today began
	zone string
	gen  int64
	now  time.Time
	segs []*keptSeg
	// usages are by ID over all days: a call in two days counts in the newer.
	usages map[uint64]keptUsage
	rows   map[string]*keptRow
	open   map[openKey]keptOpen
	// broken says that a line that could not be read took the place of one that
	// could: the day is then read in full.
	broken bool
}

type dayCache struct {
	mu sync.Mutex
	v  *keptDay
}

func (c *dayCache) drop(dir string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.v != nil && c.v.dir == dir {
		c.v = nil
	}
}

func (k *keptDay) row(agent string) *keptRow {
	r := k.rows[agent]
	if r == nil {
		r = &keptRow{models: map[string]*money{}}
		k.rows[agent] = r
	}
	return r
}

// stands says whether what was kept still holds for the segments in range.
func (k *keptDay) stands(d *folder, segs []segment) bool {
	if k.broken || len(segs) < len(k.segs) {
		return false
	}
	for i, s := range k.segs {
		if segs[i].name != s.name || segs[i].size < s.off {
			return false
		}
		f, err := d.open(s.name, unix.O_RDONLY)
		if err != nil {
			return false
		}
		var st unix.Stat_t
		tail := make([]byte, len(s.tail))
		err = unix.Fstat(int(f.Fd()), &st)
		if err == nil && len(tail) > 0 {
			_, err = f.ReadAt(tail, s.off-int64(len(tail)))
		}
		f.Close()
		if err != nil || uint64(st.Dev) != s.dev || st.Ino != s.ino || st.Size < s.off || !bytes.Equal(tail, s.tail) {
			return false
		}
	}
	return true
}

// read takes in what was appended to the segment at i.
func (k *keptDay) read(ctx context.Context, d *folder, i int, today int64, cutoff int64) error {
	s := k.segs[i]
	f, err := d.open(s.name, unix.O_RDONLY)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	s.dev, s.ino = uint64(st.Dev), st.Ino
	end, _, err := d.scan(ctx, s.name, s.off, func(l []byte, off int64, kind byte, at int64, id []byte) bool {
		switch kind {
		case lineAction[0]:
			k.action(i, l, at, hashOf(string(id)), today, cutoff)
		case lineUsage[0]:
			k.usage(d, int32(i), l, off, at, hashOf(lineUsage, string(id)), today)
		}
		return true
	})
	if err != nil {
		// What was taken in cannot be told from what was not.
		k.broken = true
		return err
	}
	s.off = end
	s.tail = make([]byte, min(end, tailCheck))
	if _, err := f.ReadAt(s.tail, end-int64(len(s.tail))); err != nil {
		k.broken = true
		return err
	}
	return nil
}

func (k *keptDay) action(i int, text []byte, at int64, id uint64, today, cutoff int64) {
	s := k.segs[i]
	v, known := s.actions[id]
	if !known {
		v.at = at
	}
	var l line
	if json.Unmarshal(text, &l) != nil || l.A == nil {
		if v.flags&addValid != 0 {
			k.broken = true
		}
		s.actions[id] = v
		return
	}
	r := k.row(l.A.Agent)
	var flags uint8 = addValid
	if v.at >= today {
		flags |= addToday
		if len(l.A.Look) > 0 {
			flags |= addMarked
		}
		if slices.ContainsFunc(l.A.Look, func(m look.Mark) bool { return m.High }) {
			flags |= addHigh
		}
	}
	count := func(f uint8, sign int) {
		if f&addToday != 0 {
			r.today += sign
		}
		if f&addMarked != 0 {
			r.marked += sign
		}
		if f&addHigh != 0 {
			r.high += sign
		}
	}
	count(v.flags, -1)
	count(flags, 1)
	v.flags = flags
	s.actions[id] = v
	p := pos{v.at, id}
	if last := r.last; last == nil || cmp.Or(strings.Compare(s.name, last.seg), comparePos(p, last.pos)) >= 0 {
		r.last = &keptLast{s.name, p, l.A}
	}
	key := openKey{int32(i), id}
	if l.A.Result == agentlog.ResultOpen && v.at >= cutoff {
		k.open[key] = keptOpen{p, l.A}
	} else {
		delete(k.open, key)
	}
}

func (k *keptDay) usage(d *folder, seg int32, text []byte, off, at int64, id uint64, today int64) {
	v, known := k.usages[id]
	before := v
	switch {
	case known && seg < v.seg && v.on:
		return // counted in a newer day
	case !known || seg != v.seg && at >= today:
		// New, or the first line of the ID in another day.
		v.at, v.seg = at, seg
	case seg != v.seg:
		return
	}
	if v.at < today {
		k.usages[id] = v
		return
	}
	var l line
	if json.Unmarshal(text, &l) != nil || l.U == nil {
		if v.on {
			k.broken = true
		}
		k.usages[id] = v
		return
	}
	if before.on {
		old, ok := k.lineAt(d, before)
		if !ok {
			k.broken = true
			return
		}
		k.count(old.U, -1)
	}
	k.count(l.U, 1)
	// The line that counts may now stand in the newer segment.
	v.off, v.n, v.seg, v.on = off, int32(len(text)), seg, true
	k.usages[id] = v
}

// lineAt reads again the line a usage was counted from.
func (k *keptDay) lineAt(d *folder, v keptUsage) (line, bool) {
	var l line
	f, err := d.open(k.segs[v.seg].name, unix.O_RDONLY)
	if err != nil {
		return l, false
	}
	defer f.Close()
	b := make([]byte, v.n)
	if _, err := f.ReadAt(b, v.off); err != nil || json.Unmarshal(b, &l) != nil || l.U == nil {
		return l, false
	}
	return l, true
}

func (k *keptDay) count(u *agentlog.Usage, sign int) {
	r := k.row(u.Agent)
	m := r.models[u.Model]
	if m == nil {
		m = &money{}
		r.models[u.Model] = m
	}
	m.add(u, sign)
	if m.calls == 0 {
		delete(r.models, u.Model)
	}
}

// answer gives the rows of the agents from what is kept.
func (k *keptDay) answer(cutoff int64) map[string]*Activity {
	all := map[string]*Activity{}
	for agent, r := range k.rows {
		v := &Activity{Agent: agent, Today: r.today, Marked: r.marked, High: r.high}
		if r.last != nil {
			v.Last = r.last.a
		} else if len(r.models) == 0 {
			continue
		}
		var cost int64
		names := make([]string, 0, len(r.models))
		for name := range r.models {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			m := r.models[name]
			t := Tokens{Input: m.input, CacheRead: m.cacheRead, CacheWrite: m.cacheWrite, Output: m.output,
				Calls: m.calls, Cost: float64(m.cost) / 1e12, Unpriced: m.unpriced, Recorded: true}
			v.Models = append(v.Models, ModelTokens{name, t})
			v.Tokens.Input += t.Input
			v.Tokens.CacheRead += t.CacheRead
			v.Tokens.CacheWrite += t.CacheWrite
			v.Tokens.Output += t.Output
			v.Tokens.Calls += t.Calls
			v.Tokens.Unpriced += t.Unpriced
			v.Tokens.Recorded = true
			cost += m.cost
		}
		v.Tokens.Cost = float64(cost) / 1e12
		all[agent] = v
	}
	open := make([]openKey, 0, len(k.open))
	for key, o := range k.open {
		if o.At < cutoff {
			delete(k.open, key)
			continue
		}
		open = append(open, key)
	}
	// Newest first, as the days are read in full.
	slices.SortFunc(open, func(a, b openKey) int {
		return cmp.Or(cmp.Compare(b.seg, a.seg), comparePos(k.open[b].pos, k.open[a].pos))
	})
	for _, key := range open {
		a := k.open[key].a
		if v := all[a.Agent]; v != nil && len(v.Open) < maxOpenList {
			v.Open = append(v.Open, *a)
		}
	}
	return all
}

// keptRows brings what is kept up to the segments and gives the rows. ok is
// false when the day has to be read in full.
func (c *SessionCache) keptRows(ctx context.Context, d *folder, dir string, segs []segment, now time.Time,
	today time.Time, gen int64) (rows map[string]*Activity, ok bool, err error) {
	c.day.mu.Lock()
	defer c.day.mu.Unlock()
	cutoff := now.Add(-openFor).UnixNano()
	k := c.day.v
	// The wall clock alone: a clock set back is not seen beside the one that
	// only runs on.
	now = now.Round(0)
	zone := today.Location().String()
	if k != nil && (k.dir != dir || k.gen != gen || k.day != today.UnixNano() || k.zone != zone || now.Before(k.now) ||
		!k.stands(d, segs)) {
		// A broken day stays broken until it is another day or log.
		if !k.broken || k.dir != dir || k.gen != gen || k.day != today.UnixNano() || k.zone != zone {
			k = nil
		}
	}
	if k == nil {
		k = &keptDay{dir: dir, gen: gen, day: today.UnixNano(), zone: zone, usages: map[uint64]keptUsage{},
			rows: map[string]*keptRow{}, open: map[openKey]keptOpen{}}
		c.day.v = k
	}
	if k.broken {
		return nil, false, nil
	}
	k.now = now
	for i, g := range segs {
		if i == len(k.segs) {
			k.segs = append(k.segs, &keptSeg{name: g.name, actions: map[uint64]keptAction{}})
		}
		if err := k.read(ctx, d, i, today.UnixNano(), cutoff); err != nil {
			c.day.v = nil // a part of it may have been taken in
			return nil, false, err
		}
		if k.broken {
			return nil, false, nil
		}
	}
	return k.answer(cutoff), true, nil
}
