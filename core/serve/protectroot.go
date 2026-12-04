package serve

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/protect/act"
	"gitlab.com/koushamad/preen/core/protect/scan"
)

// The Protection findings the person's engine refuses needs-helper go to the
// root helper (phase 2 design, section 10). The client names only finding ids
// and a plan id; serve relays root's own scan, plan and run, and keeps the
// digest of each root plan so that it never travels to the client.

// The ops of the helper's Protection.
const (
	opProtectScan    = "protect_scan"
	opProtectPlan    = "protect_plan"
	opProtectExecute = "protect_execute"
)

const (
	// maxRootProtectPlans is the most root Protection plans serve keeps; the
	// oldest goes.
	maxRootProtectPlans = 2
	// maxRootFindings is the most findings one root scan may send: the
	// helper's own limit (helper.DefaultMaxScanItems).
	maxRootFindings = 100_000
	// maxRootStops is the most programs one plan item may stop.
	maxRootStops = 256
)

// The words of the root Protection requests.
const (
	protectRootNotFoundLine = "It was not found again, so nothing was planned."
	protectRootPicksText    = "protect_root_plan needs 1 to 10000 picks"
)

// rootProtectPlan is what serve keeps of one root plan: the digest the helper
// wants for a real run, its expiry, and the path of each finding.
type rootProtectPlan struct {
	digest  string
	expires time.Time
	paths   map[string]string
}

// protectRootState is the state of the root Protection requests. protMu
// guards it.
type protectRootState struct {
	// protRootBusy is set while a protect_root_plan or protect_root_execute runs.
	protRootBusy  bool
	protRootPlans map[string]*rootProtectPlan
	protRootOrder []string
}

// The helper's Protection messages, decoded strictly.

type hwProtectProgress struct {
	hwHead
	Place    string `json:"place"`
	Files    int    `json:"files"`
	Read     int    `json:"read"`
	Bytes    int64  `json:"bytes"`
	Findings int    `json:"findings"`
}

func (m *hwProtectProgress) check() error {
	return firstErr(m.hwHead.check(), plainStr("place", m.Place, maxHelperStr), nonNeg("files", int64(m.Files)),
		nonNeg("read", int64(m.Read)), nonNeg("bytes", m.Bytes), nonNeg("findings", int64(m.Findings)))
}

type hwProtectFinding struct {
	hwHead
	Finding scan.Finding `json:"finding"`
}

func (m *hwProtectFinding) check() error {
	f := &m.Finding
	if len(f.PIDs) > maxHelperList || len(f.Reasons) > maxHelperList {
		return errors.New("a finding holds too many entries")
	}
	return firstErr(m.hwHead.check(), plainID("finding id", f.ID, true), cleanAbs("finding path", f.Path, true),
		nonNeg("finding size", f.Size), plainStr("finding sha256", f.SHA256, 128), plainStr("finding group", string(f.Group), 64),
		plainStr("finding family", f.Family, maxHelperStr), plainStr("finding severity", f.Severity, 64),
		plainStr("finding source", f.Source, 256), plainStr("finding rule", f.RuleID, maxHelperStr),
		plainStr("finding key", f.Key, maxHelperStr), plainStr("finding description", f.Desc, maxHelperStr),
		plainStr("finding started_by", f.StartedBy, maxHelperStr), plainStr("finding user", f.User, 256),
		plainStr("finding parent", f.Parent, maxHelperStr), plainStr("finding signature", f.Signature, maxHelperStr),
		strList("finding reasons", f.Reasons, maxHelperList, maxHelperStr))
}

type hwProtectScanDone struct {
	hwHead
	Session string       `json:"session"`
	Verdict scan.Verdict `json:"verdict"`
	Counts  scan.Counts  `json:"counts"`
}

func (m *hwProtectScanDone) check() error {
	return firstErr(m.hwHead.check(), plainID("session", m.Session, true),
		word("verdict", string(m.Verdict), string(scan.VerdictClean), string(scan.VerdictFound), string(scan.VerdictIncomplete)))
}

