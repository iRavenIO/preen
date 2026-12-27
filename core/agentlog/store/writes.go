package store

// What is needed to say which files a session made (package agentlog/hold).

import (
	"context"
	"encoding/json"

	"github.com/iRavenIO/preen/core/agentlog"
)

// Did is one action of a session with what only its change entries and its
// command entry hold.
type Did struct {
	agentlog.Action
	// Changed are the paths that the change entries name; without them the
	// target is all that is known.
	Changed []string
	// Command is the whole command of a command action, when it is kept.
	Command string
}

// Done gives the actions on files and the commands of a session and its
// helpers, oldest first, and the names of those sessions.
func (s *Store) Done(ctx context.Context, k SessionKey) ([]Did, []string, error) {
	o, err := s.open(ctx, k)
	if err != nil {
		return nil, nil, err
	}
	defer o.close()
	x := o.x
	var out []Did
	for n, i := range o.w.steps {
		if n%256 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
		}
		v := &x.items[i]
		if v.typ != lineAction[0] {
			continue
		}
		switch agentlog.Kind(stepKinds[v.kind]) {
		case agentlog.KindFileRead, agentlog.KindFileChange, agentlog.KindCommand:
		default:
			continue
		}
		a, ok := o.action(i)
		if !ok {
			continue
		}
		d := Did{Action: a.Action}
		for _, j := range o.w.of[v.id] {
			switch e := &x.items[j]; e.kind {
			case kindChange:
				if l, ok := o.entry(j); ok && l.Path != "" {
					d.Changed = append(d.Changed, l.Path)
				}
			case kindCommandText:
				if l, ok := o.entry(j); ok {
					d.Command = l.Text
				}
			}
		}
		out = append(out, d)
	}
	return out, append([]string(nil), x.tree...), nil
}

// EachFileAction calls do for every stored line of an action on a file or of a
// command, of every agent. An action that was written again comes again.
func (s *Store) EachFileAction(ctx context.Context, do func(agentlog.Action)) error {
	d, segs, err := s.reading()
	if d == nil {
		return err
	}
	defer d.Close()
	for _, g := range segs {
		_, _, err := d.scan(ctx, g.name, 0, func(l []byte, _ int64, k byte, _ int64, _ []byte) bool {
			if k != lineAction[0] {
				return true
			}
			var v line
			if json.Unmarshal(l, &v) != nil || v.A == nil {
				return true
			}
			switch v.A.Kind {
			case agentlog.KindFileRead, agentlog.KindFileChange, agentlog.KindCommand:
				do(v.A.Action)
			}
			return true
		})
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}
