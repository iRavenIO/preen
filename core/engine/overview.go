package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/overview"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/startup"
	"github.com/iRavenIO/preen/core/wallclock"
)

// The time limits of the Overview's steps. A step that
// reaches its limit ends timed-out and the next one starts. Test builds can
// shorten them (SetOverviewLimitsForTest); a release build cannot.
const (
	OverviewStorageLimit = 15 * time.Minute
	OverviewMemoryLimit  = time.Minute
	OverviewStartupLimit = 5 * time.Minute
)

// ErrUnknownStep means the Overview has no step with that id, or the step has
// already ended.
var ErrUnknownStep = errors.New("engine: no such step, or it has ended")

// OverviewControl lets a caller skip steps of a running Overview: a waiting
// step ends skipped without starting, a running one is stopped where it can be
// stopped. Make one with NewOverviewControl and pass it in OverviewOptions.
type OverviewControl struct {
	mu    sync.Mutex
	state map[string]scanner.StepState
	skip  map[string]func() // of the running steps
	pre   map[string]bool   // skipped before or while starting
}

// NewOverviewControl returns a control with no steps yet. Skip answers
// ErrUnknownStep until the Overview has started.
func NewOverviewControl() *OverviewControl {
	return &OverviewControl{state: map[string]scanner.StepState{}, skip: map[string]func(){}, pre: map[string]bool{}}
}

// Skip skips the step with the id.
func (c *OverviewControl) Skip(id string) error {
	c.mu.Lock()
	st, ok := c.state[id]
	if !ok || st.Ended() {
		c.mu.Unlock()
		return fmt.Errorf("%w: %q", ErrUnknownStep, id)
	}
	c.pre[id] = true
	f := c.skip[id]
	c.mu.Unlock()
	if f != nil {
		f()
	}
	return nil
}

func (c *OverviewControl) init(ids []string, pre []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, id := range ids {
		c.state[id] = scanner.StepWaiting
	}
	for _, id := range pre {
		c.pre[id] = true
	}
}

// skipped says whether the step was skipped before it started.
func (c *OverviewControl) skipped(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pre[id]
}

// begin registers the skip function of a step that has started. A skip that
// came in the meantime is applied at once.
func (c *OverviewControl) begin(id string, skip func()) {
	c.mu.Lock()
	c.skip[id] = skip
	again := c.pre[id]
	c.mu.Unlock()
	if again {
		skip()
	}
}

func (c *OverviewControl) update(rec scanner.StepRecord) {
	c.mu.Lock()
	c.state[rec.ID] = rec.State
	if rec.State.Ended() {
		delete(c.skip, rec.ID)
	}
	c.mu.Unlock()
}

// OverviewOptions say what to run.
type OverviewOptions struct {
	// Skip names steps to skip before they start. An unknown id is
	// ErrUnknownStep.
	Skip []string
	// Control, when set, lets the caller skip steps while the Overview runs.
	Control *OverviewControl
	// Only and Base go together. Only names the steps to
	// scan again; every other step is carried from Base, the session of an
	// earlier Overview that a plan could still be made from. A step of Only
	// that does not end done keeps its part of Base. When the scan succeeds,
	// Base is dropped and the new session takes its place.
	Only []string
	Base string
}

// overviewAux are the two steps that follow the scan steps.
var overviewAux = []string{overview.StepMemory, overview.StepStartup}

// OverviewHooks are the calls an Overview makes while it runs. Every field
// may be nil. All are called on one goroutine at a time.
type OverviewHooks struct {
	// Item gets each item as it is found.
	Item func(scanner.Item)
	// Stage is told when a module reaches a stage of its scan.
	Stage func(module, stage string)
	// Step gets the record of a step each time its state changes: first
	// waiting for every step, then running and the end state of each. The
	// figures are the result line's and are set when the step has
	// ended (they are the zero value before that).
	Step func(scanner.StepRecord, overview.Figures)
}

