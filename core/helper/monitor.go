package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// The second client of the helper is the Endpoint Security monitor. It has its own requests and its own
// decoder: what the app may ask does not exist for the monitor, and the other
// way round. The transport says which program is on the line, by the service it
// was let in through.

// MonitorBundleID is the identifier of the monitor.
const MonitorBundleID = "dev.koushamad.preen.monitor"

// MonitorProtocolVersion is the version of the monitor's protocol.
const MonitorProtocolVersion = 1

// The ops of the monitor.
const (
	OpMonitorHello = "monitor_hello"
	OpMonitorState = "monitor_state"
	// OpMonitorCheck asks about a program that waits to start;
	// OpMonitorChanged tells of a file that was written.
	OpMonitorCheck   = "monitor_check"
	OpMonitorChanged = "monitor_changed"
	// OpMonitorStopped tells of a start or an open of a held file that was
	// denied.
	OpMonitorStopped = "monitor_stopped"
	// OpMonitorStarted tells of a program that ran before its check ended.
	OpMonitorStarted = "monitor_started"
)

// What a stop was refused by.
const (
	byFile   = "file"
	byTeam   = "team"
	byCDHash = "cdhash"
)

// The states a monitor may say of itself.
const (
	monitorOn          = "on"
	monitorNeedsAccess = "needs-access"
	monitorFault       = "fault"
)

const (
	maxMonitorBuild = 32
	maxMonitorPath  = 1024

	monitorReplacedMessage = "a newer monitor is connected"
)

// ErrNotRoot is the error of MonitorHub.Connect for a peer that is not root.
var ErrNotRoot = errors.New("helper: the monitor does not run as root")

// MonitorConfig is what a MonitorHub needs.
type MonitorConfig struct {
	// Build is the helper's own build number and Team its own team id.
	Build string
	Team  string
	// Log takes a line for the helper's own log; standard error when nil.
	Log func(string)
	// Idle keeps the helper while a monitor is connected. When nil, New of the
	// Handler that gets the hub gives it its own.
	Idle *Idle
	// Load reads the rules files are checked with. When nil every check
	// answers unknown.
	Load func() (FileChecker, error)
	// Kept is the keep list of root; with none, nothing kept lasts.
	Kept KeepList
	// Saved keeps what waits for a choice across a restart; with none, it is
	// forgotten.
	Saved HeldStore
	// Now is the clock of the look for gone files and of what was dropped
	// lately; time.Now when nil.
	Now func() time.Time
	// SaveAfter delays a write of the saved list, so that changes share it;
	// time.After when nil.
	SaveAfter func(time.Duration) <-chan time.Time
	// After is the clock of the look for new rules; time.After when nil.
	After func(time.Duration) <-chan time.Time
	// System reads the processes of the Mac, for agent_follow; without it that
	// op is unsupported. Bundle is Preen's own, whose programs are not
	// followed. Later runs a function later; time.AfterFunc when nil.
	System CutSystem
	Bundle string
	Later  func(time.Duration, func())
}

// MonitorStatus is what the app is told about the monitor. It is all zero while
// no monitor has said hello.
type MonitorStatus struct {
	Connected bool
	Build     string
	State     string
	Gaps      uint64
	// Missed counts the files that were not checked since this monitor
	// connected.
	Missed uint64
}

// MonitorHub holds the one monitor that is served. It is safe for concurrent
// use.
type MonitorHub struct {
	cfg    MonitorConfig
	checks *checks
	held   *held
	follow *follower

	mu      sync.Mutex
	current *MonitorConn

	// lookMu guards looked, the last look for gone files.
	lookMu sync.Mutex
	looked time.Time

	quit  chan struct{}
	saver sync.WaitGroup
	once  sync.Once
}

// MonitorConn is one connection of the monitor. Its fields are guarded by the
// mutex of the hub.
type MonitorConn struct {
	m        *MonitorHub
	closed   bool
	replaced bool
	hello    bool
	build    string
	state    string
	gaps     uint64
	// gone is closed when the connection is closed or replaced, which frees
	// the requests that wait for a check.
	gone  chan struct{}
	freed bool
	// blind says that this connection does not follow: it said something that
	// could not be taken.
	blind atomic.Bool

	// dead says that nothing more is pushed: closed or replaced. pushMu is held
	// while a push is made, so pushes leave one at a time. event and queue are
	// guarded by the mutex of the list.
	dead   atomic.Bool
	pushMu sync.Mutex
	event  func([]byte)
	queue  [][]byte
}

