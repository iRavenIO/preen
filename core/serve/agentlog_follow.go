package serve

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/iRavenIO/preen/core/agentlog/seen"
	"github.com/iRavenIO/preen/core/agentlog/store"
)

// The agents are followed with the Endpoint Security monitor (design
// 2026-12-23, section 10, "How the monitor of Apple's kind helps the log").
// The engine names the agent processes to the root helper and reads what the
// helper has for this person. The list of processes goes on beside it, and
// counts alone while the monitor is not heard.

const (
	opAgentFollow = "agent_follow"
	opAgentEvents = "agent_events"

	alMonitorOn   = "on"
	alMonitorOff  = "off"
	alMonitorLost = "lost"

	// maxFollowRoots and followWait are the helper's bounds.
	maxFollowRoots = 256
	followWait     = 20
	// maxFollowEvents bounds the helper's answer.
	maxFollowEvents = 1000
	// rootKept is how long an ended agent is still named, for what is told late.
	rootKept = 30 * time.Second
	// followAgain is the wait after the helper or the monitor was not there. It
	// doubles for each time in a row, up to followAgainMost.
	followAgain     = 5 * time.Second
	followAgainMost = 5 * time.Minute
)

type hwFollowDone struct {
	hwHead
	Processes int  `json:"processes"`
	Refused   int  `json:"refused"`
	Monitor   bool `json:"monitor"`
}

func (m *hwFollowDone) check() error {
	return firstErr(m.hwHead.check(), nonNeg("processes", int64(m.Processes)), nonNeg("refused", int64(m.Refused)))
}

type hwEvents struct {
	hwHead
	Events  []seen.Event `json:"events"`
	Next    uint64       `json:"next"`
	Dropped uint64       `json:"dropped"`
	Monitor bool         `json:"monitor"`
	Since   int64        `json:"since"`
}

func (m *hwEvents) check() error {
	if err := m.hwHead.check(); err != nil {
		return err
	}
	if m.Events == nil || len(m.Events) > maxFollowEvents {
		return errFollowReply
	}
	for _, e := range m.Events {
		known := e.Kind == seen.EventExec || e.Kind == seen.EventExit || e.Kind == seen.EventFile
		n := 0
		for _, a := range e.Args {
			n += len(a)
		}
		if !known || e.PID <= 1 || e.Start <= 0 || len(e.Args) > 64 || n > 4<<10 ||
			len(e.Path) > 1024 || len(e.Folder) > 1024 || len(e.To) > 1024 {
			return errFollowReply
		}
	}
	return nil
}

type followReply struct {
	set    bool // the answer to agent_follow
	v      any
	reason string
}

// alFollow is the follow of one watch. Only the watch's goroutine touches it.
type alFollow struct {
	done          chan followReply
	setting, poll bool
	named         []cutProc
	gone          map[cutProc]time.Time
	quietUntil    time.Time
	fails         int

	after, dropped uint64
	since          int64
	coveredFrom    time.Time
	state          string
}

func newAlFollow() *alFollow {
	return &alFollow{done: make(chan followReply, 2), gone: map[cutProc]time.Time{}, state: alMonitorOff}
}

// roots are the living agents and those that ended lately.
func (f *alFollow) roots(w *seen.Watcher, now time.Time) []cutProc {
	live := map[cutProc]bool{}
	for _, g := range w.Agents() {
		live[cutProc{PID: g.PID, Start: g.StartNS}] = true
	}
	for _, p := range f.named {
		if _, ok := f.gone[p]; !live[p] && !ok {
			f.gone[p] = now
		}
	}
	for p, at := range f.gone {
		if live[p] || now.Sub(at) > rootKept {
			delete(f.gone, p)
		} else {
			live[p] = true
		}
	}
	out := make([]cutProc, 0, len(live))
	for p := range live {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b cutProc) int { return a.PID - b.PID })
	return out[:min(len(out), maxFollowRoots)]
}

var errFollowReply = errors.New("the events are not as the helper sends them")

