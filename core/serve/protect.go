package serve

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/protect/act"
	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/protect/scan"
)

// protectState is what the server keeps for the Protection requests: one scan
// at a time, and the result of the last scan under its id. protMu guards it.
type protectState struct {
	// protScan runs the scan: scan.Scan, or a fake in tests.
	protScan func(context.Context, scan.Options) (scan.Result, error)
	// protFile judges one file: scan.ScanFile, or a fake in tests.
	protFile    func(context.Context, scan.Options, string) (scan.Result, error)
	protMu      sync.Mutex
	protRunning bool
	protID      string
	protRes     scan.Result
	// protFullID and protFullRes are the last scan other than protect_file: a
	// judgement of one file does not take its place, so the page's plans stay.
	protFullID  string
	protFullRes scan.Result
	protSeq     int

	// protPlans are the plans made from protRes, by plan id, oldest first in
	// protOrder. A client names a plan by its id; the engine runs its own copy.
	protPlans map[string]*act.Plan
	protOrder []string
	// protExecuting is set while a protect_execute runs.
	protExecuting bool
	// protApplying is set while an applied (real) protect_execute runs. A plan is
	// not made then. protRunGen counts the applied runs that ended: a plan that
	// was being made while one ran is dropped.
	protApplying bool
	protRunGen   int
	// protIsRoot says whether the server runs as root; nil means
	// plan.RunsAsRoot.
	protIsRoot func() bool
}

// Limits of the Protection plans.
const (
	maxProtectPlans = 8
	maxProtectIDs   = 10_000
)

// protectProgressEvent tells how far a Protection scan has come.
type protectProgressEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Place     string `json:"place"`
	Files     int    `json:"files"`
	Read      int    `json:"read"`
	Bytes     int64  `json:"bytes"`
	Findings  int    `json:"findings"`
}

// protectScanDoneEvent answers a protect_scan. The result is embedded, so its
// fields are top-level keys under the names of its json tags.
type protectScanDoneEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Scan      string `json:"scan"`
	scan.Result
}

// protectEntryBody is one entry of the keep list as the client sees it.
type protectEntryBody struct {
	SHA256 string `json:"sha256"`
	Path   string `json:"path"`
	Key    string `json:"key"`
}

// protectIgnoreDoneEvent answers a protect_ignore. Removed is sent only for
// the remove op.
type protectIgnoreDoneEvent struct {
	Type      string             `json:"type"`
	RequestID string             `json:"request_id"`
	Removed   *bool              `json:"removed,omitempty"`
	Entries   []protectEntryBody `json:"entries"`
}

// protectItemBody is one item of a Protection plan as the client sees it.
// The idents, the digest, the programs and the home stay in the engine.
type protectItemBody struct {
	FindingID string       `json:"finding_id"`
	Path      string       `json:"path"`
	Group     string       `json:"group"`
	Family    string       `json:"family,omitempty"`
	Choice    act.Choice   `json:"choice"`
	Offers    []act.Choice `json:"offers"`
	Refused   act.Reason   `json:"refused,omitempty"`
	Line      string       `json:"line,omitempty"`
	Target    string       `json:"target,omitempty"`
	Size      int64        `json:"size"`
	Note      string       `json:"note,omitempty"`
}

// protectPlanDoneEvent answers a protect_plan.
type protectPlanDoneEvent struct {
	Type              string            `json:"type"`
	RequestID         string            `json:"request_id"`
	Plan              string            `json:"plan"`
	ExpiresIn         int64             `json:"expires_in"`
	DeletePermanently bool              `json:"delete_permanently"`
	DeleteCount       int               `json:"delete_count"`
	DeleteSize        int64             `json:"delete_size"`
	Items             []protectItemBody `json:"items"`
}

// protectResultEvent is what became of one finding of a protect_execute.
type protectResultEvent struct {
	Type       string     `json:"type"`
	RequestID  string     `json:"request_id"`
	FindingID  string     `json:"finding_id"`
	Path       string     `json:"path"`
	Choice     act.Choice `json:"choice"`
	State      string     `json:"state"`
	Reason     act.Reason `json:"reason,omitempty"`
	Line       string     `json:"line"`
	Steps      []string   `json:"steps,omitempty"`
	Quarantine string     `json:"quarantine_id,omitempty"`
	Bytes      int64      `json:"bytes,omitempty"`
}

