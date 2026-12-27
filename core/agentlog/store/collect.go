package store

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/agentlog"
)

// Progress is where a collection stands.
type Progress struct {
	Agent                 string
	FilesDone, FilesTotal int
	BytesDone, BytesTotal int64
}

// Report is what one collection stored.
type Report struct {
	// Actions counts action lines, updates included.
	Actions, Entries int
	// Usages counts the lines of the calls of models.
	Usages int
	// Duplicates were known under another session, Refused held a character
	// that must not be stored.
	Duplicates, Refused int
}

type pending struct {
	reader agentlog.Reader
	files  []agentlog.File
	failed bool
}

type run struct {
	s      *Store
	d      *folder
	st     *state
	seen   *seen
	gen    int64
	at     time.Time // when the run started
	saved  time.Time
	dirty  map[string]bool
	report Report
	// was is the quiet form of the state this run began with, and wasRun its last run.
	was    *state
	wasRun time.Time
	// wasMust is state.must of what is on the disk, wrote when that was written,
	// and ahead that st is newer.
	wasMust []byte
	wrote   time.Time
	ahead   bool
	// clearedAt is the time of the last clearing this run saw.
	clearedAt time.Time
}

// heartbeat is the longest the time of the last run stays unwritten when
// nothing else changes. It is well below gapAfter.
const heartbeat = time.Minute

// Collect reads what is new from every agent and stores it: the first time the
// files of the last seven days, then those changed since. It takes one batch of
// each agent in turn. When ctx ends, what was read is stored and the next call
// goes on from there. It returns ErrOff, ErrBusy, ErrNoRoom or ErrFull when it
// could not work, and a reader's fault is not an error: it is kept in the state.
func (s *Store) Collect(ctx context.Context) (Report, error) {
	d, err := s.folder(false)
	if errors.Is(err, unix.ENOENT) {
		return Report{}, ErrOff
	}
	if err != nil {
		return Report{}, err
	}
	defer d.Close()
	if !d.setting().On {
		if err := s.expire(ctx, d); err != nil && !errors.Is(err, ErrBusy) {
			return Report{}, err
		}
		return Report{}, ErrOff
	}
	unlock, err := d.lock(ctx, collectLock, 0)
	if err != nil {
		return Report{}, err
	}
	defer unlock()
	c, err := d.cleared()
	if err != nil {
		return Report{}, err
	}
	now := s.o.Now().UTC()
	st, ahead, wrote := s.stateToChange(d)
	r := &run{s: s, d: d, st: st, gen: c.Gen, at: now, saved: time.Now(), ahead: ahead, wrote: wrote, dirty: map[string]bool{}}
	r.was, r.wasRun, r.wasMust = r.st.clone().quiet(), r.st.LastRun, r.st.must()
	r.st.scrub(c)
	// A record from before this has no usages for what it read already, and old
	// files are not read again. A new one holds them from its first read on.
	if r.st.UsageSince.IsZero() {
		r.st.UsageSince = now
		if r.st.LastRun.IsZero() && len(r.st.Files) == 0 {
			r.st.UsageSince = now.Add(-agentlog.FirstRead)
		}
	}
	if last := r.st.LastRun; !last.IsZero() && now.Sub(last) > gapAfter {
		r.st.Gaps = append(r.st.Gaps, Gap{last, now})
		if len(r.st.Gaps) > maxGaps {
			r.st.Gaps = r.st.Gaps[len(r.st.Gaps)-maxGaps:]
		}
	}
	// The limits hold from the start, also when nothing is new.
	if err := r.write(nil); err != nil {
		return r.report, err
	}
	if s.o.Words != nil {
		ctx = agentlog.WithWords(ctx, s.o.Words())
	}
	err = r.all(ctx)
	var halt stopped
	if errors.As(err, &halt) {
		// What it remembers may hold calls that were not written: not kept.
		return r.report, halt
	}
	if c := s.o.Cache; c != nil {
		c.seen.put(d, s.dir, r.seen)
	}
	r.st.LastRun = s.o.Now().UTC()
	if serr := r.save(); serr != nil {
		return r.report, serr
	}
	s.keepState(d, r.st, r.ahead, r.wrote)
	return r.report, err
}

