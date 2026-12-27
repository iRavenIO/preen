package serve

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/wallclock"
)

// The run across both engines. The person's engine runs
// first. It puts the app bundles first, and holds back the home parts and the
// settings step of every app that goes to root: it calls the root step (rootStep)
// in the middle of its run, once its other items are done. The root plan then
// runs at the helper and moves the bundles. Only for an app whose bundle moved
// does the person's engine go on with its parts and its settings step; for the
// others it refuses them (app-stays). The window sees normal result events and
// one run_done.

// adminRunBody is the root part of a run on its own.
type adminRunBody struct {
	Trashed      int        `json:"trashed"`
	Skipped      int        `json:"skipped"`
	Failed       int        `json:"failed"`
	TrashedBytes int64      `json:"trashed_bytes"`
	Changed      int        `json:"changed,omitempty"`
	Cancelled    bool       `json:"cancelled,omitempty"`
	Error        *errorBody `json:"error,omitempty"`
}

// rootAction names the plan's lines in the person's log.
const rootAction = "administrator-run"

// measureFree reads the free space of the home's volume, or nil.
func (s *server) measureFree() *int64 {
	home, err := s.home()
	if err != nil {
		return nil
	}
	raw, _, err := s.free(home)
	if err != nil {
		return nil
	}
	return &raw
}

// rootRun is the root part of one run.
type rootRun struct {
	s     *server
	reqID string
	cp    *combinedPlan
	dry   bool
	store *records.Store

	mu     sync.Mutex
	closed bool
	seen   map[string]bool // serve's ids that have a result
	lines  map[string]hwLine
	sum    adminRunBody
	// noAnswer is set when the call left serve and the helper's answer did not
	// come: what settle then gives an item is not known to be true.
	noAnswer   bool
	unanswered map[string]bool // serve's ids that settle gave a line for in that case
}

// appDoneEvent says what became of one app that went to root: uninstalled (its
// bundle is in the Trash), would-uninstall for a dry run, or not-uninstalled with a
// note that says what this run did to it all the same (its jobs were
// stopped, its permissions were reset, part of its data is in the Trash).
type appDoneEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	AppKey    string `json:"app_key"`
	Name      string `json:"name"`
	BundleID  string `json:"bundle_id,omitempty"`
	Item      string `json:"item"`
	State     string `json:"state"`
	Reason    string `json:"reason,omitempty"`
	Note      string `json:"note,omitempty"`
	DryRun    bool   `json:"dry_run"`
	// StoppedJobs and StoppedText say, for an app that is not uninstalled, which
	// of its jobs this run stopped and that they start again at the next login.
	// Note holds only the cause.
	StoppedJobs []string `json:"stopped_jobs,omitempty"`
	StoppedText string   `json:"stopped_text,omitempty"`
	// Left names, for an app that is uninstalled, the files of it that stayed: the
	// parts under /Library that did not move and the parts in the home that did not
	// go after its bundle moved. A real run only.
	Left []string `json:"left,omitempty"`
}

// appUnknown is the state of an app whose run ended without an answer from the
// helper.
const appUnknown = "unknown"

// onEvent takes one result of the helper's run. The id must be one of the plan's
// accepted items, and only once.
func (rr *rootRun) onEvent(m helperMsg) error {
	v := m.v.(*hwResult)
	rr.mu.Lock()
	if rr.closed {
		rr.mu.Unlock()
		return errors.New("the run call is over")
	}
	it, ok := rr.cp.byHelp[v.Item]
	switch {
	case !ok:
		rr.mu.Unlock()
		return errors.New("a result for an item that is not in the plan")
	case rr.seen[it.id]:
		rr.mu.Unlock()
		return errors.New("two results for one item")
	case v.DryRun != rr.dry:
		rr.mu.Unlock()
		return errors.New("a result that disagrees with the run about dry_run")
	}
	rr.seen[it.id] = true
	// Reported under the lock: run closes the call under it, so no result can
	// reach the window after run_done.
	rr.reportLocked(it, v.hwLine)
	rr.mu.Unlock()
	return nil
}