// step sends the set when it changed and keeps one poll waiting.
func (s *server) followStep(ctx context.Context, f *alFollow, w *seen.Watcher, reqID string) {
	now := s.alNow()
	if w == nil {
		return
	}
	if !s.relay.takes(opAgentFollow) {
		// The helper left: what was followed is not any more.
		if len(f.named) > 0 {
			s.followRest(f, w, alMonitorLost)
			f.fails, f.quietUntil = 0, time.Time{}
		}
		return
	}
	if now.Before(f.quietUntil) {
		return
	}
	// An answer goes to the channel of its own set, also when it comes after
	// that set was given up.
	done := f.done
	call := func(set bool, op string, ev rootCallEvent, wait time.Duration) {
		go func() {
			v, reason := s.callHelper(ctx, op, reqID, ev, wait)
			done <- followReply{set, v, reason}
		}()
	}
	if roots := f.roots(w, now); !f.setting && !slices.Equal(roots, f.named) {
		f.setting, f.named = true, roots
		call(true, opAgentFollow, rootCallEvent{Procs: &roots}, netRelayWait)
	}
	if !f.setting && !f.poll && len(f.named) > 0 {
		f.poll = true
		after := f.after
		call(false, opAgentEvents, rootCallEvent{After: &after, Wait: followWait}, followWait*time.Second+netRelayWait)
	}
}

// followRest forgets the set, so that it is sent again after a while.
func (s *server) followRest(f *alFollow, w *seen.Watcher, state string) {
	if w != nil {
		w.Lose()
	}
	f.named, f.after, f.dropped, f.since, f.coveredFrom = nil, 0, 0, 0, time.Time{}
	f.quietUntil = s.alNow().Add(min(followAgain<<min(f.fails, 10), followAgainMost))
	f.fails++
	// A helper that left says when it is back: nothing to wait for.
	if !s.relay.takes(opAgentFollow) {
		f.fails, f.quietUntil = 0, time.Time{}
	}
	f.state = state
	// What a call still brings is of the set that was given up.
	f.done, f.setting, f.poll = make(chan followReply, 2), false, false
}

// followTake applies an answer of the helper.
func (s *server) followTake(ctx context.Context, f *alFollow, w *seen.Watcher, st *store.Store, r followReply) error {
	if r.set {
		f.setting = false
	} else {
		f.poll = false
	}
	if w == nil {
		return nil
	}
	lost := func() string {
		if f.state == alMonitorOff {
			return alMonitorOff
		}
		return alMonitorLost
	}
	if r.set {
		if m, ok := r.v.(*hwFollowDone); r.reason != "" || !ok || !m.Monitor && len(f.named) > 0 {
			s.followRest(f, w, lost())
		}
		return nil
	}
	m, ok := r.v.(*hwEvents)
	if r.reason != "" || !ok {
		s.followRest(f, w, lost())
		return nil
	}
	now := s.alNow()
	// A gap: events were dropped, the monitor or the set is another one.
	gap := m.Dropped != f.dropped || f.since != 0 && m.Since != f.since
	if gap {
		w.Lose()
	}
	ch := w.Tell(now, m.Events)
	switch {
	case !m.Monitor || m.Since == 0:
		s.followRest(f, w, lost())
	case gap:
		f.state, f.coveredFrom = alMonitorLost, time.Time{}
		f.after, f.dropped, f.since = m.Next, m.Dropped, m.Since
	default:
		if f.coveredFrom.IsZero() {
			// The first answer covers from the start of the set, one after a gap
			// from now.
			f.coveredFrom = now
			if f.state == alMonitorOff {
				f.coveredFrom = time.Unix(0, m.Since)
			}
		}
		f.after, f.dropped, f.since, f.state = m.Next, m.Dropped, m.Since, alMonitorOn
		ch.CoveredFrom, ch.CoveredTo = f.coveredFrom, now
		f.fails = 0
	}
	err := st.PutPrograms(ctx, ch, s.alHostNames())
	if err != nil {
		// What was not stored is a gap: the next answer covers from its own time.
		f.coveredFrom = time.Time{}
	}
	return err
}

// followStop ends the set at the helper, when the log is off or cleared. It does
// not wait: a set that is not polled ends by itself.
func (s *server) followStop(f *alFollow, reqID string) {
	if len(f.named) > 0 && s.relay.takes(opAgentFollow) {
		s.relayBegin(opAgentFollow, reqID, rootCallEvent{Procs: &[]cutProc{}}, netRelayWait, nil, nil)
	}
}
