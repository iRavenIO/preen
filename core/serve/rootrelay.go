package serve

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/firewall"
)

// The relay. The person's engine never talks to the
// helper. When it needs the helper it sends the event root_call; the app hands
// the op to the helper and passes back every event of the helper as the request
// root_event and the reply as the request root_reply. Serve makes the call ids
// and accepts an answer only for a call that is open.

// Time limits of a call. A scan and a run end as no-answer after this much
// silence, and any other call after the short limit.
const (
	defaultScanSilence = 2 * time.Minute
	defaultRunWait     = 10 * time.Minute
	defaultShortWait   = 30 * time.Second
	defaultPlanWait    = 5 * time.Minute
	// defaultChangeWait is the limit of a startup read and of a startup change: a
	// read signs up to 200 programs and a change stops a job.
	defaultChangeWait = 2 * time.Minute
)

// The helper's states, as the app tells them.
const (
	helperReady = "ready"
	helperNone  = "none"
	// helperQuestions is a helper that answered a person who is no
	// administrator: only the questions of strict mode go to it. For all else,
	// and in all the window is told, there is no helper.
	helperQuestions = "questions"
)

// Codes that the relay itself makes. Every other code is the helper's own.
const (
	rcNoHelper = "no-helper"
	rcNoAnswer = "no-answer"
	rcBadReply = "bad-reply"
)

// The ops the relay sends.
const (
	opScan    = "scan"
	opPlan    = "plan"
	opExecute = "execute"
	opCancel  = "cancel"
	opFree    = "free"
	opMoves   = "moves"
	opStartup = "startup"
	opChange  = "startup_change"
	opRestore = "restore"

	opProtectQuarantine = "protect_quarantine"
	opProtectRestore    = "protect_restore"
	opMaintenanceRun    = "maintenance_run"
	opSnapshotsDelete   = "snapshots_delete"
)

// rootCallEvent is the event that asks the app to relay an op. It holds the
// fields of the op exactly as the helper's decoder wants them, and no path, no
// command, no user id and no home: only module ids, ids the helper made, yeses,
// dry_run and the digest. wifi_forget adds the Wi-Fi device and the names of
// networks in base64, which the helper looks up in its own list; maintenance_run
// the name of a task and snapshots_delete the dates of snapshots. The app sets
// the helper's own id to Call and drops type and request_id.
type rootCallEvent struct {
	Type      string          `json:"type"`
	RequestID string          `json:"request_id"`
	Call      string          `json:"call"`
	Op        string          `json:"op"`
	Modules   []string        `json:"modules,omitempty"`
	Session   string          `json:"session,omitempty"`
	Items     []string        `json:"items,omitempty"`
	Confirmed map[string]bool `json:"confirmed,omitempty"`
	Plan      string          `json:"plan,omitempty"`
	DryRun    *bool           `json:"dry_run,omitempty"`
	Device    string          `json:"device,omitempty"`
	Networks  []string        `json:"networks,omitempty"`
	Task      string          `json:"task,omitempty"`
	Dates     []string        `json:"dates,omitempty"`
	Confirm   string          `json:"confirm,omitempty"`
	Record    string          `json:"record,omitempty"`
	Request   string          `json:"request,omitempty"`
	Snapshot  string          `json:"snapshot,omitempty"`
	Row       string          `json:"row,omitempty"`
	Action    string          `json:"action,omitempty"`
	Names     bool            `json:"names,omitempty"`
	// Question and Answer are for fw_answer only.
	Question uint64 `json:"question,omitempty"`
	Answer   string `json:"answer,omitempty"`
	// Finding is the helper's own id of one entry of its monitor list, for
	// monitor_session only.
	Finding string `json:"finding,omitempty"`
	// Keep is the person's keep list as digest lines, for protect_scan only (see
	// package ignore). It is data to compare with, not a path.
	Keep []string `json:"keep,omitempty"`
	// The fields of the firewall ops: the change of fw_change and its rule or
	// rule id, the list of fw_lists, and the new state of fw_enable and fw_lists.
	Change string         `json:"change,omitempty"`
	Rule   *firewall.Rule `json:"rule,omitempty"`
	RuleID string         `json:"rule_id,omitempty"`
	List   string         `json:"list,omitempty"`
	On     *bool          `json:"on,omitempty"`
	// The fields of the history ops: the last seq of net_live, and the app,
	// the cursor and the limit of net_history.
	After  *uint64 `json:"after,omitempty"`
	App    string  `json:"app,omitempty"`
	Before *string `json:"before,omitempty"`
	Limit  int     `json:"limit,omitempty"`

	// The list ops: the name, names and part of
	// fw_list_add, the category of fw_category, the filter of fw_log. Action
	// (above) is block or allow there.
	Name     string   `json:"name,omitempty"`
	Domains  []string `json:"domains,omitempty"`
	Part     *int     `json:"part,omitempty"`
	Last     *bool    `json:"last,omitempty"`
	Category string   `json:"category,omitempty"`
	Filter   *string  `json:"filter,omitempty"`
	// The programs and the label of the ops of a cut network.
	Procs *[]cutProc `json:"procs,omitempty"`
	// Wait is of agent_events, as After is.
	Wait  int       `json:"wait,omitempty"`
	Label *cutLabel `json:"label,omitempty"`
}