// reportLocked counts one line, sends it as a result event and writes it down.
// The caller holds rr.mu.
func (rr *rootRun) reportLocked(it *rootItem, l hwLine) {
	if rr.lines == nil {
		rr.lines = map[string]hwLine{}
	}
	rr.lines[it.id] = l
	switch l.State {
	case "trashed":
		rr.sum.Trashed++
		rr.sum.TrashedBytes += l.Bytes
	case "skipped":
		rr.sum.Skipped++
	default:
		rr.sum.Failed++
	}
	path := l.Path
	if path == "" {
		path = it.path
	}
	rr.s.send(resultEvent{Type: "result", RequestID: rr.reqID, Item: it.id, Path: path, State: l.State, Reason: l.Reason,
		Bytes: l.Bytes, DryRun: l.DryRun, TrashedTo: l.To, Detail: l.Detail, By: byAdministrator,
		Restore: restoreOf(l.Restore), Record: l.Record})
	if rr.dry || rr.store == nil {
		return
	}
	var st records.State
	switch l.State {
	case "trashed":
		st = records.Trashed
	case "skipped":
		st = records.Skipped
	default:
		st = records.Failed
	}
	err := rr.store.Append(records.Record{Session: rr.cp.session, Plan: rr.cp.id, Item: it.id, Rule: it.rule, Path: path,
		State: st, Reason: l.Reason, Bytes: l.Bytes, TrashedTo: l.To, Detail: l.Detail, By: byAdministrator, RootLine: l.Record})
	if err != nil {
		rr.s.diag("log: %v", err)
	}
}

// settle gives every accepted item that has no result one of its own: skipped
// with the reason when the helper refused or never ran the plan, failed when the
// helper stopped answering, since it may have moved the item.
func (rr *rootRun) settle(state, reason, detail string) {
	for _, it := range rr.cp.items {
		rr.mu.Lock()
		if !rr.seen[it.id] {
			rr.seen[it.id] = true
			if rr.noAnswer {
				if rr.unanswered == nil {
					rr.unanswered = map[string]bool{}
				}
				rr.unanswered[it.id] = true
			}
			rr.reportLocked(it, hwLine{Item: it.helperID, Path: it.path, State: state, Reason: reason, Detail: detail, DryRun: rr.dry})
		}
		rr.mu.Unlock()
	}
}

func (rr *rootRun) setNoAnswer() {
	rr.mu.Lock()
	rr.noAnswer = true
	rr.mu.Unlock()
}

// ledger writes a line about the whole root plan into the person's log. A dry
// run writes none.
func (rr *rootRun) ledger(state records.RootState, reason, detail string) error {
	if rr.dry || rr.store == nil {
		return nil
	}
	return rr.store.AppendRoot(records.RootRecord{Action: rootAction, State: state, Person: rr.s.uid(),
		Reason: reason, Detail: detail})
}

// run sends the root plan to the helper and settles every item.
func (rr *rootRun) run(ctx context.Context) {
	s, cp := rr.s, rr.cp
	// The ignore lists are looked at again: an item put on a list after the plan
	// was made must not move. The digest covers every item, so the whole root
	// part stops.
	if st := rr.store; st != nil {
		list, err := st.AllIgnored()
		if err != nil {
			rr.settle("skipped", "ignore-unreadable", "the ignore lists could not be read, so the system part did not run")
			rr.sum.Error = &errorBody{Code: "ignore-unreadable", Message: "The ignore lists could not be read, so the system part did not run."}
			return
		}
		for _, it := range cp.items {
			if ig, _, hit := plan.IgnoredBy(it.path, list); hit {
				rr.settle("skipped", "ignored", "an item was put on the ignore list after the plan was made ("+ig+"), so the system part did not run")
				rr.sum.Error = &errorBody{Code: "ignored", Message: "An item was put on the ignore list after the plan was made, so the system part did not run."}
				return
			}
		}
	}
	if err := rr.ledger(records.RootAsked, "", fmt.Sprintf("plan %s, %d items", cp.id, len(cp.items))); err != nil {
		s.diag("log: %v", err)
		rr.settle("skipped", "log-failed", "the operations log could not be written, so nothing was asked")
		rr.sum.Error = &errorBody{Code: "log-failed", Message: "The operations log could not be written, so the system part did not run."}
		return
	}
	dry := rr.dry
	ev := rootCallEvent{Plan: cp.q, DryRun: &dry}
	if !dry {
		ev.Confirm = cp.digest
	}
	call := s.relayBegin(opExecute, rr.reqID, ev, s.relay.runWait, []string{"result"}, rr.onEvent)
	end := s.relayAwait(ctx, call)
	rr.mu.Lock()
	rr.closed = true
	rr.mu.Unlock()
	sent := call.id != ""
	switch {
	case end.failed() && (preRunRefusal(end.code) || end.code == rcNoHelper && !sent):
		rr.settle("skipped", end.code, reasonText(end.code, end.msg))
	case end.failed():
		// The call left serve, so the helper may have moved the item.
		rr.setNoAnswer()
		rr.settle("failed", end.code, "the run did not end well ("+reasonText(end.code, end.msg)+"); the item may have been moved, look in the log")
	default:
		done := end.reply.v.(*hwRunDone)
		switch {
		case done.Plan != cp.q || done.DryRun != dry:
			rr.setNoAnswer()
			rr.settle("failed", rcBadReply, "the helper's reply is not for this run")
			end = callEnd{code: rcBadReply, msg: "the helper's reply is not for this run"}
		case done.Cancelled:
			rr.settle("skipped", "cancelled", "the run was cancelled")
			rr.sum.Changed, rr.sum.Cancelled = done.Changed, true
		default:
			rr.setNoAnswer()
			rr.settle("failed", "no-result", "the helper reported no result for this item")
			rr.sum.Changed = done.Changed
		}
	}
	if end.failed() {
		rr.sum.Error = &errorBody{Code: end.code, Message: "The system part of the run failed: " + reasonText(end.code, end.msg)}
	}
	state, reason := records.RootDone, ""
	if end.failed() {
		state, reason = records.RootFailed, end.code
	}
	rr.mu.Lock()
	detail := fmt.Sprintf("trashed %d, skipped %d, failed %d", rr.sum.Trashed, rr.sum.Skipped, rr.sum.Failed)
	rr.mu.Unlock()
	if err := rr.ledger(state, reason, detail); err != nil {
		s.diag("log: %v", err)
	}
}