// free is called with the mutex of the hub held.
func (c *MonitorConn) free() {
	if !c.freed {
		c.freed = true
		close(c.gone)
	}
}

// NewMonitorHub makes the hub.
func NewMonitorHub(cfg MonitorConfig) (*MonitorHub, error) {
	if !teamText(cfg.Team) {
		return nil, errors.New("helper: the team id is not 10 upper-case letters and digits")
	}
	if cfg.Build == "" {
		return nil, errors.New("helper: the helper's build is required")
	}
	m := &MonitorHub{cfg: cfg}
	m.follow = newFollower(m)
	m.checks = newChecks(cfg, m.log)
	m.held = newHeld(cfg.Kept, m.log)
	m.checks.hold = func(res scan.CheckResult) {
		m.held.add(finding{CheckResult: res}, m.checks.identity)
		m.held.flush()
	}
	m.checks.relist = func(res scan.CheckResult) {
		if !m.held.listedAt(res.Path, res.ID) {
			m.checks.hold(res)
		}
	}
	m.checks.clean = func(res scan.CheckResult) {
		m.held.clean(finding{CheckResult: res}, m.checks.identity)
		m.held.flush()
	}
	m.checks.recheckEntry = m.recheck
	// The new table first, then each listed file is checked with the new rules.
	m.checks.rulesChanged = func() {
		m.sendTable(nil, nil)
		for _, id := range m.held.owedAll() {
			m.checks.recheck(id)
		}
		m.checks.restore(m.held.pending())
	}
	m.held.ruled = m.ruled
	if cfg.Now != nil {
		m.held.now = cfg.Now
	}
	m.checks.restoreOne = m.restore
	m.checks.lookOne = m.look
	m.quit = make(chan struct{})
	if cfg.Saved != nil {
		saved, err := cfg.Saved.Load()
		if err != nil {
			m.log("monitor: the saved findings could not be read: " + err.Error())
		}
		m.saver.Add(1)
		go m.save()
		// The rules are needed now only when there is something to check again.
		if len(saved) > 0 {
			for i := range saved {
				m.held.restoring = append(m.held.restoring, &saved[i])
			}
			// What waits counts as more: the app is to read it.
			m.held.seq = 1
			m.checks.restore(m.held.pending())
			m.checks.start()
		}
	}
	return m, nil
}

// Close ends the workers, writes what is not saved yet and waits.
func (m *MonitorHub) Close() {
	m.checks.close()
	m.once.Do(func() { close(m.quit) })
	m.saver.Wait()
}

// Connect makes the connection of a monitor. It takes the place of the one
// before it, because macOS starts the new extension before the old one is gone.
func (m *MonitorHub) Connect(peer Peer) (*MonitorConn, error) {
	if !peer.Trusted {
		return nil, ErrUntrusted
	}
	if peer.UID != 0 {
		return nil, ErrNotRoot
	}
	c := &MonitorConn{m: m, gone: make(chan struct{})}
	if m.cfg.Idle != nil {
		m.cfg.Idle.Enter()
	}
	m.mu.Lock()
	old := m.current
	if old != nil {
		old.replaced = true
		old.dead.Store(true)
		old.free()
	}
	m.current = c
	m.checks.resetMissed()
	m.mu.Unlock()
	if old != nil {
		m.follow.gone(old)
		m.log("a newer monitor took the place of the one before it")
	}
	return c, nil
}

// Accept is Connect for a listener.
func (m *MonitorHub) Accept(peer Peer) (PeerConn, error) {
	c, err := m.Connect(peer)
	if err != nil {
		// An untyped nil: a nil *MonitorConn would not compare equal to nil.
		return nil, err
	}
	return c, nil
}

func (m *MonitorHub) log(line string) {
	if m.cfg.Log != nil {
		m.cfg.Log(line)
		return
	}
	fmt.Fprintln(os.Stderr, "preen-helper:", line)
}

// Status is what the live monitor last said.
func (m *MonitorHub) Status() MonitorStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.current
	if c == nil || !c.hello {
		return MonitorStatus{}
	}
	return MonitorStatus{Connected: true, Build: c.build, State: c.state, Gaps: c.gaps, Missed: m.checks.missedCount()}
}

