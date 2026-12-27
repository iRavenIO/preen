package store

// What the calls of models took: the sums, and the calls of one session.

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/agentlog/price"
)

// Tokens is a sum over calls of models.
type Tokens struct {
	Input      int64 `json:"input"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Output     int64 `json:"output"`
	// Calls counts the calls of models. Cost is that of those with a price, in
	// dollars at API prices; Unpriced counts the others.
	Calls    int     `json:"calls"`
	Cost     float64 `json:"cost"`
	Unpriced int     `json:"unpriced"`
	// Recorded is false when there is no call at all: not recorded, not zero.
	Recorded bool `json:"recorded"`
}

// Total is all tokens of the four parts.
func (t Tokens) Total() int64 { return t.Input + t.CacheRead + t.CacheWrite + t.Output }

func (t *Tokens) add(u *agentlog.Usage) {
	t.Input += u.Input
	t.CacheRead += u.CacheRead
	t.CacheWrite += u.CacheWrite
	t.Output += u.Output
	t.Calls++
	t.Recorded = true
	if cost, ok := price.Cost(u.Model, *u); ok {
		t.Cost += cost
	} else {
		t.Unpriced++
	}
}

// ModelTokens is the sum of one model. Model is empty when the file names none.
type ModelTokens struct {
	Model string `json:"model"`
	Tokens
}

type tally struct {
	all    Tokens
	models map[string]*Tokens
}

func (t *tally) add(u *agentlog.Usage) {
	t.all.add(u)
	if t.models == nil {
		t.models = map[string]*Tokens{}
	}
	if t.models[u.Model] == nil {
		t.models[u.Model] = &Tokens{}
	}
	t.models[u.Model].add(u)
}

// list gives the models by name. The sums of dollars are taken in that order
// too, so that the same lines give the same number.
func (t *tally) list() []ModelTokens {
	var out []ModelTokens
	for model, v := range t.models {
		out = append(out, ModelTokens{model, *v})
	}
	slices.SortFunc(out, func(a, b ModelTokens) int { return strings.Compare(a.Model, b.Model) })
	t.all.Cost = 0
	for _, m := range out {
		t.all.Cost += m.Cost
	}
	return out
}

// timed is a usage with the time it was stored under.
type timed struct {
	u  agentlog.Usage
	at int64
}

// matchUsage says whether a call of a model passes the parts of the filter that
// are not about actions.
func (f *Filter) matchUsage(u *agentlog.Usage, at int64) bool {
	return (f.Agent == "" || u.Agent == f.Agent) && (f.Project == "" || u.Project == f.Project) &&
		(f.Session == "" || u.Session == f.Session) &&
		(f.From.IsZero() || at >= f.From.UnixNano()) && (f.To.IsZero() || at < f.To.UnixNano())
}

// Usages is one page of calls of models, oldest first.
type Usages struct {
	Usages []agentlog.Usage
	Next   string
}

// Usages gives one page of the calls of one session. An empty agent is any.
func (s *Store) Usages(ctx context.Context, agent, session string, p Page) (Usages, error) {
	var out Usages
	size, after, err := p.parse()
	if err != nil || session == "" {
		return out, ErrBadPage
	}
	d, segs, err := s.reading()
	if d == nil {
		return out, err
	}
	defer d.Close()
	// Every day is placed first: a call in two days is the one of the newer.
	type place struct {
		spot
		day int
	}
	all := map[uint64]place{}
	for i, g := range segs {
		spots, _, err := d.index(ctx, g.name, lineUsage, want("agent", agent, "session", session))
		if err != nil {
			return out, err
		}
		for _, sp := range spots {
			all[sp.ID] = place{sp, i}
		}
	}
	var list []place
	for _, v := range all {
		if after == nil || comparePos(v.pos, *after) > 0 {
			list = append(list, v)
		}
	}
	slices.SortFunc(list, func(a, b place) int { return cmp.Or(comparePos(a.pos, b.pos), cmp.Compare(a.off, b.off)) })
	open := -1
	var y *day
	defer func() {
		if y != nil {
			y.f.Close()
		}
	}()
	for _, v := range list {
		if len(out.Usages) == size {
			return out, nil
		}
		if v.day != open {
			if y != nil {
				y.f.Close()
			}
			open = v.day
			if y, err = d.day(segs[open].name); errors.Is(err, unix.ENOENT) {
				y = nil
			} else if err != nil {
				return out, err
			}
		}
		if y == nil {
			continue
		}
		if l, ok := y.line(v.spot); ok && l.U != nil {
			out.Usages = append(out.Usages, *l.U)
			out.Next = token(v.pos)
		}
	}
	out.Next = ""
	return out, nil
}
