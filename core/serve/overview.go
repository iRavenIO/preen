package serve

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/overview"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/startup"
)

// Codes of the Overview.
const (
	codeNotOverview = "not-overview-session"
	codeStepFailed  = "step-failed"
)

// scopeOverview is the one scope a plan request may name: the four storage
// modules and the broken startup rows of the Overview.
const scopeOverview = "overview"

// overviewEngine is the part of *engine.Engine that the Overview needs. A
// stand-in that has no Overview does not offer the capability.
type overviewEngine interface {
	Overview(ctx context.Context, opts engine.OverviewOptions, hooks engine.OverviewHooks) (*engine.OverviewResult, error)
	PlanOverview(req engine.OverviewPlanRequest) (*engine.OverviewPlan, error)
	IsOverviewPlan(id string) bool
	ExecuteOverview(ctx context.Context, planID string, dryRun bool, opts engine.OverviewRunOptions,
		emit func(executor.Result), emitRow func(engine.StartupOutcome)) (engine.OverviewOutcome, error)
}

// startupPlanBody is the startup part of a plan request: the snapshot the rows
// are from, their ids and the number of them the person was shown.
type startupPlanBody struct {
	Snapshot string   `json:"snapshot"`
	Rows     []string `json:"rows"`
	Count    int      `json:"count"`
}

// stepBody is a step as the stream and the summary report it. Index counts
// from 1.
type stepBody struct {
	Step    string            `json:"step"`
	Title   string            `json:"title"`
	Index   int               `json:"index"`
	Count   int               `json:"count"`
	State   scanner.StepState `json:"state"`
	Started *string           `json:"started"`
	Ended   *string           `json:"ended"`
	Figures *overview.Figures `json:"figures,omitempty"`
	Error   *errorBody        `json:"error,omitempty"`
}

type stepEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	stepBody
}

// overviewDoneBody is the Overview part of scan_done.
type overviewDoneBody struct {
	Steps   []stepBody       `json:"steps"`
	Summary overview.Summary `json:"summary"`
	Startup *startupBody     `json:"startup,omitempty"`
	// System counts the items that the root helper found, when it took part. They
	// are worth a look and are never ticked in advance, so the engine's own
	// figures (ready, look) do not hold them.
	System *systemBody `json:"system,omitempty"`
}

// systemBody is the number and size on disk of the system items of an Overview.
type systemBody struct {
	Items int   `json:"items"`
	Size  int64 `json:"size"`
}

// overviewModuler is an Overview engine that says which modules it scans.
type overviewModuler interface {
	OverviewModules() []string
}

// startupBody is the startup snapshot the Overview took, as the startup event
// carries it.
type startupBody struct {
	Snapshot string           `json:"snapshot"`
	Taken    string           `json:"taken"`
	Rows     []startupRowBody `json:"rows"`
	Notes    startupNotesBody `json:"notes"`
}

func startupBodyOf(snap *startup.Snapshot) *startupBody {
	if snap == nil {
		return nil
	}
	b := &startupBody{Snapshot: snap.ID, Taken: snap.Taken.UTC().Format(time.RFC3339), Rows: []startupRowBody{},
		Notes: startupNotesBody{
			AppleJobs: snap.Notes.AppleJobs, AppleJobsKnown: snap.Notes.AppleJobsKnown,
			StaleOverrides: snap.Notes.StaleOverrides, StaleKnown: snap.Notes.StaleKnown,
			OpenAtLogin: snap.Notes.OpenAtLogin, IndexIncomplete: snap.Notes.IndexIncomplete,
			LoginRecordsUnread: snap.Notes.LoginRecordsUnread, Lines: snap.Notes.Lines,
		}}
	for _, r := range snap.Rows {
		b.Rows = append(b.Rows, startupRowOf(r))
	}
	return b
}

// planStartupBody is the startup part of plan_ready for an Overview plan: the
// rows the plan holds and the rows it left out, with the reason.
type planStartupBody struct {
	Accepted []acceptedRowBody `json:"accepted"`
	Rejected []rejectedRowBody `json:"rejected"`
}

type acceptedRowBody struct {
	Snapshot string `json:"snapshot"`
	Row      string `json:"row"`
	Label    string `json:"label"`
	Name     string `json:"name"`
	Program  string `json:"program,omitempty"`
}

