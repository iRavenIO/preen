package serve

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/agentlog/control"
	"github.com/iRavenIO/preen/core/agentlog/hold"
	"github.com/iRavenIO/preen/core/agentlog/look"
	"github.com/iRavenIO/preen/core/agentlog/price"
	"github.com/iRavenIO/preen/core/agentlog/seen"
	"github.com/iRavenIO/preen/core/agentlog/store"
	"github.com/iRavenIO/preen/core/firewall"
	"github.com/iRavenIO/preen/core/protect/act"
)

// The agents' log: what AI agents did, read from their own
// files and kept in the person's support folder. Every request is answered by
// the engine as the person. None goes to the root helper, and root is refused:
// the log is the person's.
//
// agentlog_clear asks nothing here. The check of the owner (Touch ID or
// password) is the window's, before it sends the request.

const (
	opAgentLogState    = "agentlog_state"
	opAgentLogSet      = "agentlog_set"
	opAgentLogList     = "agentlog_list"
	opAgentLogEntries  = "agentlog_entries"
	opAgentLogUsage    = "agentlog_usage"
	opAgentLogSessions = "agentlog_sessions"
	opAgentLogActivity = "agentlog_activity"
	opAgentLogWatch    = "agentlog_watch"
	opAgentLogClear    = "agentlog_clear"
	opAgentLogExport   = "agentlog_export"
	opAgentLogLooking  = "agent_watch_looking"

	// Events of the watch and of an export; the other answers are named as
	// their requests.
	alProgressType = "agentlog_progress"
	alChangesType  = "agentlog_changes"
	alExportedType = "agentlog_exported"

	codeAgentLogFailed = "agentlog-failed"
	codeAgentLogAsRoot = "agentlog-as-root"

	// alPartBytes is about the most bytes of the items of one event. A longer
	// answer comes in parts, far below the 8 MiB the window reads in one line.
	alPartBytes = 1 << 20

	// The bounds of a request.
	maxAlProject = 4096
	maxAlName    = 512
	maxAlText    = 1024
	maxAlToken   = 1 << 14

	// The pace of the watch.
	alFast     = 2 * time.Second
	alSlow     = 10 * time.Second
	alQuiet    = time.Minute
	alProgress = 250 * time.Millisecond
	alActivity = time.Minute
	// While no one looks at the live page (no agent_watch_looking within
	// alLookFor) the figures of the page and the changed files are told more
	// seldom. The reading itself, which finds warnings and holds, is not slowed.
	alLookFor   = 30 * time.Second
	alAway      = 15 * time.Second
	alAwayQuiet = time.Minute
)

// The words of the log's errors.
const (
	alReadText   = "the agent log could not be read"
	alSetText    = "the agent log setting could not be changed"
	alClearText  = "the agent log could not be cleared"
	alExportText = "the agent log could not be saved there"
	alUnsafeText = "the agent log folder is not safe: it, or a file in it, is a link or not yours"
	alBusyText   = "the agent log is busy, try again"
	alRootText   = "the agent log is the person's own; root keeps none"
	alPageText   = "the page is not valid"
)

// agentlogState is the watch of one engine. Tests set the seams.
type agentlogState struct {
	// alSessions keeps the compact form of the sessions asked last.
	alSessions *store.SessionCache

	alMu       sync.Mutex
	alWatching bool
	// alWake ends the wait of the watch after a change made by this engine.
	alWake chan struct{}
	// alNames are the host names that are known, under alMu.
	alNames map[netip.Addr]string
	// alPrograms is the watcher of programs of the running watch.
	alPrograms atomic.Pointer[seen.Watcher]
	// alFilesOwed says that changed files were not told yet, alFilesAt when
	// programs were told last. Only the watch uses them.
	alFilesOwed bool
	alFilesAt   time.Time
	// alLookUntil is until when the window said it looks, under alMu.
	// alActivityOwed says that a change is not yet in the figures told.
	alLookUntil    time.Time
	alActivityOwed bool
	// alCutsKnown is what the engine knows of the cuts of the network.
	alCutsKnown alCutState
	alSystem    control.System
	// alWatchID is the running watch, alHeldTold the paused sessions it was
	// told last, both under alMu.
	alWatchID, alHeldTold string
	// alRules are the words of the data file for the rules.
	alRules alWordsCache

	alNow     func() time.Time
	alAfter   func(time.Duration) <-chan time.Time
	alReaders []agentlog.Reader
	alZone    *time.Location
	alReads   seen.Reads
	// alHolds are the lists of files that can still be run, under alMu.
	alHolds []*hold.Plan
	// alCutMu is held over a cut, an uncut and one resend, so that a resend
	// never cuts again what the person has just taken back.
	alCutMu sync.Mutex
	// alAged ages the log once when this engine is first asked about it.
	alAged sync.Once
	// alTickAfter times the reads of the list of processes, apart from the
	// passes of the watch, which slow down.
	alTickAfter func(time.Duration) <-chan time.Time
}

func newAgentlogState() agentlogState {
	return agentlogState{alSessions: &store.SessionCache{}, alWake: make(chan struct{}, 1), alNow: time.Now, alAfter: time.After, alZone: time.Local,
		alReads: agentlogReads(), alSystem: agentlogSystem(), alTickAfter: time.After}
}

// agentlogGuard is told the home before the log is opened. Tests set it so that
// the real home ends the run.
var agentlogGuard = func(string) {}

// AgentLogDir is the log's folder below home.
func AgentLogDir(home string) string {
	return filepath.Join(home, "Library", "Application Support", "preen", "agentlog")
}

// OpenAgentLog opens the log of the person with that home. It makes nothing.
func OpenAgentLog(home string, o store.Options) (*store.Store, error) {
	o.Home = home
	return store.Open(AgentLogDir(home), o)
}