// OverviewResult is what an Overview made.
type OverviewResult struct {
	// Session is the scan session of the storage and Applications steps. When
	// the Overview ends without a cancel it is registered, so a plan can be made
	// from it. When it was cancelled during the scan, it is registered as
	// cancelled and a plan from it is refused. When it was cancelled during the
	// memory or startup step, it is not registered at all.
	Session *scanner.Session
	// Steps are the final records: the scan steps, then memory and startup.
	Steps   []scanner.StepRecord
	Summary overview.Summary
	// Memory and Startup are the readings of the two last steps, nil when the
	// step did not finish; MemoryErr and StartupErr say why when it failed.
	Memory     *memory.Snapshot
	MemoryErr  error
	Startup    *startup.Snapshot
	StartupErr error
	// Cancelled is true when the Overview was cancelled. The summary is then
	// empty and no plan can be made from the session.
	Cancelled bool
}

// overviewState is what the engine keeps of its Overviews.
type overviewState struct {
	mu       sync.Mutex
	sessions map[string]ovSession     // session id -> its startup snapshot and when it was made
	plans    map[string]*overviewPlan // plan id -> plan
}

// ovSession is what the engine keeps of one finished Overview.
type ovSession struct {
	snapshot string // id of the startup snapshot, "" when none
	// at is the session's end time: the oldest scan time of any of its parts.
	at time.Time
	// parts holds when each step's part was scanned; a step that is not in it
	// counts as scanned at at.
	parts map[string]time.Time
	// The readings and records of memory and startup, for an Overview that
	// carries them.
	mem      *memory.Snapshot
	memErr   error
	start    *startup.Snapshot
	startErr error
	aux      map[string]scanner.StepRecord
}

// OverviewModules lists the modules the Overview has a step for: every ready
// module in catalogue order except Files. Files is never a step of the Overview,
// also when it is ready: it walks the person's whole home and offers their own
// documents, one by one, with checks of their own, and the Overview's plan has no
// scope for it.
func (e *Engine) OverviewModules() []string {
	var mods []string
	for _, m := range e.cat.Modules() {
		// Privacy removes traces, not space, and a plug-in is chosen on its own: no
		// Overview scans or counts either.
		if m.ID == scanner.FilesModule || m.ID == scanner.PrivacyModule || m.ID == scanner.ExtensionsModule {
			continue
		}
		mods = append(mods, m.ID)
	}
	return mods
}

// pruneOverview drops the Overview sessions and plans older than twice the
// scan TTL. A plan that old is long expired, and so is its session.
func (e *Engine) pruneOverview() {
	now := e.now()
	limit := 2 * plan.ScanTTL
	e.ov.mu.Lock()
	defer e.ov.mu.Unlock()
	for id, s := range e.ov.sessions {
		if wallclock.Stale(now, s.at, limit) {
			delete(e.ov.sessions, id)
		}
	}
	for id, p := range e.ov.plans {
		if wallclock.Stale(now, p.created, limit) {
			delete(e.ov.plans, id)
		}
	}
}