// helperStateEvent answers helper_state.
type helperStateEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	State     string `json:"state"`
	Build     string `json:"build"`
}

// callEnd is how a call ended: with the helper's reply, or with a code.
type callEnd struct {
	reply helperMsg
	code  string
	msg   string
}

func (e callEnd) failed() bool { return e.code != "" }

// rcall is one open call.
type rcall struct {
	id     string
	op     string
	reqID  string
	events map[string]bool // the event types this op may send
	on     func(helperMsg) error
	done   chan callEnd

	// Guarded by relay.mu.
	timer relayTimer
	wait  time.Duration
	ended bool

	// cancelWait is how long the answer may still take after a cancel, for a
	// call whose running step is left to end. Zero is the short limit.
	cancelWait time.Duration
}

// relayTimer is the running limit of a call.
type relayTimer interface {
	Stop() bool
	Reset(d time.Duration) bool
}

// relay holds the helper's state and the open calls.
type relay struct {
	mu    sync.Mutex
	state string
	build string
	calls map[string]*rcall
	seq   int

	// known is set once the app has sent helper_state: only then does it know
	// the relay, and only then do the needs-helper groups appear.
	known bool

	scanSilence time.Duration
	runWait     time.Duration
	planWait    time.Duration
	changeWait  time.Duration
	shortWait   time.Duration

	// after starts the limit of a call. Tests replace it.
	after func(d time.Duration, f func()) relayTimer
}

func newRelay() *relay {
	return &relay{state: helperNone, calls: map[string]*rcall{},
		after:       func(d time.Duration, f func()) relayTimer { return time.AfterFunc(d, f) },
		scanSilence: defaultScanSilence, runWait: defaultRunWait, planWait: defaultPlanWait, changeWait: defaultChangeWait, shortWait: defaultShortWait}
}

func (r *relay) isKnown() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.known
}

func (r *relay) ready() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state == helperReady
}

// allows says whether the helper's state lets op through. r.mu is held.
func (r *relay) allows(op string) bool {
	// The cuts need no administrator, as the questions do not.
	return r.state == helperReady || r.state == helperQuestions && slices.Contains([]string{opFwAsks, opFwAnswer, opNetCut, opNetUncut, opNetCuts, opAgentFollow, opAgentEvents}, op)
}

func (r *relay) takes(op string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.allows(op)
}

// relayBegin opens a call and sends root_call. When the helper does not take it, or
// the app is gone, the call comes back already ended as no-helper.
func (s *server) relayBegin(op, reqID string, ev rootCallEvent, wait time.Duration, events []string, on func(helperMsg) error) *rcall {
	r := s.relay
	c := &rcall{op: op, reqID: reqID, on: on, done: make(chan callEnd, 1), events: map[string]bool{}}
	for _, e := range events {
		c.events[e] = true
	}
	r.mu.Lock()
	if !r.allows(op) || s.ctx.Err() != nil {
		r.mu.Unlock()
		c.ended = true
		c.done <- callEnd{code: rcNoHelper, msg: "the helper is not available"}
		return c
	}
	r.seq++
	c.id = fmt.Sprintf("c%d", r.seq)
	c.wait = wait
	r.calls[c.id] = c
	if wait > 0 {
		c.timer = r.after(wait, func() {
			s.relayFinish(c, callEnd{code: rcNoAnswer, msg: "the helper did not answer in time"})
		})
	}
	r.mu.Unlock()
	ev.Type, ev.RequestID, ev.Call, ev.Op = "root_call", reqID, c.id, op
	s.send(ev)
	return c
}

// relayFinish ends a call once. Later answers for it are for an unknown call.
func (s *server) relayFinish(c *rcall, e callEnd) {
	r := s.relay
	r.mu.Lock()
	if c.ended {
		r.mu.Unlock()
		return
	}
	c.ended = true
	delete(r.calls, c.id)
	if c.timer != nil {
		c.timer.Stop()
	}
	r.mu.Unlock()
	c.done <- e
}

