package serve

import (
	"context"
	"encoding/json"

	"github.com/iRavenIO/preen/core/agentlog/control"
	"github.com/iRavenIO/preen/core/agentlog/store"
)

// Pause, Continue and Stop of a session. A
// request names an agent and a session and nothing else: which processes those
// are the engine finds itself.

const (
	opAgentLogPause    = "agentlog_pause"
	opAgentLogContinue = "agentlog_continue"
	opAgentLogStop     = "agentlog_stop"
	opAgentLogHeld     = "agentlog_held"

	alControlType = "agentlog_control"
)

// agentlogSystem is what the control reads of the Mac, besides the reads of
// the watch. Tests replace it.
var agentlogSystem = control.Mac

type alControlEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	control.Result
}

type alHeldEvent struct {
	Type      string         `json:"type"`
	RequestID string         `json:"request_id"`
	Sessions  []control.Held `json:"sessions"`
	Damaged   bool           `json:"damaged,omitempty"`
}

// alCanControl says whether the buttons of a session can work.
type alCanControl struct {
	Pause  bool   `json:"pause"`
	Reason string `json:"reason,omitempty"`
	// Cut says that the network can be cut now, IsCut that it is.
	Cut   bool `json:"cut"`
	IsCut bool `json:"is_cut"`
}

func (s *server) alController(st *store.Store) *control.Controller {
	sys := s.alSystem
	sys.Reads = s.alReads
	return &control.Controller{Store: st, Sys: sys, Watch: s.alPrograms.Load()}
}

func (s *server) alControl(ctx context.Context, st *store.Store, req request) []any {
	c, k := s.alController(st), control.Key{Agent: req.Agent, Session: req.Session}
	var r control.Result
	switch req.Type {
	case opAgentLogPause:
		r = c.Pause(ctx, k)
	case opAgentLogContinue:
		r = c.Continue(ctx, k)
	case opAgentLogStop:
		r = c.Stop(ctx, k)
	}
	s.alTellHeld(st)
	return []any{alControlEvent{Type: alControlType, RequestID: req.RequestID, Result: r}}
}

func (s *server) alCan(ctx context.Context, st *store.Store, k control.Key) *alCanControl {
	c := s.alController(st)
	// Judging the session reads the log: not for an agent that does not run.
	if reason := c.Present(k.Agent); reason != "" {
		return &alCanControl{Reason: reason}
	}
	r := c.Plan(ctx, control.ActionPause, k)
	switch {
	case r.Reason != "":
		return &alCanControl{Reason: r.Reason}
	case r.Counts.Planned == 0:
		return &alCanControl{Reason: control.ReasonNotRunning}
	}
	return &alCanControl{Pause: true}
}

func (s *server) alHeld(ctx context.Context, st *store.Store, id string) (alHeldEvent, error) {
	ev := alHeldEvent{Type: opAgentLogHeld, RequestID: id, Sessions: []control.Held{}}
	got, damaged := s.alController(st).Held()
	if damaged != nil {
		if !control.IsDamaged(damaged) {
			return ev, damaged
		}
		ev.Damaged = true
		return ev, nil
	}
	for i, h := range got {
		runs, err := st.Runs(ctx, store.RunFilter{Agent: h.Agent, Session: h.Session}, store.Page{Size: 1})
		if err != nil {
			return ev, err
		}
		if len(runs.Runs) > 0 {
			got[i].Title, got[i].Project = runs.Runs[0].Title, runs.Runs[0].Project
		}
	}
	ev.Sessions = append(ev.Sessions, got...)
	return ev, nil
}

// alPaused are the paused sessions, for the state of a session. What cannot be
// read holds none.
func (s *server) alPaused(st *store.Store) map[control.Key]bool {
	got, _ := s.alController(st).Held()
	out := map[control.Key]bool{}
	for _, h := range got {
		out[control.Key{Agent: h.Agent, Session: h.Session}] = true
	}
	return out
}

// alTellHeld tells the watch, when one runs, that the paused sessions are not
// those it was told last.
func (s *server) alTellHeld(st *store.Store) {
	got, err := s.alController(st).Held()
	if err != nil {
		return
	}
	type one struct {
		Agent, Session string
		Programs       int
	}
	list := []one{}
	for _, h := range got {
		list = append(list, one{h.Agent, h.Session, h.Programs})
	}
	b, err := json.Marshal(list)
	if err != nil {
		return
	}
	s.alMu.Lock()
	defer s.alMu.Unlock()
	if s.alWatchID == "" || string(b) == s.alHeldTold {
		return
	}
	s.alHeldTold = string(b)
	s.send(alChangesEvent{Type: alChangesType, RequestID: s.alWatchID, Actions: []store.Action{}, Held: true})
}

// alWatchHeld starts and ends the telling for one watch.
func (s *server) alWatchHeld(id string) {
	s.alMu.Lock()
	defer s.alMu.Unlock()
	s.alWatchID, s.alHeldTold = id, "[]"
	s.alCutsKnown.told, s.alCutsKnown.looked = "[]", false
}
