package serve

import (
	"context"
	"fmt"
)

// The other requests that go through the relay: free, the list of what root
// moved, and a restore of one move.

// freeViaHelper runs free at the helper. It reports false when the helper is
// not there or does not do it, and the caller then runs free as it always did.
// When it reports true, the answer or the error has been sent.
func (s *server) freeViaHelper(ctx context.Context, id string) bool {
	if !s.relay.ready() {
		return false
	}
	call := s.relayBegin(opFree, id, rootCallEvent{}, s.relay.shortWait, nil, nil)
	end := s.relayAwait(ctx, call)
	if end.code == rcNoHelper || end.code == "unsupported" {
		return false
	}
	stopped := ctx.Err() != nil
	s.finish(id)
	if end.failed() {
		if end.code == "cancelled" || stopped {
			s.sendError(id, codeCancelled, "the request was cancelled")
			return true
		}
		s.sendError(id, codeFreeFailed, "the helper could not free memory: "+reasonText(end.code, end.msg))
		return true
	}
	f := end.reply.v.(*hwFreeDone)
	s.send(freeDoneEvent{Type: "free_done", RequestID: id, State: f.State, Reason: f.Reason, Detail: f.Detail, Exit: f.Exit,
		Before: statsOfHelper(f.Before), After: statsOfHelper(f.After)})
	return true
}

func statsOfHelper(h *hwStats) *statsBody {
	if h == nil {
		return nil
	}
	b := statsBody{Installed: h.Installed, App: h.App, Wired: h.Wired, Compressed: h.Compressed, Cached: h.Cached, Free: h.Free,
		Used: h.Used, SwapUsed: h.SwapUsed, SwapTotal: h.SwapTotal, Pressure: h.Pressure, PageSize: h.PageSize}
	return &b
}

// moveBody is one move that root made into the person's Trash.
type moveBody struct {
	Record     string `json:"record"`
	Time       string `json:"time"`
	Path       string `json:"path"`
	TrashedTo  string `json:"trashed_to,omitempty"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
	Detail     string `json:"detail,omitempty"`
	Entries    int    `json:"entries"`
	CanRestore bool   `json:"can_restore"`
	CanFinish  bool   `json:"can_finish"`
}

type rootMovesEvent struct {
	Type      string     `json:"type"`
	RequestID string     `json:"request_id"`
	Moves     []moveBody `json:"moves"`
}

type rootRestoreDoneEvent struct {
	Type       string   `json:"type"`
	RequestID  string   `json:"request_id"`
	Record     string   `json:"record"`
	DryRun     bool     `json:"dry_run"`
	State      string   `json:"state"`
	Reason     string   `json:"reason,omitempty"`
	Detail     string   `json:"detail,omitempty"`
	Path       string   `json:"path,omitempty"`
	TrashedTo  string   `json:"trashed_to,omitempty"`
	Entries    int      `json:"entries"`
	Restorable bool     `json:"restorable"`
	Left       int      `json:"left"`
	Steps      []string `json:"steps"`
}

// rootFailure sends the error of a relayed request that did not end with a reply.
func (s *server) rootFailure(id string, end callEnd) {
	s.sendError(id, codeRootFailed, fmt.Sprintf("%s (%s)", reasonText(end.code, end.msg), end.code))
}

// rootMoves lists what root moved for the person.
func (s *server) rootMoves(req request) {
	id := req.RequestID
	ctx, ok := s.start(id, "root_moves")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		call := s.relayBegin(opMoves, id, rootCallEvent{}, s.relay.shortWait, nil, nil)
		end := s.relayAwait(ctx, call)
		s.finish(id)
		if end.failed() {
			s.rootFailure(id, end)
			return
		}
		m := end.reply.v.(*hwMoves)
		ev := rootMovesEvent{Type: "root_moves", RequestID: id, Moves: []moveBody{}}
		for _, v := range m.Moves {
			ev.Moves = append(ev.Moves, moveBody{Record: v.Record, Time: v.Time, Path: v.Path, TrashedTo: v.TrashedTo, Status: v.Status,
				Reason: v.Reason, Detail: v.Detail, Entries: v.Entries, CanRestore: v.CanRestore, CanFinish: v.CanFinish})
		}
		s.send(ev)
	}()
}

// rootRestore puts one move of root back. The helper wants the record named
// again as its confirmation for a real restore; the request names it once.
func (s *server) rootRestore(req request) {
	id := req.RequestID
	if err := plainID("record", req.Record, true); err != nil {
		s.sendError(id, codeBadRequest, "root_restore needs a record: "+err.Error())
		return
	}
	if req.DryRun == nil {
		s.sendError(id, codeBadRequest, "root_restore needs dry_run")
		return
	}
	dry := *req.DryRun
	ctx, ok := s.start(id, "root_restore")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		ev := rootCallEvent{Record: req.Record, DryRun: &dry}
		if !dry {
			ev.Confirm = req.Record
		}
		call := s.relayBegin(opRestore, id, ev, s.relay.runWait, nil, nil)
		end := s.relayAwait(ctx, call)
		s.finish(id)
		if end.failed() {
			s.rootFailure(id, end)
			return
		}
		m := end.reply.v.(*hwMoveDone)
		if m.Record != req.Record || m.DryRun != dry {
			s.sendError(id, codeBadReply, "the helper's reply is not for this restore")
			return
		}
		steps := m.Steps
		if steps == nil {
			steps = []string{}
		}
		s.send(rootRestoreDoneEvent{Type: "root_restore_done", RequestID: id, Record: m.Record, DryRun: m.DryRun, State: m.State,
			Reason: m.Reason, Detail: m.Detail, Path: m.Path, TrashedTo: m.TrashedTo, Entries: m.Entries,
			Restorable: m.Restorable, Left: m.Left, Steps: steps})
	}()
}