func (s *server) agentLog(progress func(store.Progress)) (*store.Store, string, error) {
	home, err := s.home()
	if err != nil {
		return nil, "", err
	}
	agentlogGuard(home)
	st, err := OpenAgentLog(home, store.Options{Readers: s.alReaders, Now: s.alNow, Progress: progress, Cache: s.alSessions,
		Words: func() *look.Words { return s.alWords(home) }})
	return st, home, err
}

// alAgeEvery is how often the watch ages a log that is off.
const alAgeEvery = time.Hour

// agentLogAge removes what is past its age while the log is off: a collection
// does that and reads no file of an agent. It does nothing to a log that is on.
func (s *server) agentLogAge(ctx context.Context) {
	st, _, err := s.agentLog(nil)
	if err != nil {
		return
	}
	if set, err := st.Setting(); err != nil || set.On {
		return
	}
	if _, err := st.Collect(ctx); err != nil && !errors.Is(err, store.ErrOff) && ctx.Err() == nil {
		s.diag("%s: %v", opAgentLogState, err)
	}
}

// agentNames are the agents whose files can be read.
func (s *server) agentNames() []string {
	readers := s.alReaders
	if readers == nil {
		readers = agentlog.Readers()
	}
	out := make([]string, len(readers))
	for i, r := range readers {
		out[i] = r.Agent()
	}
	return out
}

type alAgent struct {
	Name       string    `json:"name"`
	Last       time.Time `json:"last,omitzero"`
	Unreadable int       `json:"unreadable"`
	Error      string    `json:"error,omitempty"`
}

type alStateEvent struct {
	Type      string      `json:"type"`
	RequestID string      `json:"request_id"`
	On        bool        `json:"on"`
	Keep      store.Keep  `json:"keep"`
	Since     time.Time   `json:"since,omitzero"`
	Damaged   bool        `json:"damaged,omitempty"`
	Size      int64       `json:"size"`
	Limit     int64       `json:"limit"`
	NoRoom    bool        `json:"no_room"`
	Full      bool        `json:"full"`
	LastRun   time.Time   `json:"last_run,omitzero"`
	Agents    []alAgent   `json:"agents"`
	Gaps      []store.Gap `json:"gaps"`
	Readable  []string    `json:"readable"`
}

type alListEvent struct {
	Type      string         `json:"type"`
	RequestID string         `json:"request_id"`
	Actions   []store.Action `json:"actions"`
	// More says that another part of this answer follows. The other fields are
	// those of the last part.
	More       bool   `json:"more"`
	Next       string `json:"next,omitempty"`
	Cut        bool   `json:"cut,omitempty"`
	Unreadable int    `json:"unreadable,omitempty"`
}

type alEntriesEvent struct {
	Type      string           `json:"type"`
	RequestID string           `json:"request_id"`
	Entries   []agentlog.Entry `json:"entries"`
	More      bool             `json:"more"`
	Next      string           `json:"next,omitempty"`
}

// alUsage is a call of a model. Cost is absent when the model has no price.
type alUsage struct {
	agentlog.Usage
	Cost *float64 `json:"cost,omitempty"`
}

type alUsageEvent struct {
	Type      string    `json:"type"`
	RequestID string    `json:"request_id"`
	Usages    []alUsage `json:"usages"`
	More      bool      `json:"more"`
	Next      string    `json:"next,omitempty"`
	// PricesReadOn is the day the list prices behind cost were read.
	PricesReadOn string `json:"prices_read_on,omitempty"`
}

type alSession struct {
	Agent   string                  `json:"agent"`
	Session string                  `json:"session"`
	Parent  string                  `json:"parent_session,omitempty"`
	Project string                  `json:"project,omitempty"`
	First   time.Time               `json:"first"`
	Last    time.Time               `json:"last"`
	Kinds   map[agentlog.Kind]int   `json:"kinds"`
	Results map[agentlog.Result]int `json:"results"`
	Tokens  store.Tokens            `json:"tokens"`
	Models  []store.ModelTokens     `json:"models,omitempty"`
}

type alSessionsEvent struct {
	Type      string      `json:"type"`
	RequestID string      `json:"request_id"`
	Sessions  []alSession `json:"sessions"`
	More      bool        `json:"more"`
	// TokensSince is from when tokens are recorded.
	TokensSince  time.Time `json:"tokens_since,omitzero"`
	PricesReadOn string    `json:"prices_read_on,omitempty"`
}

// alRun is a session of the list with runs: its sums are those of the session
// and its helpers.
type alRun struct {
	alSession
	Title   string      `json:"title"`
	State   string      `json:"state"`
	Helpers int         `json:"helpers"`
	Failed  int         `json:"failed"`
	Marked  int         `json:"marked"`
	High    int         `json:"high"`
	Shape   store.Shape `json:"shape"`
}

type alRunsEvent struct {
	Type      string  `json:"type"`
	RequestID string  `json:"request_id"`
	Sessions  []alRun `json:"sessions"`
	More      bool    `json:"more"`
	// Next, on the last part, asks for the older ones.
	Next         string    `json:"next,omitempty"`
	TokensSince  time.Time `json:"tokens_since,omitzero"`
	PricesReadOn string    `json:"prices_read_on,omitempty"`
}

type alAct struct {
	Agent string        `json:"agent"`
	Last  *store.Action `json:"last"`
	Today int           `json:"today"`
	// Marked and High are the actions of today that need a look, and those of
	// them with a high mark.
	Marked int            `json:"marked"`
	High   int            `json:"high"`
	Open   []store.Action `json:"open"`
	// Tokens is what the calls of models of today took.
	Tokens store.Tokens        `json:"tokens"`
	Models []store.ModelTokens `json:"models,omitempty"`
	// State is "paused" while a session of the agent is.
	State string `json:"state,omitempty"`
}

