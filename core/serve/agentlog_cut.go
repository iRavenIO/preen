package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/iRavenIO/preen/core/agentlog/control"
	"github.com/iRavenIO/preen/core/agentlog/store"
)

// The cut of the network of a session. See
// "Cut network" in docs/how-preen-is-built.md. The engine finds the programs as for Pause and the root
// helper keeps the cut. Nothing is signalled.

const (
	opAgentLogCut   = "agentlog_cut"
	opAgentLogUncut = "agentlog_uncut"
	opAgentLogCuts  = "agentlog_cuts"

	opNetCut   = "net_cut"
	opNetUncut = "net_uncut"
	opNetCuts  = "net_cuts"

	alCutAction   = "cut"
	alUncutAction = "uncut"
	alStateCut    = "cut"
	alStateUncut  = "uncut"

	alNoHelper = "no_helper"
	alNoFilter = "no_filter"

	// maxCuts and maxCutText bound the helper's answer.
	maxCuts    = 64
	maxCutText = 200
)

// cutChunk is how many programs one net_cut takes. A test lowers it.
var cutChunk = 1000

// alCutEvery is the least time between two looks at the helper's cuts while the
// log is watched. Tests shorten it.
var alCutEvery = 2 * time.Second

type cutProc struct {
	PID   int   `json:"pid"`
	Start int64 `json:"start"`
}

type cutLabel struct {
	Agent   string `json:"agent"`
	Session string `json:"session"`
}

type hwNetCutDone struct {
	hwHead
	Processes int `json:"processes"`
	Refused   int `json:"refused"`
}

func (m *hwNetCutDone) check() error {
	return firstErr(m.hwHead.check(), nonNeg("processes", int64(m.Processes)), nonNeg("refused", int64(m.Refused)))
}

type hwCut struct {
	Agent     string `json:"agent"`
	Session   string `json:"session"`
	Since     int64  `json:"since"`
	Processes int    `json:"processes"`
}

type hwNetCuts struct {
	hwHead
	Filter bool    `json:"filter"`
	Cuts   []hwCut `json:"cuts"`
}

func (m *hwNetCuts) check() error {
	if err := m.hwHead.check(); err != nil {
		return err
	}
	if m.Cuts == nil || len(m.Cuts) > maxCuts {
		return errors.New("cuts is missing or holds too many")
	}
	for _, c := range m.Cuts {
		if c.Agent == "" || c.Session == "" {
			return errors.New("a cut names no session")
		}
		if err := firstErr(netText("agent", c.Agent, maxCutText), netText("session", c.Session, maxCutText),
			nonNeg("since", c.Since), nonNeg("processes", int64(c.Processes))); err != nil {
			return err
		}
	}
	return nil
}

type alCut struct {
	Agent    string    `json:"agent"`
	Session  string    `json:"session"`
	Title    string    `json:"title,omitempty"`
	Project  string    `json:"project,omitempty"`
	Since    time.Time `json:"since"`
	Programs int       `json:"programs"`
}

type alCutsEvent struct {
	Type      string  `json:"type"`
	RequestID string  `json:"request_id"`
	Available bool    `json:"available"`
	Reason    string  `json:"reason,omitempty"`
	Cuts      []alCut `json:"cuts"`
}

// alCutState is what a running watch knows of the cuts. s.alMu guards it.
type alCutState struct {
	// sent are the programs of each cut that the helper was given here.
	sent map[control.Key]map[control.Member]bool
	// looked says that the helper was asked once, told what the watch heard.
	looked, busy bool
	at           time.Time
	told         string
}

// callCut asks the helper through the app. reason is empty on success.
func (s *server) callCut(ctx context.Context, op, reqID string, ev rootCallEvent) (any, string) {
	return s.callHelper(ctx, op, reqID, ev, netRelayWait)
}

// callHelper is callCut with a wait of its own.
func (s *server) callHelper(ctx context.Context, op, reqID string, ev rootCallEvent, wait time.Duration) (any, string) {
	if !s.relay.takes(op) {
		return nil, alNoHelper
	}
	call := s.relayBegin(op, reqID, ev, wait, nil, nil)
	var end callEnd
	select {
	case end = <-call.done:
	case <-ctx.Done():
		s.relayFinish(call, callEnd{code: codeCancelled, msg: "the request was cancelled"})
		return nil, control.ReasonUnknown
	}
	switch end.code {
	case "":
		return end.reply.v, ""
	case "no-filter":
		return nil, alNoFilter
	case "busy", "too-large":
		return nil, control.ReasonBusy
	}
	// An older helper does not know the op.
	return nil, alNoHelper
}