// expire removes what is past its age while the log is off. No file of an agent
// is read.
func (s *Store) expire(ctx context.Context, d *folder) error {
	// A log that never held anything gets no file for this.
	if segs, err := d.segments(); err != nil {
		return err
	} else if _, err := d.read(stateName, maxState); len(segs) == 0 && errors.Is(err, unix.ENOENT) {
		return nil
	}
	unlock, err := d.lock(ctx, collectLock, 0)
	if err != nil {
		return err
	}
	defer unlock()
	write, err := d.lock(ctx, writeLock, lockWait)
	if err != nil {
		return err
	}
	defer write()
	now := s.o.Now().UTC()
	r := &run{s: s, d: d, st: d.loadState(), at: now, dirty: map[string]bool{}}
	was := r.st.clone().quiet()
	if _, err := r.trim(math.MaxInt64); err != nil {
		return err
	}
	oldest := now.AddDate(0, 0, -Days-1)
	for _, files := range r.st.Files {
		for path, f := range files {
			if f.Mod.Before(oldest) {
				delete(files, path)
			}
		}
	}
	first := dayStart(dayName(now.AddDate(0, 0, -Days+1)))
	for _, a := range r.st.Agents {
		if a.Last.Before(first) {
			a.Newest = nil
		}
	}
	if was.sameAs(r.st.quiet()) {
		return nil
	}
	return d.saveState(r.st, nil)
}

// stopped ends a run without saving the state: what was not written must be
// read again.
type stopped struct{ cause error }

func (e stopped) Error() string { return e.cause.Error() }
func (e stopped) Unwrap() error { return e.cause }

const tooManyText = "This agent has more session files than Preen reads in one search. Some were not read."

// plainWords says what went wrong with an agent, with no path in it.
func plainWords(err error) string {
	switch {
	case errors.Is(err, agentlog.ErrNotPlain):
		return "A session file is a link or not a file of this person. It was not read."
	case errors.Is(err, fs.ErrPermission):
		return "Preen has no permission to read a file of this agent."
	}
	return "A file of this agent could not be read."
}

func (r *run) agent(name string) *AgentState {
	a := r.st.Agents[name]
	if a == nil {
		a = &AgentState{}
		r.st.Agents[name] = a
	}
	return a
}

func (r *run) all(ctx context.Context) error {
	var queues []*pending
	var p Progress
	for _, reader := range r.s.o.Readers {
		name := reader.Agent()
		a := r.agent(name)
		a.Error, a.At = "", r.at
		if a.Since.IsZero() {
			a.Since = r.at.Add(-agentlog.FirstRead)
		}
		found, err := reader.Discover(ctx, r.s.o.Home, a.Since)
		if err := ctx.Err(); err != nil {
			return err
		}
		if err != nil {
			a.Error = plainWords(err)
			continue
		}
		if len(found.Unreadable) > 0 {
			a.Error = plainWords(agentlog.ErrNotPlain)
		}
		if found.Cut {
			a.Error = tooManyText
		}
		if r.st.Files[name] == nil {
			r.st.Files[name] = map[string]*fileState{}
		}
		files := r.st.Files[name]
		for path, f := range files {
			if f.Mod.Before(r.at.AddDate(0, 0, -Days-1)) {
				delete(files, path)
			}
		}
		// A search that was cut starts at the same place the next time.
		q := &pending{reader: reader, failed: found.Cut}
		var fresh []agentlog.File
		for _, f := range found.Files {
			have := files[f.Path]
			if have != nil && have.Done && have.Size == f.Size && have.Mod.Equal(f.ModTime) {
				continue
			}
			if have == nil {
				fresh = append(fresh, f)
			} else {
				q.files = append(q.files, f)
			}
			p.FilesTotal++
			p.BytesTotal += f.Size
			if have != nil {
				p.BytesTotal -= min(have.Cursor.Offset, f.Size)
			}
		}
		// New files oldest first: what a fork copied belongs to the original.
		slices.SortStableFunc(fresh, func(a, b agentlog.File) int { return a.ModTime.Compare(b.ModTime) })
		q.files = append(q.files, fresh...)
		queues = append(queues, q)
	}
	for busy := true; busy; {
		busy = false
		for _, q := range queues {
			if len(q.files) == 0 {
				continue
			}
			busy = true
			if err := r.step(ctx, q, &p); err != nil {
				return err
			}
		}
	}
	for _, q := range queues {
		// A minute back: a file may change while it is listed.
		if !q.failed {
			r.agent(q.reader.Agent()).Since = r.at.Add(-time.Minute)
		}
	}
	return nil
}