// protectExecuteDoneEvent ends a protect_execute. Bytes is the sum of the
// findings that were done.
type protectExecuteDoneEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	DryRun    bool   `json:"dry_run"`
	Done      int    `json:"done"`
	Refused   int    `json:"refused"`
	Failed    int    `json:"failed"`
	Bytes     int64  `json:"bytes"`
}

// The fixed texts of the Protection requests. The raw error goes to the
// diagnostics only: it can hold a path.
const (
	protectFailedText     = "the Protection scan could not run"
	protectBusyText       = "a Protection scan is already running"
	protectBadPathText    = "path is not one Preen takes"
	protectKeepUnreadNote = "The list of findings you keep could not be read."
	protectListReadText   = "the list of findings you keep could not be read"
	protectListWriteText  = "the list of findings you keep could not be written"
	protectBadEntryText   = "the entry is not well formed"
	protectBadOpText      = "op is list or remove"
	protectRunBusyText    = "a Protection run is going on"
	protectStaleText      = "the Protection scan is not the last one; scan again"
	protectNotInScanText  = "a finding is not in the scan"
	protectBothText       = "a finding is both picked and kept"
	protectTooManyText    = "too many findings"
	protectPlanFailedText = "the plan could not be made"
	protectRunFailedText  = "the run could not start"
	protectNoLogText      = "the run log could not be opened"
	protectCountUsedText  = "The plan is used up: make the plan again."
)

// protectScan runs one Protection scan of the person's home. It reads only;
// nothing is moved or changed. No path comes from the client.
func (s *server) protectScan(req request) {
	s.protectSession(req, "protect_scan", s.protScan)
}

// protectFile judges one file the client names, and keeps the answer as a scan
// of its own, so that protect_plan and protect_execute take it as it is. It
// moves nothing.
func (s *server) protectFile(req request) {
	if !scan.ValidPath(req.Path) {
		s.sendError(req.RequestID, codeBadRequest, protectBadPathText)
		return
	}
	s.protectSession(req, "protect_file", func(ctx context.Context, o scan.Options) (scan.Result, error) {
		return s.protFile(ctx, o, req.Path)
	})
}

// protectSession runs one scan and keeps its result: the finding's messages,
// the limits and the errors are the same for every kind of scan.
func (s *server) protectSession(req request, name string, run func(context.Context, scan.Options) (scan.Result, error)) {
	s.protMu.Lock()
	if s.protRunning {
		s.protMu.Unlock()
		s.sendError(req.RequestID, codeBusy, protectBusyText)
		return
	}
	if s.protExecuting || s.protRootBusy {
		s.protMu.Unlock()
		s.sendError(req.RequestID, codeBusy, protectRunBusyText)
		return
	}
	s.protRunning = true
	s.protMu.Unlock()
	ctx, ok := s.start(req.RequestID, name)
	if !ok {
		s.protMu.Lock()
		s.protRunning = false
		s.protMu.Unlock()
		return
	}
	go func() {
		defer s.wg.Done()
		id := req.RequestID
		done := func() {
			s.protMu.Lock()
			s.protRunning = false
			s.protMu.Unlock()
		}
		home, err := s.home()
		var res scan.Result
		var notes []string
		if err == nil {
			o := scan.Options{Home: home, Version: s.version}
			st, oerr := ignore.OpenAt(home)
			var m ignore.Matcher
			if oerr == nil {
				m, oerr = st.Matcher()
			}
			if oerr != nil {
				s.diag("%s: keep list: %v", name, oerr)
				notes = append(notes, protectKeepUnreadNote)
			} else {
				o.Ignore = m
			}
			var progMu sync.Mutex
			var last time.Time
			o.Progress = func(p scan.Progress) {
				progMu.Lock()
				due := last.IsZero() || s.now().Sub(last) >= progressEvery
				if due {
					last = s.now()
				}
				progMu.Unlock()
				if !due {
					return
				}
				s.send(protectProgressEvent{Type: "protect_progress", RequestID: id,
					Place: plainNodeName(p.Place), Files: p.Counts.Files, Read: p.Counts.Read,
					Bytes: p.Counts.Bytes, Findings: p.Findings})
			}
			res, err = run(ctx, o)
		}
		stopped := ctx.Err() != nil
		switch {
		case stopped && (err != nil || res.Cancelled), err == nil && res.Cancelled:
			s.finish(id)
			done()
			s.sendError(id, codeCancelled, "the request was cancelled")
			return
		case err != nil:
			s.diag("%s: %v", name, err)
			s.finish(id)
			done()
			s.sendError(id, codeProtectFailed, protectFailedText)
			return
		}
		if res.Findings == nil {
			res.Findings = []scan.Finding{}
		}
		res.Notes = append(res.Notes, notes...)
		s.protMu.Lock()
		s.protSeq++
		sid := "p" + strconv.Itoa(s.protSeq)
		s.protID, s.protRes = sid, res
		if name != "protect_file" {
			s.protFullID, s.protFullRes = sid, res
			s.protPlans, s.protOrder = nil, nil
		}
		s.protRunning = false
		s.protMu.Unlock()
		s.finish(id)
		s.send(protectScanDoneEvent{Type: "protect_scan_done", RequestID: id, Scan: sid, Result: res})
	}()
}