type rejectedRowBody struct {
	Row    string `json:"row"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

// startupResultEvent is the outcome of one startup row of a run of the
// Overview's plan. State is the state of the remove action: done, refused or
// failed.
type startupResultEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Snapshot  string `json:"snapshot"`
	Row       string `json:"row"`
	Label     string `json:"label"`
	State     string `json:"state"`
	Reason    string `json:"reason,omitempty"`
	Detail    string `json:"detail,omitempty"`
	DryRun    bool   `json:"dry_run"`
	TrashedTo string `json:"trashed_to,omitempty"`
	// Would lists, for a dry run, what would be done in order, as the startup
	// change event does.
	Would []string `json:"would,omitempty"`
}

// startupTotalsBody counts the rows of a run by what became of them. A real run
// counts Removed; a dry run counts WouldRemove and never Removed. NotRun counts
// the rows the run never reached (the state "not-run" of a startup_result).
type startupTotalsBody struct {
	Removed     int `json:"removed"`
	WouldRemove int `json:"would_remove"`
	Refused     int `json:"refused"`
	Failed      int `json:"failed"`
	NotRun      int `json:"not_run"`
}

// stateWould is the state of a startup_result of a dry run for a row that the
// real run would remove. A dry run never reports "done", so that a client
// cannot mistake a row it did not remove for a removed one by state alone.
// (A storage result of a dry run keeps its state and sets dry_run; the startup
// rows go further and change the state as well.)
const stateWould = "would"

// stateNotRun is the state of a startup_result for a row the run did not reach;
// its reason is cancelled or log-failed.
const stateNotRun = "not-run"

func (s *server) overviewEngine() (overviewEngine, bool) {
	oe, ok := s.eng.(overviewEngine)
	return oe, ok
}

func fmtTime(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	v := t.UTC().Format(time.RFC3339)
	return &v
}

// stepTitle is the name of a step: the module's title, or Memory or Startup.
func (s *server) stepTitle(id string) string {
	switch id {
	case overview.StepMemory:
		return "Memory"
	case overview.StepStartup:
		return "Startup"
	}
	for _, m := range s.eng.Catalogue().AllModules() {
		if m.ID == id {
			return m.Title
		}
	}
	return id
}

func (s *server) stepBodyOf(rec scanner.StepRecord, index, count int, fig *overview.Figures) stepBody {
	b := stepBody{Step: rec.ID, Title: s.stepTitle(rec.ID), Index: index, Count: count, State: rec.State,
		Started: fmtTime(rec.Started), Ended: fmtTime(rec.Ended), Figures: fig}
	if rec.Err != nil {
		b.Error = &errorBody{Code: codeStepFailed, Message: rec.Err.Error()}
	}
	return b
}

// doOverview runs the Overview as a scan request: the step events, the items,
// the progress of the running step, and scan_done with the summary.
func (s *server) doOverview(ctx context.Context, req request, oe overviewEngine, ctl *engine.OverviewControl) {
	id := req.RequestID
	var (
		mu       sync.Mutex
		items    int
		bytesSum int64
		lastProg time.Time
		stepNow  string
		stepCnt  int
		stepSum  int64
		order    = map[string]int{}
	)
	progress := func(stage string) {
		mu.Lock()
		ev := progressEvent{Type: "progress", RequestID: id, Items: items, Bytes: bytesSum, Stage: stage}
		if stepNow != "" {
			n, b := stepCnt, stepSum
			ev.Step, ev.StepItems, ev.StepBytes = stepNow, &n, &b
		}
		mu.Unlock()
		s.send(ev)
	}
	var rs *rootScan
	// tick counts one item of the root helper in the totals of the progress.
	tick := func(size int64) {
		mu.Lock()
		items++
		bytesSum += size
		due := lastProg.IsZero() || s.now().Sub(lastProg) >= progressEvery
		if due {
			lastProg = s.now()
		}
		mu.Unlock()
		if due {
			progress("")
		}
	}
	// The modules of the Overview that have system entries go to the helper at
	// the same time, when it is ready. A module skipped by name is left out.
	var rootMods []string
	if om, ok := oe.(overviewModuler); ok {
		var mods []string
		for _, m := range om.OverviewModules() {
			// A scan of some parts still asks the helper for every module: the
			// root part of a carried step is not carried (its ids belong to the
			// base's root session), so it is scanned again.
			if !containsString(req.Skip, m) {
				mods = append(mods, m)
			}
		}
		rootMods = s.rootModules(mods)
	}
	if len(rootMods) > 0 && s.relay.ready() {
		rs = s.startRootScan(id, rootMods, tick)
	}
	var sawNeedsHelper atomic.Bool
	hooks := engine.OverviewHooks{
		Item: func(it scanner.Item) {
			body := s.itemOf(it)
			if body.NeedsHelper {
				sawNeedsHelper.Store(true)
			}
			if rs.personItem(it, body) {
				return
			}
			s.send(itemEvent{Type: "item", RequestID: id, Item: body})
			mu.Lock()
			items++
			bytesSum += it.CountedSize()
			stepCnt++
			stepSum += it.CountedSize()
			due := lastProg.IsZero() || s.now().Sub(lastProg) >= progressEvery
			if due {
				lastProg = s.now()
			}
			mu.Unlock()
			if due {
				progress("")
			}
		},
		Stage: func(_, st string) { progress(st) },
		Step: func(rec scanner.StepRecord, fig overview.Figures) {
			mu.Lock()
			if _, ok := order[rec.ID]; !ok {
				order[rec.ID] = len(order) + 1
			}
			idx, cnt := order[rec.ID], overviewStepCount(s.eng.Catalogue())
			switch rec.State {
			case scanner.StepRunning:
				stepNow, stepCnt, stepSum = rec.ID, 0, 0
			case scanner.StepWaiting:
			default:
				if stepNow == rec.ID {
					stepNow = ""
				}
			}
			mu.Unlock()
			if rec.State.Ended() && rec.State != scanner.StepBusy && rec.State != scanner.StepCancelled {
				f := fig
				s.send(stepEvent{Type: "step", RequestID: id, stepBody: s.stepBodyOf(rec, idx, cnt, &f)})
				return
			}
			s.send(stepEvent{Type: "step", RequestID: id, stepBody: s.stepBodyOf(rec, idx, cnt, nil)})
		},
	}
	res, err := oe.Overview(ctx, engine.OverviewOptions{Skip: req.Skip, Control: ctl, Only: req.Only, Base: req.Base}, hooks)
	cancelled := res != nil && res.Cancelled
	if res == nil && err != nil && ctx.Err() != nil {
		cancelled = true
	}
	var rootOut rootScanOutcome
	if rs != nil {
		if err != nil && !cancelled {
			s.abandonRootScan(rs)
			s.flushRootApps(ctx, rs, false)
		} else {
			rootOut = s.finishRootScan(ctx, rs)
			rootOut.notes = append(rootOut.notes, s.flushRootApps(ctx, rs, rootOut.ok)...)
		}
		if ctx.Err() != nil && err == nil {
			cancelled = true
		}
	}
	stopped := cancelled || ctx.Err() != nil
	s.finish(id)
	switch {
	case cancelled:
	case errors.Is(err, engine.ErrUnknownStep), errors.Is(err, engine.ErrOverviewOnly):
		s.sendError(id, codeBadRequest, err.Error())
		return
	case baseError(err) != "":
		s.sendError(id, baseError(err), err.Error())
		return
	case errors.Is(err, engine.ErrBusy):
		s.sendError(id, codeBusy, err.Error())
		return
	case err != nil:
		s.sendError(id, codeScanFailed, err.Error())
		return
	}

	done := scanDoneEvent{Type: "scan_done", RequestID: id, State: "finished", Notes: []noteBody{}, Groups: []groupBody{}}
	if cancelled {
		done.State = "cancelled"
	}
	if res != nil && res.Session != nil {
		sess := res.Session
		done.Session = sess.ID()
		for _, n := range sess.Notes() {
			done.Notes = append(done.Notes, noteBody{Rule: n.RuleID, Path: n.Path, Reason: n.Reason, Detail: n.Detail, Bytes: n.Bytes})
		}
		for _, g := range sess.Groups() {
			done.Groups = append(done.Groups, groupBodyOf(g, s.eng.Catalogue().GroupTitle(g.ID)))
		}
		if !cancelled {
			body := &overviewDoneBody{Steps: []stepBody{}, Summary: res.Summary, Startup: startupBodyOf(res.Startup)}
			for i, rec := range res.Steps {
				body.Steps = append(body.Steps, s.stepBodyOf(rec, i+1, len(res.Steps), nil))
			}
			done.Overview = body
		}
	}
	if len(rootMods) > 0 {
		s.mergeRoot(&done, rootMods, rs, rootOut, stopped, sawNeedsHelper.Load())
		if rs != nil && rootOut.ok && done.Overview != nil {
			n, size := rs.sess.totals()
			done.Overview.System = &systemBody{Items: n, Size: size}
		}
	}
	if home, herr := s.home(); herr != nil {
		s.diag("free space: %v", herr)
	} else if raw, withP, ferr := s.free(home); ferr != nil {
		s.diag("free space: %v", ferr)
	} else {
		done.Free = freeBody{Raw: raw, WithPurgeable: withP}
	}
	s.send(done)
}

// overviewOnlyEngine is an Overview engine that can scan some parts again and
// carry the rest.
type overviewOnlyEngine interface {
	CheckOverviewOnly(opts engine.OverviewOptions) error
}

// checkOnly checks the shape of the fields only and base of an Overview, and
// asks the engine whether it takes them, before anything starts. It sends the
// error and reports false when the request is refused.
func (s *server) checkOnly(req request) bool {
	id := req.RequestID
	switch {
	case req.Only == nil && req.Base == "":
		return true
	case req.Only != nil && req.Base == "":
		s.sendError(id, codeBadRequest, `"only" needs "base"`)
		return false
	case req.Only == nil:
		s.sendError(id, codeBadRequest, `"base" needs "only"`)
		return false
	case len(req.Skip) > 0:
		s.sendError(id, codeBadRequest, `"only" cannot go with "skip"`)
		return false
	case len(req.Only) == 0:
		s.sendError(id, codeBadRequest, `"only" names no step`)
		return false
	}
	oc, ok := s.eng.(overviewOnlyEngine)
	if !ok {
		s.sendError(id, codeBadRequest, "this engine cannot scan some parts of the overview again")
		return false
	}
	err := oc.CheckOverviewOnly(engine.OverviewOptions{Only: req.Only, Base: req.Base})
	switch {
	case err == nil:
		return true
	case errors.Is(err, engine.ErrOverviewOnly):
		s.sendError(id, codeBadRequest, err.Error())
	case baseError(err) != "":
		s.sendError(id, baseError(err), err.Error())
	default:
		s.sendError(id, codeScanFailed, err.Error())
	}
	return false
}

// baseError is the code of an error about the base of an Overview, the code a
// plan from that session gets, or "" for any other error.
func baseError(err error) string {
	switch {
	case errors.Is(err, engine.ErrNotOverviewSession):
		return codeNotOverview
	case errors.Is(err, plan.ErrUnknownSession):
		return codeUnknownSession
	case errors.Is(err, plan.ErrScanNotFinished):
		return codeScanNotFinished
	case errors.Is(err, plan.ErrScanExpired):
		return codeScanExpired
	}
	return ""
}

// planOverview answers a plan request with scope "overview": the storage items
// through the ordinary plan with the scope of the four storage modules, and the
// startup rows the engine accepts. Items of the root helper are split off and
// planned there, as in the plain plan.
func (s *server) planOverview(req request, oe overviewEngine) {
	if rs, root, own, _, _ := s.splitPlan(req); len(root) > 0 {
		// A broken startup row of an app that is gone is also a root leftover of the
		// applications scan. When the person chose the leftover and the root plan
		// accepts it, the root plan takes the file and the startup row is left out,
		// so one file is never named twice (see rootAccepted).
		s.planCombined(req, rs, root, own, &overviewPlanner{s: s, req: req, oe: oe}, nil, nil)
		return
	}
	pp := &overviewPlanner{s: s, req: req, oe: oe}
	id := req.RequestID
	ev, _, _, ok := pp.plan(id, req.Items, req.Confirmed)
	if ok {
		s.send(ev)
	}
}

// overviewPlanner is the person's side of the Overview's plan.
type overviewPlanner struct {
	s   *server
	req request
	oe  overviewEngine
	// dropped are the startup rows that were left out because the root plan takes
	// their file.
	dropped []rejectedRowBody
}

// dropStartupRowsOf takes out of the plan request the startup rows whose plist is a
// root leftover that the person chose. It returns the request without them (the
// count follows) and the rows it left out.
func dropStartupRowsOf(req request, root []*rootItem) (request, []rejectedRowBody) {
	if req.Startup == nil || len(req.Startup.Rows) == 0 {
		return req, nil
	}
	taken := map[string]bool{}
	for _, it := range root {
		if it.isLeftover() {
			taken[logicalSystemPath(it.path)] = true
		}
	}
	snap, ok := findStartup(req.Startup.Snapshot)
	if len(taken) == 0 || !ok {
		return req, nil
	}
	plist := map[string]string{}
	for _, r := range snap.Rows {
		plist[r.ID] = logicalSystemPath(r.Plist)
	}
	st := *req.Startup
	st.Rows = nil
	var dropped []rejectedRowBody
	for _, id := range req.Startup.Rows {
		if p := plist[id]; p != "" && taken[p] {
			dropped = append(dropped, rejectedRowBody{Row: id, Reason: "in-root-plan",
				Detail: "this file is in the part of the plan that runs as administrator"})
			continue
		}
		st.Rows = append(st.Rows, id)
	}
	st.Count -= len(dropped)
	if st.Count < 0 {
		st.Count = 0
	}
	req.Startup = &st
	return req, dropped
}

// allows takes the root items of the four storage modules and the root leftovers
// of removed apps (a broken startup item of a gone app is one; the Overview's one
// plan takes it from there).
func (op *overviewPlanner) allows(it *rootItem) bool {
	return containsString(overview.StorageModules, it.module) || it.isLeftover()
}

// rootAccepted drops the startup rows whose file the root plan accepted.
func (op *overviewPlanner) rootAccepted(items []*rootItem) {
	op.req, op.dropped = dropStartupRowsOf(op.req, items)
}
func (op *overviewPlanner) overview() bool { return true }
func (op *overviewPlanner) needed(own []string) bool {
	return len(own) > 0 || op.req.Startup != nil && len(op.req.Startup.Rows) > 0
}
func (op *overviewPlanner) absent(string) bool { return false }
func (op *overviewPlanner) empty(id string) planReadyEvent {
	return planReadyEvent{Type: "plan_ready", RequestID: id, Plan: randomID("rp"), Accepted: []acceptedBody{}, Rejected: []rejectedBody{},
		Startup: &planStartupBody{Accepted: []acceptedRowBody{}, Rejected: append([]rejectedRowBody{}, op.dropped...)}}
}

func (op *overviewPlanner) plan(id string, own []string, confirmed map[string]bool) (planReadyEvent, time.Time, partTotalsBody, bool) {
	req := op.req
	oreq := engine.OverviewPlanRequest{Session: req.Session, Items: own, Confirmed: confirmed,
		Removal: plan.Removal(req.Removal), QuitOwners: req.QuitOwners}
	if req.Startup != nil {
		oreq.Startup = &engine.OverviewStartup{Snapshot: req.Startup.Snapshot, Rows: req.Startup.Rows, Count: req.Startup.Count}
	}
	p, err := op.oe.PlanOverview(oreq)
	if op.s.overviewPlanFailure(id, err) {
		return planReadyEvent{}, time.Time{}, partTotalsBody{}, false
	}
	expires := int(p.ExpiresIn / time.Second)
	ev := planReadyEvent{Type: "plan_ready", RequestID: id, Plan: p.ID, Accepted: []acceptedBody{}, Rejected: []rejectedBody{},
		ExpiresIn: &expires,
		Startup:   &planStartupBody{Accepted: []acceptedRowBody{}, Rejected: []rejectedRowBody{}}}
	var tot partTotalsBody
	if p.Storage != nil {
		for _, a := range p.Storage.Accepted {
			ev.Accepted = append(ev.Accepted, acceptedBody{Item: a.Item.ID, Action: string(a.Action)})
			tot.Items++
			tot.Bytes += a.Item.SizeOnDisk
		}
		for _, r := range p.Storage.Rejected {
			ev.Rejected = append(ev.Rejected, rejectedBody{Item: r.ItemID, Reason: string(r.Reason), Detail: r.Detail})
		}
		ev.OwnerQuits = ownerQuitsOf(p.Storage)
	}
	for _, r := range p.Startup {
		ev.Startup.Accepted = append(ev.Startup.Accepted, acceptedRowBody{Snapshot: r.Snapshot, Row: r.Row, Label: r.Label, Name: r.Name, Program: r.Program})
	}
	for _, r := range p.Refused {
		ev.Startup.Rejected = append(ev.Startup.Rejected, rejectedRowBody{Row: r.Row, Reason: r.Reason, Detail: r.Detail})
	}
	ev.Startup.Rejected = append(ev.Startup.Rejected, op.dropped...)
	return ev, op.s.now().Add(p.ExpiresIn), tot, true
}

// overviewPlanFailure sends the error of an Overview plan that was refused whole
// and says whether it did.
func (s *server) overviewPlanFailure(id string, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, engine.ErrOverviewRemoval), errors.Is(err, plan.ErrQuitOwnerUnknown), errors.Is(err, plan.ErrQuitOwnersRoot):
		s.sendError(id, codeBadRequest, err.Error())
	case errors.Is(err, engine.ErrStartupCount):
		s.sendError(id, codeConfirmMismatch, err.Error())
	case errors.Is(err, engine.ErrStartupSnapshot), errors.Is(err, engine.ErrUnknownSnapshot):
		s.sendError(id, codeUnknownSnapshot, err.Error())
	case errors.Is(err, engine.ErrNotOverviewSession):
		s.sendError(id, codeNotOverview, err.Error())
	case errors.Is(err, plan.ErrUnknownSession):
		s.sendError(id, codeUnknownSession, err.Error())
	case errors.Is(err, plan.ErrScanNotFinished):
		s.sendError(id, codeScanNotFinished, err.Error())
	case errors.Is(err, plan.ErrScanExpired):
		s.sendError(id, codeScanExpired, err.Error())
	case errors.Is(err, plan.ErrEmpty):
		s.sendError(id, codeEmpty, err.Error())
	default:
		s.sendError(id, codePlanFailed, err.Error())
	}
	return true
}

// startupResultOf words the outcome of one row. An error that came with no
// outcome is told as failed, or as refused when the list or row is gone.
func startupResultOf(id string, o engine.StartupOutcome, dry bool) startupResultEvent {
	ev := startupResultEvent{Type: "startup_result", RequestID: id, Snapshot: o.Ref.Snapshot, Row: o.Ref.Row, Label: o.Ref.Label, DryRun: dry}
	r := o.Result
	switch {
	case o.NotRun != "":
		ev.State, ev.Reason = stateNotRun, o.NotRun
		ev.Detail = notRunDetail(o.NotRun)
	case o.Err == nil || errors.Is(o.Err, startup.ErrLog):
		ev.State, ev.Reason, ev.Detail, ev.TrashedTo, ev.Would = r.State, r.Reason, r.Detail, r.MovedTo, r.Would
		if o.Err != nil && ev.Detail == "" {
			ev.Detail = o.Err.Error()
		}
	case errors.Is(o.Err, engine.ErrUnknownSnapshot), errors.Is(o.Err, engine.ErrUnknownRow):
		ev.State, ev.Reason, ev.Detail = startup.ResultRefused, startup.ReasonChanged, o.Err.Error()
	default:
		ev.State, ev.Reason, ev.Detail = startup.ResultFailed, "error", o.Err.Error()
	}
	if ev.State == "" {
		ev.State = startup.ResultFailed
	}
	if dry && ev.State == startup.ResultDone {
		ev.State = stateWould
	}
	return ev
}

func notRunDetail(reason string) string {
	if reason == engine.NotRunLogFailed {
		return "the operations log could not be written for an earlier item, so this one was not run"
	}
	return "the run was cancelled before this item"
}

// overviewPart runs the person's part of an Overview plan: the startup rows,
// then the storage items. It sends the results and the startup rows. rows is the
// number of startup rows reported.
func (s *server) overviewPart(ctx context.Context, req request, id string, dry bool, oe overviewEngine) (pr personRun, tot startupTotalsBody, rows int) {
	out, err := oe.ExecuteOverview(ctx, req.Plan, dry,
		engine.OverviewRunOptions{Removal: plan.Removal(req.Removal), StartupCount: req.StartupCount,
			QuitOwners: req.QuitOwners, OnOwner: s.ownerSender(req, id)},
		func(r executor.Result) {
			pr.results++
			s.sendResult(id, r)
		},
		func(o engine.StartupOutcome) {
			rows++
			ev := startupResultOf(id, o, dry)
			switch {
			case ev.State == stateNotRun:
				tot.NotRun++
			case ev.State == stateWould:
				tot.WouldRemove++
			case ev.State == startup.ResultDone:
				tot.Removed++
			case ev.State == startup.ResultRefused:
				tot.Refused++
			default:
				tot.Failed++
			}
			pr.results++
			s.send(ev)
		})
	pr.out, pr.err = out.Storage, err
	return pr, tot, rows
}

// runOverviewPlan runs a plan that PlanOverview made.
func (s *server) runOverviewPlan(ctx context.Context, req request, id string, dry bool, oe overviewEngine) {
	pr, tot, rows := s.overviewPart(ctx, req, id, dry, oe)
	s.finish(id)
	// Once a startup row has been reported, the run is not a bare error any more:
	// the client has to learn what the rows did, so it gets run_done with the error.
	if rows == 0 && s.sendRunError(id, pr.err, pr.results) {
		return
	}
	sum := pr.out.Summary
	done := runDoneEvent{Type: "run_done", RequestID: id, Summary: summaryBody{
		Deleted: sum.Deleted, Trashed: sum.Trashed, Skipped: sum.Skipped, Failed: sum.Failed,
		FreedBytes: sum.FreedBytes, TrashedBytes: sum.TrashedBytes, DryRun: dry,
		DeletedPermanently: sum.DeletedPermanently, DeletedPermanentlyBytes: sum.DeletedPermanentlyBytes,
	}, Startup: &tot}
	if pr.err != nil {
		done.Error = &errorBody{Code: runErrorCode(pr.err), Message: pr.err.Error()}
	}
	done.FreeBefore, done.FreeAfter = runFree(pr.out.FreeBefore), runFree(pr.out.FreeAfter)
	s.send(done)
}

// sendResult sends one result event of an item.
func (s *server) sendResult(id string, r executor.Result) {
	ev := resultEvent{
		Type: "result", RequestID: id, Item: r.ItemID, Path: r.Path, State: string(r.State),
		Reason: r.Reason, Bytes: r.Bytes, DryRun: r.DryRun, TrashedTo: r.TrashedTo, Detail: r.Detail,
	}
	if r.Action == plan.ActionDeletePermanently {
		ev.Action = string(r.Action)
	}
	s.send(ev)
}

// runErrorCode is the code of an error that ends a run.
func runErrorCode(err error) string {
	switch {
	case errors.Is(err, plan.ErrUnknownPlan):
		return codeUnknownPlan
	case errors.Is(err, plan.ErrPlanUsed):
		return codePlanUsed
	case errors.Is(err, plan.ErrPlanExpired):
		return codePlanExpired
	case errors.Is(err, engine.ErrBusy):
		return codeBusy
	case errors.Is(err, engine.ErrRemovalMismatch):
		return codeRemovalMismatch
	case errors.Is(err, engine.ErrQuitMismatch):
		return codeQuitMismatch
	case errors.Is(err, engine.ErrConfirmMismatch), errors.Is(err, engine.ErrStartupCount):
		return codeConfirmMismatch
	}
	return codeRunFailed
}

// sendRunError answers a run that ended in an error that is the whole answer:
// an unknown or spent plan, a busy engine, a count or removal that is not the
// plan's, or a failure before anything was reported. It reports whether it sent
// one. results is the number of results reported so far.
func (s *server) sendRunError(id string, err error, results int) bool {
	switch {
	case errors.Is(err, plan.ErrUnknownPlan):
		s.sendError(id, codeUnknownPlan, err.Error())
	case errors.Is(err, plan.ErrPlanUsed):
		s.sendError(id, codePlanUsed, err.Error())
	case errors.Is(err, plan.ErrPlanExpired):
		s.sendError(id, codePlanExpired, err.Error())
	case errors.Is(err, engine.ErrBusy):
		s.sendError(id, codeBusy, err.Error())
	case errors.Is(err, engine.ErrRemovalMismatch):
		s.sendError(id, codeRemovalMismatch, err.Error())
	case errors.Is(err, engine.ErrQuitMismatch):
		s.sendError(id, codeQuitMismatch, err.Error())
	case errors.Is(err, engine.ErrConfirmMismatch), errors.Is(err, engine.ErrStartupCount):
		s.sendError(id, codeConfirmMismatch, err.Error())
	case err != nil && results == 0:
		s.sendError(id, codeRunFailed, err.Error())
	default:
		return false
	}
	return true
}

// overviewStepCount is the number of steps of an Overview: the ready modules
// except Files (never a step of the Overview), and memory and startup.
func overviewStepCount(cat *catalogue.Catalogue) int {
	n := 2
	for _, m := range cat.Modules() {
		if m.ID != scanner.FilesModule && m.ID != scanner.PrivacyModule && m.ID != scanner.ExtensionsModule {
			n++
		}
	}
	return n
}
