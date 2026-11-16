package serve

import (
	"context"
	"errors"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/memory"
)

// statsBody is the memory picture of one moment. All sizes are bytes. The
// formulas are the ones of package memory: used is app, wired and compressed
// memory; cached is file-backed and purgeable memory.
type statsBody struct {
	Installed  uint64 `json:"installed"`
	App        uint64 `json:"app"`
	Wired      uint64 `json:"wired"`
	Compressed uint64 `json:"compressed"`
	Cached     uint64 `json:"cached"`
	Free       uint64 `json:"free"`
	Used       uint64 `json:"used"`
	SwapUsed   uint64 `json:"swap_used"`
	SwapTotal  uint64 `json:"swap_total"`
	Pressure   string `json:"pressure"`
	PageSize   uint64 `json:"page_size"`
}

func statsOf(s memory.Stats) statsBody {
	return statsBody{Installed: s.Installed, App: s.App, Wired: s.Wired, Compressed: s.Compressed,
		Cached: s.Cached, Free: s.Free, Used: s.Used, SwapUsed: s.SwapUsed, SwapTotal: s.SwapTotal,
		Pressure: s.Pressure, PageSize: s.PageSize}
}

func statsPtr(s *memory.Stats) *statsBody {
	if s == nil {
		return nil
	}
	b := statsOf(*s)
	return &b
}

// consumerBody is one row of a memory snapshot: an app with all its
// processes, or one lone process. ID is what a quit names, together with the
// snapshot. Pids are shown and never taken back in a request.
type consumerBody struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	BundleID   string  `json:"bundle_id,omitempty"`
	BundlePath string  `json:"bundle_path,omitempty"`
	Pids       []int   `json:"pids"`
	Footprint  uint64  `json:"footprint"`
	Share      float64 `json:"share"`
	Quittable  bool    `json:"quittable"`
	WhyNot     string  `json:"why_not,omitempty"`
}

type memoryEvent struct {
	Type      string         `json:"type"`
	RequestID string         `json:"request_id"`
	Snapshot  string         `json:"snapshot"`
	Taken     string         `json:"taken"`
	Stats     statsBody      `json:"stats"`
	Rows      []consumerBody `json:"rows"`
	// Unread counts the processes whose memory could not be read.
	Unread int `json:"unread"`
}

// quitDoneEvent ends a quit. State is quit, still-running, gone, refused or
// failed; Reason says why for the last two and for the others that have one.
// Before and After are the memory figures around the request, left out when
// no request was sent.
type quitDoneEvent struct {
	Type      string     `json:"type"`
	RequestID string     `json:"request_id"`
	State     string     `json:"state"`
	Reason    string     `json:"reason,omitempty"`
	Detail    string     `json:"detail,omitempty"`
	Name      string     `json:"name"`
	BundleID  string     `json:"bundle_id,omitempty"`
	Force     bool       `json:"force"`
	Before    *statsBody `json:"before,omitempty"`
	After     *statsBody `json:"after,omitempty"`
}

// freeDoneEvent ends a free. State is done, refused or failed. Exit is the
// exit status of the command, or -1 when it did not run.
type freeDoneEvent struct {
	Type      string     `json:"type"`
	RequestID string     `json:"request_id"`
	State     string     `json:"state"`
	Reason    string     `json:"reason,omitempty"`
	Detail    string     `json:"detail,omitempty"`
	Exit      int        `json:"exit"`
	Before    *statsBody `json:"before,omitempty"`
	After     *statsBody `json:"after,omitempty"`
}

// memorySnapshot answers with one reading of the figures and the consumers.
func (s *server) memorySnapshot(req request) {
	ctx, ok := s.start(req.RequestID, "memory")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		id := req.RequestID
		snap, err := s.eng.MemorySnapshot(ctx)
		stopped := ctx.Err() != nil
		s.finish(id)
		switch {
		case err != nil && stopped:
			s.sendError(id, codeCancelled, "the request was cancelled")
			return
		case err != nil:
			s.sendError(id, codeMemoryFailed, err.Error())
			return
		}
		ev := memoryEvent{Type: "memory", RequestID: id, Snapshot: snap.ID,
			Taken: snap.Taken.UTC().Format(time.RFC3339), Stats: statsOf(snap.Stats),
			Rows: []consumerBody{}, Unread: snap.Unread}
		for _, r := range snap.Rows {
			pids := []int{}
			for _, p := range r.PIDs {
				pids = append(pids, p.PID)
			}
			ev.Rows = append(ev.Rows, consumerBody{ID: r.Key, Name: r.Name, BundleID: r.BundleID, BundlePath: r.BundlePath,
				Pids: pids, Footprint: r.Footprint, Share: r.Share, Quittable: r.Quittable, WhyNot: r.WhyNot})
		}
		s.send(ev)
	}()
}

// memoryQuit asks the app of one row of a snapshot to quit. A request the
// checks refuse is an answer, quit_done with state refused, not an error. So
// is every outcome that was reached, failed ones included: the operations log
// could not be written so nothing was asked, the system took no request, or
// the request call failed. An error event means no outcome was reached: a
// snapshot or row that does not exist, a malformed request, a cancel before
// the request, or an unexpected failure.
func (s *server) memoryQuit(req request) {
	id := req.RequestID
	if req.Snapshot == "" || req.Row == "" {
		s.sendError(id, codeBadRequest, "quit needs a snapshot and a row")
		return
	}
	ctx, ok := s.start(id, "quit")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		res, err := s.eng.MemoryQuit(ctx, req.Snapshot, req.Row, req.Force)
		stopped := ctx.Err() != nil
		s.finish(id)
		switch {
		case errors.Is(err, memory.ErrNoSnapshot):
			s.sendError(id, codeUnknownSnapshot, err.Error())
			return
		case errors.Is(err, engine.ErrUnknownRow):
			s.sendError(id, codeUnknownRow, err.Error())
			return
		case err != nil && !errors.Is(err, memory.ErrLog):
			if stopped || errors.Is(err, context.Canceled) {
				s.sendError(id, codeCancelled, "the request was cancelled before anything was asked")
				return
			}
			s.sendError(id, codeQuitFailed, err.Error())
			return
		}
		// An error that wraps ErrLog comes with a result whose detail says
		// what could not be written: the outcome is still reported.
		s.send(quitDoneEvent{Type: "quit_done", RequestID: id, State: res.State, Reason: res.Reason, Detail: res.Detail,
			Name: res.Name, BundleID: res.BundleID, Force: res.Force, Before: statsPtr(res.Before), After: statsPtr(res.After)})
	}()
}

// memoryFree empties the file cache. When the engine is not root the answer
// is free_done with state refused and reason needs-root.
func (s *server) memoryFree(req request) {
	ctx, ok := s.start(req.RequestID, "free")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		id := req.RequestID
		// With a ready helper the cache is emptied there, as administrator.
		if s.freeViaHelper(ctx, id) {
			return
		}
		res, err := s.eng.MemoryFree(ctx)
		stopped := ctx.Err() != nil
		s.finish(id)
		if err != nil && !errors.Is(err, memory.ErrLog) {
			if stopped || errors.Is(err, context.Canceled) {
				s.sendError(id, codeCancelled, "the request was cancelled before anything was run")
				return
			}
			s.sendError(id, codeFreeFailed, err.Error())
			return
		}
		s.send(freeDoneEvent{Type: "free_done", RequestID: id, State: res.State, Reason: res.Reason, Detail: res.Detail,
			Exit: res.Exit, Before: statsPtr(res.Before), After: statsPtr(res.After)})
	}()
}