// Overview runs the steps of the Overview: every ready module in
// catalogue order as one scan session, then memory, then startup, and sums
// what they found. It removes nothing. A module that a run is working on is
// not scanned and its step ends busy. A step that fails, times out or is
// skipped is recorded and the next one runs. Cancelling ctx ends the whole
// Overview; the result then has Cancelled set and the error is ctx.Err().
func (e *Engine) Overview(ctx context.Context, opts OverviewOptions, hooks OverviewHooks) (*OverviewResult, error) {
	mods := e.OverviewModules()
	ids := append(append([]string{}, mods...), overview.StepMemory, overview.StepStartup)
	// The base is looked at before anything is pruned or scanned, with the
	// checks a plan makes.
	if err := checkOnlyShape(opts, ids); err != nil {
		return nil, err
	}
	var (
		base *scanner.Session
		bov  ovSession
	)
	if opts.Base != "" {
		var err error
		if base, bov, err = e.overviewBase(opts.Base); err != nil {
			return nil, err
		}
	}
	only := map[string]bool{}
	for _, id := range opts.Only {
		only[id] = true
	}
	// scanned says whether the step is scanned; a step that is not is carried.
	scanned := func(id string) bool { return base == nil || only[id] }
	e.pruneOverview()
	known := map[string]bool{}
	for _, id := range ids {
		known[id] = true
	}
	for _, id := range opts.Skip {
		if !known[id] {
			return nil, fmt.Errorf("%w: %q", ErrUnknownStep, id)
		}
	}
	ctl := opts.Control
	if ctl == nil {
		ctl = NewOverviewControl()
	}
	ctl.init(ids, opts.Skip)
	storageLimit, memLimit, startLimit := overviewLimits()

	// The Overview counts as a scan of every module it covers. A carried module
	// is held too, because a run would remove items the scan carries. A module
	// that a run is working on is busy and is not scanned.
	steps := make([]scanner.Step, 0, len(mods))
	var held []string
	e.mu.Lock()
	for _, m := range mods {
		st := scanner.Step{Module: m, Limit: storageLimit}
		if !scanned(m) {
			st.Carry = true
			if !(e.busy && e.running[m]) {
				e.scanning[m]++
				held = append(held, m)
			}
		} else if e.busy && e.running[m] {
			st.Busy = true
		} else {
			e.scanning[m]++
		}
		steps = append(steps, st)
	}
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		for _, st := range steps {
			if st.Busy || st.Carry {
				continue
			}
			if e.scanning[st.Module]--; e.scanning[st.Module] <= 0 {
				delete(e.scanning, st.Module)
			}
		}
		for _, m := range held {
			if e.scanning[m]--; e.scanning[m] <= 0 {
				delete(e.scanning, m)
			}
		}
		e.mu.Unlock()
	}()

	var (
		pubMu    sync.Mutex
		auxRecs  = map[string]scanner.StepRecord{}
		firsts   = map[string]bool{}
		auxFirst bool
	)
	groupModules := map[string]string{}
	for _, m := range e.cat.AllModules() {
		for _, g := range m.Groups {
			groupModules[g.ID] = m.ID
		}
	}
	var live *scanner.Session
	figuresOf := func(rec scanner.StepRecord, mem *memory.Snapshot, memErr error, st *startup.Snapshot, stErr error) overview.Figures {
		in := overview.Input{GroupModules: groupModules, Steps: []scanner.StepRecord{rec},
			Memory: mem, MemoryErr: memErr, Startup: st, StartupErr: stErr, Now: e.now()}
		if live != nil {
			in.Items, in.Groups, in.Notes = live.Items(), live.Groups(), live.Notes()
		}
		return overview.StepFigures(in, rec.ID)
	}
	publish := func(rec scanner.StepRecord, fig overview.Figures) {
		ctl.update(rec)
		if hooks.Step != nil {
			hooks.Step(rec, fig)
		}
	}
	publishAux := func(rec scanner.StepRecord, mem *memory.Snapshot, memErr error, st *startup.Snapshot, stErr error) {
		pubMu.Lock()
		auxRecs[rec.ID] = rec
		pubMu.Unlock()
		var fig overview.Figures
		if rec.State.Ended() {
			fig = figuresOf(rec, mem, memErr, st, stErr)
		}
		publish(rec, fig)
	}
	// late holds the end events of scanned steps of a scan on a base that did
	// not end done. Such a step falls back to the base's part when the scan
	// ends, so its figures are counted then, from the items the session holds.
	var late []scanner.StepRecord
	stepHook := func(rec scanner.StepRecord) {
		var fig overview.Figures
		deferred := false
		if rec.State.Ended() && rec.State != scanner.StepBusy {
			if base != nil && rec.State != scanner.StepDone && scanned(rec.ID) {
				deferred = true
			} else {
				fig = figuresOf(rec, nil, nil, nil, nil)
			}
		}
		if deferred {
			late = append(late, rec)
			ctl.update(rec)
		} else {
			publish(rec, fig)
		}
		// Once every scan step has been announced, announce the two last ones.
		if !auxFirst {
			firsts[rec.ID] = true
			if len(firsts) == len(steps) {
				auxFirst = true
				publishAux(scanner.StepRecord{ID: overview.StepMemory, State: scanner.StepWaiting}, nil, nil, nil, nil)
				publishAux(scanner.StepRecord{ID: overview.StepStartup, State: scanner.StepWaiting}, nil, nil, nil, nil)
			}
		}
	}

	res := &OverviewResult{}
	var carry *scanner.Carry
	if base != nil {
		carry = &scanner.Carry{Base: base}
	}
	sess, err := e.scanner.ScanStepsCarry(ctx, steps, carry, hooks.Item, scanner.StepHooks{
		Session: func(s *scanner.Session) { live = s },
		Stage:   hooks.Stage,
		Skip:    ctl.skipped,
		Begin:   ctl.begin,
		Step:    stepHook,
	})
	// The end events held back go out now, counted from the final session.
	for _, rec := range late {
		var fig overview.Figures
		if sess != nil {
			fig = figuresOf(rec, nil, nil, nil, nil)
		}
		if hooks.Step != nil {
			hooks.Step(rec, fig)
		}
	}
	if sess == nil {
		return nil, err
	}
	res.Session = sess
	if sess.State() == scanner.Failed {
		return res, err
	}
	cancelRest := func(ids ...string) {
		for _, id := range ids {
			rec := auxRecs[id]
			if !rec.State.Ended() {
				publishAux(scanner.StepRecord{ID: id, State: scanner.StepCancelled, Ended: e.now()}, nil, nil, nil, nil)
			}
		}
	}
	if sess.State() == scanner.Cancelled {
		cancelRest(overview.StepMemory, overview.StepStartup)
		res.Cancelled = true
		res.Steps = e.finalSteps(sess, auxRecs)
		e.sessions.Add(sess)
		return res, ctx.Err()
	}

	// Memory, then startup. Each is read in a goroutine, so that its limit and
	// a skip end the step even where the system call itself cannot be stopped.
	memTake := e.seams.memTake
	if memTake == nil {
		memTake = memory.Take
	}
	startTake := e.seams.startTake
	if startTake == nil {
		startTake = startup.Take
	}
	auxPublish := func(rec scanner.StepRecord, v any, err error) {
		mem, _ := v.(*memory.Snapshot)
		st, _ := v.(*startup.Snapshot)
		var memErr, stErr error
		if rec.ID == overview.StepMemory {
			memErr = err
		} else {
			stErr = err
		}
		publishAux(rec, mem, memErr, st, stErr)
	}
	// fell holds the steps of Only whose part of the base is kept because they
	// did not end done.
	fell := map[string]bool{}
	// A carried memory or startup step is published, with the base's record, in
	// its place: after the scan steps, memory before startup.
	publishCarried := func(id string) {
		rec, ok := bov.aux[id]
		if !ok {
			rec = scanner.StepRecord{ID: id, State: scanner.StepSkipped}
		}
		publishAux(rec, bov.mem, bov.memErr, bov.start, bov.startErr)
	}
	if !scanned(overview.StepMemory) {
		publishCarried(overview.StepMemory)
	} else {
		mv, merr := e.runAux(ctx, ctl, overview.StepMemory, memLimit, auxPublish, func(c context.Context) (any, error) {
			return memTake(c)
		})
		res.MemoryErr = merr
		if s, ok := mv.(*memory.Snapshot); ok {
			res.Memory = s
		}
	}
	if base != nil && (!scanned(overview.StepMemory) || auxRecs[overview.StepMemory].State != scanner.StepDone) {
		fell[overview.StepMemory] = scanned(overview.StepMemory)
		res.Memory, res.MemoryErr = bov.mem, bov.memErr
	}
	if ctx.Err() != nil {
		cancelRest(overview.StepMemory, overview.StepStartup)
		res.Cancelled, res.Memory = true, nil
		res.Steps = e.finalSteps(sess, auxRecs)
		return res, ctx.Err()
	}
	if !scanned(overview.StepStartup) {
		publishCarried(overview.StepStartup)
	} else {
		sv, serr := e.runAux(ctx, ctl, overview.StepStartup, startLimit, auxPublish, func(c context.Context) (any, error) {
			return startTake(c)
		})
		res.StartupErr = serr
		if s, ok := sv.(*startup.Snapshot); ok {
			res.Startup = s
		}
	}
	if base != nil && (!scanned(overview.StepStartup) || auxRecs[overview.StepStartup].State != scanner.StepDone) {
		fell[overview.StepStartup] = scanned(overview.StepStartup)
		res.Startup, res.StartupErr = bov.start, bov.startErr
	}
	if ctx.Err() != nil {
		cancelRest(overview.StepStartup)
		res.Cancelled, res.Memory, res.Startup = true, nil, nil
		res.Steps = e.finalSteps(sess, auxRecs)
		return res, ctx.Err()
	}

	res.Steps = e.finalSteps(sess, auxRecs)
	res.Summary = overview.Summarize(overview.Input{
		Items: sess.Items(), Groups: sess.Groups(), Notes: sess.Notes(), GroupModules: groupModules,
		Steps:  res.Steps,
		Memory: res.Memory, MemoryErr: res.MemoryErr, Startup: res.Startup, StartupErr: res.StartupErr,
		Now: e.now().UTC(),
		Protected: func(id string) bool {
			_, ok := e.cat.ProtectedApp(id)
			return ok
		},
	})
	snapID := ""
	if res.Startup != nil {
		snapID = res.Startup.ID
	}
	// When each part was scanned: a carried part keeps the base's time, so the
	// session's time, which a plan judges, is that of its oldest part.
	parts := sess.PartTimes()
	for _, m := range mods {
		if _, ok := parts[m]; !ok {
			parts[m] = sess.EndedAt()
		}
	}
	for _, id := range overviewAux {
		if _, ok := fell[id]; ok {
			parts[id] = bov.partTime(id)
			sess.Backdate(parts[id])
		} else {
			parts[id] = auxRecs[id].Ended
		}
	}
	aux := map[string]scanner.StepRecord{}
	for _, id := range overviewAux {
		if _, ok := fell[id]; ok && !fell[id] {
			aux[id] = bov.aux[id] // carried as it was
			continue
		}
		aux[id] = auxRecs[id]
	}
	// The session becomes known to plans only now that every step is over.
	e.sessions.Add(sess)
	e.ov.mu.Lock()
	if e.ov.sessions == nil {
		e.ov.sessions = map[string]ovSession{}
	}
	e.ov.sessions[sess.ID()] = ovSession{snapshot: snapID, at: sess.EndedAt(), parts: parts,
		mem: res.Memory, memErr: res.MemoryErr, start: res.Startup, startErr: res.StartupErr, aux: aux}
	e.ov.mu.Unlock()
	if base != nil {
		// The new session takes the base's place.
		e.dropOverviewBase(base.ID())
	}
	return res, nil
}

