package serve

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/iRavenIO/preen/core/agentlog/control"
	"github.com/iRavenIO/preen/core/agentlog/hold"
	"github.com/iRavenIO/preen/core/agentlog/store"
	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/protect/act"
	"github.com/iRavenIO/preen/core/wallclock"
)

// Holding the files a session made. The list
// names each file with an id; the run takes the plan and those ids. No request
// carries a path. The engine moves only the person's own files, never through
// the helper.

const (
	opAgentLogHoldList = "agentlog_hold_list"
	opAgentLogHold     = "agentlog_hold"

	// maxHoldPlans is how many lists are kept to be run.
	maxHoldPlans = 8

	alHoldPlanText = "the list is not known or too old; ask for a new one"
)

var (
	errHoldPlan = errors.New(alHoldPlanText)
	errHoldBusy = errors.New(protectRunBusyText)
	errHoldLog  = errors.New(protectNoLogText)
)

type alHoldListEvent struct {
	Type      string      `json:"type"`
	RequestID string      `json:"request_id"`
	Files     []hold.File `json:"files"`
	// More says that another part follows; the fields below are those of the
	// last one.
	More    bool      `json:"more"`
	Plan    string    `json:"plan,omitempty"`
	Expires time.Time `json:"expires,omitzero"`
	// Running says that a process of the session lives, so that the agent can
	// write again.
	Running bool `json:"running,omitempty"`
	Cut     bool `json:"cut,omitempty"`
}

type alHoldEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	hold.Result
}

// alRunning says whether a process of the session lives.
func (s *server) alRunning(ctx context.Context, st *store.Store, k control.Key) bool {
	p := s.alController(st).Plan(ctx, control.ActionPause, k)
	return p.Counts.Planned > 0 || p.Reason == control.ReasonShared
}

func (s *server) alHoldList(ctx context.Context, st *store.Store, home string, req request) ([]any, error) {
	k := control.Key{Agent: req.Agent, Session: req.Session}
	// The list is judged by what the log holds. A running watch reads what is
	// new, and reading it here would take it from the window; without one it is
	// read first. A log that lags only makes the list more careful.
	s.alMu.Lock()
	watching := s.alWatching
	s.alMu.Unlock()
	set, err := st.Setting()
	if err != nil {
		return nil, err
	}
	if set.On && !watching {
		if _, err := st.Collect(ctx); err != nil && !errors.Is(err, store.ErrBusy) && !errors.Is(err, store.ErrNoRoom) && !errors.Is(err, store.ErrFull) {
			return nil, err
		}
	}
	p, err := hold.List(ctx, st, store.SessionKey{Agent: req.Agent, Session: req.Session}, home, s.alRunning(ctx, st, k))
	if err != nil {
		return nil, err
	}
	s.alKeepHold(p)
	files := slices.Clone(p.Files)
	for i := range files {
		files[i].Path, files[i].Name = datafile.CleanText(files[i].Path), datafile.CleanText(files[i].Name)
	}
	parts := alParts(files)
	var out []any
	for i, part := range parts {
		ev := alHoldListEvent{Type: req.Type, RequestID: req.RequestID, Files: append([]hold.File{}, part...), More: i < len(parts)-1}
		if !ev.More {
			ev.Plan, ev.Expires, ev.Running, ev.Cut = p.ID, p.Expires, p.Running, p.Cut
		}
		out = append(out, ev)
	}
	return out, nil
}

// alKeepHold keeps a list to be run, the newest of them.
func (s *server) alKeepHold(p *hold.Plan) {
	s.alMu.Lock()
	defer s.alMu.Unlock()
	s.alHolds = append(slices.DeleteFunc(s.alHolds, func(o *hold.Plan) bool { return wallclock.Expired(time.Now(), o.Expires) }), p)
	if len(s.alHolds) > maxHoldPlans {
		s.alHolds = slices.Delete(s.alHolds, 0, len(s.alHolds)-maxHoldPlans)
	}
}

func (s *server) alHoldPlan(id string) *hold.Plan {
	s.alMu.Lock()
	defer s.alMu.Unlock()
	if i := slices.IndexFunc(s.alHolds, func(p *hold.Plan) bool { return p.ID == id }); i >= 0 {
		return s.alHolds[i]
	}
	return nil
}

func (s *server) alHoldRun(ctx context.Context, req request) ([]any, error) {
	p := s.alHoldPlan(req.Plan)
	if p == nil {
		return nil, errHoldPlan
	}
	// No scan or run of Protection while files are moved.
	s.protMu.Lock()
	if s.protRunning || s.protExecuting || s.protRootBusy {
		s.protMu.Unlock()
		return nil, errHoldBusy
	}
	s.protExecuting = true
	s.protMu.Unlock()
	defer func() {
		s.protMu.Lock()
		s.protExecuting = false
		s.protMu.Unlock()
	}()
	o := hold.Options{Apply: *req.Apply}
	if o.Apply {
		st := s.eng.Records()
		if st == nil {
			return nil, errHoldLog
		}
		o.Log = st
		// Not beside an update of an app.
		unlock, err := s.hold(false)
		if err != nil {
			return nil, errHoldBusy
		}
		defer unlock()
	}
	res, err := hold.Hold(ctx, p, req.IDs, o)
	if err != nil {
		return nil, err
	}
	for i := range res.Moved {
		res.Moved[i].Path, res.Moved[i].Line = datafile.CleanText(res.Moved[i].Path), datafile.CleanText(res.Moved[i].Line)
	}
	for i := range res.Failed {
		res.Failed[i].Line = datafile.CleanText(res.Failed[i].Line)
	}
	return []any{alHoldEvent{Type: req.Type, RequestID: req.RequestID, Result: res}}, nil
}

// alHoldFault is the code and words of a hold that did not run, when err is one.
func alHoldFault(err error) (string, string, bool) {
	for _, e := range []error{errHoldPlan, hold.ErrOff, hold.ErrCleared, act.ErrExpired, act.ErrUsed, act.ErrUnknownFile, act.ErrTooMany} {
		if errors.Is(err, e) {
			return codeBadRequest, e.Error(), true
		}
	}
	switch {
	case errors.Is(err, errHoldBusy):
		return codeBusy, err.Error(), true
	case errors.Is(err, errHoldLog):
		return codeAgentLogFailed, err.Error(), true
	}
	return "", "", false
}
