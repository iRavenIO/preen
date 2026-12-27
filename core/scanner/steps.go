package scanner

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
)

// aiModelsModule is the module whose items the stored-twice check looks at.
const aiModelsModule = "ai-models"

// StepState is where one step of a step-mode scan stands.
type StepState string

// Step states. A step is waiting until it starts, runs, and then ends in one
// of done, failed, timed-out, skipped or cancelled. Busy is for a module that
// was not scanned because a run of it was going on.
const (
	StepWaiting   StepState = "waiting"
	StepRunning   StepState = "running"
	StepDone      StepState = "done"
	StepFailed    StepState = "failed"
	StepTimedOut  StepState = "timed-out"
	StepSkipped   StepState = "skipped"
	StepBusy      StepState = "busy"
	StepCancelled StepState = "cancelled"
)

// Ended reports whether the state is one a step does not leave.
func (s StepState) Ended() bool {
	switch s {
	case StepDone, StepFailed, StepTimedOut, StepSkipped, StepBusy, StepCancelled:
		return true
	}
	return false
}

// Step is one step of a step-mode scan: one module.
type Step struct {
	// Module is the module the step scans. It is also the step's id.
	Module string
	// Limit ends the step when it runs this long. Zero means no limit.
	Limit time.Duration
	// Busy says the module is not to be scanned, because a run of it is going
	// on. The step is recorded as busy and the module is not part of the
	// session.
	Busy bool
	// Carry says the step is not scanned: its part is taken from the base
	// session of ScanStepsCarry.
	Carry bool
}

// StepRecord is what a session keeps of one step.
type StepRecord struct {
	ID      string
	State   StepState
	Started time.Time // zero until the step starts
	Ended   time.Time // zero until the step ends
	// Err is why the step failed. It is nil in every other state.
	Err error
	// Items and Bytes count the items the step offered and their counted size
	// (Item.CountedSize), live while it runs.
	Items int
	Bytes int64
}

// StepHooks are the calls a step-mode scan makes. Every field may be nil. All
// of them are called on the goroutine that scans, except the function that
// Begin hands over, which may be called from any goroutine.
type StepHooks struct {
	// Stage is called as a module's scan moves from one stage to the next, as
	// the stage hook of ScanStaged is.
	Stage func(module, stage string)
	// Skip is asked just before a waiting step would start. When it returns
	// true the step ends as skipped and nothing is scanned for it.
	Skip func(id string) bool
	// Begin is called when a step starts. The function it receives ends that
	// step as skipped; after the step has ended it does nothing.
	Begin func(id string, skip func())
	// Session is called once with the session, before the first step event, so
	// that a caller can read what the scan has found so far while it runs.
	Session func(*Session)
	// Step is called with the record of a step each time its state changes:
	// first waiting for every step in order, then running and the end state of
	// each step as it comes. A busy step is published once, as busy, and never
	// as waiting; its Ended stays zero. Every other step gets exactly one end
	// event, also when the scan is cancelled (its waiting steps end cancelled).
	Step func(StepRecord)
}

var (
	errStepLimit   = errors.New("scanner: step limit reached")
	errStepSkipped = errors.New("scanner: step skipped")
)

// afterStepWork is a seam for tests. It is called inside a step, after the
// step's module has been scanned without error and while the step's context is
// still the one that carries its limit and its skip. An error it returns
// ends the step as the scan's own error would. Only tests set it; nothing
// outside the package can.
var afterStepWork func(ctx context.Context, module string) error

// ScanSteps scans the modules of steps one at a time, in the order given, in
// one session. For each module it does, in this order: the walked entries,
// the listed entries (their lists start with the step), the found entries,
// the app matching for the applications module and the notes of that module.
// Which module owns a path does not change: that is decided by the
// catalogue's claims and by the modules the session covers, not by which step
// ran first.
//
// Each step runs under its own context with the step's limit. A step that
// reaches its limit, is skipped or fails is recorded with that state, a
// step-stopped note says that what it had not reached is not listed, what it
// found before stays in the session, and the next step runs. Cancelling ctx
// ends the whole scan as Cancelled. A session that was not cancelled ends
// Finished, also when some steps failed. Setup that fails before the first
// step (the home folder, the path checker) fails every step and the session.
//
// An unknown module, or no step at all, is an error before anything is
// walked, and no session is returned.
func (sc *Scanner) ScanSteps(ctx context.Context, steps []Step, emit func(Item), hooks StepHooks) (*Session, error) {
	return sc.ScanStepsCarry(ctx, steps, nil, emit, hooks)
}

