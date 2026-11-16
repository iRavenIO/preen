package serve

import (
	"context"
	"errors"
	"sync"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/overview"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/scanner"
	"gitlab.com/koushamad/preen/core/startup"
)

// Codes of the Overview.
const (
	codeNotOverview = "not-overview-session"
	codeStepFailed  = "step-failed"
)

// scopeOverview is the one scope a plan request may name: the four storage
// modules and the broken startup rows of the Overview (design sections 6 and 19).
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
	hooks := engine.OverviewHooks{
		Item: func(it scanner.Item) {
			s.send(itemEvent{Type: "item", RequestID: id, Item: s.itemOf(it)})
			mu.Lock()
			items++
			bytesSum += it.SizeOnDisk
			stepCnt++
			stepSum += it.SizeOnDisk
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
	res, err := oe.Overview(ctx, engine.OverviewOptions{Skip: req.Skip, Control: ctl}, hooks)
	cancelled := res != nil && res.Cancelled
	if res == nil && err != nil && ctx.Err() != nil {
		cancelled = true
	}
	s.finish(id)
	switch {
	case cancelled:
	case errors.Is(err, engine.ErrUnknownStep):
		s.sendError(id, codeBadRequest, err.Error())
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
			done.Groups = append(done.Groups, groupBody{ID: g.ID, Title: s.eng.Catalogue().GroupTitle(g.ID), Rules: g.Rules, Items: g.Items, Size: g.Size,
				Selected: g.Selected, SelectedSize: g.SelectedSize, State: g.State})
		}
		if !cancelled {
			body := &overviewDoneBody{Steps: []stepBody{}, Summary: res.Summary, Startup: startupBodyOf(res.Startup)}
			for i, rec := range res.Steps {
				body.Steps = append(body.Steps, s.stepBodyOf(rec, i+1, len(res.Steps), nil))
			}
			done.Overview = body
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

// planOverview answers a plan request with scope "overview": the storage items
// through the ordinary plan with the scope of the four storage modules, and the
// startup rows the engine accepts.
func (s *server) planOverview(req request, oe overviewEngine) {
	id := req.RequestID
	oreq := engine.OverviewPlanRequest{Session: req.Session, Items: req.Items, Confirmed: req.Confirmed,
		Removal: plan.Removal(req.Removal)}
	if req.Startup != nil {
		oreq.Startup = &engine.OverviewStartup{Snapshot: req.Startup.Snapshot, Rows: req.Startup.Rows, Count: req.Startup.Count}
	}
	p, err := oe.PlanOverview(oreq)
	switch {
	case errors.Is(err, engine.ErrOverviewRemoval):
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
	case err != nil:
		s.sendError(id, codePlanFailed, err.Error())
	default:
		expires := int(p.ExpiresIn / time.Second)
		ev := planReadyEvent{Type: "plan_ready", RequestID: id, Plan: p.ID, Accepted: []acceptedBody{}, Rejected: []rejectedBody{},
			ExpiresIn: &expires,
			Startup:   &planStartupBody{Accepted: []acceptedRowBody{}, Rejected: []rejectedRowBody{}}}
		if p.Storage != nil {
			for _, a := range p.Storage.Accepted {
				ev.Accepted = append(ev.Accepted, acceptedBody{Item: a.Item.ID, Action: string(a.Action)})
			}
			for _, r := range p.Storage.Rejected {
				ev.Rejected = append(ev.Rejected, rejectedBody{Item: r.ItemID, Reason: string(r.Reason), Detail: r.Detail})
			}
		}
		for _, r := range p.Startup {
			ev.Startup.Accepted = append(ev.Startup.Accepted, acceptedRowBody{Snapshot: r.Snapshot, Row: r.Row, Label: r.Label, Name: r.Name, Program: r.Program})
		}
		for _, r := range p.Refused {
			ev.Startup.Rejected = append(ev.Startup.Rejected, rejectedRowBody{Row: r.Row, Reason: r.Reason, Detail: r.Detail})
		}
		s.send(ev)
	}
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

// runOverviewPlan runs a plan that PlanOverview made.
func (s *server) runOverviewPlan(ctx context.Context, req request, id string, dry bool, oe overviewEngine) {
	results, rows := 0, 0
	var tot startupTotalsBody
	out, err := oe.ExecuteOverview(ctx, req.Plan, dry,
		engine.OverviewRunOptions{Removal: plan.Removal(req.Removal), StartupCount: req.StartupCount},
		func(r executor.Result) {
			results++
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
			results++
			s.send(ev)
		})
	s.finish(id)
	// Once a startup row has been reported, the run is not a bare error any more:
	// the client has to learn what the rows did, so it gets run_done with the error.
	if rows == 0 && s.sendRunError(id, err, results) {
		return
	}
	sum := out.Storage.Summary
	done := runDoneEvent{Type: "run_done", RequestID: id, Summary: summaryBody{
		Deleted: sum.Deleted, Trashed: sum.Trashed, Skipped: sum.Skipped, Failed: sum.Failed,
		FreedBytes: sum.FreedBytes, TrashedBytes: sum.TrashedBytes, DryRun: dry,
		DeletedPermanently: sum.DeletedPermanently, DeletedPermanentlyBytes: sum.DeletedPermanentlyBytes,
	}, Startup: &tot}
	if err != nil {
		done.Error = &errorBody{Code: runErrorCode(err), Message: err.Error()}
	}
	done.FreeBefore, done.FreeAfter = runFree(out.Storage.FreeBefore), runFree(out.Storage.FreeAfter)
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
		if m.ID != scanner.FilesModule {
			n++
		}
	}
	return n
}