// Close is called when the monitor goes away: what it said is forgotten. It is
// safe to call twice.
func (c *MonitorConn) Close() {
	m := c.m
	c.dead.Store(true)
	// Every caller waits here, a second Close too.
	m.held.stop(c)
	m.follow.gone(c)
	m.mu.Lock()
	if c.closed {
		m.mu.Unlock()
		return
	}
	c.closed = true
	c.free()
	// A replaced connection is not the current one, so it clears nothing.
	if m.current == c {
		m.current = nil
		m.checks.drop()
	}
	m.mu.Unlock()
	if m.cfg.Idle != nil {
		m.cfg.Idle.Leave()
	}
}

// Handle answers one message with one reply, or nil when the connection is
// closed. event is for pushes to the monitor, kept from its hello until Close.
// The reply to monitor_check comes when the check is done.
func (c *MonitorConn) Handle(raw []byte, event func([]byte)) []byte {
	req, derr := decodeMonitor(raw)
	reply, job := c.answer(req, derr)
	switch {
	case derr != nil && opOf(raw) == opAgentEvents:
		// What it told is lost: from now the list of processes counts alone.
		c.blind.Store(true)
		c.m.follow.gone(c)
	case derr == nil && c.saidHello() && req.op == opFollowReady:
		if req.followOff {
			c.m.follow.off(c)
		} else {
			c.m.follow.ready(c)
		}
	case derr == nil && c.saidHello() && req.op == opAgentEvents:
		c.m.follow.take(c, req.seq, req.dropped, req.events)
	}
	if derr == nil && req.op == OpMonitorHello && event != nil {
		// The table goes out before the hello reply, which the transport sends
		// after this returns: the monitor takes it before that reply. This keeps
		// the order with no word from the transport.
		c.m.sendTable(c, event)
	}
	if job == nil {
		return reply
	}
	select {
	case <-job.done:
	case <-c.gone:
	}
	m := c.m
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.closed {
		return nil
	}
	if c.replaced {
		return errReply(req.id, CodeReplaced, monitorReplacedMessage)
	}
	return verdictReply(req.id, m.held.judge(job.res), job.rules)
}

func (c *MonitorConn) saidHello() bool {
	c.m.mu.Lock()
	defer c.m.mu.Unlock()
	return c.hello && !c.closed && !c.replaced
}

// opOf is the op of a message that was refused, "" when it has none.
func opOf(raw []byte) string {
	var v struct {
		Op string `json:"op"`
	}
	if len(raw) > MaxMessage || json.Unmarshal(raw, &v) != nil {
		return ""
	}
	return v.Op
}

// answer does all of Handle that never waits.
func (c *MonitorConn) answer(req monitorRequest, derr *Error) ([]byte, *programJob) {
	m := c.m
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.closed {
		return nil, nil
	}
	if c.replaced {
		return errReply(req.id, CodeReplaced, monitorReplacedMessage), nil
	}
	if derr != nil {
		return errOf("", derr), nil
	}
	if req.op == OpMonitorHello {
		c.hello, c.build = true, req.build
		m.checks.start()
		return marshal(monitorHelloMsg{head: head{ID: req.id, Type: OpMonitorHello}, Protocol: MonitorProtocolVersion,
			Build: m.cfg.Build, Team: m.cfg.Team,
			Identifiers: ownIdentifiers()}), nil
	}
	if !c.hello {
		return errReply(req.id, CodeBadRequest, "monitor_hello comes first"), nil
	}
	switch req.op {
	case OpMonitorState:
		c.state, c.gaps = req.state, req.gaps
	case opFollowReady, opAgentEvents:
		// Handle does the rest, outside the lock of the hub.
	case OpMonitorCheck:
		res, rules, job := m.checks.program(req.path, *req.file)
		if job != nil {
			return nil, job
		}
		return verdictReply(req.id, m.held.judge(res), rules), nil
	case OpMonitorChanged:
		m.checks.fileChanged(req.path, req.file, req.program)
	case OpMonitorStopped:
		if l := m.held.stoppedAt(req.path, *req.file, req.by, req.value); l != nil {
			m.checks.look(*l)
		}
	case OpMonitorStarted:
		if l := m.held.startedAt(req.path, *req.file); l != nil {
			m.checks.look(*l)
		}
	default:
		return errReply(req.id, CodeBadRequest, codeUnknownOpMessage), nil
	}
	return marshal(head{ID: req.id, Type: "ok"}), nil
}