func (sc *Scanner) scanSteps(ctx context.Context, steps []Step, carry *Carry, emit func(Item), hooks StepHooks) (*Session, error) {
	if sc.Catalogue == nil {
		return nil, errors.New("scanner: no catalogue")
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("%w: no module named", ErrUnknownModule)
	}
	var list []Step
	var mods []string
	var entries []catalogue.Entry
	byModule := map[string][]catalogue.Entry{}
	seen := map[string]bool{}
	for _, st := range steps {
		if seen[st.Module] {
			continue
		}
		seen[st.Module] = true
		es := sc.Catalogue.Module(st.Module)
		if len(es) == 0 && !sc.isAppsModule(st.Module) && !sc.isFilesModule(st.Module) {
			return nil, fmt.Errorf("%w: %q", ErrUnknownModule, st.Module)
		}
		list = append(list, st)
		if st.Busy {
			continue
		}
		if st.Carry {
			// The groups of a carried module that the base covered are the
			// session's too, in the order a full scan gives them.
			if carry.Base.hasModule(st.Module) {
				mods = append(mods, st.Module)
				entries = append(entries, es...)
			}
			continue
		}
		mods = append(mods, st.Module)
		entries = append(entries, es...)
		byModule[st.Module] = append([]catalogue.Entry(nil), es...)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	for _, es := range byModule {
		sort.Slice(es, func(i, j int) bool { return es[i].ID < es[j].ID })
	}

	sess := newSession(mods, entries)
	scanned := map[string]bool{}
	carriedApps := false
	for _, st := range list {
		switch {
		case st.Busy:
		case st.Carry:
			carriedApps = carriedApps || st.Module == appsModule && carry.Base.hasModule(appsModule)
		default:
			scanned[st.Module] = true
		}
	}
	if scanned[appsModule] || carriedApps {
		sess.addGroup(GroupInstalledApps, RulePart, apps.RuleBundle)
		sess.addGroup(GroupLeftovers, RuleLeftover)
	}
	stage := hooks.Stage
	if stage == nil {
		stage = sc.Stage
	}
	r := &run{sc: sc, ctx: ctx, sess: sess, emit: emit, stage: stage, unowned: map[string]bool{}, cat: sc.Catalogue, scanned: scanned,
		seen: map[string]bool{}, notes: map[RuleNote]bool{}, comps: map[string]catalogue.Pattern{},
		modelDigests: map[string][]string{}}
	if scanned[FilesModule] {
		sess.addGroup(GroupLargeOld, RuleLargeOld)
		r.filesOpts, _ = FilesOptions{}.withDefaults()
	}

	if hooks.Session != nil {
		hooks.Session(sess)
	}
	publish := func(rec StepRecord) {
		if hooks.Step != nil {
			hooks.Step(rec)
		}
	}
	for _, st := range list {
		state := StepWaiting
		if st.Busy {
			state = StepBusy
		}
		publish(sess.addStep(StepRecord{ID: st.Module, State: state}))
	}

	var err error
	state := Finished
	if err = r.begin(); err != nil {
		state = Failed
		for _, st := range list {
			if st.Busy {
				continue
			}
			publish(sess.setStep(st.Module, func(rec *StepRecord) {
				rec.State, rec.Err, rec.Ended = StepFailed, err, sc.now()
			}))
		}
		sess.end(state, sc.now())
		return sess, err
	}

	// The base's part of each carried step is read now, so that the scanned
	// steps know which paths it holds. It is sent after them.
	var k *carrier
	if carry != nil {
		k = newCarrier(r, carry)
		for _, st := range list {
			if st.Carry {
				k.prepare(st.Module)
			}
		}
	}

run:
	for _, st := range list {
		if st.Busy || st.Carry {
			continue
		}
		if cerr := ctx.Err(); cerr != nil {
			break
		}
		id := st.Module
		if hooks.Skip != nil && hooks.Skip(id) {
			r.unowned[id] = true
			r.stopped(id, StepSkipped)
			publish(sess.setStep(id, func(rec *StepRecord) { rec.State, rec.Ended = StepSkipped, sc.now() }))
			continue
		}
		switch r.runStep(st, byModule[id], hooks, publish) {
		case StepCancelled:
			break run
		}
	}
	if ctx.Err() != nil {
		state, err = Cancelled, ctx.Err()
		// Each step gets one end event: the ones that never started end here.
		for _, rec := range sess.Steps() {
			if rec.State == StepWaiting {
				publish(sess.setStep(rec.ID, func(rec *StepRecord) { rec.State, rec.Ended = StepCancelled, sc.now() }))
			}
		}
	}
	end := sc.now()
	if k != nil && state == Finished {
		// A scanned step that did not end done keeps its part of the base; it
		// sends nothing more.
		for _, rec := range sess.Steps() {
			if !k.isCarried(rec.ID, list) && rec.State != StepDone {
				k.fallBack(rec.ID)
			}
		}
		k.dedupe()
		for _, st := range list {
			if !st.Carry && !k.fellBack[st.Module] {
				sess.setPart(st.Module, end)
			}
		}
		// Then each carried step in order: its items, then its step event. An
		// item dedupe left out is never sent.
		for _, st := range list {
			if st.Carry {
				publish(k.send(st.Module))
			}
		}
	}
	sess.end(state, end)
	if k != nil {
		for _, at := range sess.PartTimes() {
			sess.Backdate(at)
		}
	}
	return sess, err
}

// runStep runs one step and records how it ended. It returns StepCancelled
// when the parent context ended, and the end state otherwise.
//
// The limit and the skip work only where the scan looks at the context: between
// directory reads and entries in fsx Measure, between items and bundles, and in
// the app index build. Some calls cannot be interrupted and run to their end
// first: one getattrlistbulk call inside a single huge folder, the Spotlight
// last-opened lookup of each bundle (MDItemCopyAttribute), the process snapshot
// of the owner check and of the app index (procs.Snapshot), and the Spotlight
// lookup of a file item. A step can therefore end later than its limit.
func (r *run) runStep(st Step, entries []catalogue.Entry, hooks StepHooks, publish func(StepRecord)) StepState {
	id := st.Module
	parent := r.ctx
	defer func() { r.ctx = parent; r.onItem = nil }()

	sctx, cancelCause := context.WithCancelCause(parent)
	defer cancelCause(nil)
	if st.Limit > 0 {
		var cancelTimer context.CancelFunc
		sctx, cancelTimer = context.WithTimeoutCause(sctx, st.Limit, errStepLimit)
		defer cancelTimer()
	}
	r.ctx = sctx
	r.onItem = func(it Item) { r.sess.countStep(id, it.CountedSize()) }

	publish(r.sess.setStep(id, func(rec *StepRecord) { rec.State, rec.Started = StepRunning, r.sc.now() }))
	if hooks.Begin != nil {
		hooks.Begin(id, func() { cancelCause(errStepSkipped) })
	}

	err := r.stepScan(id, entries)

	end := func(state StepState, serr error) StepState {
		publish(r.sess.setStep(id, func(rec *StepRecord) { rec.State, rec.Err, rec.Ended = state, serr, r.sc.now() }))
		return state
	}
	if parent.Err() != nil {
		return end(StepCancelled, nil)
	}
	if sctx.Err() != nil {
		state := StepSkipped
		if errors.Is(context.Cause(sctx), errStepLimit) {
			state = StepTimedOut
		}
		r.unowned[id] = true
		r.stopped(id, state)
		return end(state, nil)
	}
	if err != nil {
		r.unowned[id] = true
		r.stopped(id, StepFailed)
		return end(StepFailed, err)
	}
	return end(StepDone, nil)
}

// stepScan is the work of one step.
func (r *run) stepScan(module string, entries []catalogue.Entry) error {
	if err := r.scanSet(entries, module); err != nil {
		return err
	}
	if afterStepWork != nil {
		return afterStepWork(r.ctx, module)
	}
	return nil
}

// stopped adds the note that a step ended before it had looked at everything.
func (r *run) stopped(module string, state StepState) {
	r.addNote(RuleNote{RuleID: module, Reason: ReasonStepStopped, Detail: string(state)})
}