// protectIgnore lists the keep list or takes one entry off it. It is short and
// runs inline. Adding is not offered here: Keep is a choice of a plan.
func (s *server) protectIgnore(req request) {
	id := req.RequestID
	if req.Op != "list" && req.Op != "remove" {
		s.sendError(id, codeBadRequest, protectBadOpText)
		return
	}
	var e ignore.Entry
	if req.Op == "remove" {
		if req.Entry == nil || ignore.Check(*req.Entry) != nil {
			s.sendError(id, codeBadRequest, protectBadEntryText)
			return
		}
		e = *req.Entry
	}
	s.protMu.Lock()
	defer s.protMu.Unlock()
	home, err := s.home()
	var st *ignore.Store
	if err == nil {
		st, err = ignore.OpenAt(home)
	}
	if err != nil {
		s.diag("protect_ignore: %v", err)
		s.sendError(id, codeProtectFailed, protectListReadText)
		return
	}
	ev := protectIgnoreDoneEvent{Type: "protect_ignore_done", RequestID: id}
	if req.Op == "remove" {
		removed, err := st.Remove(e)
		if err != nil {
			s.diag("protect_ignore: remove: %v", err)
			if errors.Is(err, ignore.ErrRead) {
				s.sendError(id, codeProtectFailed, protectListReadText)
				return
			}
			s.sendError(id, codeProtectFailed, protectListWriteText)
			return
		}
		ev.Removed = &removed
	}
	es, err := st.List()
	if err != nil {
		s.diag("protect_ignore: list: %v", err)
		s.sendError(id, codeProtectFailed, protectListReadText)
		return
	}
	ev.Entries = make([]protectEntryBody, 0, len(es))
	for _, x := range es {
		ev.Entries = append(ev.Entries, protectEntryBody{SHA256: x.SHA256, Path: x.Path, Key: x.Key})
	}
	s.send(ev)
}