type hwProtectPlanItem struct {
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

func (it *hwProtectPlanItem) check() error {
	if it.Refused != (it.Reason != "") {
		return errors.New("an item is refused without a reason, or has a reason but is not refused")
	}
	if len(it.Stops) > maxRootStops {
		return errors.New("an item stops too many programs")
	}
	for _, p := range it.Stops {
		if err := cleanAbs("stops", p, false); err != nil {
			return err
		}
	}
	return firstErr(plainID("item id", it.ID, true), cleanAbs("target", it.Target, true), nonNeg("size", it.Size),
		cleanAbs("turn_off", it.TurnOff, true), plainID("reason", it.Reason, false), plainStr("line", it.Line, maxHelperStr))
}

type hwProtectPlan struct {
	hwHead
	Plan    string              `json:"plan"`
	Digest  string              `json:"digest"`
	Expires time.Time           `json:"expires"`
	Items   []hwProtectPlanItem `json:"items"`
}

func (m *hwProtectPlan) check() error {
	if len(m.Items) > maxProtectIDs {
		return errors.New("the plan holds too many items")
	}
	if m.Expires.IsZero() {
		return errors.New("the plan has no expiry")
	}
	seen := make(map[string]bool, len(m.Items))
	for i := range m.Items {
		if err := m.Items[i].check(); err != nil {
			return err
		}
		if seen[m.Items[i].ID] {
			return errors.New("the plan names an item twice")
		}
		seen[m.Items[i].ID] = true
	}
	return firstErr(m.hwHead.check(), plainID("plan", m.Plan, true), plainID("digest", m.Digest, true))
}

type hwProtectResult struct {
	hwHead
	act.Result
}

func (m *hwProtectResult) check() error {
	r := &m.Result
	return firstErr(m.hwHead.check(), plainID("finding_id", r.FindingID, true), plainStr("path", r.Path, maxHelperStr),
		word("choice", string(r.Choice), "", string(act.Quarantine)),
		word("state", r.State, act.StateDone, act.StateRefused, act.StateFailed, act.StateDryRun),
		plainID("reason", string(r.Reason), false), plainStr("line", r.Line, maxHelperStr), strList("steps", r.Steps, 64, maxHelperStr),
		plainID("record", r.Quarantine, false), nonNeg("bytes", r.Bytes))
}

type hwProtectExecuteDone struct {
	hwHead
	Plan    string `json:"plan"`
	DryRun  bool   `json:"dry_run"`
	Done    int    `json:"done"`
	Refused int    `json:"refused"`
	Failed  int    `json:"failed"`
}

func (m *hwProtectExecuteDone) check() error {
	return firstErr(m.hwHead.check(), plainID("plan", m.Plan, true), nonNeg("done", int64(m.Done)),
		nonNeg("refused", int64(m.Refused)), nonNeg("failed", int64(m.Failed)))
}

// What the client gets.

type protectRootItemBody struct {
	FindingID string   `json:"finding_id"`
	Path      string   `json:"path"`
	Target    string   `json:"target"`
	Size      int64    `json:"size"`
	Bundle    bool     `json:"bundle"`
	Stops     []string `json:"stops"`
	TurnOff   string   `json:"turn_off"`
	Refused   string   `json:"refused,omitempty"`
	Line      string   `json:"line"`
}

type protectRootPlanDoneEvent struct {
	Type      string                `json:"type"`
	RequestID string                `json:"request_id"`
	Plan      string                `json:"plan"`
	ExpiresIn int64                 `json:"expires_in"`
	Items     []protectRootItemBody `json:"items"`
}

type protectRootResultEvent struct {
	Type      string     `json:"type"`
	RequestID string     `json:"request_id"`
	FindingID string     `json:"finding_id"`
	Path      string     `json:"path"`
	State     string     `json:"state"`
	Reason    act.Reason `json:"reason,omitempty"`
	Line      string     `json:"line"`
	Steps     []string   `json:"steps"`
	Record    string     `json:"record,omitempty"`
}

type protectRootExecuteDoneEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	DryRun    bool   `json:"dry_run"`
	Done      int    `json:"done"`
	Refused   int    `json:"refused"`
	Failed    int    `json:"failed"`
}

// protRootTake marks a root Protection call as running. It sends the busy
// error and reports false when a Protection scan or run of the person, or
// another root call, is going on.
func (s *server) protRootTake(id string) bool {
	s.protMu.Lock()
	defer s.protMu.Unlock()
	switch {
	case s.protRunning:
		s.sendError(id, codeBusy, protectBusyText)
		return false
	case s.protExecuting:
		s.sendError(id, codeBusy, protectRunBusyText)
		return false
	case s.protRootBusy:
		s.sendError(id, codeBusy, protectRunBusyText)
		return false
	}
	s.protRootBusy = true
	return true
}

func (s *server) protRootRelease() {
	s.protMu.Lock()
	s.protRootBusy = false
	s.protMu.Unlock()
}

// protRootFailure sends the error of a root call that ended without a reply.
func (s *server) protRootFailure(id string, end callEnd, stopped bool) {
	if end.code == "cancelled" || stopped {
		s.sendError(id, codeCancelled, "the request was cancelled")
		return
	}
	s.rootFailure(id, end)
}