type alActivityEvent struct {
	Type      string  `json:"type"`
	RequestID string  `json:"request_id"`
	Agents    []alAct `json:"agents"`
	// TokensSince is from when tokens are recorded.
	TokensSince  time.Time `json:"tokens_since,omitzero"`
	PricesReadOn string    `json:"prices_read_on,omitempty"`
}

type alWatchEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	// State is "on", "off" or "busy" (another collector runs).
	State string `json:"state"`
	Error string `json:"error,omitempty"`
	// Monitor is "on", "off" or "lost" while the state is "on".
	Monitor string `json:"monitor,omitempty"`
}

type alProgressEvent struct {
	Type       string `json:"type"`
	RequestID  string `json:"request_id"`
	Agent      string `json:"agent"`
	FilesDone  int    `json:"files_done"`
	FilesTotal int    `json:"files_total"`
	BytesDone  int64  `json:"bytes_done"`
	BytesTotal int64  `json:"bytes_total"`
}

type alChangesEvent struct {
	Type      string         `json:"type"`
	RequestID string         `json:"request_id"`
	Actions   []store.Action `json:"actions"`
	// Sessions are those that something was written for.
	Sessions []alRef `json:"sessions,omitempty"`
	// Reset says that the log was cleared: drop what is shown.
	Reset bool `json:"reset"`
	// Programs says that programs of an agent started, ended or reached a new
	// host. It names no session: which one a program is of is worked out when
	// agentlog_programs asks, which costs too much for every two seconds.
	Programs bool `json:"programs,omitempty"`
	// Held says that the paused sessions changed: agentlog_held gives them.
	Held bool `json:"held,omitempty"`
	// Cut says that the cuts of the network changed: agentlog_cuts gives them.
	Cut bool `json:"cut,omitempty"`
}

type alExportedEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Count     int    `json:"count"`
}

// alParts cuts items so that each part is at most about alPartBytes. There is
// always one part, and an item larger than that stands alone.
func alParts[T any](items []T) [][]T {
	var out [][]T
	start, size := 0, 0
	for i := range items {
		b, _ := json.Marshal(items[i])
		if i > start && size+len(b) > alPartBytes {
			out = append(out, items[start:i])
			start, size = i, 0
		}
		size += len(b) + 1
	}
	return append(out, items[start:])
}

// agentLogFields are the fields each request takes.
var agentLogFields = map[string][]string{
	opAgentLogState:    nil,
	opAgentLogSet:      {"on", "keep"},
	opAgentLogList:     append([]string{"page", "limit"}, alFilterFields...),
	opAgentLogEntries:  {"agent", "session", "action", "page", "limit"},
	opAgentLogUsage:    {"agent", "session", "page", "limit"},
	opAgentLogSessions: slices.Concat([]string{"runs", "page", "limit"}, alFilterFields),
	opAgentLogActivity: nil,
	opAgentLogWatch:    nil,
	opAgentLogLooking:  {"looking"},
	opAgentLogClear:    nil,
	opAgentLogExport:   append([]string{"path", "format"}, alFilterFields...),
	opAgentLogSession:  {"agent", "session", "from", "to"},
	opAgentLogLanes:    {"agent", "session", "from", "to"},
	opAgentLogSteps: {"agent", "session", "from", "to", "kinds", "failed", "look", "text", "in_output", "helpers",
		"path", "page", "limit"},
	opAgentLogStep:     {"agent", "session", "id"},
	opAgentLogFiles:    {"agent", "session", "from", "to"},
	opAgentLogContext:  {"agent", "session", "from", "to"},
	opAgentLogPrograms: {"agent", "session", "from", "to"},
	opAgentLogPause:    {"agent", "session"},
	opAgentLogContinue: {"agent", "session"},
	opAgentLogStop:     {"agent", "session"},
	opAgentLogHeld:     nil,
	opAgentLogCut:      {"agent", "session"},
	opAgentLogUncut:    {"agent", "session"},
	opAgentLogCuts:     nil,
	opAgentLogHoldList: {"agent", "session"},
	opAgentLogHold:     {"plan", "ids", "apply"},
}

var alFilterFields = []string{"agent", "project", "session", "kind", "result", "from", "to", "text", "in_entries", "needs_look"}

