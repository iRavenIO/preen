package serve

import (
	"context"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/iRavenIO/preen/core/agentlog/price"
	"github.com/iRavenIO/preen/core/agentlog/store"
)

// One session for the page with the timeline: its head and requests, its lanes,
// its steps by page and one step in full.

const (
	opAgentLogSession = "agentlog_session"
	opAgentLogLanes   = "agentlog_lanes"
	opAgentLogSteps   = "agentlog_steps"
	opAgentLogStep    = "agentlog_step"
	opAgentLogFiles   = "agentlog_files"
	opAgentLogContext = "agentlog_context"

	alNoSessionText = "the session is not in the log"
	alNoStepText    = "the step is not in the log"

	// maxAlSearch is the most characters of a search in a session.
	maxAlSearch = 200
)

type alSessionEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	store.Overview
	Requests     []store.Request `json:"requests"`
	PricesReadOn string          `json:"prices_read_on,omitempty"`
	// Control says whether Pause and Stop can work now.
	Control *alCanControl `json:"control,omitempty"`
	More    bool          `json:"more"`
}

// alSessionPart is every part of a session's answer but the last.
type alSessionPart struct {
	Type      string          `json:"type"`
	RequestID string          `json:"request_id"`
	Requests  []store.Request `json:"requests"`
	More      bool            `json:"more"`
}

// alSessionHelpers is the part with the helpers, before the last one.
type alSessionHelpers struct {
	Type       string          `json:"type"`
	RequestID  string          `json:"request_id"`
	Requests   []store.Request `json:"requests"`
	HelperList []store.Helper  `json:"helper_list"`
	More       bool            `json:"more"`
}

type alFilesEvent struct {
	Type      string       `json:"type"`
	RequestID string       `json:"request_id"`
	Files     []store.File `json:"files"`
	// Cut says that files were left out, HelpersCut that helpers were not read.
	Cut        bool `json:"cut,omitempty"`
	HelpersCut bool `json:"helpers_cut,omitempty"`
	More       bool `json:"more"`
}

type alContextEvent struct {
	Type      string        `json:"type"`
	RequestID string        `json:"request_id"`
	Calls     int           `json:"calls"`
	Points    []store.Point `json:"points"`
	Recorded  bool          `json:"recorded"`
	More      bool          `json:"more"`
}

type alLanesEvent struct {
	Type      string       `json:"type"`
	RequestID string       `json:"request_id"`
	Lanes     []store.Lane `json:"lanes"`
	// HelpersCut says that there are more helpers than are read.
	HelpersCut bool `json:"helpers_cut,omitempty"`
	More       bool `json:"more"`
}

type alStepsEvent struct {
	Type      string      `json:"type"`
	RequestID string      `json:"request_id"`
	Steps     []store.Row `json:"steps"`
	More      bool        `json:"more"`
	Next      string      `json:"next,omitempty"`
	Cut       bool        `json:"cut,omitempty"`
}

type alStepEvent struct {
	Type      string     `json:"type"`
	RequestID string     `json:"request_id"`
	Step      store.Step `json:"step"`
}

// alSessionCheck gives the words of a bad request about one session.
func alSessionCheck(req request) string {
	switch {
	case req.Agent == "":
		return "agent is missing"
	case req.Session == "":
		return "session is missing"
	case req.Type == opAgentLogStep && req.ID == "":
		return "id is missing"
	case req.Type == opAgentLogSteps && (req.Limit == nil || *req.Limit < 1 || *req.Limit > store.MaxPage):
		return fmt.Sprintf("limit is 1 to %d", store.MaxPage)
	case utf8.RuneCountInString(req.Text) > maxAlSearch:
		return fmt.Sprintf("text is over %d characters", maxAlSearch)
	}
	known := store.StepKinds()
	if len(req.Kinds) > len(known) {
		return "kinds names too many"
	}
	for _, k := range req.Kinds {
		if !slices.Contains(known, k) {
			return "kinds has a kind of step that is not known"
		}
	}
	for _, v := range []struct{ name, v string }{{"from", req.From}, {"to", req.To}} {
		if t, err := time.Parse(time.RFC3339, v.v); v.v != "" && err == nil && (t.Year() < 1971 || t.Year() > 2200) {
			return v.name + " is out of range"
		}
	}
	return ""
}

