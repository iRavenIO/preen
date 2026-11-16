package serve

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/records"
)

// The run across both engines (design 5.4 and 5.5). The person's items run
// first, in the person's engine, which puts the app bundles last. Then the root
// plan runs at the helper. The window sees normal result events and one
// run_done.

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
	sum    adminRunBody
}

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
			rr.reportLocked(it, hwLine{Item: it.helperID, Path: it.path, State: state, Reason: reason, Detail: detail, DryRun: rr.dry})
		}
		rr.mu.Unlock()
	}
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
		rr.settle("failed", end.code, "the run did not end well ("+reasonText(end.code, end.msg)+"); the item may have been moved, look in the log")
	default:
		done := end.reply.v.(*hwRunDone)
		switch {
		case done.Plan != cp.q || done.DryRun != dry:
			rr.settle("failed", rcBadReply, "the helper's reply is not for this run")
			end = callEnd{code: rcBadReply, msg: "the helper's reply is not for this run"}
		case done.Cancelled:
			rr.settle("skipped", "cancelled", "the run was cancelled")
			rr.sum.Changed, rr.sum.Cancelled = done.Changed, true
		default:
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
	if !s.now().Before(cp.expires) {
		s.finish(id)
		s.sendError(id, codePlanExpired, "the plan is too old to run")
		return
	}
	var before *int64
	if !dry {
		before = s.measureFree()
	}
	var pr personRun
	var startupTot *startupTotalsBody
	if cp.person {
		var fail func() bool
		pr, startupTot, fail = s.runPersonPart(ctx, req, id, dry, cp)
		if fail != nil && fail() {
			return
		}
		if pr.out.FreeBefore != nil {
			before = pr.out.FreeBefore
		}
	}
	rr := &rootRun{s: s, reqID: id, cp: cp, dry: dry, store: s.eng.Records(), seen: map[string]bool{}}
	switch {
	case ctx.Err() != nil:
		rr.settle("skipped", "cancelled", "the run was cancelled before the system part")
		rr.sum.Cancelled = true
	case pr.err != nil:
		rr.settle("skipped", "not-run", "the person's part of the run failed, so the system part did not run")
	default:
		rr.run(ctx)
	}
	var after *int64
	if !dry {
		after = s.measureFree()
	}
	s.finish(id)
	rr.mu.Lock()
	admin := rr.sum
	rr.mu.Unlock()
	done := s.runDone(id, pr, &admin, before, after)
	done.Summary.DryRun = dry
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
func (s *server) runPersonPart(ctx context.Context, req request, id string, dry bool, cp *combinedPlan) (personRun, *startupTotalsBody, func() bool) {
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
	pr, code, msg := s.personPart(ctx, req, id, dry)
	return pr, nil, func() bool {
		if code == "" {
			return false
		}
		s.finish(id)
		s.sendError(id, code, msg)
		return true
	}
}