func verdictReply(id string, res scan.CheckResult, rules uint64) []byte {
	msg := monitorVerdictMsg{head: head{ID: id, Type: "monitor_verdict"}, Verdict: string(res.Verdict),
		Rules: fmt.Sprintf("%016x", rules)}
	if res.Verdict == scan.CheckMalware || res.Verdict == scan.CheckUnwanted {
		msg.Family = res.Family
	}
	return marshal(msg)
}

// monitorRequest is a decoded, checked request of the monitor.
type monitorRequest struct {
	// followOff is follow_ready with on false.
	followOff            bool
	id, op, build, state string
	gaps                 uint64
	path                 string
	file                 *scan.FileID // nil when the request names none
	program              bool         // checked wherever it lies
	by, value            string       // of monitor_stopped; by is empty for "file"
	seq, dropped         uint64       // of agent_events
	events               []followEvent
}

// monitorWire is the union of the monitor's requests.
type monitorWire struct {
	ID       *string `json:"id"`
	Op       *string `json:"op"`
	Protocol *int    `json:"protocol"`
	Build    *string `json:"build"`
	State    *string `json:"state"`
	Gaps     *uint64 `json:"gaps"`
	Path     *string `json:"path"`
	Dev      *int64  `json:"dev"`
	Ino      *uint64 `json:"ino"`
	Size     *int64  `json:"size"`
	CtimeSec *int64  `json:"ctime_sec"`
	CtimeNs  *int64  `json:"ctime_nsec"`
	What     *string `json:"what"`
	Program  *bool   `json:"program"`
	By       *string `json:"by"`
	Value    *string `json:"value"`

	Seq     *uint64            `json:"seq"`
	Dropped *uint64            `json:"dropped"`
	On      *bool              `json:"on"`
	Events  *[]json.RawMessage `json:"events"`
}

// monitorIdentity are the fields that name one version of a file.
var monitorIdentity = []string{"dev", "ino", "size", "ctime_sec", "ctime_nsec"}

// monitorSpecs is the monitor's own table, never the app's: every field listed
// is required. monitor_changed may carry the identity too, all of it or none,
// and program. monitor_stopped may carry by, and with "team" or "cdhash" value.
var monitorSpecs = map[string][]string{
	OpMonitorHello:   {"protocol", "build"},
	OpMonitorState:   {"state", "gaps"},
	OpMonitorCheck:   append([]string{"path"}, monitorIdentity...),
	OpMonitorChanged: {"path"},
	OpMonitorStopped: append(append([]string{"path"}, monitorIdentity...), "what"),
	OpMonitorStarted: append([]string{"path"}, monitorIdentity...),
	opFollowReady:    {},
	opAgentEvents:    {"seq", "events", "dropped"},
}

