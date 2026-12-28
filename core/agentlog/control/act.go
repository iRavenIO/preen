package control

import (
	"context"
	"errors"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

const (
	pauseTime   = 3 * time.Second
	pauseRounds = 20
	roundWait   = 20 * time.Millisecond
	stopGrace   = 5 * time.Second
	stopKill    = 2 * time.Second
	stopPoll    = 100 * time.Millisecond
	fgWait      = 300 * time.Millisecond
)

// job is one action under the lock.
type job struct {
	c     *Controller
	dir   noteDir
	note  []entry
	t     target
	tally tally
	res   Result
}

func (j *job) mine(e entry) bool { return e.Agent == j.t.key.Agent && e.Session == j.t.key.Session }

func (j *job) noted() []entry {
	var out []entry
	for _, e := range j.note {
		if j.mine(e) {
			out = append(out, e)
		}
	}
	return out
}

func (j *job) index(p id) int {
	return slices.IndexFunc(j.note, func(e entry) bool { return e.PID == p.pid && e.Start == p.start })
}

// forget takes out the entries of the session that are not frozen any more.
func (j *job) forget(rows table) error {
	j.note = slices.DeleteFunc(j.note, func(e entry) bool {
		return j.mine(e) && !(rows.has(id{e.PID, e.Start}) && rows[e.PID].Stopped)
	})
	return j.dir.write(j.note)
}

// begin takes the lock, reads the note and finds what to act on. ok is false
// when the answer is already there.
func (c *Controller) begin(ctx context.Context, action string, k Key) (*job, func(), bool) {
	j := &job{c: c, t: target{key: k}, res: Result{Action: action}}
	no := func(reason string) (*job, func(), bool) {
		damaged := j.res.Damaged
		j.res = refused(action, reason)
		j.res.Damaged = damaged
		return j, func() {}, false
	}
	dir, err := c.openNote(true)
	if err != nil {
		return no(ReasonUnknown)
	}
	unlock, err := dir.lock()
	if err != nil {
		dir.close()
		if errors.Is(err, errBusy) {
			return no(ReasonBusy)
		}
		return no(ReasonUnknown)
	}
	release := func() { unlock(); dir.close() }
	fail := func(reason string) (*job, func(), bool) {
		release()
		return no(reason)
	}
	j.dir = dir
	j.note, err = dir.read()
	if errors.Is(err, ErrDamaged) {
		j.res.Damaged = true
		if action == ActionContinue || dir.setAside() != nil {
			return fail(ReasonUnknown)
		}
	} else if err != nil {
		return fail(ReasonUnknown)
	}
	if action == ActionContinue {
		return j, release, true
	}
	// Without the whole chain of Preen an agent above it could be stopped.
	if _, known := c.above(c.Sys.Self); !known {
		return fail(ReasonUnknown)
	}
	t, reason, sessions := c.find(ctx, k)
	j.t = t
	// What Preen paused before can be stopped whatever the log says now.
	if reason != "" && !(action == ActionStop && len(j.noted()) > 0) {
		job, r, ok := fail(reason)
		job.res.Sessions = sessions
		return job, r, ok
	}
	// A stop of what is paused needs a watcher also when nothing else was found.
	if c.Watch == nil {
		if _, err := c.watcher(); err != nil {
			return fail(ReasonUnknown)
		}
	}
	if ctx.Err() != nil {
		return fail(ReasonUnknown)
	}
	return j, release, true
}

func (j *job) spare(left []spared) {
	for _, s := range left {
		j.tally.set(s.id, s.path, OutcomeSpared, s.reason)
	}
}

// signal checks who p is and sends sig. The empty outcome says it was sent.
func (j *job) signal(p proc, sig unix.Signal) (outcome, reason string) {
	look := j.c.check
	switch {
	case sig == unix.SIGCONT && j.index(p.id) >= 0:
		look = j.c.frozen
	case sig == unix.SIGSTOP:
		p.noted = false
	}
	if outcome, reason = look(p); outcome != "" {
		return outcome, reason
	}
	switch err := send(p.pid, p.start, sig); {
	case errors.Is(err, unix.ESRCH):
		return OutcomeGone, ""
	case err != nil:
		return OutcomeFailed, ""
	}
	return "", ""
}

// freeze stops the programs, parents first, until two reads in a row find no
// new one and all that got the signal have stopped: until then a program can
// start another one. Each is in the note before its signal. What was frozen before by
// someone else is not noted.
func (j *job) freeze() {
	began, quiet := time.Now(), 0
	done := map[id]bool{}
	var sent []proc
	for round := 0; quiet < 2; round++ {
		if round >= pauseRounds || time.Since(began) > pauseTime {
			j.res.Incomplete = true
			break
		}
		if round > 0 {
			time.Sleep(roundWait)
			if err := j.c.Watch.Refresh(time.Now()); err != nil {
				j.res.Incomplete = true
				break
			}
		}
		rows, err := j.c.table()
		if err != nil {
			j.res.Incomplete = true
			break
		}
		list, left := j.c.members(j.t, j.noted(), rows, j.res.Action == ActionStop)
		j.spare(left)
		unread := slices.ContainsFunc(left, func(s spared) bool { return s.unread })
		var fresh []proc
		for _, p := range list {
			switch {
			case done[p.id]:
			case p.unread:
				// It cannot be stopped by its path; a stop ends it.
			case rows[p.pid].Stopped:
				done[p.id] = true
				if j.index(p.id) >= 0 {
					j.tally.set(p.id, p.path, OutcomePaused, "")
				}
			default:
				done[p.id] = true
				fresh = append(fresh, p)
			}
		}
		if len(fresh) == 0 && slices.ContainsFunc(sent, func(p proc) bool { return rows.has(p.id) && !rows[p.pid].Stopped }) {
			// pauseTime alone limits this wait: a round is one with a new program.
			quiet = 0
			round--
			continue
		}
		if len(fresh) == 0 {
			// What could not be read may be a program between fork and exec.
			if !unread {
				quiet++
			}
			continue
		}
		quiet = 0
		before := slices.Clone(j.note)
		now := time.Now().UTC()
		for _, p := range fresh {
			if i := j.index(p.id); i >= 0 {
				j.note[i].Path = p.path
			} else {
				j.note = append(j.note, entry{Agent: j.t.key.Agent, Session: j.t.key.Session, PID: p.pid,
					Start: p.start, Path: p.path, Depth: p.depth, Time: now})
			}
		}
		// What cannot be noted is not signalled.
		if err := j.dir.write(j.note); err != nil {
			j.note = before
			for _, p := range fresh {
				j.tally.set(p.id, p.path, OutcomeFailed, "")
			}
			j.res.Incomplete = true
			break
		}
		for _, p := range fresh {
			if outcome, reason := j.signal(p, unix.SIGSTOP); outcome != "" {
				j.tally.set(p.id, p.path, outcome, reason)
				// It exec'd since it was listed: the next round sees it anew.
				if reason == SparedChanged {
					delete(done, p.id)
				}
				continue
			}
			sent = append(sent, p)
		}
	}
	rows, err := j.c.table()
	for _, p := range sent {
		switch {
		case err != nil:
			j.tally.set(p.id, p.path, OutcomeFailed, "")
		case !rows.has(p.id):
			j.tally.set(p.id, p.path, OutcomeGone, "")
		case !rows[p.pid].Stopped:
			j.tally.set(p.id, p.path, OutcomeFailed, "")
		default:
			j.tally.set(p.id, p.path, OutcomePaused, "")
		}
	}
	if err == nil {
		_ = j.forget(rows)
	}
}

func (j *job) finish(state string) Result {
	j.tally.fill(&j.res)
	c := j.res.Counts
	acted := c.Paused + c.Continued + c.Ended + c.Forced
	changed := 0
	for _, p := range j.tally.of {
		if p.Outcome == OutcomeSpared && p.Reason == SparedChanged {
			changed++
		}
	}
	switch {
	case acted == 0 && changed > 0 && c.Still == 0 && c.Failed == 0:
		j.res.State, j.res.Reason = StateRefused, ReasonChanged
	case c.Spared > 0 || c.Failed > 0 || c.Still > 0 || j.res.Incomplete:
		j.res.State = StatePartly
	default:
		j.res.State = state
	}
	return j.res
}

// Pause freezes the agent of the session and every program it started. A
// cancel before the first signal does nothing; after it the work is finished.
func (c *Controller) Pause(ctx context.Context, k Key) Result {
	j, release, ok := c.begin(ctx, ActionPause, k)
	if !ok {
		return j.res
	}
	defer release()
	j.freeze()
	return j.finish(StatePaused)
}

// Continue lets go on what Preen paused for the session, children first.
func (c *Controller) Continue(ctx context.Context, k Key) Result {
	j, release, ok := c.begin(ctx, ActionContinue, k)
	if !ok {
		return j.res
	}
	defer release()
	list := j.noted()
	if len(list) == 0 {
		return refused(ActionContinue, ReasonNotRunning)
	}
	rows, err := c.table()
	if err != nil {
		return refused(ActionContinue, ReasonUnknown)
	}
	slices.Reverse(list)
	slices.SortStableFunc(list, func(a, b entry) int { return b.Depth - a.Depth })
	done := map[id]bool{}
	var sent []proc
	for _, e := range list {
		p := proc{id: id{e.PID, e.Start}, path: e.Path, depth: e.Depth}
		outcome, reason := c.frozen(p)
		switch {
		case outcome == OutcomeGone:
			done[p.id] = true
		case outcome == "" && !rows[p.pid].Stopped:
			// Someone else let it go on.
			done[p.id] = true
			continue
		case outcome == "":
			if outcome, reason = j.signal(p, unix.SIGCONT); outcome == "" {
				outcome, done[p.id] = OutcomeContinued, true
				sent = append(sent, p)
			}
		}
		j.tally.set(p.id, p.path, outcome, reason)
	}
	j.note = slices.DeleteFunc(j.note, func(e entry) bool { return done[id{e.PID, e.Start}] })
	if err := j.dir.write(j.note); err != nil {
		j.res.Incomplete = true
	}
	if len(sent) > 0 {
		time.Sleep(fgWait)
		if rows, err = c.table(); err == nil {
			for _, p := range sent {
				// A shell took the terminal back when the agent was frozen.
				r := rows[p.pid]
				if rows.has(p.id) && (r.Stopped || r.TTY && r.PGID != r.TPGID) {
					j.res.NeedsFg = true
				}
			}
		}
	}
	return j.finish(StateContinued)
}

// Stop ends the agent of the session and every program it started: all are
// frozen, asked to end and let go on, and what still lives is ended by force.
// Once it has begun it is finished, so that nothing stays frozen.
func (c *Controller) Stop(ctx context.Context, k Key) Result {
	j, release, ok := c.begin(ctx, ActionStop, k)
	if !ok {
		return j.res
	}
	defer release()
	j.freeze()

	asked := map[id]proc{}
	forced := map[id]bool{}
	// find gives the programs not yet in have, and notes what is left alone.
	find := func(have func(id) bool) []proc {
		_ = c.Watch.Refresh(time.Now())
		rows, err := c.table()
		if err != nil {
			return nil
		}
		list, left := c.members(j.t, j.noted(), rows, true)
		j.spare(left)
		return slices.DeleteFunc(list, func(p proc) bool { return have(p.id) })
	}
	wasAsked := func(p id) bool { _, ok := asked[p]; return ok }
	// living are those asked that have not ended.
	living := func() []proc {
		var out []proc
		for p, v := range asked {
			info, err := c.Sys.Look(p.pid)
			if err != nil || info.Exists && !info.Zombie && info.Start == p.start {
				out = append(out, v)
			}
		}
		slices.SortFunc(out, func(a, b proc) int { return a.depth - b.depth })
		return out
	}
	ask := func(list []proc) {
		var sent []proc
		for _, p := range list {
			asked[p.id] = p
			if outcome, reason := j.signal(p, unix.SIGTERM); outcome == "" {
				sent = append(sent, p)
			} else {
				j.tally.set(p.id, p.path, outcome, reason)
				if outcome == OutcomeSpared {
					delete(asked, p.id)
				}
			}
		}
		for _, p := range sent {
			j.signal(p, unix.SIGCONT)
		}
	}
	ask(find(wasAsked))
	for until := time.Now().Add(stopGrace); time.Now().Before(until); {
		more := find(wasAsked)
		ask(more)
		if len(more) == 0 && len(living()) == 0 {
			break
		}
		time.Sleep(stopPoll)
	}
	force := func(list []proc) {
		if len(list) == 0 {
			return
		}
		// A program that on the first signal started another file is the same
		// process with another path: it is read again. A change after this
		// look is still refused by the check before the signal.
		now := map[id]string{}
		if rows, err := c.table(); err == nil {
			_ = c.Watch.Refresh(time.Now())
			got, _ := c.members(j.t, j.noted(), rows, true)
			for _, p := range got {
				if !p.unread {
					now[p.id] = p.path
				}
			}
		}
		for _, p := range list {
			if path := now[p.id]; path != "" {
				p.path = path
			}
			asked[p.id] = p
			switch outcome, reason := j.signal(p, unix.SIGKILL); outcome {
			case "":
				forced[p.id] = true
			default:
				j.tally.set(p.id, p.path, outcome, reason)
			}
		}
	}
	force(append(living(), find(wasAsked)...))
	for until := time.Now().Add(stopKill); len(living()) > 0 && time.Now().Before(until); {
		time.Sleep(stopPoll)
		force(find(wasAsked))
	}
	alive := map[id]bool{}
	for _, p := range living() {
		alive[p.id] = true
	}
	for p, v := range asked {
		switch {
		case alive[p]:
			j.tally.set(p, v.path, OutcomeStill, "")
		case forced[p]:
			j.tally.set(p, v.path, OutcomeForced, "")
		default:
			j.tally.set(p, v.path, OutcomeEnded, "")
		}
	}
	// Nothing that was left alone or lives on stays frozen by Preen.
	if rows, err := c.table(); err == nil {
		for _, e := range j.noted() {
			p := proc{id: id{e.PID, e.Start}, path: e.Path, depth: e.Depth}
			if rows.has(p.id) && rows[p.pid].Stopped {
				j.signal(p, unix.SIGCONT)
			}
		}
		if rows, err = c.table(); err == nil {
			_ = j.forget(rows)
		}
	}
	return j.finish(StateStopped)
}

// Plan says what Pause or Stop would act on. Nothing is signalled or written.
func (c *Controller) Plan(ctx context.Context, action string, k Key) Result {
	j := &job{c: c, t: target{key: k}, res: Result{Action: action}}
	if dir, err := c.openNote(false); err == nil {
		j.note, err = dir.read()
		j.res.Damaged = errors.Is(err, ErrDamaged)
		dir.close()
	}
	t, reason, sessions := c.find(ctx, k)
	j.t = t
	if reason != "" && !(action == ActionStop && len(j.noted()) > 0) {
		r := refused(action, reason)
		r.Sessions = sessions
		return r
	}
	rows, err := c.table()
	if _, known := c.above(c.Sys.Self); err != nil || !known {
		return refused(action, ReasonUnknown)
	}
	list, left := c.members(t, j.noted(), rows, action == ActionStop)
	for _, p := range list {
		j.tally.set(p.id, p.path, OutcomeWill, "")
	}
	j.spare(left)
	j.tally.fill(&j.res)
	return j.res
}

// Held is one session with programs that Preen paused and that are still
// frozen.
type Held struct {
	Agent    string    `json:"agent"`
	Session  string    `json:"session"`
	Title    string    `json:"title,omitempty"`
	Project  string    `json:"project,omitempty"`
	Since    time.Time `json:"since"`
	Programs int       `json:"programs"`
	Alive    int       `json:"alive"`
}

// Held gives the paused sessions. It also takes out of the note what ended or
// was let go on by someone else, unless another engine is at work. The lock is
// taken only for that, so that a look never makes an action busy.
func (c *Controller) Held() ([]Held, error) {
	dir, err := c.openNote(false)
	if errors.Is(err, unix.ENOENT) {
		return []Held{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.close()
	note, out, kept, err := c.held(dir)
	if err != nil || len(kept) == len(note) {
		return out, err
	}
	unlock, err := dir.lock()
	if err != nil {
		return out, nil
	}
	defer unlock()
	// Read again: the holder before may have changed it.
	note, out, kept, err = c.held(dir)
	if err != nil || len(kept) == len(note) {
		return out, err
	}
	if err := dir.write(kept); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Programs = out[i].Alive
	}
	return out, nil
}

// held reads the note and sorts out what is still frozen.
func (c *Controller) held(dir noteDir) (note []entry, out []Held, kept []entry, err error) {
	out = []Held{}
	note, err = dir.read()
	if err != nil || len(note) == 0 {
		return note, out, nil, err
	}
	rows, err := c.table()
	if err != nil {
		return nil, nil, nil, err
	}
	at := map[Key]int{}
	for _, e := range note {
		p := proc{id: id{e.PID, e.Start}, path: e.Path, depth: e.Depth}
		outcome, _ := c.frozen(p)
		frozen := outcome == "" && rows[p.pid].Stopped
		if frozen {
			kept = append(kept, e)
		}
		k := Key{e.Agent, e.Session}
		i, ok := at[k]
		if !ok {
			i = len(out)
			at[k] = i
			out = append(out, Held{Agent: e.Agent, Session: e.Session, Since: e.Time})
		}
		out[i].Programs++
		if frozen {
			out[i].Alive++
		}
		if e.Time.Before(out[i].Since) {
			out[i].Since = e.Time
		}
	}
	return note, slices.DeleteFunc(out, func(h Held) bool { return h.Alive == 0 }), kept, nil
}