// agentLogCheck gives the words of a bad request.
func (s *server) agentLogCheck(req request, raw map[string]json.RawMessage) string {
	for k := range raw {
		if k != "type" && k != "request_id" && !slices.Contains(agentLogFields[req.Type], k) {
			return req.Type + " does not take the field " + fmt.Sprintf("%q", k)
		}
	}
	if req.Page != nil && len(*req.Page) > maxAlToken {
		return alPageText
	}
	switch req.Type {
	case opAgentLogLooking:
		if req.Looking == nil {
			return "looking is missing"
		}
	case opAgentLogSessions:
		if bad := alRunsCheck(req, raw); bad != "" {
			return bad
		}
	case opAgentLogSet:
		if req.On == nil {
			return "on is missing"
		}
		if k := store.Keep(req.Keep); k != store.KeepEverything && k != store.KeepActions {
			return "keep is everything or actions"
		}
	case opAgentLogList, opAgentLogEntries, opAgentLogUsage:
		if req.Limit == nil || *req.Limit < 1 || *req.Limit > store.MaxPage {
			return fmt.Sprintf("limit is 1 to %d", store.MaxPage)
		}
		if req.Type == opAgentLogEntries && req.Session == "" && req.Action == "" {
			return "session or action is missing"
		}
		if req.Type == opAgentLogUsage && req.Session == "" {
			return "session is missing"
		}
	case opAgentLogSession, opAgentLogLanes, opAgentLogSteps, opAgentLogStep, opAgentLogFiles, opAgentLogContext, opAgentLogPrograms:
		if bad := alSessionCheck(req); bad != "" {
			return bad
		}
		if err := netText("id", req.ID, maxAlName); err != nil {
			return err.Error()
		}
		if err := netText("path", req.Path, maxAlProject); err != nil {
			return err.Error()
		}
	case opAgentLogHold:
		if bad := alHoldCheck(req); bad != "" {
			return bad
		}
	case opAgentLogPause, opAgentLogContinue, opAgentLogStop, opAgentLogHoldList, opAgentLogCut, opAgentLogUncut:
		if req.Agent == "" {
			return "agent is missing"
		}
		if req.Session == "" {
			return "session is missing"
		}
	case opAgentLogExport:
		if req.Format != string(store.FormatJSON) && req.Format != string(store.FormatText) {
			return "format is json or text"
		}
		if bad := pathCheck(req.Path); bad != "" {
			return bad
		}
	}
	for _, f := range []struct {
		name, v string
		max     int
	}{{"project", req.Project, maxAlProject}, {"session", req.Session, maxAlName},
		{"action", req.Action, maxAlName}, {"text", req.Text, maxAlText}} {
		if err := netText(f.name, f.v, f.max); err != nil {
			return err.Error()
		}
	}
	if req.Agent != "" && !slices.Contains(s.agentNames(), req.Agent) {
		return "agent is one of " + strings.Join(s.agentNames(), ", ")
	}
	if _, bad := alFilter(req); bad != "" {
		return bad
	}
	return ""
}

// alHoldCheck gives the words of a bad request to hold files.
func alHoldCheck(req request) string {
	switch {
	case req.Plan == "" || len(req.Plan) > maxAlName:
		return "plan is missing"
	case req.Apply == nil:
		return "apply is missing"
	case len(req.IDs) == 0:
		return "ids is missing"
	case len(req.IDs) > act.MaxHold:
		return fmt.Sprintf("ids holds at most %d", act.MaxHold)
	case slices.ContainsFunc(req.IDs, func(id string) bool { return id == "" || len(id) > maxAlName }):
		return "ids holds an id of the list"
	}
	return ""
}

// alRunsCheck gives the words of a bad request for the list of sessions.
// Without runs the list is whole, so a page is not taken.
func alRunsCheck(req request, raw map[string]json.RawMessage) string {
	if !req.Runs {
		for _, k := range []string{"page", "limit"} {
			if _, ok := raw[k]; ok {
				return req.Type + " does not take the field " + fmt.Sprintf("%q", k) + " without runs"
			}
		}
		return ""
	}
	switch {
	case req.Limit == nil || *req.Limit < 1 || *req.Limit > store.MaxPage:
		return fmt.Sprintf("limit is 1 to %d", store.MaxPage)
	case utf8.RuneCountInString(req.Text) > maxAlSearch:
		return fmt.Sprintf("text is over %d characters", maxAlSearch)
	}
	if _, ok := raw["in_entries"]; ok {
		return req.Type + " with runs does not take the field \"in_entries\""
	}
	return ""
}

// alRunsAnswer is one page of the list with each run once.
func alRunsAnswer(ctx context.Context, st *store.Store, req request, f store.Filter, page store.Page) ([]any, error) {
	got, err := st.Runs(ctx, store.RunFilter{Span: store.Span{From: f.From, To: f.To}, Agent: f.Agent,
		Project: f.Project, Session: f.Session, Kind: f.Kind, Result: f.Result, NeedsLook: f.NeedsLook,
		Text: f.Text}, page)
	if err != nil {
		return nil, err
	}
	list := make([]alRun, len(got.Runs))
	for i, v := range got.Runs {
		list[i] = alRun{alSession: alSession{Agent: v.Agent, Session: v.Session, Parent: v.Parent, Project: v.Project,
			First: v.First, Last: v.Last, Kinds: v.Kinds, Results: v.Results, Tokens: v.Tokens, Models: v.Models},
			Title: v.Title, State: v.State, Helpers: v.Helpers, Failed: v.Failed, Marked: v.Marked, High: v.High,
			Shape: v.Shape}
	}
	status, err := st.Status()
	if err != nil {
		return nil, err
	}
	parts := alParts(list)
	var out []any
	for i, part := range parts {
		ev := alRunsEvent{Type: opAgentLogSessions, RequestID: req.RequestID,
			Sessions: append([]alRun{}, part...), More: i < len(parts)-1}
		if !ev.More {
			ev.Next, ev.TokensSince, ev.PricesReadOn = got.Next, status.UsageSince, price.ReadOn
		}
		out = append(out, ev)
	}
	return out, nil
}

// alFilter is the store's filter of a request.
func alFilter(req request) (store.Filter, string) {
	f := store.Filter{Agent: req.Agent, Project: req.Project, Session: req.Session,
		Kind: agentlog.Kind(req.Kind), Result: agentlog.Result(req.Result),
		Text: req.Text, InEntries: req.InEntries, NeedsLook: req.NeedsLook}
	switch f.Kind {
	case "", agentlog.KindCommand, agentlog.KindFileRead, agentlog.KindFileChange, agentlog.KindWeb,
		agentlog.KindToolServer, agentlog.KindHelperAgent, agentlog.KindQuestion, agentlog.KindOther:
	default:
		return f, "kind is not a kind of action"
	}
	switch f.Result {
	case "", agentlog.ResultOpen, agentlog.ResultDone, agentlog.ResultFailed, agentlog.ResultRefused:
	default:
		return f, "result is open, done, failed or refused"
	}
	for _, t := range []struct {
		name, v string
		to      *time.Time
	}{{"from", req.From, &f.From}, {"to", req.To, &f.To}} {
		if t.v == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339, t.v)
		if err != nil {
			return f, t.name + " is a time in RFC 3339 form"
		}
		*t.to = at
	}
	if !f.From.IsZero() && !f.To.IsZero() && !f.To.After(f.From) {
		return f, "to is after from"
	}
	return f, ""
}