// step reads and stores one batch of the first file of an agent.
func (r *run) step(ctx context.Context, q *pending, p *Progress) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	set := r.d.setting()
	if !set.On {
		return stopped{ErrOff}
	}
	keep := agentlog.ActionsOnly
	if set.Keep == KeepEverything {
		keep = agentlog.Everything
	}
	name, file := q.reader.Agent(), q.files[0]
	a := r.agent(name)
	have := r.st.Files[name][file.Path]
	var from agentlog.Cursor
	if have != nil {
		from = have.Cursor
	}
	b, err := q.reader.Read(ctx, r.s.o.Home, file.Path, from, keep)
	cancelled := err != nil && ctx.Err() != nil
	if err != nil && !cancelled {
		a.Error = plainWords(err)
		q.failed = true
		q.files = q.files[1:]
		p.FilesDone++
		return nil
	}
	empty := len(b.New)+len(b.Updates)+len(b.Entries)+len(b.Usages) == 0
	if cancelled && empty && reflect.ValueOf(b.Cursor).IsZero() {
		return err
	}
	gen := r.gen
	if werr := r.write(&batch{Batch: b, agent: name, file: file}); werr != nil {
		return werr
	}
	if r.gen != gen {
		// Cleared meanwhile: the new cursor holds text of before too.
		b.Cursor.Project, b.Cursor.ProjectMasked = "", false
		scrubOpen(&b.Cursor, r.clearedAt)
	}
	// A reader that asks for more without moving would be asked for ever.
	stuck := empty && b.Cursor.Offset == from.Offset && b.Cursor.Within == from.Within && len(b.Cursor.Seen) == len(from.Seen)
	done := !cancelled && (!b.More || stuck)
	r.st.Files[name][file.Path] = &fileState{Cursor: b.Cursor, Size: file.Size, Mod: file.ModTime, Done: done}
	a.Unreadable += b.Unreadable
	p.Agent = name
	p.BytesDone += max(b.Cursor.Offset-from.Offset, 0)
	if done {
		q.files = q.files[1:]
		p.FilesDone++
	}
	if r.s.o.Progress != nil {
		r.s.o.Progress(*p)
	}
	if cancelled {
		return ctx.Err()
	}
	if time.Since(r.saved) >= r.s.o.saveEvery {
		return r.save()
	}
	return nil
}

func (r *run) fail(step string) error {
	if r.s.o.fail == nil {
		return nil
	}
	return r.s.o.fail(step)
}

// save writes the cursors, after the lines they rest on are on the disk.
func (r *run) save() error {
	for name := range r.dirty {
		if err := r.d.sync(name); err != nil {
			return err
		}
	}
	clear(r.dirty)
	r.saved = time.Now()
	if !r.ahead && r.st.quiet().sameAs(r.was) && r.st.LastRun.Sub(r.wasRun) < heartbeat {
		return nil
	}
	must := r.st.must()
	if r.s.o.Cache != nil && bytes.Equal(must, r.wasMust) && !r.wrote.IsZero() && time.Since(r.wrote) < r.s.o.stateEvery {
		r.ahead = true
		return nil
	}
	if err := r.d.saveState(r.st, func() error { return r.fail("state-rename") }); err != nil {
		return err
	}
	r.was, r.wasRun, r.wasMust = r.st.clone().quiet(), r.st.LastRun, must
	r.ahead, r.wrote = false, time.Now()
	return nil
}