// protectRootPlan runs root's Protection scan, plans the picks it found again
// and answers the plan. Nothing is moved or changed.
func (s *server) protectRootPlan(req request) {
	id := req.RequestID
	if len(req.Picks) == 0 || len(req.Picks) > maxProtectIDs {
		s.sendError(id, codeBadRequest, protectRootPicksText)
		return
	}
	seen := make(map[string]bool, len(req.Picks))
	for _, p := range req.Picks {
		if err := plainID("pick", p, true); err != nil {
			s.sendError(id, codeBadRequest, "protect_root_plan: "+err.Error())
			return
		}
		if strings.Contains(p, "/") {
			// A finding id is a hash, never a path.
			s.sendError(id, codeBadRequest, "protect_root_plan: a pick is a finding id, not a path")
			return
		}
		if seen[p] {
			s.sendError(id, codeBadRequest, "protect_root_plan names a pick twice")
			return
		}
		seen[p] = true
	}
	picks := append([]string(nil), req.Picks...)
	if !s.protRootTake(id) {
		return
	}
	ctx, ok := s.start(id, "protect_root_plan")
	if !ok {
		s.protRootRelease()
		return
	}
	go func() {
		defer s.wg.Done()
		end := func() {
			s.finish(id)
			s.protRootRelease()
		}
		// 1. Root's scan. The findings come as events, collected under fmu: a
		// call can end by its limit while an event is taken.
		var fmu sync.Mutex
		found := map[string]string{}
		on := func(m helperMsg) error {
			switch v := m.v.(type) {
			case *hwProtectProgress:
				s.send(protectProgressEvent{Type: "protect_progress", RequestID: id, Place: plainNodeName(v.Place), Files: v.Files,
					Read: v.Read, Bytes: v.Bytes, Findings: v.Findings})
			case *hwProtectFinding:
				fmu.Lock()
				defer fmu.Unlock()
				if len(found) >= maxRootFindings {
					return errors.New("the scan sent too many findings")
				}
				found[v.Finding.ID] = v.Finding.Path
			}
			return nil
		}
		call := s.relayBegin(opProtectScan, id, rootCallEvent{}, s.relay.scanSilence, []string{"protect_progress", "protect_finding"}, on)
		res := s.relayAwait(ctx, call)
		if res.failed() {
			stopped := ctx.Err() != nil
			end()
			s.protRootFailure(id, res, stopped)
			return
		}
		if ctx.Err() != nil {
			end()
			s.sendError(id, codeCancelled, "the request was cancelled")
			return
		}
		session := res.reply.v.(*hwProtectScanDone).Session
		fmu.Lock()
		paths := make(map[string]string, len(found))
		var ask []string
		for _, p := range picks {
			if path, ok := found[p]; ok {
				paths[p] = path
				ask = append(ask, p)
			}
		}
		fmu.Unlock()

		// 2. Root's plan of the picks it found.
		var hp *hwProtectPlan
		byID := map[string]*hwProtectPlanItem{}
		if len(ask) > 0 {
			call := s.relayBegin(opProtectPlan, id, rootCallEvent{Session: session, Items: ask}, s.relay.planWait, nil, nil)
			res := s.relayAwait(ctx, call)
			if res.failed() {
				stopped := ctx.Err() != nil
				end()
				s.protRootFailure(id, res, stopped)
				return
			}
			hp = res.reply.v.(*hwProtectPlan)
			for i := range hp.Items {
				byID[hp.Items[i].ID] = &hp.Items[i]
			}
			if len(hp.Items) != len(ask) {
				end()
				s.sendError(id, codeBadReply, "the helper's reply is not for this plan")
				return
			}
			for _, x := range ask {
				if byID[x] == nil {
					end()
					s.sendError(id, codeBadReply, "the helper's reply is not for this plan")
					return
				}
			}
		}

		// 3. The answer, in the order of the picks.
		ev := protectRootPlanDoneEvent{Type: "protect_root_plan_done", RequestID: id, Items: make([]protectRootItemBody, 0, len(picks))}
		planned := false
		for _, p := range picks {
			it := byID[p]
			if it == nil {
				ev.Items = append(ev.Items, protectRootItemBody{FindingID: p, Stops: []string{}, Refused: string(act.ReasonChanged),
					Line: protectRootNotFoundLine})
				continue
			}
			b := protectRootItemBody{FindingID: p, Path: plainNodeName(paths[p]), Target: plainNodeName(it.Target), Size: it.Size,
				Bundle: it.Bundle, Stops: make([]string, 0, len(it.Stops)), TurnOff: plainNodeName(it.TurnOff),
				Refused: it.Reason, Line: plainNodeName(it.Line)}
			for _, x := range it.Stops {
				b.Stops = append(b.Stops, plainNodeName(x))
			}
			if !it.Refused {
				planned = true
			}
			ev.Items = append(ev.Items, b)
		}
		if hp != nil && planned {
			ev.Plan = hp.Plan
			left := hp.Expires.Sub(s.now()) / time.Second
			if left < 0 {
				left = 0
			}
			ev.ExpiresIn = int64(left)
			s.protMu.Lock()
			if s.protRootPlans == nil {
				s.protRootPlans = map[string]*rootProtectPlan{}
			}
			if _, had := s.protRootPlans[hp.Plan]; !had {
				s.protRootOrder = append(s.protRootOrder, hp.Plan)
			}
			s.protRootPlans[hp.Plan] = &rootProtectPlan{digest: hp.Digest, expires: hp.Expires, paths: paths}
			for len(s.protRootOrder) > maxRootProtectPlans {
				delete(s.protRootPlans, s.protRootOrder[0])
				s.protRootOrder = s.protRootOrder[1:]
			}
			s.protMu.Unlock()
		}
		end()
		s.send(ev)
	}()
}

