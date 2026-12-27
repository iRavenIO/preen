package store

// What the programs of a session are judged by: the programs, and of the lines
// of an agent only the fields that the match needs. It is read per day file. A
// store with a cache keeps each day's part and reads only what the file gained,
// as SessionCache does for the steps.

import (
	"bytes"
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iRavenIO/preen/core/agentlog"
)

// maxFactBytes is the most memory, by estimate, of the parts that a cache
// keeps for all agents together. An agent whose parts are larger is not kept:
// its log is read anew each time, with the same answers.
const maxFactBytes = 96 << 20

// factPart is what one day file holds, up to end. It is not changed once it is
// kept.
type factPart struct {
	mon      map[string]period
	files    map[string]*fileLine
	ino      uint64
	end      int64
	programs map[string]*programLine
	actions  map[string]logAction
	sessions map[string]*logSession
	parents  map[string]string
	since    int64
	left     map[string]int
	bytes    int
}

func newPart(ino uint64) *factPart {
	return &factPart{ino: ino, programs: map[string]*programLine{}, actions: map[string]logAction{},
		sessions: map[string]*logSession{}, parents: map[string]string{}, left: map[string]int{},
		mon: map[string]period{}, files: map[string]*fileLine{}}
}

// clone copies what a further read changes. A programLine is replaced by a new
// line and never changed.
func (p *factPart) clone() *factPart {
	n := *p
	n.programs, n.actions = maps.Clone(p.programs), maps.Clone(p.actions)
	n.parents, n.left = maps.Clone(p.parents), maps.Clone(p.left)
	n.mon, n.files = maps.Clone(p.mon), maps.Clone(p.files)
	n.sessions = make(map[string]*logSession, len(p.sessions))
	for k, v := range p.sessions {
		n.sessions[k] = &logSession{extent: v.extent, projects: maps.Clone(v.projects)}
	}
	return &n
}

type factKey struct{ dir, agent string }

// factIndex is the parts of one agent, by the name of the day file.
type factIndex struct {
	gen   int64
	parts map[string]*factPart
	bytes int
}

func (c *SessionCache) getFacts(k factKey, gen int64) *factIndex {
	c.mu.Lock()
	defer c.mu.Unlock()
	if x := c.facts[k]; x != nil && x.gen == gen {
		return x
	}
	delete(c.facts, k)
	return nil
}

func (c *SessionCache) putFacts(k factKey, x *factIndex) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.facts, k)
	if x.bytes > maxFactBytes {
		return
	}
	total := x.bytes
	for _, v := range c.facts {
		total += v.bytes
	}
	for other, v := range c.facts {
		if total <= maxFactBytes {
			break
		}
		total -= v.bytes
		delete(c.facts, other)
	}
	if c.facts == nil {
		c.facts = map[factKey]*factIndex{}
	}
	c.facts[k] = x
}

// facts puts the parts of all days together, reading what no part holds yet. A
// day that is gone, shorter or replaced loses its part.
func (s *Store) facts(ctx context.Context, d *folder, segs []segment, agent string) (*facts, error) {
	c, err := d.cleared()
	if err != nil {
		return nil, err
	}
	key := factKey{s.dir, agent}
	var have *factIndex
	if s.o.Cache != nil {
		have = s.o.Cache.getFacts(key, c.Gen)
	}
	x := &factIndex{gen: c.Gen, parts: make(map[string]*factPart, len(segs))}
	of := want("agent", agent)[0]
	for _, g := range segs {
		ino := inode(d, g.name)
		var p *factPart
		if have != nil {
			p = have.parts[g.name]
		}
		switch {
		case p == nil || p.ino != ino || g.size < p.end:
			p = newPart(ino)
		case g.size > p.end:
			p = p.clone()
		}
		if g.size > p.end {
			end, err := d.readPart(ctx, g.name, p, of)
			if err != nil {
				return nil, err
			}
			p.end = end
		}
		x.parts[g.name] = p
		x.bytes += p.bytes
	}
	if s.o.Cache != nil {
		s.o.Cache.putFacts(key, x)
	}
	return x.merge(segs), nil
}

