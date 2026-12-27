package control

import "context"

// Member is one program of a session by number and start.
type Member struct {
	PID   int
	Start int64
}

// Living lists the programs of a session that Pause would freeze, with the
// refusals of Pause (off, not_running, shared, unknown) and how many are left
// alone. It is what the cut of the network takes. Nothing is signalled and
// nothing is noted.
func (c *Controller) Living(ctx context.Context, k Key) (list []Member, left int, reason string, sessions []string) {
	j := &job{c: c, t: target{key: k}}
	if dir, err := c.openNote(false); err == nil {
		j.note, _ = dir.read()
		dir.close()
	}
	t, reason, sessions := c.find(ctx, k)
	j.t = t
	if reason != "" {
		return nil, 0, reason, sessions
	}
	rows, err := c.table()
	if _, known := c.above(c.Sys.Self); err != nil || !known {
		return nil, 0, ReasonUnknown, nil
	}
	got, spared := c.members(t, j.noted(), rows, false)
	for _, p := range got {
		list = append(list, Member{p.pid, p.start})
	}
	return list, len(spared), "", nil
}