// executeCombined runs a plan that has a root part. The person's items go
// first; the root plan then runs unless the run was cancelled or the person's
// part failed, in which case its items end as skipped.
func (s *server) executeCombined(ctx context.Context, req request, id string, dry bool, cp *combinedPlan) {
	if wallclock.Expired(s.now(), cp.expires) {
		s.finish(id)
		s.sendError(id, codePlanExpired, "the plan is too old to run")
		return
	}
	// Before anything runs: the person's plan and the root plan must still name the
	// same apps, the same bundles and the same stops. The plan is spent either way.
	if why := rootPlansAgree(cp); why != "" {
		s.finish(id)
		s.sendError(id, codeRootMismatch, why)
		return
	}
	var before *int64
	if !dry {
		// Held over both parts: the root part is not run beside an update.
		unlock, err := s.hold(false)
		if err != nil {
			s.finish(id)
			s.sendError(id, codeBusy, err.Error())
			return
		}
		defer unlock()
		before = s.measureFree()
	}
	rr := &rootRun{s: s, reqID: id, cp: cp, dry: dry, store: s.eng.Records(), seen: map[string]bool{}}
	skipDetail := ""
	stepped := false
	var step executor.RootStep
	if cp.person && len(cp.apps) > 0 && !cp.overview {
		step = func(ctx context.Context, reports []executor.RootAppReport) map[string]bool {
			stepped = true
			return s.rootStep(ctx, cp, rr, reports, &skipDetail)
		}
	}
	var pr personRun
	var startupTot *startupTotalsBody
	if cp.person {
		var fail func() bool
		pr, startupTot, fail = s.runPersonPart(ctx, req, id, dry, cp, step)
		if fail != nil && fail() {
			return
		}
		if pr.out.FreeBefore != nil {
			before = pr.out.FreeBefore
		}
	}
	// The root part has run in the middle of the person's run (rootStep), unless
	// that run ended before it got there. Then the root items are settled here.
	if !stepped {
		skipDetail = ""
		ready, first := appsReady(cp, pr.out.Summary.RootApps)
		switch {
		case ctx.Err() != nil:
			rr.settle("skipped", "cancelled", "the run was cancelled before the system part")
			rr.sum.Cancelled = true
		case len(cp.apps) > 0:
			// An app that goes to root is finished only by the step in the middle of the
			// person's run: its parts are refused when that step did not run, so the
			// root part must not run alone after them.
			rr.settle("skipped", "not-run", "the person's part of the run did not reach the system part, so it did not run")
		case !ready:
			skipDetail = executor.RootSkipDetail(first)
			rr.settle("skipped", executor.ReasonAppIncomplete, skipDetail)
		case pr.err != nil:
			rr.settle("skipped", "not-run", "the person's part of the run failed, so the system part did not run")
		default:
			rr.run(ctx)
		}
	}
	var after *int64
	if !dry {
		after = s.measureFree()
	}
	s.reportApps(id, cp, pr, rr, skipDetail, dry)
	s.finish(id)
	rr.mu.Lock()
	admin := rr.sum
	rr.mu.Unlock()
	done := s.runDone(id, pr, &admin, before, after)
	done.Summary.DryRun = dry
	// After a real run that moved an app the window scans again: the list it has
	// is not the Mac any more.
	done.Rescan = !dry && len(cp.apps) > 0
	if cp.overview {
		if startupTot == nil {
			startupTot = &startupTotalsBody{}
		}
		done.Startup = startupTot
		if pr.err != nil && done.Error != nil && done.Error.Message == pr.err.Error() {
			done.Error.Code = runErrorCode(pr.err)
		}
	}
	s.send(done)
}