// decodeMonitor checks one request of the monitor by the rules of Decode.
func decodeMonitor(raw []byte) (monitorRequest, *Error) {
	var none monitorRequest
	if len(raw) == 0 || len(raw) > MaxMessage {
		return none, bad("a message is 1 to %d bytes", MaxMessage)
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return none, bad("a message holds no NUL byte")
	}
	if !utf8.Valid(raw) {
		return none, bad("a message is UTF-8")
	}
	keys, err := topKeys(raw)
	if err != nil {
		return none, bad("%v", err)
	}
	var w monitorWire
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return none, bad("%v", err)
	}
	if w.Op == nil {
		return none, bad("op is missing")
	}
	r := monitorRequest{op: *w.Op}
	required, ok := monitorSpecs[r.op]
	if !ok {
		return none, bad("%s", codeUnknownOpMessage)
	}
	for _, k := range keys {
		if r.op == OpMonitorChanged && has(monitorIdentity, k) {
			required = append([]string{"path"}, monitorIdentity...)
		}
	}
	stops := map[string]bool{}
	for _, k := range keys {
		stops[k] = true
		if k == "program" && r.op == OpMonitorChanged {
			if w.Program == nil {
				return none, bad("program is true or false")
			}
			r.program = *w.Program
			continue
		}
		if k == "on" && r.op == opFollowReady {
			if w.On == nil {
				return none, bad("on is true or false")
			}
			r.followOff = !*w.On
			continue
		}
		if r.op == OpMonitorStopped && (k == "by" || k == "value") {
			continue
		}
		if k != "id" && k != "op" && !has(required, k) {
			return none, bad("the field %q does not belong to %s", k, r.op)
		}
	}
	present := map[string]bool{"protocol": w.Protocol != nil, "build": w.Build != nil, "state": w.State != nil, "gaps": w.Gaps != nil,
		"path": w.Path != nil, "dev": w.Dev != nil, "ino": w.Ino != nil, "size": w.Size != nil,
		"ctime_sec": w.CtimeSec != nil, "ctime_nsec": w.CtimeNs != nil,
		"what": w.What != nil, "seq": w.Seq != nil, "events": w.Events != nil, "dropped": w.Dropped != nil}
	for _, f := range required {
		if !present[f] {
			return none, bad("the field %q is missing", f)
		}
	}
	if r.op == OpMonitorStopped {
		if stops["by"] && (w.By == nil || *w.By != byFile && *w.By != byTeam && *w.By != byCDHash) {
			return none, bad("by is file, team or cdhash")
		}
		if w.By != nil && *w.By != byFile {
			if w.Value == nil {
				return none, bad("the field %q is missing", "value")
			}
			if *w.By == byTeam && !teamText(*w.Value) || *w.By == byCDHash && !cdhashText(*w.Value) {
				return none, bad("value is not a %s", *w.By)
			}
			r.by, r.value = *w.By, *w.Value
		} else if stops["value"] {
			return none, bad("value goes with by team or cdhash")
		}
	}
	// An escaped NUL passes the check of the raw bytes: the shape checks below
	// refuse it.
	if w.ID != nil && *w.ID != "" {
		if len(*w.ID) > MaxIDLen || !idText(*w.ID) {
			return none, bad("id is not an id")
		}
		r.id = *w.ID
	}
	switch r.op {
	case opAgentEvents:
		events, e := decodeEvents(raw, *w.Events)
		if e != nil {
			return none, e
		}
		r.seq, r.dropped, r.events = *w.Seq, *w.Dropped, events
	case OpMonitorHello:
		if *w.Protocol != MonitorProtocolVersion {
			return none, bad("this monitor speaks another protocol")
		}
		if !monitorBuildText(*w.Build) {
			return none, bad("build is 1 to %d digits and dots", maxMonitorBuild)
		}
		r.build = *w.Build
	case OpMonitorState:
		if *w.State != monitorOn && *w.State != monitorNeedsAccess && *w.State != monitorFault {
			return none, bad("state is on, needs-access or fault")
		}
		r.state, r.gaps = *w.State, *w.Gaps
	case OpMonitorCheck, OpMonitorChanged, OpMonitorStopped, OpMonitorStarted:
		p := *w.Path
		if len(p) > maxMonitorPath || !utf8.ValidString(p) || strings.IndexByte(p, 0) >= 0 ||
			!filepath.IsAbs(p) || filepath.Clean(p) != p {
			return none, bad("path is a clean absolute path of at most %d bytes", maxMonitorPath)
		}
		r.path = p
		if r.op == OpMonitorStopped {
			if *w.What != "start" && *w.What != "open" {
				return none, bad("what is start or open")
			}
		}
		if w.Dev == nil {
			break
		}
		if *w.Size < 0 {
			return none, bad("size is 0 or more")
		}
		if *w.CtimeNs < 0 || *w.CtimeNs > 999999999 {
			return none, bad("ctime_nsec is 0 to 999999999")
		}
		// dev is sign extended, as the scan takes it.
		r.file = &scan.FileID{Dev: uint64(*w.Dev), Ino: *w.Ino, Size: *w.Size, CtimeSec: *w.CtimeSec, CtimeNsec: *w.CtimeNs}
	}
	return r, nil
}

// cdhashText is the form the rules take: 40 lower-case hex digits.
func cdhashText(s string) bool { return len(s) == 40 && lowerHex(s) }

func lowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func monitorBuildText(s string) bool {
	if len(s) == 0 || len(s) > maxMonitorBuild {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c != '.' && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}