func (s *server) netCuts(ctx context.Context, reqID string) (*hwNetCuts, string) {
	v, reason := s.callCut(ctx, opNetCuts, reqID, rootCallEvent{})
	if reason != "" {
		return nil, reason
	}
	m, ok := v.(*hwNetCuts)
	if !ok {
		return nil, alNoHelper
	}
	return m, ""
}

// sendCut gives the helper the programs of a session, in parts.
func (s *server) sendCut(ctx context.Context, reqID string, k control.Key, list []control.Member) (held, refused int, reason string) {
	label := &cutLabel{k.Agent, k.Session}
	done := 0
	// What the helper took is noted also when a later part fails: the watch
	// sends the rest.
	note := func() {
		if held == 0 {
			return
		}
		s.alMu.Lock()
		defer s.alMu.Unlock()
		if s.alCutsKnown.sent == nil {
			s.alCutsKnown.sent = map[control.Key]map[control.Member]bool{}
		}
		sent := map[control.Member]bool{}
		for _, m := range list[:done] {
			sent[m] = true
		}
		s.alCutsKnown.sent[k] = sent
	}
	for part := range slices.Chunk(list, cutChunk) {
		procs := make([]cutProc, len(part))
		for i, m := range part {
			procs[i] = cutProc(m)
		}
		v, why := s.callCut(ctx, opNetCut, reqID, rootCallEvent{Procs: &procs, Label: label})
		m, ok := v.(*hwNetCutDone)
		if why == "" && !ok {
			why = alNoHelper
		}
		if why != "" {
			note()
			return held, refused, why
		}
		held, refused, done = m.Processes, refused+m.Refused, done+len(part)
	}
	note()
	return held, refused, ""
}

func alCutResult(id, action, state, reason string) alControlEvent {
	return alControlEvent{Type: alControlType, RequestID: id,
		Result: control.Result{Action: action, State: state, Reason: reason, Programs: []control.Program{}}}
}

func (s *server) alCutNetwork(ctx context.Context, st *store.Store, req request) []any {
	id, k := req.RequestID, control.Key{Agent: req.Agent, Session: req.Session}
	list, left, reason, sessions := s.alController(st).Living(ctx, k)
	if reason == "" && len(list) == 0 {
		reason = control.ReasonNotRunning
	}
	if reason != "" {
		ev := alCutResult(id, alCutAction, control.StateRefused, reason)
		ev.Sessions = sessions
		return []any{ev}
	}
	s.alCutMu.Lock()
	held, refused, reason := s.sendCut(ctx, id, k, list)
	s.alCutMu.Unlock()
	ev := alCutResult(id, alCutAction, alStateCut, "")
	ev.Counts = control.Counts{Planned: len(list), Cut: held, Spared: left, Failed: refused}
	switch {
	case reason != "" && held == 0:
		ev.State, ev.Reason = control.StateRefused, reason
	case held == 0:
		ev.State, ev.Reason = control.StateRefused, control.ReasonNotRunning
	case reason != "" || refused > 0:
		ev.State, ev.Reason = control.StatePartly, reason
	}
	s.alTellCuts(ctx, id)
	return []any{ev}
}

func (s *server) alUncutNetwork(ctx context.Context, req request) []any {
	id, k := req.RequestID, control.Key{Agent: req.Agent, Session: req.Session}
	s.alCutMu.Lock()
	_, reason := s.callCut(ctx, opNetUncut, id, rootCallEvent{Label: &cutLabel{k.Agent, k.Session}})
	if reason == "" {
		s.alMu.Lock()
		delete(s.alCutsKnown.sent, k)
		s.alMu.Unlock()
	}
	s.alCutMu.Unlock()
	if reason != "" {
		return []any{alCutResult(id, alUncutAction, control.StateRefused, reason)}
	}
	s.alTellCuts(ctx, id)
	return []any{alCutResult(id, alUncutAction, alStateUncut, "")}
}

func (s *server) alCuts(ctx context.Context, st *store.Store, id string) (alCutsEvent, error) {
	ev := alCutsEvent{Type: opAgentLogCuts, RequestID: id, Cuts: []alCut{}}
	m, reason := s.netCuts(ctx, id)
	if reason != "" {
		ev.Reason = reason
		return ev, nil
	}
	ev.Available = m.Filter
	if !m.Filter {
		ev.Reason = alNoFilter
	}
	for _, c := range m.Cuts {
		out := alCut{Agent: c.Agent, Session: c.Session, Since: time.Unix(c.Since, 0).UTC(), Programs: c.Processes}
		runs, err := st.Runs(ctx, store.RunFilter{Agent: c.Agent, Session: c.Session}, store.Page{Size: 1})
		if err != nil {
			return ev, err
		}
		if len(runs.Runs) > 0 {
			out.Title, out.Project = runs.Runs[0].Title, runs.Runs[0].Project
		}
		ev.Cuts = append(ev.Cuts, out)
	}
	return ev, nil
}