type batch struct {
	agentlog.Batch
	agent string
	file  agentlog.File
}

// write stores one batch and holds the limits. It holds the write lock, so that
// Clear and a change of the setting come before or after it, never within.
func (r *run) write(b *batch) error {
	unlock, err := r.d.lock(context.Background(), writeLock, lockWait)
	if err != nil {
		return stopped{err}
	}
	defer unlock()
	set := r.d.setting()
	if !set.On {
		return stopped{ErrOff}
	}
	c, err := r.d.cleared()
	if err != nil {
		return stopped{err}
	}
	if c.Gen != r.gen {
		r.gen = c.Gen
		r.seen = nil // read again when a line needs it
		r.st.scrub(c)
		r.clearedAt = c.At
		clear(r.dirty)
	}
	if r.st.DroppedGen != c.Gen {
		r.st.Dropped, r.st.DroppedGen = time.Time{}, c.Gen
	}
	most := r.s.limit(set.Keep)
	total, err := r.trim(most)
	if err != nil {
		return stopped{err}
	}
	if b == nil {
		return nil
	}
	r.needSeen(b)
	days, size, report := r.lines(b, c.At)
	if size > 0 && total >= most {
		return stopped{ErrFull}
	}
	if size > 0 && !r.s.room(r.d, size) {
		return stopped{ErrNoRoom}
	}
	if err := r.fail("before-segment"); err != nil {
		return stopped{err}
	}
	for name, lines := range days {
		if err := r.d.appendLines(name, lines); err != nil {
			return stopped{err}
		}
		r.dirty[name] = true
	}
	if err := r.fail("after-segment"); err != nil {
		return stopped{err}
	}
	if r.seen == nil {
		// Nothing to remember in this batch.
	} else if err := r.d.saveSeen(r.seen); err != nil {
		return stopped{err}
	}
	r.report.Actions += report.Actions
	r.report.Entries += report.Entries
	r.report.Usages += report.Usages
	r.report.Duplicates += report.Duplicates
	r.report.Refused += report.Refused
	if _, err := r.trim(most); err != nil {
		return stopped{err}
	}
	if err := r.fail("after-seen"); err != nil {
		return stopped{err}
	}
	return nil
}

// needSeen reads the memory of duplicates, or takes the kept one, when a batch
// has something to remember.
func (r *run) needSeen(b *batch) {
	if r.seen != nil || len(b.New)+len(b.Updates)+len(b.Entries)+len(b.Usages) == 0 {
		return
	}
	if c := r.s.o.Cache; c != nil {
		r.seen = c.seen.take(r.d, r.s.dir, r.s.o.maxSeen)
	}
	if r.seen == nil {
		r.seen = r.d.loadSeen(r.s.o.maxSeen)
	}
}