// relayTouch restarts the silence limit of a call after an event.
func (s *server) relayTouch(c *rcall) {
	r := s.relay
	r.mu.Lock()
	if !c.ended && c.timer != nil && c.wait > 0 {
		c.timer.Reset(c.wait)
	}
	r.mu.Unlock()
}

// relayLimit sets a new silence limit on an open call.
func (s *server) relayLimit(c *rcall, wait time.Duration) {
	r := s.relay
	r.mu.Lock()
	if !c.ended && c.timer != nil {
		c.wait = wait
		c.timer.Reset(wait)
	}
	r.mu.Unlock()
}

// relayEndAll ends every open call, as the app does when its input closes:
// nobody is left to answer.
func (s *server) relayEndAll(code, msg string) {
	r := s.relay
	r.mu.Lock()
	open := make([]*rcall, 0, len(r.calls))
	for _, c := range r.calls {
		open = append(open, c)
	}
	r.mu.Unlock()
	for _, c := range open {
		s.relayFinish(c, callEnd{code: code, msg: msg})
	}
}

// relayCancel asks the helper, through the app, to stop the call c. It does not
// wait: the call itself ends with the helper's own answer or its limit.
func (s *server) relayCancel(c *rcall) {
	if c.id == "" {
		return
	}
	s.relayBegin(opCancel, c.reqID, rootCallEvent{Request: c.id}, s.relay.shortWait, nil, nil)
}

// relayAwait waits for the end of a call. When the job is cancelled the cancel
// is relayed and the call gets the short limit. When the app is gone the call
// ends as no-answer.
func (s *server) relayAwait(ctx context.Context, c *rcall) callEnd {
	select {
	case e := <-c.done:
		return e
	case <-ctx.Done():
	case <-s.ctx.Done():
	}
	if s.ctx.Err() != nil {
		s.relayFinish(c, callEnd{code: rcNoAnswer, msg: "the app went away"})
		return <-c.done
	}
	s.relayCancel(c)
	s.relayLimit(c, max(s.relay.shortWait, c.cancelWait))
	return <-c.done
}

// callFor finds an open call. For one that is unknown or finished it sends the
// error and reports false; nothing changes.
func (s *server) callFor(req request) (*rcall, bool) {
	r := s.relay
	r.mu.Lock()
	c := r.calls[req.Call]
	r.mu.Unlock()
	if req.Call == "" || c == nil {
		s.sendError(req.RequestID, codeUnknownCall, fmt.Sprintf("no open call has the id %q", req.Call))
		return nil, false
	}
	return c, true
}

// replyTypes are the replies each op may end with.
var replyTypes = map[string][]string{
	opScan:       {"scan_done"},
	opPlan:       {"plan_ready"},
	opExecute:    {"run_done"},
	opFree:       {"free_done"},
	opBTMReset:   {"btm_reset_done"},
	opWifiForget: {"wifi_forget_done"},

	opMaintenanceRun:  {"maintenance_done"},
	opSnapshotsDelete: {"snapshots_delete_done"},
	opMoves:           {"moves"},
	opRestore:         {"restore_done"},
	opCancel:          {"ok"},
	opNetCut:          {"net_cut_done"},
	opNetUncut:        {"ok"},
	opNetCuts:         {"net_cuts"},
	opAgentFollow:     {"agent_follow_done"},
	opAgentEvents:     {"agent_events"},
	opStartup:         {"startup_rows"},
	opChange:          {"startup_done"},

	opProtectScan:    {"protect_scan_done"},
	opProtectPlan:    {"protect_plan"},
	opProtectExecute: {"protect_execute_done"},
	// The check of one finding answers as a scan does.
	opMonitorSession: {"protect_scan_done"},

	opProtectQuarantine: {"protect_quarantine"},
	opProtectRestore:    {"protect_restore_done"},
}

func (c *rcall) replyOK(typ string) bool {
	for _, t := range replyTypes[c.op] {
		if t == typ {
			return true
		}
	}
	return false
}

// rootEvent takes one event of the helper for an open call.
func (s *server) rootEvent(req request) {
	c, ok := s.callFor(req)
	if !ok {
		return
	}
	if len(req.Event) == 0 || string(req.Event) == "null" {
		s.sendError(req.RequestID, codeBadRequest, "root_event needs an event")
		return
	}
	msg, err := decodeHelper(req.Event)
	if err != nil {
		s.sendError(req.RequestID, codeBadEvent, "the event of the helper was refused: "+err.Error())
		return
	}
	if got := msg.id(); got != c.id {
		s.sendError(req.RequestID, codeBadEvent, fmt.Sprintf("the event has the id %q, not the call %q", got, c.id))
		return
	}
	if !c.events[msg.typ] {
		s.sendError(req.RequestID, codeBadEvent, fmt.Sprintf("a %s call takes no %s event", c.op, msg.typ))
		return
	}
	if c.on != nil {
		if err := c.on(msg); err != nil {
			s.sendError(req.RequestID, codeBadEvent, "the event of the helper was refused: "+err.Error())
			return
		}
	}
	s.relayTouch(c)
}