// agentLogRequest answers every agentlog request.
func (s *server) agentLogRequest(req request, raw map[string]json.RawMessage) {
	id := req.RequestID
	if bad := s.agentLogCheck(req, raw); bad != "" {
		s.sendError(id, codeBadRequest, bad)
		return
	}
	if s.uid() == 0 {
		s.sendError(id, codeAgentLogAsRoot, alRootText)
		return
	}
	if req.Type == opAgentLogLooking {
		s.alLooking(*req.Looking)
		s.send(alLookingEvent{Type: opAgentLogLooking, RequestID: id, Looking: *req.Looking})
		return
	}
	ctx, ok := s.start(id, req.Type)
	if !ok {
		return
	}
	s.alAged.Do(func() { s.agentLogAge(ctx) })
	if req.Type == opAgentLogWatch {
		s.alMu.Lock()
		taken := s.alWatching
		s.alWatching = true
		s.alMu.Unlock()
		if taken {
			s.finish(id)
			s.sendError(id, codeBusy, "the agent log is already watched")
			s.wg.Done()
			return
		}
	}
	go func() {
		defer s.wg.Done()
		if req.Type == opAgentLogWatch {
			s.agentLogWatch(ctx, id)
			return
		}
		events, err := s.agentLogAnswer(ctx, req)
		stopped := ctx.Err() != nil
		s.finish(id)
		switch {
		case err != nil && stopped:
			s.sendError(id, codeCancelled, "the request was cancelled")
		case err != nil:
			code, msg := s.agentLogFault(req.Type, err)
			s.sendError(id, code, msg)
		default:
			for _, ev := range events {
				s.send(ev)
			}
		}
	}()
}

// agentLogFault is the code and the words of a failed request. What names a
// file goes to the diagnostics only.
func (s *server) agentLogFault(op string, err error) (string, string) {
	base := alReadText
	switch op {
	case opAgentLogSet:
		base = alSetText
	case opAgentLogClear:
		base = alClearText
	case opAgentLogExport:
		base = alExportText
	}
	if code, msg, ok := alHoldFault(err); ok {
		return code, msg
	}
	switch {
	case errors.Is(err, store.ErrBadPage):
		return codeBadRequest, alPageText
	case errors.Is(err, store.ErrNoSession):
		return codeBadRequest, alNoSessionText
	case errors.Is(err, store.ErrNoStep):
		return codeBadRequest, alNoStepText
	case errors.Is(err, store.ErrBusy):
		return codeBusy, alBusyText
	}
	s.diag("%s: %v", op, err)
	if errors.Is(err, store.ErrUnsafe) {
		return codeAgentLogFailed, base + ": " + alUnsafeText
	}
	return codeAgentLogFailed, base
}