// readPart adds the lines of a day file after p.end to p. The last line of an
// ID counts.
func (d *folder) readPart(ctx context.Context, name string, p *factPart, of []byte) (int64, error) {
	end, _, err := d.scan(ctx, name, p.end, func(l []byte, _ int64, kind byte, at int64, id []byte) bool {
		if kind == lineProgram[0] {
			v, ok := decodeProgram(l)
			if !ok {
				return true
			}
			switch name := string(id); {
			case strings.HasPrefix(name, markWatch):
				if t := nanos(v.Since); t != 0 && (p.since == 0 || t < p.since) {
					p.since = t
				}
			case strings.HasPrefix(name, markLeft):
				p.left[name] = v.Left
			case strings.HasPrefix(name, markMon):
				p.mon[name] = period{v.Since, v.End}
			case strings.HasPrefix(name, markFile):
				if x := v.File; x != nil && plainText(name, x.Program, x.Path) {
					p.files[name] = x
					p.bytes += len(l) + 200
				}
			case plainText(name, v.Parent, v.Of, v.Path, v.Folder, v.Args):
				// A line that replaces one is counted again: an estimate that
				// errs on the safe side.
				p.programs[name] = v
				p.bytes += len(l) + 300
			}
			return true
		}
		if !bytes.Contains(l, of) {
			return true
		}
		s, ok := member(l, `"session":"`)
		if !ok || s == "" {
			return true
		}
		parent, _ := member(l, `"parent_session":"`)
		link(p.parents, s, parent)
		v := p.sessions[s]
		if v == nil {
			v = &logSession{projects: map[string]bool{}}
			p.sessions[s] = v
			p.bytes += 300
		}
		v.add(at)
		if kind == lineEntry[0] {
			return true
		}
		if project, ok := member(l, `"project":"`); ok && project != "" {
			v.projects[filepath.Clean(project)] = true
		}
		done := stamp(l, `"end":"`)
		v.add(done)
		if kind != lineAction[0] {
			return true
		}
		what, _ := member(l, `"kind":"`)
		switch agentlog.Kind(what) {
		case agentlog.KindCommand, agentlog.KindToolServer, agentlog.KindHelperAgent:
			result, _ := member(l, `"result":"`)
			p.actions[string(id)] = logAction{id: string(id), session: s, kind: what,
				start: stamp(l, `"start":"`), end: done, open: agentlog.Result(result) == agentlog.ResultOpen}
			p.bytes += 250
		}
		return true
	})
	return end, err
}

// merge gives facts of its own to one question, which may change them.
func (x *factIndex) merge(segs []segment) *facts {
	f := &facts{sessions: map[string]*logSession{}, parents: map[string]string{}, actions: map[string]*logAction{},
		programs: map[string]*node{}, left: map[string]int{}, files: map[string]*fileLine{}}
	var since int64
	var names []string
	for _, g := range segs {
		names = append(names, g.name)
	}
	slices.Sort(names)
	for _, n := range names {
		p := x.parts[n]
		if p.since != 0 && (since == 0 || p.since < since) {
			since = p.since
		}
		maps.Copy(f.left, p.left)
		maps.Copy(f.files, p.files)
		for _, v := range p.mon {
			f.mon = append(f.mon, v)
		}
		for id, v := range p.programs {
			f.programs[id] = &node{id: id, p: v}
		}
		for id, v := range p.actions {
			a := v
			f.actions[id] = &a
		}
		for s, parent := range p.parents {
			link(f.parents, s, parent)
		}
		for s, v := range p.sessions {
			have := f.sessions[s]
			if have == nil {
				have = &logSession{projects: map[string]bool{}}
				f.sessions[s] = have
			}
			have.add(v.first, v.last)
			maps.Copy(have.projects, v.projects)
		}
	}
	if since != 0 {
		f.since = clock(since)
	}
	return f
}