// rootReply ends an open call with the helper's reply or with an error.
func (s *server) rootReply(req request) {
	c, ok := s.callFor(req)
	if !ok {
		return
	}
	hasReply := len(req.Reply) > 0 && string(req.Reply) != "null"
	switch {
	case req.ErrorCode != "" && hasReply:
		s.sendError(req.RequestID, codeBadRequest, "root_reply has a reply or an error, not both")
		return
	case req.ErrorCode != "":
		if err := plainID("error", req.ErrorCode, true); err != nil {
			s.sendError(req.RequestID, codeBadRequest, err.Error())
			return
		}
		msg := ""
		if plainStr("message", req.Message, maxHelperStr) == nil {
			msg = req.Message
		}
		s.relayFinish(c, callEnd{code: req.ErrorCode, msg: msg})
		return
	case !hasReply:
		s.sendError(req.RequestID, codeBadRequest, "root_reply needs a reply or an error")
		return
	}
	msg, err := decodeHelper(req.Reply)
	if err != nil {
		s.sendError(req.RequestID, codeBadReply, "the reply of the helper was refused: "+err.Error())
		s.relayFinish(c, callEnd{code: rcBadReply, msg: "the reply of the helper was refused"})
		return
	}
	if got := msg.id(); got != c.id {
		s.sendError(req.RequestID, codeBadReply, fmt.Sprintf("the reply has the id %q, not the call %q", got, c.id))
		s.relayFinish(c, callEnd{code: rcBadReply, msg: "the reply of the helper is for another call"})
		return
	}
	switch {
	case msg.typ == "error":
		e := msg.v.(*hwError)
		s.relayFinish(c, callEnd{code: e.Code, msg: e.Message})
	case c.replyOK(msg.typ):
		s.relayFinish(c, callEnd{reply: msg})
	default:
		s.sendError(req.RequestID, codeBadReply, fmt.Sprintf("a %s call does not end with %s", c.op, msg.typ))
		s.relayFinish(c, callEnd{code: rcBadReply, msg: "the reply of the helper was not the one for this call"})
	}
}

// helperState takes what the app says about the helper.
func (s *server) helperState(req request) {
	id := req.RequestID
	if req.State != helperReady && req.State != helperNone && req.State != helperQuestions {
		s.sendError(id, codeBadRequest, `helper_state needs a state of "ready", "questions" or "none"`)
		return
	}
	if err := plainStr("build", req.Build, maxHelperID); err != nil || strings.ContainsAny(req.Build, "\r\n") {
		s.sendError(id, codeBadRequest, "the build of the helper is not a short plain text")
		return
	}
	s.relay.mu.Lock()
	s.relay.state, s.relay.build, s.relay.known = req.State, req.Build, true
	var lost []*rcall
	if req.State == helperQuestions {
		for _, c := range s.relay.calls {
			if !s.relay.allows(c.op) {
				lost = append(lost, c)
			}
		}
	}
	s.relay.mu.Unlock()
	// The helper no longer serves this person for these.
	for _, c := range lost {
		s.relayFinish(c, callEnd{code: rcNoHelper, msg: "the helper is not available"})
	}
	s.send(helperStateEvent{Type: "helper_state", RequestID: id, State: req.State, Build: req.Build})
}

// reasonText turns the code of a failed call into the words of a note.
func reasonText(code, msg string) string {
	switch code {
	case rcNoHelper:
		return "the helper is not available"
	case rcNoAnswer:
		return "the helper did not answer"
	case rcBadReply:
		return "the helper sent something Preen does not understand"
	case "busy":
		return "the helper is busy with another job"
	case "too-large":
		return "there are too many system items"
	case "cancelled":
		return "it was cancelled"
	case "plan-expired":
		return "the plan is too old to run"
	case "plan-used":
		return "the plan was already run"
	case "unknown-plan", "unknown-session":
		return "the helper no longer knows this " + strings.TrimPrefix(code, "unknown-")
	case "confirm-mismatch":
		return "the helper did not accept the confirmation of this plan"
	case "not-admin":
		return "this account is not an administrator"
	case "no-access":
		return "Preen has no access to them"
	case "older-than-before", "unsigned", "no-person":
		return "the helper does not accept this copy of Preen (" + code + ")"
	}
	if msg != "" {
		return "the helper said: " + msg
	}
	return "the helper said: " + code
}