// preRunRefusal says whether the code is one that the helper gives before it
// moves anything: the run did not start.
func preRunRefusal(code string) bool {
	switch code {
	case "unknown-plan", "plan-used", "plan-expired", "confirm-mismatch", "busy", "not-admin", "no-person", "unsigned", "older-than-before":
		return true
	}
	return false
}

// answersRun says whether sendRunError would make err the whole answer of a run.
func answersRun(err error, results int) bool {
	switch {
	case errors.Is(err, plan.ErrUnknownPlan), errors.Is(err, plan.ErrPlanUsed), errors.Is(err, plan.ErrPlanExpired),
		errors.Is(err, engine.ErrBusy), errors.Is(err, engine.ErrRemovalMismatch),
		errors.Is(err, engine.ErrConfirmMismatch), errors.Is(err, engine.ErrStartupCount):
		return true
	}
	return err != nil && results == 0
}

// runPersonPart runs the person's part of a combined plan: the plain run, or the
// Overview's startup rows and storage items. fail, when it is not nil, sends the
// error that refuses the run whole, after the caller finished the job, and says
// whether it did.
func (s *server) runPersonPart(ctx context.Context, req request, id string, dry bool, cp *combinedPlan, step executor.RootStep) (personRun, *startupTotalsBody, func() bool) {
	if cp.overview {
		if oe, ok := s.overviewEngine(); ok {
			pr, tot, rows := s.overviewPart(ctx, req, id, dry, oe)
			return pr, &tot, func() bool {
				if rows != 0 || !answersRun(pr.err, pr.results) {
					return false
				}
				s.finish(id)
				return s.sendRunError(id, pr.err, pr.results)
			}
		}
	}
	pr, code, msg := s.personPart(ctx, req, id, dry, step)
	return pr, nil, func() bool {
		if code == "" {
			return false
		}
		s.finish(id)
		s.sendError(id, code, msg)
		return true
	}
}

// rootStep is the root part of the run, called by the person's engine in the
// middle of its run (executor.RootStep). It runs the root plan when every app
// that goes to root is ready, settles the root items otherwise, and says which
// apps had their bundle moved by the root part (in a dry run: would be).
func (s *server) rootStep(ctx context.Context, cp *combinedPlan, rr *rootRun, reports []executor.RootAppReport, skipDetail *string) map[string]bool {
	ready, first := appsReady(cp, reports)
	switch {
	case ctx.Err() != nil:
		rr.settle("skipped", "cancelled", "the run was cancelled before the system part")
		rr.sum.Cancelled = true
	case !ready:
		*skipDetail = executor.RootSkipDetail(first)
		rr.settle("skipped", executor.ReasonAppIncomplete, *skipDetail)
	default:
		rr.run(ctx)
	}
	moved := map[string]bool{}
	rr.mu.Lock()
	defer rr.mu.Unlock()
	for _, la := range cp.apps {
		if l, ok := rr.lines[la.personID]; ok && l.State == "trashed" {
			moved[la.appKey] = true
		}
	}
	return moved
}

// appsReady says whether the root part may run: every app that goes to root has a
// report of the person's side and every report is ready. When not, first is the
// first that is not (a missing report is told as an app whose own side is
// unknown).
func appsReady(cp *combinedPlan, reports []executor.RootAppReport) (bool, executor.RootAppReport) {
	if len(cp.apps) == 0 {
		return true, executor.RootAppReport{}
	}
	sum := executor.Summary{RootApps: reports}
	for _, la := range cp.apps {
		found := false
		for _, r := range sum.RootApps {
			if r.AppKey == la.appKey {
				found = true
			}
		}
		if !found {
			// No report of its own side: not ready, and nothing else is known of it.
			return false, executor.RootAppReport{AppKey: la.appKey, Name: la.name, BundleID: la.bundleID, Reason: executor.ReasonAppIncomplete}
		}
	}
	if !sum.RootReady() {
		first, _ := sum.FirstNotReady()
		return false, first
	}
	return true, executor.RootAppReport{}
}