// protectPlan makes a plan from the last Protection scan. The client names the
// scan and the findings by id; the engine plans from its own copy of the
// result and keeps the plan. Nothing is moved or changed here.
func (s *server) protectPlan(req request) {
	id := req.RequestID
	if len(req.Picks)+len(req.Keeps) > maxProtectIDs {
		s.sendError(id, codeBadRequest, protectTooManyText)
		return
	}
	s.protMu.Lock()
	if s.protRunning {
		s.protMu.Unlock()
		s.sendError(id, codeBusy, protectBusyText)
		return
	}
	if s.protApplying {
		// The run may move the findings, and the plan would be dropped when it ends.
		s.protMu.Unlock()
		s.sendError(id, codeBusy, protectRunBusyText)
		return
	}
	res, held := s.protHeld(req.Scan)
	if !held {
		s.protMu.Unlock()
		s.sendError(id, codeUnknownSession, protectStaleText)
		return
	}
	gen := s.protRunGen
	s.protMu.Unlock()
	known := make(map[string]bool, len(res.Findings))
	for _, f := range res.Findings {
		known[f.ID] = true
	}
	picked := make(map[string]bool, len(req.Picks))
	for _, x := range req.Picks {
		if !known[x] {
			s.sendError(id, codeBadRequest, protectNotInScanText)
			return
		}
		picked[x] = true
	}
	for _, x := range req.Keeps {
		if !known[x] {
			s.sendError(id, codeBadRequest, protectNotInScanText)
			return
		}
		if picked[x] {
			s.sendError(id, codeBadRequest, protectBothText)
			return
		}
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		home, err := s.home()
		var p *act.Plan
		if err == nil {
			p, err = act.BuildPlan(res, act.Options{Home: home, Picks: req.Picks, Keeps: req.Keeps, Delete: req.DeletePermanently, OnlyPicks: true})
		}
		if err != nil {
			s.diag("protect_plan: %v", err)
			s.sendError(id, codeProtectPlanFailed, protectPlanFailedText)
			return
		}
		s.protMu.Lock()
		if _, held := s.protHeld(req.Scan); !held || s.protRunGen != gen || s.protApplying {
			// A newer scan or an applied run came in while the plan was made.
			s.protMu.Unlock()
			s.sendError(id, codeUnknownSession, protectStaleText)
			return
		}
		if s.protPlans == nil {
			s.protPlans = map[string]*act.Plan{}
		}
		s.protPlans[p.ID] = p
		s.protOrder = append(s.protOrder, p.ID)
		for len(s.protOrder) > maxProtectPlans {
			delete(s.protPlans, s.protOrder[0])
			s.protOrder = s.protOrder[1:]
		}
		s.protMu.Unlock()
		n, size := p.DeleteCount()
		left := p.Expires.Sub(s.now()) / time.Second
		if left < 0 {
			left = 0
		}
		ev := protectPlanDoneEvent{Type: "protect_plan_done", RequestID: id, Plan: p.ID, ExpiresIn: int64(left),
			DeletePermanently: p.Delete, DeleteCount: n, DeleteSize: size, Items: make([]protectItemBody, 0, len(p.Items))}
		for _, it := range p.Items {
			ev.Items = append(ev.Items, protectItemBody{FindingID: it.FindingID, Path: plainNodeName(it.Path),
				Group: it.Group, Family: plainNodeName(it.Family), Choice: it.Choice, Offers: it.Offers,
				Refused: it.Refused, Line: plainNodeName(it.Line), Target: plainNodeName(it.Target),
				Size: it.Size, Note: plainNodeName(it.Note)})
		}
		s.send(ev)
	}()
}

// takeProtectPlan drops a plan from the kept ones. protMu must be held.
func (s *server) takeProtectPlan(pid string) {
	delete(s.protPlans, pid)
	for i, x := range s.protOrder {
		if x == pid {
			s.protOrder = append(s.protOrder[:i:i], s.protOrder[i+1:]...)
			break
		}
	}
}

// protectRunError maps an error of a whole run to its code and words. The
// words of act's errors hold no path.
func protectRunError(err error) (string, string) {
	switch {
	case errors.Is(err, act.ErrExpired):
		return codePlanExpired, err.Error()
	case errors.Is(err, act.ErrUsed):
		return codePlanUsed, err.Error()
	case errors.Is(err, act.ErrDigest):
		return codePlanFailed, err.Error()
	case errors.Is(err, act.ErrAsRoot):
		return codePermanentAsRoot, err.Error()
	case errors.Is(err, act.ErrNoCount), errors.Is(err, act.ErrBadCount):
		return codeCountMismatch, err.Error()
	}
	return codeProtectRunFailed, protectRunFailedText
}