// agentLogAnswer does one request that is not the watch.
func (s *server) agentLogAnswer(ctx context.Context, req request) ([]any, error) {
	id := req.RequestID
	st, home, err := s.agentLog(nil)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, _ := alFilter(req)
	page := store.Page{}
	if req.Limit != nil {
		page.Size = *req.Limit
	}
	if req.Page != nil {
		page.Token = *req.Page
	}
	switch req.Type {
	case opAgentLogPrograms:
		v, err := st.Programs(ctx, store.SessionKey{Agent: req.Agent, Session: req.Session},
			store.Span{From: f.From, To: f.To}, s.alAlive)
		if err != nil {
			return nil, err
		}
		return alProgramParts(id, v), nil
	case opAgentLogSession, opAgentLogLanes, opAgentLogSteps, opAgentLogStep, opAgentLogFiles, opAgentLogContext:
		out, err := alSessionAnswer(ctx, st, req, f)
		if err != nil || req.Type != opAgentLogSession {
			return out, err
		}
		// The last part is the head.
		if ev, ok := out[len(out)-1].(alSessionEvent); ok {
			k := control.Key{Agent: req.Agent, Session: req.Session}
			if s.alPaused(st)[k] {
				ev.State = control.StatePaused
			}
			ev.Control = s.alCan(ctx, st, k)
			s.alCutButtons(ctx, req.RequestID, k, ev.Control)
			out[len(out)-1] = ev
		}
		return out, nil
	case opAgentLogPause, opAgentLogContinue, opAgentLogStop:
		return s.alControl(ctx, st, req), nil
	case opAgentLogCut:
		return s.alCutNetwork(ctx, st, req), nil
	case opAgentLogUncut:
		return s.alUncutNetwork(ctx, req), nil
	case opAgentLogCuts:
		ev, err := s.alCuts(ctx, st, id)
		if err != nil {
			return nil, err
		}
		return []any{ev}, nil
	case opAgentLogHoldList:
		return s.alHoldList(ctx, st, home, req)
	case opAgentLogHold:
		return s.alHoldRun(ctx, req)
	case opAgentLogHeld:
		ev, err := s.alHeld(ctx, st, id)
		if err != nil {
			return nil, err
		}
		return []any{ev}, nil
	case opAgentLogState:
	case opAgentLogSet:
		if err := st.SetSetting(*req.On, store.Keep(req.Keep)); err != nil {
			return nil, err
		}
		s.agentLogPoke()
	case opAgentLogClear:
		if err := st.Clear(); err != nil {
			return nil, err
		}
		s.agentLogPoke()
	case opAgentLogList:
		p, err := st.Actions(ctx, f, page)
		if err != nil {
			return nil, err
		}
		parts := alParts(p.Actions)
		var out []any
		for i, part := range parts {
			ev := alListEvent{Type: opAgentLogList, RequestID: id, Actions: append([]store.Action{}, part...), More: i < len(parts)-1}
			if !ev.More {
				ev.Next, ev.Cut, ev.Unreadable = p.Next, p.Cut, p.Unreadable
			}
			out = append(out, ev)
		}
		return out, nil
	case opAgentLogEntries:
		p, err := st.Entries(ctx, store.EntryQuery{Agent: req.Agent, Session: req.Session, Action: req.Action}, page)
		if err != nil {
			return nil, err
		}
		parts := alParts(p.Entries)
		var out []any
		for i, part := range parts {
			ev := alEntriesEvent{Type: opAgentLogEntries, RequestID: id, Entries: append([]agentlog.Entry{}, part...), More: i < len(parts)-1}
			if !ev.More {
				ev.Next = p.Next
			}
			out = append(out, ev)
		}
		return out, nil
	case opAgentLogUsage:
		p, err := st.Usages(ctx, req.Agent, req.Session, page)
		if err != nil {
			return nil, err
		}
		list := make([]alUsage, len(p.Usages))
		for i, u := range p.Usages {
			list[i].Usage = u
			if cost, ok := price.Cost(u.Model, u); ok {
				list[i].Cost = &cost
			}
		}
		parts := alParts(list)
		var out []any
		for i, part := range parts {
			ev := alUsageEvent{Type: opAgentLogUsage, RequestID: id, Usages: append([]alUsage{}, part...), More: i < len(parts)-1}
			if !ev.More {
				ev.Next, ev.PricesReadOn = p.Next, price.ReadOn
			}
			out = append(out, ev)
		}
		return out, nil
	case opAgentLogSessions:
		if req.Runs {
			out, err := alRunsAnswer(ctx, st, req, f, page)
			if err != nil {
				return nil, err
			}
			paused := s.alPaused(st)
			for _, v := range out {
				if ev, ok := v.(alRunsEvent); ok {
					for i, r := range ev.Sessions {
						if paused[control.Key{Agent: r.Agent, Session: r.Session}] {
							ev.Sessions[i].State = control.StatePaused
						}
					}
				}
			}
			return out, nil
		}
		got, err := st.Sessions(ctx, f)
		if err != nil {
			return nil, err
		}
		list := make([]alSession, len(got))
		for i, v := range got {
			list[i] = alSession(v)
		}
		v, err := st.Status()
		if err != nil {
			return nil, err
		}
		parts := alParts(list)
		var out []any
		for i, part := range parts {
			ev := alSessionsEvent{Type: opAgentLogSessions, RequestID: id,
				Sessions: append([]alSession{}, part...), More: i < len(parts)-1}
			if !ev.More {
				ev.TokensSince, ev.PricesReadOn = v.UsageSince, price.ReadOn
			}
			out = append(out, ev)
		}
		return out, nil
	case opAgentLogActivity:
		ev, err := s.agentLogActivity(ctx, st, id)
		if err != nil {
			return nil, err
		}
		return []any{ev}, nil
	case opAgentLogExport:
		n, err := exportAgentLog(ctx, st, AgentLogDir(home), req.Path, f, store.Format(req.Format))
		if err != nil {
			return nil, err
		}
		return []any{alExportedEvent{Type: alExportedType, RequestID: id, Count: n}}, nil
	}
	ev, err := s.agentLogStateEvent(st, id)
	if err != nil {
		return nil, err
	}
	return []any{ev}, nil
}

func (s *server) agentLogStateEvent(st *store.Store, id string) (alStateEvent, error) {
	v, err := st.Status()
	if err != nil {
		return alStateEvent{}, err
	}
	ev := alStateEvent{Type: opAgentLogState, RequestID: id, On: v.Setting.On, Keep: v.Setting.Keep,
		Since: v.Setting.Since, Damaged: v.Setting.Damaged, Size: v.Bytes, Limit: v.Limit, NoRoom: v.NoRoom,
		Full: v.Full, LastRun: v.LastRun, Agents: []alAgent{}, Gaps: append([]store.Gap{}, v.Gaps...),
		Readable: s.agentNames()}
	// With nothing chosen yet, the choice that is offered first stands.
	if ev.Keep == "" {
		ev.Keep = store.KeepEverything
	}
	if ev.Limit == 0 {
		ev.Limit = store.MaxEverything
	}
	for _, name := range ev.Readable {
		a := v.Agents[name]
		ev.Agents = append(ev.Agents, alAgent{Name: name, Last: a.Last, Unreadable: a.Unreadable, Error: a.Error})
	}
	return ev, nil
}

func (s *server) agentLogActivity(ctx context.Context, st *store.Store, id string) (alActivityEvent, error) {
	got, err := st.Activity(ctx, s.alZone)
	ev := alActivityEvent{Type: opAgentLogActivity, RequestID: id, Agents: []alAct{}}
	held := map[string]bool{}
	for k := range s.alPaused(st) {
		held[k.Agent] = true
	}
	for _, a := range got {
		state := ""
		if held[a.Agent] {
			state = control.StatePaused
		}
		ev.Agents = append(ev.Agents, alAct{Agent: a.Agent, Last: a.Last, Today: a.Today, Marked: a.Marked, High: a.High, Open: append([]store.Action{}, a.Open...), Tokens: a.Tokens, Models: a.Models, State: state})
	}
	if err != nil {
		return ev, err
	}
	v, err := st.Status()
	ev.TokensSince, ev.PricesReadOn = v.UsageSince, price.ReadOn
	return ev, err
}