// reportApps sends one app_done per app that went to root, after the results of
// both parts.
func (s *server) reportApps(id string, cp *combinedPlan, pr personRun, rr *rootRun, skipDetail string, dry bool) {
	for _, la := range cp.apps {
		var rep executor.RootAppReport
		for _, r := range pr.out.Summary.RootApps {
			if r.AppKey == la.appKey {
				rep = r
			}
		}
		rr.mu.Lock()
		line, have := rr.lines[la.personID]
		rr.mu.Unlock()
		ev := appDoneEvent{Type: "app_done", RequestID: id, AppKey: la.appKey, Name: la.name, BundleID: la.bundleID, Item: la.personID, DryRun: dry}
		if have && line.State == "trashed" {
			ev.State = "uninstalled"
			if dry {
				ev.State = "would-uninstall"
			} else {
				stayed := rr.partsThatStayed(la)
				if len(stayed) > 0 {
					// The bundle went; a part did not. The app is uninstalled, and the note
					// says what stayed.
					ev.Note = fmt.Sprintf("%s is uninstalled, but %d of its files under /Library stayed: %s.", la.name, len(stayed), strings.Join(stayed, ", "))
				}
				ev.Left = append(append([]string(nil), stayed...), rep.Leftovers...)
			}
			s.send(ev)
			continue
		}
		rr.mu.Lock()
		unknown := rr.unanswered[la.personID]
		rr.mu.Unlock()
		if unknown && !dry {
			// The helper did not answer: part of the app may have been moved.
			ev.State, ev.Reason = appUnknown, line.Reason
			ev.StoppedJobs, ev.StoppedText = rep.Stopped, executor.JobsText(rep.Stopped)
			ev.Note = fmt.Sprintf("Preen got no answer from the administrator helper. Part of %s may have been moved: look in your Trash, then scan again.", la.name)
			s.send(ev)
			continue
		}
		why := skipDetail
		switch {
		case have && line.Detail != "":
			why = line.Detail
		case have && line.Reason != "":
			why = line.Reason
		case why == "" && have:
			why = line.State
		}
		ev.State, ev.Reason = "not-uninstalled", line.Reason
		if !have {
			ev.Reason = executor.ReasonAppIncomplete
		}
		ev.StoppedJobs, ev.StoppedText = rep.Stopped, executor.JobsText(rep.Stopped)
		ev.Note = executor.RootNote(rep, why)
		s.send(ev)
	}
}

// partsThatStayed lists the paths of the root parts of an app whose line is not
// trashed.
func (rr *rootRun) partsThatStayed(la *linkedApp) []string {
	rr.mu.Lock()
	defer rr.mu.Unlock()
	var out []string
	for _, it := range la.required {
		if _, planned := rr.cp.byHelp[it.helperID]; !planned {
			continue
		}
		if l, ok := rr.lines[it.id]; !ok || l.State != "trashed" {
			out = append(out, it.path)
		}
	}
	return out
}

// rootPlansAgree compares what the person's plan said of the apps it sends to root
// with what the root plan holds: every such app has its bundle in the root plan
// (the same path and identity), every bundle in the root plan belongs to such an
// app, and the stops of each app are the stops the root plan makes. It returns
// the sentence of the first difference, or "".
func rootPlansAgree(cp *combinedPlan) string {
	if len(cp.apps) == 0 && len(cp.personApps) == 0 {
		return ""
	}
	byKey := map[string]*linkedApp{}
	for _, la := range cp.apps {
		byKey[la.appKey] = la
	}
	seen := map[string]bool{}
	for _, ra := range cp.personApps {
		la := byKey[ra.AppKey]
		switch {
		case la == nil:
			return fmt.Sprintf("The plan sends %s to the administrator's part, but that part does not hold its bundle.", ra.Name)
		case ra.BundlePath != la.path || ra.Identity.Dev != la.ident.Dev || ra.Identity.Ino != la.ident.Ino || !ra.Identity.Birth.Equal(la.ident.Birth):
			return fmt.Sprintf("The bundle of %s is not the same in both parts of the plan.", ra.Name)
		case !sameStrings(ra.Stops, la.stops):
			return fmt.Sprintf("The jobs to stop for %s are not the same in both parts of the plan.", ra.Name)
		}
		seen[ra.AppKey] = true
	}
	for _, la := range cp.apps {
		if !seen[la.appKey] {
			return fmt.Sprintf("The administrator's part holds the bundle of %s, which the plan does not send there.", la.name)
		}
	}
	for _, it := range cp.items {
		if !it.isBundle() {
			continue
		}
		known := false
		for _, la := range cp.apps {
			if la.bundle == it {
				known = true
			}
		}
		if !known {
			return "The administrator's part holds a bundle that belongs to no app of the plan."
		}
	}
	return ""
}

func sameStrings(a, b []string) bool {
	x, y := append([]string(nil), a...), append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	return strings.Join(x, "\x00") == strings.Join(y, "\x00")
}