// lines turns a batch into the lines of each day.
func (r *run) lines(b *batch, clearedAt time.Time) (days map[string][]byte, size int64, rep Report) {
	days = map[string][]byte{}
	oldest := dayStart(dayName(r.at.AddDate(0, 0, -Days+1)))
	if r.st.Dropped.After(oldest) {
		oldest = r.st.Dropped
	}
	add := func(l *line, when time.Time) bool {
		if when.Before(oldest) || when.Before(clearedAt) {
			return false
		}
		l.At = when.UnixNano()
		enc, err := encode(l)
		if err != nil {
			rep.Refused++
			return false
		}
		days[dayName(when)] = append(days[dayName(when)], enc...)
		size += int64(len(enc))
		return true
	}
	when := func(t ...time.Time) time.Time {
		for _, v := range t {
			if !v.IsZero() {
				return v
			}
		}
		return b.file.ModTime
	}
	for _, list := range [][]agentlog.Action{b.New, b.Updates} {
		for _, a := range list {
			sa := &Action{Action: a}
			if !plainAction(sa) {
				rep.Refused++
				continue
			}
			if call, ok := callOf(a.ID, a.Session); ok {
				key := hashOf(a.Agent, call)
				// With no time the day is a guess, so a second line could
				// land in another day: it is not written at all.
				_, known := r.seen.calls[key]
				if (known && a.Start.IsZero() && a.End.IsZero()) || !r.seen.claim(key, hashOf(a.Session)) {
					rep.Duplicates++
					continue
				}
			}
			t := when(a.Start, a.End)
			if add(&line{K: lineAction, ID: a.ID, A: sa}, t) {
				rep.Actions++
				if st := r.agent(b.agent); !t.Before(st.Last) {
					st.Last, st.Newest = t.UTC(), sa
				}
			}
		}
	}
	for i := range b.Entries {
		e := &b.Entries[i]
		if !plainEntry(e) {
			rep.Refused++
			continue
		}
		if call, ok := callOf(e.Action, e.Session); ok {
			if have, known := r.seen.calls[hashOf(e.Agent, call)]; known && have != hashOf(e.Session) {
				rep.Duplicates++
				continue
			}
		}
		// Words belong to no call. Those that another session brought first,
		// as a fork does with the lines it copied, are not stored again.
		if call, ok := callOf(e.ID, e.Session); ok && e.Action == "" {
			if !r.seen.claim(hashOf(e.Agent, "words", call), hashOf(e.Session)) {
				rep.Duplicates++
				continue
			}
		}
		if add(&line{K: lineEntry, ID: e.ID, E: e}, when(e.Time)) {
			rep.Entries++
		}
	}
	for i := range b.Usages {
		u := &b.Usages[i]
		if !plainUsage(u) {
			rep.Refused++
			continue
		}
		// Messages are counted apart from calls, which can have the same name.
		if call, ok := callOf(u.ID, u.Session); ok {
			key := hashOf(u.Agent, "usage", call)
			_, known := r.seen.calls[key]
			if (known && u.Start.IsZero() && u.End.IsZero()) || !r.seen.claim(key, hashOf(u.Session)) {
				rep.Duplicates++
				continue
			}
		}
		if add(&line{K: lineUsage, ID: u.ID, U: u}, when(u.Start, u.End)) {
			rep.Usages++
		}
	}
	if rep.Refused > 0 {
		r.agent(b.agent).Refused += rep.Refused
	}
	return days, size, rep
}

// callOf takes the call out of an action ID, which is agent, session and call.
func callOf(id, session string) (string, bool) {
	_, call, ok := strings.Cut(id, ":"+session+":")
	return call, ok && call != ""
}

func (s *Store) limit(k Keep) int64 {
	switch {
	case s.o.maxBytes > 0:
		return s.o.maxBytes
	case k == KeepActions:
		return MaxActions
	}
	return MaxEverything
}

// room says whether size more bytes leave the disk its reserve.
func (s *Store) room(d *folder, size int64) bool {
	free, total, err := s.o.free(d.fd)
	if err != nil {
		return false
	}
	return free >= min(uint64(minFree), total/50)+uint64(size)
}

// trim removes the days past the age, then the oldest days while the size is
// past the limit. Today stays. It gives the size that is left.
func (r *run) trim(most int64) (int64, error) {
	segs, err := r.d.segments()
	if err != nil {
		return 0, err
	}
	var total int64
	for _, s := range segs {
		total += s.size
	}
	oldest, today := dayName(r.at.AddDate(0, 0, -Days+1)), dayName(r.at)
	for _, s := range segs {
		forSize := s.name >= oldest
		if forSize && (total < most || s.name >= today) {
			break
		}
		if err := unix.Unlinkat(r.d.fd, s.name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
			return 0, err
		}
		delete(r.dirty, s.name)
		total -= s.size
		if forSize {
			r.st.Dropped = dayStart(s.name).AddDate(0, 0, 1)
		}
	}
	return total, nil
}