// alSessionAnswer does one of the requests about one session.
func alSessionAnswer(ctx context.Context, st *store.Store, req request, f store.Filter) ([]any, error) {
	id := req.RequestID
	key := store.SessionKey{Agent: req.Agent, Session: req.Session}
	span := store.Span{From: f.From, To: f.To}
	var out []any
	switch req.Type {
	case opAgentLogSession:
		v, err := st.Overview(ctx, key, span)
		if err != nil {
			return nil, err
		}
		parts := alParts(v.Requests)
		for _, part := range parts[:len(parts)-1] {
			out = append(out, alSessionPart{Type: req.Type, RequestID: id, Requests: part, More: true})
		}
		if len(v.HelperList) > 0 {
			out = append(out, alSessionHelpers{Type: req.Type, RequestID: id, Requests: []store.Request{},
				HelperList: v.HelperList, More: true})
		}
		out = append(out, alSessionEvent{Type: req.Type, RequestID: id, Overview: v,
			Requests: append([]store.Request{}, parts[len(parts)-1]...), PricesReadOn: price.ReadOn})
	case opAgentLogFiles:
		v, err := st.Files(ctx, key, span)
		if err != nil {
			return nil, err
		}
		parts := alParts(v.Files)
		for i, part := range parts {
			ev := alFilesEvent{Type: req.Type, RequestID: id, Files: append([]store.File{}, part...), More: i < len(parts)-1}
			if !ev.More {
				ev.Cut, ev.HelpersCut = v.Cut, v.HelpersCut
			}
			out = append(out, ev)
		}
	case opAgentLogContext:
		v, err := st.Context(ctx, key, span)
		if err != nil {
			return nil, err
		}
		parts := alParts(v.Points)
		for i, part := range parts {
			out = append(out, alContextEvent{Type: req.Type, RequestID: id, Calls: v.Calls,
				Points: append([]store.Point{}, part...), Recorded: v.Recorded, More: i < len(parts)-1})
		}
	case opAgentLogLanes:
		v, err := st.Lanes(ctx, key, span)
		if err != nil {
			return nil, err
		}
		parts := alLaneParts(v.Lanes)
		for i, part := range parts {
			ev := alLanesEvent{Type: req.Type, RequestID: id, Lanes: part, More: i < len(parts)-1}
			if !ev.More {
				ev.HelpersCut = v.HelpersCut
			}
			out = append(out, ev)
		}
	case opAgentLogSteps:
		page := store.Page{Size: *req.Limit}
		if req.Page != nil {
			page.Token = *req.Page
		}
		v, err := st.Steps(ctx, key, store.StepFilter{Span: span, Kinds: req.Kinds, Failed: req.Failed, Look: req.Look,
			Text: req.Text, InOutput: req.InOutput, Helpers: req.Helpers, Path: req.Path}, page)
		if err != nil {
			return nil, err
		}
		parts := alParts(v.Steps)
		for i, part := range parts {
			ev := alStepsEvent{Type: req.Type, RequestID: id, Steps: append([]store.Row{}, part...), More: i < len(parts)-1}
			if !ev.More {
				ev.Next, ev.Cut = v.Next, v.Cut
			}
			out = append(out, ev)
		}
	case opAgentLogStep:
		v, err := st.Step(ctx, key, req.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, alStepEvent{Type: req.Type, RequestID: id, Step: v})
	}
	return out, nil
}

// alLaneParts cuts the lanes so that each event stays small. A lane can go on
// in the next part, under the same name.
func alLaneParts(lanes []store.Lane) [][]store.Lane {
	type placed struct {
		lane string
		mark store.Mark
	}
	var all []placed
	for _, l := range lanes {
		for _, m := range l.Marks {
			all = append(all, placed{l.Lane, m})
		}
	}
	// A mark weighs about its ID and its two times.
	var out [][]store.Lane
	size, at := 0, map[string]int{}
	part := []store.Lane{}
	for _, l := range lanes {
		at[l.Lane] = len(part)
		part = append(part, store.Lane{Lane: l.Lane, Marks: []store.Mark{}})
	}
	for _, v := range all {
		n := 160 + len(v.mark.ID)
		if size > 0 && size+n > alPartBytes {
			out = append(out, part)
			part, size, at = []store.Lane{}, 0, map[string]int{}
		}
		i, ok := at[v.lane]
		if !ok {
			i = len(part)
			at[v.lane] = i
			part = append(part, store.Lane{Lane: v.lane, Marks: []store.Mark{}})
		}
		part[i].Marks = append(part[i].Marks, v.mark)
		size += n
	}
	return append(out, part)
}

// alRef names a session that something was written for.
type alRef struct {
	Agent   string `json:"agent"`
	Session string `json:"session"`
	Parent  string `json:"parent_session,omitempty"`
}

// alRefs gives each session of what came, so that a page knows to ask again,
// also when only words or calls of a model came.
func alRefs(c store.Change) []alRef {
	var out []alRef
	seen := map[alRef]bool{}
	add := func(agent, session, parent string) {
		r := alRef{agent, session, parent}
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	for _, a := range c.Actions {
		add(a.Agent, a.Session, a.ParentSession)
	}
	for _, e := range c.Entries {
		add(e.Agent, e.Session, e.ParentSession)
	}
	for _, u := range c.Usages {
		add(u.Agent, u.Session, u.ParentSession)
	}
	return out
}
