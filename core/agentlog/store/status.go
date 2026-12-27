package store

import "time"

// Status is what a person is told about the log.
type Status struct {
	Setting Setting
	// Bytes is the size of the segments, and Limit the most they may be.
	Bytes, Limit int64
	// NoRoom says that the disk is nearly full and nothing is written; Full that
	// today alone has reached the limit.
	NoRoom, Full bool
	LastRun      time.Time
	Agents       map[string]AgentState
	Gaps         []Gap
	// UsageSince is from when the calls of models are recorded.
	UsageSince time.Time
}

// Status reads the state. With no folder it is off and empty.
func (s *Store) Status() (Status, error) {
	d, segs, err := s.reading()
	if d == nil {
		return Status{}, err
	}
	defer d.Close()
	st := s.stateNow(d)
	out := Status{Setting: d.setting(), LastRun: st.LastRun, Gaps: st.Gaps, UsageSince: st.UsageSince, Agents: map[string]AgentState{}}
	out.Limit = s.limit(out.Setting.Keep)
	today := dayName(s.o.Now())
	var todays int64
	for _, g := range segs {
		out.Bytes += g.size
		if g.name >= today {
			todays += g.size
		}
	}
	out.Full = todays >= out.Limit
	out.NoRoom = out.Setting.On && !s.room(d, 0)
	for name, a := range st.Agents {
		out.Agents[name] = *a
	}
	return out, nil
}
