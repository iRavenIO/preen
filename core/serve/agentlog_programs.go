package serve

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/netip"
	"time"

	"github.com/iRavenIO/preen/core/agentlog/seen"
	"github.com/iRavenIO/preen/core/agentlog/store"
)

// The programs that the agents really started.
// The watch reads the list of processes while the log is on, the store keeps
// what belongs to an agent, and agentlog_programs answers for one session.

const (
	opAgentLogPrograms = "agentlog_programs"

	alProgramsFault = "The running programs could not be recorded."

	// maxAlNames bounds the host names that are remembered.
	maxAlNames = 4096
)

// agentlogReads are the reads of the system behind the watch of programs.
// Tests replace it, so that none reads the real list of processes.
var agentlogReads = seen.Mac

type alProgramsEvent struct {
	Type      string          `json:"type"`
	RequestID string          `json:"request_id"`
	Programs  []store.Program `json:"programs"`
	Hosts     []store.HostSum `json:"hosts"`
	Source    string          `json:"source"`
	// Since, MonitorSince, LeftOut and Cut are those of the last part.
	Since        time.Time `json:"since,omitzero"`
	MonitorSince time.Time `json:"monitor_since,omitzero"`
	LeftOut      int       `json:"left_out,omitempty"`
	Cut          bool      `json:"cut,omitempty"`
	More         bool      `json:"more"`
}

// alProgramParts puts the programs first and then the hosts, each in parts.
func alProgramParts(id string, v store.Programs) []any {
	var out []alProgramsEvent
	add := func(p []store.Program, h []store.HostSum) {
		out = append(out, alProgramsEvent{Type: opAgentLogPrograms, RequestID: id, Programs: append([]store.Program{}, p...),
			Hosts: append([]store.HostSum{}, h...), Source: cmp.Or(v.Source, store.SourceList), More: true})
	}
	programs, hosts := alParts(v.Programs), alParts(v.Hosts)
	for _, p := range programs[:len(programs)-1] {
		add(p, nil)
	}
	add(programs[len(programs)-1], hosts[0])
	for _, h := range hosts[1:] {
		add(nil, h)
	}
	last := &out[len(out)-1]
	last.Since, last.MonitorSince = v.Since, v.MonitorSince
	last.LeftOut, last.Cut, last.More = v.LeftOut, v.Cut, false
	events := make([]any, len(out))
	for i := range out {
		events[i] = out[i]
	}
	return events
}

// alLearn remembers the host name of an address, from the connections that the
// helper named. The engine asks no name server.
func (s *server) alLearn(ip, host string) {
	addr, err := netip.ParseAddr(ip)
	if err != nil || host == "" || !netHost(host) {
		return
	}
	addr = addr.Unmap()
	s.alMu.Lock()
	defer s.alMu.Unlock()
	if len(s.alNames) >= maxAlNames {
		s.alNames = nil
	}
	if s.alNames == nil {
		s.alNames = map[netip.Addr]string{}
	}
	s.alNames[addr] = host
}

// alHostNames is a copy of what is known, for one write.
func (s *server) alHostNames() func(netip.Addr) string {
	s.alMu.Lock()
	m := maps.Clone(s.alNames)
	s.alMu.Unlock()
	return func(a netip.Addr) string { return m[a] }
}

// alAlive says whether the watch saw the program live at its last tick.
func (s *server) alAlive(id string) bool {
	w := s.alPrograms.Load()
	return w != nil && w.Alive(id)
}

// alWatcher is the watch of programs of one agentlog_watch.
type alWatcher struct {
	s  *server
	st *store.Store
	w  *seen.Watcher
	// gen is the generation of the log that w was made for.
	gen int64
	// next fires when the next tick is due; nil while nothing is watched.
	next <-chan time.Time
	// fault is in words, and empty while the ticks work.
	fault string
	// follow is the follow with the monitor, reqID that of the watch.
	follow *alFollow
	reqID  string
}

// drop forgets the watcher and all it saw.
func (a *alWatcher) drop() {
	if a.w != nil && a.follow != nil {
		a.s.followStop(a.follow, a.reqID)
		a.follow = newAlFollow()
	}
	a.w, a.next, a.fault = nil, nil, ""
	a.s.alPrograms.Store(nil)
	a.st.ForgetPrograms()
}

// arm times the next tick. It comes after what the last one found was sent.
func (a *alWatcher) arm() {
	if a.w != nil {
		a.next = a.s.alTickAfter(alFast)
	}
}

// tick reads the list of processes once and stores what changed. It gives an
// error to be told, and nil when it was cancelled. With the log off nothing is
// read.
func (a *alWatcher) tick(ctx context.Context) error {
	a.next = nil
	err := a.read(ctx)
	switch {
	case ctx.Err() != nil:
		return nil
	case errors.Is(err, store.ErrOff):
		a.drop()
		return nil
	case err != nil:
		a.fault = alProgramsFault
	default:
		a.fault = ""
	}
	return err
}

func (a *alWatcher) read(ctx context.Context) error {
	set, err := a.st.Setting()
	if err != nil {
		return err
	}
	if !set.On {
		return store.ErrOff
	}
	gen, err := a.st.Generation()
	if err != nil {
		return err
	}
	if a.w != nil && gen != a.gen {
		// Cleared: the programs that run are recorded anew.
		a.drop()
	}
	if a.w == nil {
		a.w, a.gen = seen.New(a.s.alReads), gen
	}
	type result struct {
		ch  seen.Changes
		err error
	}
	// The read of the system takes no context. A cancel does not wait for it,
	// and what it finds then is not stored.
	done := make(chan result, 1)
	w, now := a.w, a.s.alNow()
	go func() {
		ch, err := w.Tick(now)
		done <- result{ch, err}
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case r := <-done:
		if r.err != nil {
			return r.err
		}
		a.s.alPrograms.Store(w)
		return a.st.PutPrograms(ctx, r.ch, a.s.alHostNames())
	}
}
