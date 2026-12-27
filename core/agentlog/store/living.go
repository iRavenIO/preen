package store

// Which of the agent processes that live now is the one of a session, for
// Pause and Stop. It is judged for the present: a session that ended before is
// no rival.

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	watcher "github.com/iRavenIO/preen/core/agentlog/seen"
)

// Living says which processes fit a session now.
type Living struct {
	// ByID are those whose arguments name the session, Fits those that only the
	// folder gives. Both are indexes into the processes asked about.
	ByID, Fits []int
	// Rivals are the other sessions that fit a process of Fits or ByID as well.
	Rivals []string
}

// Living judges the agent processes, all of the agent of k, for the session k.
// A session that the log does not hold is ErrNoSession.
func (s *Store) Living(ctx context.Context, k SessionKey, procs []watcher.Program) (Living, error) {
	var out Living
	d, segs, err := s.reading()
	if d == nil {
		if err == nil || errors.Is(err, ErrNoSession) {
			return out, ErrNoSession
		}
		return out, err
	}
	defer d.Close()
	f, err := s.facts(ctx, d, segs, k.Agent)
	if err != nil {
		return out, err
	}
	if k.Session == "" || f.sessions[k.Session] == nil {
		return out, ErrNoSession
	}
	target := f.top(k.Session)
	// Each session with its helpers as one.
	ext, projects := map[string]*extent{}, map[string]map[string]bool{}
	for name, v := range f.sessions {
		t := f.top(name)
		if ext[t] == nil {
			ext[t], projects[t] = &extent{}, map[string]bool{}
		}
		ext[t].add(v.first)
		ext[t].add(v.last)
		for p := range v.projects {
			projects[t][p] = true
		}
	}
	open := map[string]bool{}
	for _, a := range f.actions {
		if a.open {
			open[f.top(a.session)] = true
		}
	}
	now := s.o.Now()
	busy := func(t string) bool { return atWork(ext[t].last, open[t], now) }
	named := make([][]string, len(procs))
	owned := map[string]bool{}
	for i, p := range procs {
		// Only the values of the session flags count here: an id in a prompt
		// must not tie a process to a session that can then be signalled.
		named[i] = f.named(&programLine{SIDs: p.SessionIDs})
		for _, n := range named[i] {
			owned[n] = true
		}
	}
	for i, p := range procs {
		folder := filepath.Clean(p.Folder)
		since := nanos(time.Unix(0, p.StartNS).Add(-near))
		here := func(t string) bool { return p.Folder != "" && projects[t][folder] && ext[t].last >= since }
		if len(named[i]) > 0 {
			// The arguments say what the process was started for, not what it
			// does now: after /clear or a fork it works on another session.
			if slices.Contains(named[i], target) {
				out.ByID = append(out.ByID, i)
				for _, n := range named[i] {
					if n != target {
						out.Rivals = append(out.Rivals, n)
					}
				}
				for t := range ext {
					if t != target && here(t) && (busy(t) || ext[t].last > ext[target].last) {
						out.Rivals = append(out.Rivals, t)
					}
				}
			} else if here(target) && (busy(target) || !slices.ContainsFunc(named[i], func(n string) bool { return ext[n].last >= ext[target].last })) {
				// It may be the one of the target by now: shared, not absent.
				out.ByID = append(out.ByID, i)
				out.Rivals = append(out.Rivals, named[i]...)
			}
			continue
		}
		if !here(target) {
			continue
		}
		out.Fits = append(out.Fits, i)
		for t := range ext {
			if t != target && !owned[t] && projects[t][folder] && ext[t].last >= since &&
				(busy(t) || !busy(target) && ext[t].last > ext[target].last) {
				out.Rivals = append(out.Rivals, t)
			}
		}
	}
	slices.Sort(out.Rivals)
	out.Rivals = slices.Compact(out.Rivals)
	return out, nil
}

// Dir is the folder of the log.
func (s *Store) Dir() string { return s.dir }