// dropRootProtectPlan forgets a root plan. protMu must be held.
func (s *server) dropRootProtectPlan(pid string) {
	delete(s.protRootPlans, pid)
	for i, x := range s.protRootOrder {
		if x == pid {
			s.protRootOrder = append(s.protRootOrder[:i:i], s.protRootOrder[i+1:]...)
			break
		}
	}
}

// protectRootExecute runs a root plan at the helper. A real run sends the
// digest serve kept; the client never sees it.
func (s *server) protectRootExecute(req request) {
	id := req.RequestID
	if req.DryRun == nil {
		s.sendError(id, codeBadRequest, "protect_root_execute needs dry_run")
		return
	}
	dry := *req.DryRun
	s.protMu.Lock()
	kept := s.protRootPlans[req.Plan]
	if req.Plan == "" || kept == nil || !s.now().Before(kept.expires) {
		if kept != nil {
			s.dropRootProtectPlan(req.Plan)
		}
		s.protMu.Unlock()
		s.sendError(id, codeUnknownPlan, plan.ErrUnknownPlan.Error())
		return
	}
	digest, paths := kept.digest, kept.paths
	s.protMu.Unlock()
	if !s.protRootTake(id) {
		return
	}
	ctx, ok := s.start(id, "protect_root_execute")
	if !ok {
		s.protRootRelease()
		return
	}
	go func() {
		defer s.wg.Done()
		on := func(m helperMsg) error {
			r := m.v.(*hwProtectResult)
			path, ok := paths[r.FindingID]
			if !ok {
				return fmt.Errorf("the finding %q is not in this plan", r.FindingID)
			}
			steps := make([]string, 0, len(r.Steps))
			for _, x := range r.Steps {
				steps = append(steps, plainNodeName(x))
			}
			s.send(protectRootResultEvent{Type: "protect_root_result", RequestID: id, FindingID: r.FindingID, Path: plainNodeName(path),
				State: r.State, Reason: r.Reason, Line: plainNodeName(r.Line), Steps: steps, Record: r.Quarantine})
			return nil
		}
		ev := rootCallEvent{Plan: req.Plan, DryRun: &dry}
		if !dry {
			ev.Confirm = digest
		}
		call := s.relayBegin(opProtectExecute, id, ev, s.relay.runWait, []string{"protect_result"}, on)
		res := s.relayAwait(ctx, call)
		if res.failed() {
			stopped := ctx.Err() != nil
			s.finish(id)
			s.protRootRelease()
			s.protRootFailure(id, res, stopped)
			return
		}
		d := res.reply.v.(*hwProtectExecuteDone)
		// The helper forgets a plan after any run that ended, a dry run too.
		s.protMu.Lock()
		s.dropRootProtectPlan(req.Plan)
		s.protMu.Unlock()
		s.finish(id)
		s.protRootRelease()
		if d.Plan != req.Plan || d.DryRun != dry {
			s.sendError(id, codeBadReply, "the helper's reply is not for this run")
			return
		}
		s.send(protectRootExecuteDoneEvent{Type: "protect_root_execute_done", RequestID: id, DryRun: d.DryRun, Done: d.Done,
			Refused: d.Refused, Failed: d.Failed})
	}()
}