// protectExecute runs a kept Protection plan. Without "dry_run":false it is a
// dry run and changes nothing. A real run takes the plan, so it runs once, and
// leaves the scan stale: the client must scan again.
func (s *server) protectExecute(req request) {
	id := req.RequestID
	apply := req.DryRun != nil && !*req.DryRun
	ctx, ok := s.start(id, "protect_execute")
	if !ok {
		return
	}
	refuse := func(code, msg string) {
		s.protMu.Unlock()
		s.finish(id)
		s.wg.Done()
		s.sendError(id, code, msg)
	}
	s.protMu.Lock()
	if s.protRunning {
		refuse(codeBusy, protectBusyText)
		return
	}
	if s.protExecuting || s.protRootBusy {
		refuse(codeBusy, protectRunBusyText)
		return
	}
	p := s.protPlans[req.Plan]
	if req.Plan == "" || p == nil {
		refuse(codeUnknownPlan, plan.ErrUnknownPlan.Error())
		return
	}
	isRoot := s.protIsRoot
	if isRoot == nil {
		isRoot = plan.RunsAsRoot
	}
	// Only a real run is refused as root. A dry run changes nothing, so it may
	// show what the plan would do.
	if apply && p.Delete && isRoot() {
		refuse(codePermanentAsRoot, plan.ErrPermanentAsRoot.Error())
		return
	}
	ro := act.RunOptions{Apply: apply, ConfirmedCount: req.ConfirmedCount}
	if apply {
		// The count is checked here too. A wrong count uses the plan up: it is never
		// tried a second time. act.Execute checks the count again.
		if n, _ := p.DeleteCount(); n > 0 {
			switch {
			case req.ConfirmedCount == nil:
				refuse(codeCountMismatch, act.ErrNoCount.Error())
				return
			case *req.ConfirmedCount != n:
				s.takeProtectPlan(p.ID)
				refuse(codeCountMismatch, act.ErrBadCount.Error()+" "+protectCountUsedText)
				return
			}
		}
		st := s.eng.Records()
		if st == nil {
			refuse(codeProtectRunFailed, protectNoLogText)
			return
		}
		ro.Log = st
		s.takeProtectPlan(p.ID)
	}
	s.protExecuting = true
	s.protApplying = apply
	s.protMu.Unlock()
	go func() {
		defer s.wg.Done()
		var results []act.Result
		var err error
		unlock, held := func() {}, error(nil)
		if apply {
			unlock, held = s.hold(false)
		}
		if held != nil {
			err = held
		} else {
			results, err = act.Execute(ctx, p, ro)
			unlock()
		}
		stopped := ctx.Err() != nil
		s.protMu.Lock()
		s.protExecuting = false
		s.protApplying = false
		if apply {
			// Whatever the result, items may have moved: the scan and every plan made
			// from it go, and the next plan needs a new scan.
			s.protID, s.protRes = "", scan.Result{}
			s.protFullID, s.protFullRes = "", scan.Result{}
			s.protPlans, s.protOrder = nil, nil
			s.protRunGen++
		}
		s.protMu.Unlock()
		if err != nil {
			code, msg := protectRunError(err)
			if code == codeProtectRunFailed {
				s.diag("protect_execute: %v", err)
			}
			s.finish(id)
			s.sendError(id, code, msg)
			return
		}
		done := protectExecuteDoneEvent{Type: "protect_execute_done", RequestID: id, DryRun: !apply}
		for _, r := range results {
			steps := make([]string, 0, len(r.Steps))
			for _, x := range r.Steps {
				steps = append(steps, plainNodeName(x))
			}
			if len(steps) == 0 {
				steps = nil
			}
			s.send(protectResultEvent{Type: "protect_result", RequestID: id, FindingID: r.FindingID,
				Path: plainNodeName(r.Path), Choice: r.Choice, State: r.State, Reason: r.Reason,
				Line: plainNodeName(r.Line), Steps: steps, Quarantine: r.Quarantine, Bytes: r.Bytes})
			switch r.State {
			case act.StateDone:
				done.Done++
				done.Bytes += r.Bytes
			case act.StateRefused:
				done.Refused++
			case act.StateFailed:
				done.Failed++
			}
		}
		s.finish(id)
		if stopped {
			s.sendError(id, codeCancelled, "the request was cancelled")
			return
		}
		s.send(done)
	}()
}

// protHeld is the result of the scan named, when the engine still keeps it.
// protMu is held.
func (s *server) protHeld(id string) (scan.Result, bool) {
	switch id {
	case "":
	case s.protID:
		return s.protRes, true
	case s.protFullID:
		return s.protFullRes, true
	}
	return scan.Result{}, false
}
