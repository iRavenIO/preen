package helper

import (
	"context"
	"errors"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/protect/act"
	"gitlab.com/koushamad/preen/core/protect/scan"
	"gitlab.com/koushamad/preen/core/root"
)

// The Protection ops (phase 2, section 10). They follow scan, plan and execute:
// a scan and a run hold the helper's one job slot, every id is the peer's own,
// and a real run needs the digest of the plan the client was shown.

type protectProgressMsg struct {
	head
	Place    string `json:"place"`
	Files    int    `json:"files"`
	Read     int    `json:"read"`
	Bytes    int64  `json:"bytes"`
	Findings int    `json:"findings"`
}

type protectFindingMsg struct {
	head
	Finding scan.Finding `json:"finding"`
}

type protectScanDoneMsg struct {
	head
	Session string       `json:"session"`
	Verdict scan.Verdict `json:"verdict"`
	Counts  scan.Counts  `json:"counts"`
}

type protectPlanItem struct {
	ID      string   `json:"id"`
	Target  string   `json:"target"`
	Size    int64    `json:"size"`
	Bundle  bool     `json:"bundle"`
	Stops   []string `json:"stops"`
	TurnOff string   `json:"turn_off"`
	Refused bool     `json:"refused"`
	Reason  string   `json:"reason"`
	Line    string   `json:"line"`
}

type protectPlanMsg struct {
	head
	Plan    string            `json:"plan"`
	Digest  string            `json:"digest"`
	Expires time.Time         `json:"expires"`
	Items   []protectPlanItem `json:"items"`
}

type protectResultMsg struct {
	head
	act.Result
}

type protectExecuteDoneMsg struct {
	head
	Plan    string `json:"plan"`
	DryRun  bool   `json:"dry_run"`
	Done    int    `json:"done"`
	Refused int    `json:"refused"`
	Failed  int    `json:"failed"`
}

// progressEvery is the least time between two protect_progress events.
const progressEvery = 250 * time.Millisecond

func (h *Handler) protectScan(c *Conn, p root.Person, req Request, send func([]byte)) []byte {
	id := req.ID
	if !h.room(p.UID()) {
		return errReply(id, CodeBusy, tooManyMessage)
	}
	j, ctx, e := h.begin(c, OpProtectScan, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	ctx, stop := context.WithTimeout(ctx, h.cfg.ScanTimeout)
	defer stop()
	var last time.Time
	session, res, err := h.cfg.Engine.ProtectScan(ctx, p, func(pr scan.Progress) {
		if now := h.now(); last.IsZero() || now.Sub(last) >= progressEvery {
			last = now
			send(marshal(protectProgressMsg{head: head{ID: id, Type: "protect_progress"}, Place: pr.Place, Files: pr.Counts.Files,
				Read: pr.Counts.Read, Bytes: pr.Counts.Bytes, Findings: pr.Findings}))
		}
	})
	switch {
	case err != nil:
		return errOf(id, mapErr(err, CodeUnknownSession))
	case ctx.Err() != nil || res.Cancelled:
		return errReply(id, CodeCancelled, "the scan was cancelled or took too long")
	case len(res.Findings) > h.cfg.MaxScanItems:
		return errReply(id, CodeTooLarge, "the scan found more than the helper sends")
	}
	if !h.own(session, ownedID{uid: p.UID(), protect: true}) {
		return errReply(id, CodeBusy, tooManyMessage)
	}
	for _, f := range res.Findings {
		send(marshal(protectFindingMsg{head: head{ID: id, Type: "protect_finding"}, Finding: f}))
	}
	return marshal(protectScanDoneMsg{head: head{ID: id, Type: "protect_scan_done"}, Session: session, Verdict: res.Verdict, Counts: res.Counts})
}

func (h *Handler) protectPlan(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	if _, ok := h.protectOwnedBy(req.Session, p.UID(), false); !ok {
		return errReply(id, CodeUnknownSession, "no such scan for this person")
	}
	if !h.room(p.UID()) {
		return errReply(id, CodeBusy, tooManyMessage)
	}
	j, ctx, e := h.begin(c, OpProtectPlan, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	pl, err := h.cfg.Engine.ProtectPlan(ctx, p, req.Session, req.Items)
	if err != nil {
		return errOf(id, mapErr(err, CodeUnknownSession))
	}
	if !h.own(pl.ID, ownedID{uid: p.UID(), digest: pl.Digest, plan: true, protect: true}) {
		return errReply(id, CodeBusy, tooManyMessage)
	}
	return marshal(protectPlanOf(id, pl))
}

func protectPlanOf(id string, pl *act.Plan) protectPlanMsg {
	m := protectPlanMsg{head: head{ID: id, Type: "protect_plan"}, Plan: pl.ID, Digest: pl.Digest, Expires: pl.Expires.UTC(),
		Items: []protectPlanItem{}}
	for _, it := range pl.Items {
		pi := protectPlanItem{ID: it.FindingID, Target: it.Target, Size: it.Size, Bundle: it.IsAppBundle(), Stops: []string{},
			Refused: it.Refused != "", Reason: string(it.Refused), Line: it.Line}
		for _, pr := range it.Procs {
			pi.Stops = append(pi.Stops, pr.Path)
		}
		if it.Agent != "" {
			pi.TurnOff = it.Agent
		}
		if pi.Line == "" {
			pi.Line = it.Note
		}
		m.Items = append(m.Items, pi)
	}
	return m
}

func (h *Handler) protectExecute(c *Conn, p root.Person, req Request, send func([]byte)) []byte {
	id := req.ID
	o, ok := h.protectOwnedBy(req.Plan, p.UID(), true)
	if !ok {
		if h.expiredFor(req.Plan, p.UID()) {
			return errReply(id, CodePlanExpired, "the plan is past its time: scan again")
		}
		return errReply(id, CodeUnknownPlan, "no such plan for this person")
	}
	if !req.DryRun && (req.Confirm == "" || req.Confirm != o.digest) {
		// Nothing runs, and the plan is not spent by the try.
		return errReply(id, CodeConfirmMismatch, "the confirmation is not the digest of this plan")
	}
	j, ctx, e := h.begin(c, OpProtectExecute, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	h.setJob(j, func(j *job) { j.plan = req.Plan })
	results, err := h.cfg.Engine.ProtectExecute(ctx, p, req.Plan, req.DryRun, req.Confirm)
	if !errors.Is(err, engine.ErrBusy) && !errors.Is(err, root.ErrBusy) && !errors.Is(err, engine.ErrRootConfirmMismatch) {
		// The engine spends a plan once it takes it.
		h.forget(req.Plan)
	}
	if err != nil {
		return errOf(id, mapErr(err, CodeUnknownPlan))
	}
	done := protectExecuteDoneMsg{head: head{ID: id, Type: "protect_execute_done"}, Plan: req.Plan, DryRun: req.DryRun}
	for _, r := range results {
		send(marshal(protectResultMsg{head: head{ID: id, Type: "protect_result"}, Result: r}))
		switch r.State {
		case act.StateDone, act.StateDryRun:
			done.Done++
		case act.StateRefused:
			done.Refused++
		default:
			done.Failed++
		}
	}
	return marshal(done)
}