// finalSteps joins the records of the scan with those of memory and startup.
func (e *Engine) finalSteps(sess *scanner.Session, aux map[string]scanner.StepRecord) []scanner.StepRecord {
	out := sess.Steps()
	for _, id := range []string{overview.StepMemory, overview.StepStartup} {
		if r, ok := aux[id]; ok {
			out = append(out, r)
		}
	}
	return out
}

var (
	errAuxLimit   = errors.New("engine: step limit reached")
	errAuxSkipped = errors.New("engine: step skipped")
)

// runAux runs one of the two last steps and records how it ended. fn runs in
// its own goroutine: when the step's limit or a skip comes first, the step
// ends at once and what fn returns later is dropped. The value and the error
// of fn come back only when the step is done or failed.
func (e *Engine) runAux(parent context.Context, ctl *OverviewControl, id string, limit time.Duration,
	publish func(scanner.StepRecord, any, error), fn func(context.Context) (any, error)) (any, error) {
	rec := scanner.StepRecord{ID: id}
	end := func(state scanner.StepState, v any, err error) {
		rec.State, rec.Err, rec.Ended = state, err, e.now()
		publish(rec, v, err)
	}
	if parent.Err() != nil {
		end(scanner.StepCancelled, nil, nil)
		return nil, nil
	}
	if ctl.skipped(id) {
		end(scanner.StepSkipped, nil, nil)
		return nil, nil
	}
	sctx, cancelCause := context.WithCancelCause(parent)
	defer cancelCause(nil)
	cancelTimer := func() {}
	if limit > 0 {
		sctx, cancelTimer = context.WithTimeoutCause(sctx, limit, errAuxLimit)
	}
	defer cancelTimer()

	rec.State, rec.Started = scanner.StepRunning, e.now()
	publish(rec, nil, nil)
	ctl.begin(id, func() { cancelCause(errAuxSkipped) })

	type answer struct {
		v   any
		err error
	}
	done := make(chan answer, 1)
	go func() {
		v, err := fn(sctx)
		done <- answer{v, err}
	}()
	var a answer
	select {
	case a = <-done:
	case <-sctx.Done():
		// The step is cut short; what fn returns later is dropped.
		a.err = sctx.Err()
	}
	switch {
	case parent.Err() != nil:
		end(scanner.StepCancelled, nil, nil)
		return nil, nil
	case sctx.Err() != nil:
		state := scanner.StepSkipped
		if errors.Is(context.Cause(sctx), errAuxLimit) {
			state = scanner.StepTimedOut
		}
		end(state, nil, nil)
		return nil, nil
	case a.err != nil:
		end(scanner.StepFailed, nil, a.err)
		return nil, a.err
	}
	end(scanner.StepDone, a.v, nil)
	return a.v, nil
}
