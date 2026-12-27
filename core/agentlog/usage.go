package agentlog

import (
	"encoding/json"
	"math"
	"slices"
	"time"
)

const (
	// maxTokens is the most one number of a call can be. More is a fault.
	maxTokens = 100_000_000
	// maxModel bounds a model name.
	maxModel = 128
	// maxCounted is how many calls a cursor remembers: the lines of one answer
	// stand close together.
	maxCounted = 16
)

// Usage is what one call of a model took. It holds no words.
type Usage struct {
	// ID is the same however often the file is read: agent, session and message.
	// A later Usage of the same ID replaces the earlier one.
	ID      string `json:"id"`
	Agent   string `json:"agent"`
	Session string `json:"session"`
	// ParentSession is the session that started a helper agent.
	ParentSession string `json:"parent_session,omitempty"`
	Project       string `json:"project,omitempty"`
	Model         string `json:"model,omitempty"`
	// Start and End are zero when the file has no time for them.
	Start time.Time `json:"start,omitzero"`
	End   time.Time `json:"end,omitzero"`
	// Input is what was new: it was neither read from the cache nor written to it.
	Input      int64 `json:"input"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Output     int64 `json:"output"`
	// CacheWriteHour is the part of CacheWrite that is kept for an hour, which
	// costs more. Zero when the file does not tell the two apart.
	CacheWriteHour int64 `json:"cache_write_hour,omitempty"`
	// Window is the size of the context of the model, when the file names it.
	Window int64 `json:"window,omitempty"`
	// Compacted says that the context was compacted between the call before and
	// this one, as the file of the agent says.
	Compacted bool `json:"compacted,omitempty"`
}

// Counted is a call a cursor already gave.
type Counted struct {
	ID    string    `json:"id"`
	Model string    `json:"model,omitempty"`
	Start time.Time `json:"start,omitzero"`
	End   time.Time `json:"end,omitzero"`
	N     [5]int64  `json:"n"`
	// Compacted stays with the call when a later line of it replaces it.
	Compacted bool `json:"compacted,omitempty"`
}

// usage is a call of this session with no numbers yet. A model name is text
// from outside.
func (w who) usage(message string, model any) Usage {
	if !goodID(message) {
		message = hashID(message)
	}
	s, _ := model.(string)
	s, _, _ = uncut(s)
	s, _ = masked(s, false, maxModel)
	return Usage{ID: w.actionID(message), Agent: w.agent, Session: w.session,
		ParentSession: w.parent, Project: w.project, Model: s}
}

// numbers reads counts from a usage object; an absent one is zero. there says
// that the object holds one of them, ok that each is a whole number from 0 to
// most.
func numbers(m map[string]any, most float64, keys ...string) (n []int64, there, ok bool) {
	n, ok = make([]int64, len(keys)), true
	for i, k := range keys {
		v := m[k]
		if v == nil {
			continue
		}
		there = true
		f, is := v.(float64)
		if !is || f < 0 || f > most || f != math.Trunc(f) {
			ok = false
			continue
		}
		n[i] = int64(f)
	}
	return n, there, ok
}

// usageObject is the object a usage field holds, or nil.
func usageObject(raw json.RawMessage) map[string]any {
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return m
}

// use takes a call. One that was given comes again only when it says something
// new, and keeps the times it had, so that it stays in its day. aside says that
// it is a call beside the session, which takes no mark of a compaction.
func (j *join) use(u Usage, aside bool) {
	c := Counted{ID: u.ID, Model: u.Model, Start: u.Start, End: u.End,
		N: [5]int64{u.Input, u.CacheRead, u.CacheWrite, u.Output, u.CacheWriteHour}}
	i := slices.IndexFunc(j.counted, func(o Counted) bool { return o.ID == u.ID })
	if i >= 0 {
		old := j.counted[i]
		if !old.Start.IsZero() {
			c.Start = old.Start
		}
		if !old.End.IsZero() {
			c.End = old.End
		}
		c.Compacted, u.Compacted = old.Compacted, old.Compacted
		if c.Model == old.Model && c.N == old.N && c.Start.Equal(old.Start) && c.End.Equal(old.End) {
			return
		}
		j.counted[i] = c
		u.Start, u.End = c.Start, c.End
	} else {
		if !aside && u.Session == j.batch.Cursor.Compacted {
			c.Compacted, u.Compacted = true, true
			j.batch.Cursor.Compacted = ""
		}
		j.counted = append(j.counted, c)
		if len(j.counted) > maxCounted {
			j.counted = j.counted[1:]
		}
	}
	if n, ok := j.usedAt[u.ID]; ok {
		j.used[n] = u
		return
	}
	j.usedAt[u.ID] = len(j.used)
	j.used = append(j.used, u)
}