// alCutButtons fills what the head of a session says of the cut.
func (s *server) alCutButtons(ctx context.Context, id string, k control.Key, c *alCanControl) {
	m, reason := s.netCuts(ctx, id)
	if reason != "" {
		return
	}
	c.IsCut = slices.ContainsFunc(m.Cuts, func(v hwCut) bool { return v.Agent == k.Agent && v.Session == k.Session })
	c.Cut = m.Filter && c.Pause && !c.IsCut
}

// cutsText is what of the cuts a watch is told of.
func cutsText(m *hwNetCuts) string {
	list := []string{}
	for _, c := range m.Cuts {
		list = append(list, fmt.Sprintf("%s %s %d %t", c.Agent, c.Session, c.Processes, m.Filter))
	}
	b, _ := json.Marshal(list)
	return string(b)
}

// alTellCuts tells the watch, when one runs, that the cuts are not those it was
// told last. It gives the cuts, nil when the helper did not say.
func (s *server) alTellCuts(ctx context.Context, id string) *hwNetCuts {
	m, reason := s.netCuts(ctx, id)
	if reason != "" {
		return nil
	}
	text := cutsText(m)
	s.alMu.Lock()
	defer s.alMu.Unlock()
	if s.alWatchID == "" || text == s.alCutsKnown.told {
		return m
	}
	s.alCutsKnown.told = text
	s.send(alChangesEvent{Type: alChangesType, RequestID: s.alWatchID, Actions: []store.Action{}, Cut: true})
	return m
}

// alKeepCuts is called by the watch. It looks at the cuts beside it, so that a
// slow helper holds nothing up: once, and then only while something is cut.
func (s *server) alKeepCuts(ctx context.Context, st *store.Store, id string) {
	if !s.relay.takes(opNetCuts) {
		return
	}
	s.alMu.Lock()
	defer s.alMu.Unlock()
	k := &s.alCutsKnown
	if k.busy || k.looked && len(k.sent) == 0 || k.looked && s.alNow().Sub(k.at) < alCutEvery {
		return
	}
	k.busy, k.looked, k.at = true, true, s.alNow()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			s.alMu.Lock()
			s.alCutsKnown.busy = false
			s.alMu.Unlock()
		}()
		s.alResend(ctx, st, id)
	}()
}

// alResend sends a cut's programs again when one is seen that the helper was
// not given: it may have cut itself loose from the agent before the cut.
func (s *server) alResend(ctx context.Context, st *store.Store, id string) {
	m := s.alTellCuts(ctx, id)
	if m == nil {
		return
	}
	now := map[control.Key]bool{}
	s.alMu.Lock()
	if s.alCutsKnown.sent == nil {
		s.alCutsKnown.sent = map[control.Key]map[control.Member]bool{}
	}
	for _, c := range m.Cuts {
		k := control.Key{Agent: c.Agent, Session: c.Session}
		now[k] = true
		if s.alCutsKnown.sent[k] == nil {
			s.alCutsKnown.sent[k] = map[control.Member]bool{}
		}
	}
	// What the helper no longer has was taken back or has ended.
	sent := map[control.Key]map[control.Member]bool{}
	for k, v := range s.alCutsKnown.sent {
		if now[k] {
			sent[k] = v
		} else {
			delete(s.alCutsKnown.sent, k)
		}
	}
	s.alMu.Unlock()
	if !m.Filter {
		return
	}
	for k, had := range sent {
		list, _, reason, _ := s.alController(st).Living(ctx, k)
		if reason != "" || !slices.ContainsFunc(list, func(m control.Member) bool { return !had[m] }) {
			continue
		}
		s.alResendOne(ctx, id, k, list)
	}
}

// alResendOne sends the programs of a session when it is still cut: the person
// may have taken the cut back while they were looked for.
func (s *server) alResendOne(ctx context.Context, id string, k control.Key, list []control.Member) {
	s.alCutMu.Lock()
	defer s.alCutMu.Unlock()
	m, reason := s.netCuts(ctx, id)
	if reason != "" || !slices.ContainsFunc(m.Cuts, func(c hwCut) bool { return c.Agent == k.Agent && c.Session == k.Session }) {
		return
	}
	s.sendCut(ctx, id, k, list)
}