type countLines struct {
	f *os.File
	n int
}

func (c *countLines) Write(p []byte) (int, error) {
	c.n += bytes.Count(p, []byte("\n"))
	return c.f.Write(p)
}

// exportAgentLog writes the actions to path as fw_list_export writes its file:
// to a new file next to it, never through a link, renamed over path only when
// path is absent or a regular file. The log is private, so is the file, and it
// never goes into the log's own folder.
func exportAgentLog(ctx context.Context, st *store.Store, logDir, path string, f store.Filter, format store.Format) (int, error) {
	dir := filepath.Dir(path)
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return 0, err
	}
	if own, err := filepath.EvalSymlinks(logDir); err == nil {
		// The volume takes names in any case.
		if strings.HasPrefix(strings.ToLower(real)+"/", strings.ToLower(own)+"/") {
			return 0, errors.New("the file is inside the log's folder")
		}
	}
	regular := func() error {
		fi, err := os.Lstat(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return nil
		case err != nil:
			return err
		case !fi.Mode().IsRegular():
			return errors.New("the target is not a regular file")
		}
		return nil
	}
	if err := regular(); err != nil {
		return 0, err
	}
	tmp := filepath.Join(dir, ".preen-"+firewall.NewID()+".tmp")
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return 0, err
	}
	w := &countLines{f: file}
	err = st.Export(ctx, w, f, format)
	if err == nil {
		err = file.Sync()
	}
	if cerr := file.Close(); err == nil {
		err = cerr
	}
	// Checked again just before the rename: a link put there meanwhile is
	// refused, not replaced.
	if err == nil {
		err = regular()
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}
	return w.n, nil
}

func (s *server) agentLogPoke() {
	select {
	case s.alWake <- struct{}{}:
	default:
	}
}

type alLookingEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Looking   bool   `json:"looking"`
}

// alLooking notes whether the window shows the live page. A yes wakes the
// watch, so that the page is brought up to date at once.
func (s *server) alLooking(yes bool) {
	s.alMu.Lock()
	s.alLookUntil = time.Time{}
	if yes {
		s.alLookUntil = s.alNow().Add(alLookFor)
	}
	s.alMu.Unlock()
	if yes {
		s.agentLogPoke()
	}
}

func (s *server) alLooked() bool {
	s.alMu.Lock()
	defer s.alMu.Unlock()
	return s.alNow().Before(s.alLookUntil)
}

// alActivityDue says whether the figures of the page are to be read now: since
// is the time since they were read, quiet the time since the last change.
func alActivityDue(looked, owed bool, since, quiet time.Duration) bool {
	due := owed || since >= alActivity
	switch {
	case looked:
		return due
	case quiet >= alQuiet:
		return due && since >= alAwayQuiet
	}
	return due && since >= alAway
}

// agentLogWatch collects and sends what changed until it is cancelled. While
// the log is off it reads the setting only.
func (s *server) agentLogWatch(ctx context.Context, id string) {
	var (
		mode, token, told                 string
		activity                          []byte
		changedAt, activityAt, progressAt time.Time
		// first is set while the collection that starts a run of "on" goes.
		first bool
	)
	st, _, err := s.agentLog(func(p store.Progress) {
		now := s.alNow()
		if !first || !progressAt.IsZero() && now.Sub(progressAt) < alProgress {
			return
		}
		progressAt = now
		s.send(alProgressEvent{Type: alProgressType, RequestID: id, Agent: p.Agent, FilesDone: p.FilesDone,
			FilesTotal: p.FilesTotal, BytesDone: p.BytesDone, BytesTotal: p.BytesTotal})
	})
	if err != nil {
		code, msg := s.agentLogFault(opAgentLogWatch, err)
		s.alMu.Lock()
		s.alWatching = false
		s.alMu.Unlock()
		s.finish(id)
		s.sendError(id, code, msg)
		return
	}
	// A change made before the watch is seen by its first pass.
	select {
	case <-s.alWake:
	default:
	}
	programs := &alWatcher{s: s, st: st, follow: newAlFollow(), reqID: id}
	// A watch that ends leaves the set to end by itself.
	defer func() {
		programs.follow = nil
		programs.drop()
	}()
	monitor := ""
	s.alWatchHeld(id)
	defer s.alWatchHeld("")
	// tell sends the state when it or the fault changed. A fault is told when
	// it starts and taken back when it ends.
	tell := func(next, fault string, failed error) {
		now := ""
		if next == "on" {
			now = programs.follow.state
		}
		if next != mode || fault != told || now != monitor {
			monitor = now
			if fault != "" && fault != told {
				s.diag("%s: %v", opAgentLogWatch, failed)
			}
			s.send(alWatchEvent{Type: opAgentLogWatch, RequestID: id, State: next, Error: fault, Monitor: monitor})
		}
		mode, told = next, fault
	}
	// passFault is that of the last pass, without the programs'.
	passFault := ""
	agedAt := s.alNow()
	for ctx.Err() == nil {
		now := s.alNow()
		next, fault, changed := mode, "", false
		var failed error
		set, err := st.Setting()
		switch {
		case err != nil:
			failed = err
		case !set.On:
			next, token, activity = "off", "", nil
			if now.Sub(agedAt) >= alAgeEvery {
				agedAt = now
				s.agentLogAge(ctx)
			}
		default:
			next, first = "on", token == ""
			_, err := st.Collect(ctx)
			switch {
			case ctx.Err() != nil:
			case errors.Is(err, store.ErrOff):
				next, token, activity = "off", "", nil
			case errors.Is(err, store.ErrBusy):
				next = "busy"
			case err != nil:
				failed = err
			}
			// The first tick of the programs comes with the first pass, before the
			// token of the changes; the others have their own time.
			if next == "on" && programs.next == nil && ctx.Err() == nil {
				if err := programs.tick(ctx); err != nil && failed == nil {
					failed = err
				}
				programs.arm()
			}
			if next != "off" && ctx.Err() == nil {
				if changed, err = s.agentLogChanges(ctx, st, id, &token); err != nil && failed == nil {
					failed = err
				}
			}
		}
		if ctx.Err() != nil {
			break
		}
		if failed != nil {
			fault = agentLogWords(failed)
			if next == "" {
				next = "off"
			}
		}
		if next != "on" {
			programs.drop()
		}
		passFault = fault
		if next != mode {
			changed = true
		}
		tell(next, cmp.Or(fault, programs.fault), failed)
		s.alTellHeld(st)
		s.alKeepCuts(ctx, st, id)
		if next == "on" {
			s.followStep(ctx, programs.follow, programs.w, id)
		}
		s.alActivityOwed = s.alActivityOwed || changed
		if mode != "off" && mode != "" && alActivityDue(s.alLooked(), s.alActivityOwed, now.Sub(activityAt), now.Sub(changedAt)) {
			activityAt, s.alActivityOwed = now, false
			if ev, err := s.agentLogActivity(ctx, st, id); err == nil {
				if b, _ := json.Marshal(ev); !bytes.Equal(b, activity) {
					activity = b
					s.send(ev)
				}
			}
		}
		if changed {
			changedAt = now
		}
		wait := alFast
		if now.Sub(changedAt) >= alQuiet {
			wait = alSlow
		}
		passDue := s.alAfter(wait)
		for waiting := true; waiting; {
			select {
			case <-ctx.Done():
				waiting = false
			case <-passDue:
				waiting = false
			case <-s.alWake:
				waiting = false
			case <-programs.next:
				failed := programs.tick(ctx)
				if ctx.Err() != nil {
					break
				}
				if _, err := s.agentLogChanges(ctx, st, id, &token); err != nil {
					failed = cmp.Or(failed, err)
				}
				tell(mode, cmp.Or(passFault, programs.fault), failed)
				s.alTellHeld(st)
				s.alKeepCuts(ctx, st, id)
				s.followStep(ctx, programs.follow, programs.w, id)
				programs.arm()
			case r := <-programs.follow.done:
				failed := s.followTake(ctx, programs.follow, programs.w, st, r)
				if ctx.Err() != nil || errors.Is(failed, store.ErrOff) {
					break
				}
				if _, err := s.agentLogChanges(ctx, st, id, &token); err != nil {
					failed = cmp.Or(failed, err)
				}
				tell(mode, cmp.Or(passFault, programs.fault), failed)
				s.followStep(ctx, programs.follow, programs.w, id)
			}
		}
	}
	s.alWatchHeld("")
	// Freed first, so that the next watch is not refused.
	s.alMu.Lock()
	s.alWatching = false
	s.alMu.Unlock()
	s.finish(id)
	s.sendError(id, codeCancelled, "the request was cancelled")
}

// alFilesEvery is the least time between two tellings of changed files.
const alFilesEvery = 2 * time.Second

// agentLogChanges sends what was written since the token. An empty token gives
// the token of now and sends nothing: the window lists after the state "on".
func (s *server) agentLogChanges(ctx context.Context, st *store.Store, id string, token *string) (bool, error) {
	if *token == "" {
		c, err := st.Tail(ctx, "")
		*token = c.Token
		return true, err
	}
	changed := false
	for ctx.Err() == nil {
		c, err := st.Tail(ctx, *token)
		if err != nil {
			return changed, err
		}
		*token = c.Token
		changed = changed || c.Reset || len(c.Actions)+len(c.Entries)+len(c.Usages) > 0
		s.alFilesOwed = s.alFilesOwed || c.Files
		if c.Reset || c.Programs || len(c.Actions)+len(c.Entries)+len(c.Usages) > 0 {
			for i, part := range alParts(c.Actions) {
				ev := alChangesEvent{Type: alChangesType, RequestID: id, Actions: append([]store.Action{}, part...),
					Reset: c.Reset && i == 0}
				if i == 0 {
					ev.Sessions, ev.Programs = alRefs(c), c.Programs
					if c.Programs {
						s.alFilesOwed, s.alFilesAt = false, s.alNow()
					}
				}
				s.send(ev)
			}
		}
		if !c.More {
			break
		}
	}
	// Files that programs changed are told as programs, at most once in
	// alFilesEvery, so that a busy install does not reload the page each time.
	every := alFilesEvery
	if !s.alLooked() {
		every = alAway
	}
	if now := s.alNow(); s.alFilesOwed && ctx.Err() == nil && now.Sub(s.alFilesAt) >= every {
		s.alFilesOwed, s.alFilesAt = false, now
		s.send(alChangesEvent{Type: alChangesType, RequestID: id, Actions: []store.Action{}, Programs: true})
	}
	return changed, nil
}

// agentLogWords says why a pass failed, with no path in it.
func agentLogWords(err error) string {
	switch {
	case errors.Is(err, store.ErrNoRoom):
		return "The disk is nearly full, nothing is written."
	case errors.Is(err, store.ErrFull):
		return "Today has reached the size limit of the log, nothing more is written."
	case errors.Is(err, store.ErrUnsafe):
		return "The agent log folder is not safe: it, or a file in it, is a link or not yours."
	}
	return "The agent log could not be updated."
}
