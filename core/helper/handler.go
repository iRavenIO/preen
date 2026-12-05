package helper

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/executor"
	"gitlab.com/koushamad/preen/core/netview"
	"gitlab.com/koushamad/preen/core/plan"
	"gitlab.com/koushamad/preen/core/protect/act"
	"gitlab.com/koushamad/preen/core/root"
	"gitlab.com/koushamad/preen/core/scanner"
)

// Who may do what (design 13 and the rulings on the helper).
//
// A request runs only when two things hold, and both come from the system, not
// from the message:
//
//  1. The transport checked the client's code signature against AppRequirement
//     before it read a message (Peer.Trusted), and
//  2. the person the connection belongs to (the peer's user id, never a field of
//     the request) is made by the same checks as the command line's FromSudo and
//     is an administrator.
//
// There is no password per run: the owner's rule is that an administrator
// approved the helper once. The digest (execute) and the move id (restore,
// finish) that a client echoes are NOT an authorization. They only tie one run
// to one plan as the person saw it, so that a run is not made on a plan other
// than the one shown. Anyone who passes 1 and 2 could echo them.

// Peer is who sent the messages of one connection, as the system knows it.
type Peer struct {
	// UID is the peer's effective user id (xpc_connection_get_euid).
	UID uint32
	// Trusted says that the transport checked the peer against the requirement
	// of AppRequirement before the first message was read.
	Trusted bool
}

// ErrUntrusted is the error of Connect for a peer the transport did not check.
var ErrUntrusted = errors.New("helper: the peer did not pass the code-signing requirement")

// Default bounds of a scan.
const (
	DefaultScanTimeout  = 10 * time.Minute
	DefaultMaxScanItems = 100000
	// maxOwned is how many scan sessions and plans the handler remembers.
	maxOwned = 256
	// maxOwnedPerUser is how many of them one user id may hold (design phase 1,
	// section 3.2), so one person cannot fill the table for the others.
	maxOwnedPerUser = 32
	// PruneEvery is how often PruneLoop drops what is past its time.
	PruneEvery = 10 * time.Minute
	// ownedTTL is how long a session or plan the handler remembers can still be
	// used: plan.ScanTTL, after which the engine refuses it too.
	ownedTTL = plan.ScanTTL
	// tooManyMessage is the answer of a request over the cap of its user id.
	tooManyMessage = "Too many open scans. Close one and try again."
)

// Config is what a Handler needs. Engine and PersonFor are required.
type Config struct {
	Engine Engine
	// PersonFor makes the person for a user id from the peer: the same checks as
	// root.FromSudo (a real person account, in the user database, home valid).
	PersonFor func(uid uint32) (root.Person, error)
	// Admin says whether the person is an administrator; root.IsAdmin when nil.
	Admin func(root.Person) (bool, error)
	// Access is the probe of the folders Full Disk Access guards; ProbeAccess
	// when nil.
	Access func(root.Person) Access
	// Build is the helper's own build number and Bundle the path of the bundle
	// it runs from; both go into hello.
	Build  string
	Bundle string
	// Floor is the state of the floor file (ApplyFloor).
	Floor FloorState
	// Clock is for the idle time; time.Now when nil. IdleTime is IdleTime when 0.
	Clock    func() time.Time
	IdleTime time.Duration
	// ScanTimeout and MaxScanItems bound one scan.
	ScanTimeout  time.Duration
	MaxScanItems int
	// Log takes a line for the helper's own log (an error the reply does not
	// carry); standard error when nil.
	Log func(string)
	// Names is the source of host names for net_snapshot with names; nil
	// gives no names.
	Names NameSource
	// KeepNames says that the firewall needs host names, so a snapshot without
	// names does not stop the reader; nil is false.
	KeepNames func() bool
	// Firewall owns the rule file and pf; nil makes every fw_* op answer
	// unsupported and leaves "firewall" out of hello's capabilities.
	Firewall Firewall
	// History is the network history the helper records; nil makes net_live
	// answer recording false. While it is set the helper does not idle out:
	// it records all the time.
	History *History
}

// Handler is the request handler of the helper. It is safe for concurrent use:
// many connections, and on each connection a request arrives while another is
// being answered. At most one scan or run goes on across all connections.
type Handler struct {
	cfg  Config
	idle *Idle
	// epoch is the epoch of net_live when there is no history.
	epoch string

	mu      sync.Mutex
	job     *job
	closing bool
	owned   map[string]ownedID
	order   []string
	// expired remembers the plans that were dropped for their age, so that
	// execute answers plan-expired for them, as for an expired plan.
	expired      map[string]uint32
	expiredOrder []string

	exitOnce sync.Once
	exit     chan struct{}
}

type ownedID struct {
	uid    uint32
	digest string // plan: the digest the client was shown
	plan   bool
	made   time.Time
	// protect marks a Protection scan or plan: only the protect ops take it,
	// and they take nothing else.
	protect bool
}

// job is the scan or run that holds the helper.
type job struct {
	conn    *Conn
	kind    string
	reqID   string
	session string
	plan    string
	cancel  context.CancelFunc
	// done is closed when the job ends.
	done chan struct{}
}

// New makes the handler.
func New(cfg Config) (*Handler, error) {
	if cfg.Engine == nil || cfg.PersonFor == nil {
		return nil, errors.New("helper: an engine and a way to make the person are required")
	}
	if cfg.Admin == nil {
		cfg.Admin = root.IsAdmin
	}
	if cfg.Access == nil {
		cfg.Access = ProbeAccess
	}
	if cfg.ScanTimeout <= 0 {
		cfg.ScanTimeout = DefaultScanTimeout
	}
	if cfg.MaxScanItems <= 0 {
		cfg.MaxScanItems = DefaultMaxScanItems
	}
	h := &Handler{cfg: cfg, idle: NewIdle(cfg.Clock, cfg.IdleTime), epoch: netview.NewEpoch(), owned: map[string]ownedID{}, expired: map[string]uint32{}, exit: make(chan struct{})}
	if cfg.History != nil {
		// The recording holds the helper as a connection does, for as long as
		// the helper runs.
		h.idle.Enter()
	}
	return h, nil
}

// Idle is the idle tracker: the program exits when it says Expired.
func (h *Handler) Idle() *Idle { return h.idle }

// ExitRequested is closed after the exit op was answered. The program gives the
// reply a moment to leave, then exits.
func (h *Handler) ExitRequested() <-chan struct{} { return h.exit }

// Conn is one client connection. Make it with Connect and call Close when the
// client goes away.
type Conn struct {
	h      *Handler
	peer   Peer
	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
}

// Connect makes the connection object for a peer and counts it as holding the
// helper. The transport calls it when the first message of the peer reaches it,
// and not before: the system delivers a message only from a peer that meets
// the requirement, so a peer that never sends one (or that fails the
// requirement) holds nothing. A peer that was not checked gets none.
func (h *Handler) Connect(peer Peer) (*Conn, error) {
	if !peer.Trusted {
		return nil, ErrUntrusted
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.idle.Enter()
	return &Conn{h: h, peer: peer, ctx: ctx, cancel: cancel}, nil
}

// Close is called when the client goes away: a scan of this connection is
// cancelled, a run of it stops after the item it is on, and nothing more is
// sent. It is safe to call twice.
func (c *Conn) Close() {
	c.once.Do(func() {
		c.cancel()
		c.h.idle.Leave()
	})
}

func (c *Conn) closed() bool { return c.ctx.Err() != nil }

// Handle answers one message of the connection and returns the reply bytes
// (always one reply, an error included). Events go out through event before the
// reply. Handle may be called at the same time for several messages of one
// connection. It returns nil when the connection is closed.
func (c *Conn) Handle(raw []byte, event func([]byte)) []byte {
	if c.closed() {
		return nil
	}
	req, derr := Decode(raw)
	if derr != nil {
		return errOf("", derr)
	}
	send := func(b []byte) {
		if event != nil && !c.closed() {
			event(b)
		}
	}
	out := c.h.dispatch(c, req, send)
	if c.closed() {
		return nil
	}
	return out
}

func errReply(id, code, msg string) []byte {
	return marshal(errorMsg{head: head{ID: id, Type: "error"}, Code: code, Message: clip(msg)})
}

func errOf(id string, e *Error) []byte { return errReply(id, e.Code, e.Message) }

func (h *Handler) dispatch(c *Conn, req Request, send func([]byte)) []byte {
	id := req.ID
	if req.Op == OpHello {
		return h.hello(c, id)
	}
	p, e := h.gate(c)
	if e != nil {
		return errOf(id, e)
	}
	h.Prune()
	switch req.Op {
	case OpScan:
		return h.scan(c, p, req, send)
	case OpPlan:
		return h.plan(c, p, req)
	case OpExecute:
		return h.execute(c, p, req, send)
	case OpMoves:
		list, err := h.cfg.Engine.Moves(p)
		if err != nil {
			return errOf(id, mapErr(err, CodeUnknownMove))
		}
		return marshal(movesOf(id, list))
	case OpRestore, OpFinish:
		return h.move(c, p, req)
	case OpCancel:
		return h.cancel(c, p, req)
	case OpExit:
		// Not while a scan, run, Restore, Finish or free goes on: the process
		// would die in the middle of an item.
		h.mu.Lock()
		busy := h.job != nil
		h.mu.Unlock()
		if busy {
			return errReply(id, CodeBusy, "a scan or run is going on")
		}
		h.exitOnce.Do(func() { close(h.exit) })
		return marshal(head{ID: id, Type: "ok"})
	case OpFree:
		return h.free(c, p, req)
	case OpStartup:
		return h.startupRows(c, p, req)
	case OpStartupChange:
		return h.startupChange(c, p, req)
	case OpBTMReset:
		return h.btmReset(c, p, req)
	case OpProtectScan:
		return h.protectScan(c, p, req, send)
	case OpProtectPlan:
		return h.protectPlan(c, p, req)
	case OpProtectExecute:
		return h.protectExecute(c, p, req, send)
	case OpNetSnapshot:
		return h.netSnapshot(c, p, req)
	case OpNetLive:
		return h.netLive(c, p, req)
	case OpNetHistory:
		return h.netHistory(c, p, req)
	case OpNetHistoryClear:
		return h.netHistoryClear(c, p, req)
	case OpFwList:
		return h.fwList(c, p, req)
	case OpFwChange, OpFwEnable, OpFwLists, OpFwListAdd, OpFwListRemove, OpFwCategory, OpFwRuleSet:
		return h.fwChange(c, p, req)
	case OpFwListNames:
		return h.fwListNames(c, p, req)
	case OpFwLog:
		return h.fwLog(c, p, req)
	case OpRead:
		// The root engine has no system reads yet (docs/plans/todo.md, Root
		// helper). The request is decoded and checked like any other, so the
		// protocol is final; it is not answered.
		return errReply(id, CodeUnsupported, "the root engine does not do this yet")
	}
	return errReply(id, CodeBadRequest, codeUnknownOpMessage)
}

// gate is the authorization of every op but hello: the floor, then the person,
// then the administrator check. See the comment at the top of this file.
func (h *Handler) gate(c *Conn) (root.Person, *Error) {
	if h.cfg.Floor.Older {
		return root.Person{}, &Error{CodeOlderThanBefore, "this build is older than one that ran before"}
	}
	p, e := h.person(c.peer)
	if e != nil {
		return root.Person{}, e
	}
	ok, err := h.cfg.Admin(p)
	if err != nil || !ok {
		return root.Person{}, &Error{CodeNotAdmin, "the person is not an administrator"}
	}
	return p, nil
}

// person makes the person of a peer from the user id the system gave, never
// from the message, and refuses one that is not for that user id.
func (h *Handler) person(peer Peer) (root.Person, *Error) {
	p, err := h.cfg.PersonFor(peer.UID)
	if err != nil || !p.Valid() || p.UID() != peer.UID {
		return root.Person{}, &Error{CodeNoPerson, "no person to act for"}
	}
	return p, nil
}

func (h *Handler) hello(c *Conn, id string) []byte {
	m := helloMsg{head: head{ID: id, Type: "hello"}, Protocol: ProtocolVersion, Build: h.cfg.Build, Bundle: h.cfg.Bundle,
		Floor: fmt.Sprintf("%08d", h.cfg.Floor.Floor), Status: "ok", Access: Access{Trash: AccessUnknown, TCC: AccessUnknown},
		Capabilities: []string{"protect"}}
	if h.cfg.Firewall != nil {
		m.Capabilities = append(m.Capabilities, "firewall")
	}
	if h.cfg.Floor.Older {
		m.Status = CodeOlderThanBefore
	}
	p, e := h.person(c.peer)
	if e != nil {
		return errOf(id, e)
	}
	m.Person.UID = p.UID()
	if ok, err := h.cfg.Admin(p); err == nil && ok {
		m.Person.Admin = true
	}
	if m.Person.Admin && m.Status == "ok" {
		m.Access = h.cfg.Access(p)
	}
	return marshal(m)
}

// begin takes the one slot of a scan or run. A second request gets busy.
func (h *Handler) begin(c *Conn, kind, reqID string) (*job, context.Context, *Error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return nil, nil, &Error{CodeBusy, "the helper is stopping"}
	}
	if h.job != nil {
		return nil, nil, &Error{CodeBusy, "another scan or run is going on"}
	}
	ctx, cancel := context.WithCancel(c.ctx)
	j := &job{conn: c, kind: kind, reqID: reqID, cancel: cancel, done: make(chan struct{})}
	h.job = j
	h.idle.Enter()
	return j, ctx, nil
}

// end gives the slot back. It is called once per begin, deferred by the
// request itself, never from another request (the engine's own run lock is
// taken and given up inside its call, so a run has one Begin and one end that
// belong to this connection's request).
func (h *Handler) end(j *job) {
	h.mu.Lock()
	if h.job == j {
		h.job = nil
	}
	h.mu.Unlock()
	j.cancel()
	h.idle.Leave()
	close(j.done)
}

// TryClose is the idle exit: it refuses new jobs, then looks once more at
// whether anything holds the helper (a job, a connection that has sent a
// message). When something does, the helper goes on, and new jobs are taken
// again. It returns true when the program may stop.
func (h *Handler) TryClose() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closing = true
	if h.job != nil || h.idle.Holding() != 0 {
		h.closing = false
		return false
	}
	return true
}

// Shutdown is the end on a signal: no new job is taken, the job that goes on is
// cancelled (a run stops after the item it is on), and Shutdown waits for it to
// end, at most wait. It returns false when the job did not end in time.
func (h *Handler) Shutdown(wait time.Duration) bool {
	h.mu.Lock()
	h.closing = true
	j := h.job
	h.mu.Unlock()
	if j == nil {
		return true
	}
	j.cancel()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-j.done:
		return true
	case <-t.C:
		return false
	}
}

func (h *Handler) setJob(j *job, f func(*job)) {
	h.mu.Lock()
	f(j)
	h.mu.Unlock()
}

// now is the handler's clock.
func (h *Handler) now() time.Time {
	if h.cfg.Clock != nil {
		return h.cfg.Clock()
	}
	return time.Now()
}

// past says whether an entry made at t can no longer be used.
func past(now, t time.Time) bool {
	age := now.Sub(t)
	return age < 0 || age > ownedTTL
}

// Prune drops the sessions and plans past their time, here and in the engine
// (design phase 1, section 3.1). The session or plan of the job that holds the
// helper is kept. A dropped plan is remembered as expired.
func (h *Handler) Prune() {
	h.mu.Lock()
	h.pruneLocked(h.now(), func(ownedID) bool { return true })
	h.mu.Unlock()
	h.cfg.Engine.Prune()
}

// pruneLocked drops the entries past their time for which which says true.
func (h *Handler) pruneLocked(now time.Time, which func(ownedID) bool) {
	keep := h.order[:0]
	for _, id := range h.order {
		o, ok := h.owned[id]
		if !ok {
			continue
		}
		inUse := h.job != nil && (h.job.session == id || h.job.plan == id)
		if !inUse && which(o) && past(now, o.made) {
			delete(h.owned, id)
			if o.plan {
				h.markExpired(id, o.uid)
			}
			continue
		}
		keep = append(keep, id)
	}
	h.order = keep
}

func (h *Handler) markExpired(id string, uid uint32) {
	if _, ok := h.expired[id]; !ok {
		h.expiredOrder = append(h.expiredOrder, id)
	}
	h.expired[id] = uid
	for len(h.expiredOrder) > maxOwned {
		delete(h.expired, h.expiredOrder[0])
		h.expiredOrder = h.expiredOrder[1:]
	}
}

// expiredFor says whether id is a plan of the user id that was dropped for its
// age.
func (h *Handler) expiredFor(id string, uid uint32) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	u, ok := h.expired[id]
	return ok && u == uid
}

// countLocked is how many entries the user id holds.
func (h *Handler) countLocked(uid uint32) int {
	n := 0
	for _, o := range h.owned {
		if o.uid == uid {
			n++
		}
	}
	return n
}

// room says whether the user id may add one more entry (see roomLocked).
func (h *Handler) room(uid uint32) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.roomLocked(uid, h.now())
}

// roomLocked says whether the user id may add one more entry: it is under its
// own cap and the table is not full. It first drops what is past its time:
// the user's own entries for the user's cap, everyone's for a full table. It
// never drops an entry of another user that can still be used.
func (h *Handler) roomLocked(uid uint32, now time.Time) bool {
	if h.countLocked(uid) >= maxOwnedPerUser {
		h.pruneLocked(now, func(o ownedID) bool { return o.uid == uid })
		if h.countLocked(uid) >= maxOwnedPerUser {
			return false
		}
	}
	if len(h.owned) >= maxOwned {
		h.pruneLocked(now, func(ownedID) bool { return true })
	}
	return len(h.owned) < maxOwned
}

// own remembers a session or plan of a user id. It refuses one over the cap of
// that user id, or over the size of the table, after dropping what is past its
// time. It never pushes out another entry that can still be used.
func (h *Handler) own(id string, o ownedID) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	o.made = h.now()
	if _, ok := h.owned[id]; !ok {
		if !h.roomLocked(o.uid, o.made) {
			return false
		}
		h.order = append(h.order, id)
	}
	h.owned[id] = o
	return true
}

// PruneLoop runs Prune every PruneEvery until stop is closed.
func (h *Handler) PruneLoop(stop <-chan struct{}) {
	t := time.NewTicker(PruneEvery)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			h.Prune()
		}
	}
}

func (h *Handler) ownedBy(id string, uid uint32, wantPlan bool) (ownedID, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	o, ok := h.owned[id]
	if !ok || o.uid != uid || o.plan != wantPlan || o.protect {
		return ownedID{}, false
	}
	return o, true
}

// protectOwnedBy is ownedBy for the Protection scans and plans.
func (h *Handler) protectOwnedBy(id string, uid uint32, wantPlan bool) (ownedID, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	o, ok := h.owned[id]
	if !ok || o.uid != uid || o.plan != wantPlan || !o.protect {
		return ownedID{}, false
	}
	return o, true
}

func (h *Handler) forget(id string) {
	h.mu.Lock()
	delete(h.owned, id)
	h.mu.Unlock()
}

func (h *Handler) scan(c *Conn, p root.Person, req Request, send func([]byte)) []byte {
	id := req.ID
	if !h.room(p.UID()) {
		return errReply(id, CodeBusy, tooManyMessage)
	}
	j, ctx, e := h.begin(c, OpScan, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	ctx, stop := context.WithTimeout(ctx, h.cfg.ScanTimeout)
	defer stop()
	var sent, items int
	var bytes int64
	over := false
	out, err := h.cfg.Engine.Scan(ctx, p, req.Modules, func(it scanner.Item) {
		if over {
			return
		}
		if sent >= h.cfg.MaxScanItems {
			over = true
			j.cancel()
			return
		}
		sent++
		// The totals of scan_done count what can be chosen, as the group
		// events do: an item blocked for its owner or by the lists is listed,
		// and left out of them.
		if it.Blocked != scanner.BlockedOwnerUnexpected && it.Blocked != scanner.BlockedNotAllowed {
			items++
			bytes += it.SizeOnDisk
		}
		h.setJob(j, func(j *job) {
			if j.session == "" {
				j.session = it.Session
			}
		})
		send(marshal(itemOf(id, it)))
	})
	switch {
	case over:
		return errReply(id, CodeTooLarge, fmt.Sprintf("a scan holds at most %d items", h.cfg.MaxScanItems))
	case err != nil:
		return errOf(id, mapErr(err, CodeUnknownSession))
	case ctx.Err() != nil:
		return errReply(id, CodeCancelled, "the scan was cancelled or took too long")
	}
	for _, g := range out.Groups {
		send(marshal(groupMsg{head: head{ID: id, Type: "group"}, Session: out.Session, Group: g.ID, Items: g.Items, Size: g.Size, State: g.State}))
	}
	if !h.own(out.Session, ownedID{uid: p.UID()}) {
		return errReply(id, CodeBusy, tooManyMessage)
	}
	notes := []noteMsg{}
	for _, n := range out.Notes {
		notes = append(notes, noteMsg{Rule: n.RuleID, Path: n.Path, Reason: n.Reason, Detail: n.Detail, Bytes: n.Bytes})
	}
	return marshal(scanDoneMsg{head: head{ID: id, Type: "scan_done"}, Session: out.Session, Items: items, Bytes: bytes, Notes: notes})
}

func (h *Handler) plan(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	if _, ok := h.ownedBy(req.Session, p.UID(), false); !ok {
		return errReply(id, CodeUnknownSession, "no such scan for this person")
	}
	if !h.room(p.UID()) {
		return errReply(id, CodeBusy, tooManyMessage)
	}
	j, ctx, e := h.begin(c, OpPlan, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	rp, err := h.cfg.Engine.Plan(ctx, p, req.Session, req.Items, req.Confirmed)
	if err != nil {
		return errOf(id, mapErr(err, CodeUnknownSession))
	}
	if rp.Plan != nil {
		if !h.own(rp.Plan.ID, ownedID{uid: p.UID(), digest: rp.Digest, plan: true}) {
			return errReply(id, CodeBusy, tooManyMessage)
		}
	}
	return marshal(planReadyOf(id, rp))
}

func (h *Handler) execute(c *Conn, p root.Person, req Request, send func([]byte)) []byte {
	id := req.ID
	o, ok := h.ownedBy(req.Plan, p.UID(), true)
	if !ok {
		if h.expiredFor(req.Plan, p.UID()) {
			return errReply(id, CodePlanExpired, "the plan is past its time: scan again")
		}
		return errReply(id, CodeUnknownPlan, "no such plan for this person")
	}
	if !req.DryRun && (req.Confirm == "" || req.Confirm != o.digest) {
		// Nothing runs, and the plan is not spent by the try.
		return errReply(id, CodeConfirmMismatch, "the confirmation is not the digest of this plan")
	}
	j, ctx, e := h.begin(c, OpExecute, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	h.setJob(j, func(j *job) { j.plan = req.Plan })
	run, err := h.cfg.Engine.Execute(ctx, p, req.Plan, req.DryRun, req.Confirm, func(r executor.Result) {
		send(marshal(resultMsg{head: head{ID: id, Type: "result"}, lineBody: lineOf(r)}))
	})
	if !errors.Is(err, engine.ErrBusy) {
		// The engine spends a plan once it takes it, whatever happens after.
		h.forget(req.Plan)
	}
	if err != nil {
		return errOf(id, mapErr(err, CodeUnknownPlan))
	}
	s := run.Summary
	return marshal(runDoneMsg{head: head{ID: id, Type: "run_done"}, Plan: req.Plan, DryRun: req.DryRun, Trashed: s.Trashed,
		Skipped: s.Skipped, Failed: s.Failed, TrashedBytes: s.TrashedBytes, Changed: run.Changed, Cancelled: ctx.Err() != nil})
}

func (h *Handler) move(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	if !req.DryRun && req.Confirm != req.Record {
		return errReply(id, CodeConfirmMismatch, "a real run is confirmed by naming the move")
	}
	j, ctx, e := h.begin(c, req.Op, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	do := h.cfg.Engine.Restore
	typ := "restore_done"
	if req.Op == OpFinish {
		do, typ = h.cfg.Engine.Finish, "finish_done"
	}
	// A move's id is the person's own: the engine reads root's log for the
	// person and refuses an id of another (ErrUnknownMove). It survives the
	// helper, which exits when idle, so the handler keeps no table of moves.
	r, err := do(ctx, p, req.Record, req.DryRun, req.Confirm)
	if err != nil {
		return errOf(id, mapErr(err, CodeUnknownMove))
	}
	steps := r.Steps
	if steps == nil {
		steps = []string{}
	}
	return marshal(moveDoneMsg{head: head{ID: id, Type: typ}, Record: req.Record, DryRun: req.DryRun, State: r.State, Reason: r.Reason,
		Detail: r.Detail, Path: r.Path, TrashedTo: r.TrashedTo, Entries: r.Entries, Restorable: r.Restorable, Left: r.Left, Steps: steps})
}

// startupRows answers op startup: one reading of the two system folders for the
// peer's person, kept as a snapshot of that person. It takes no job slot, as a
// read does not. The request names nothing but itself.
func (h *Handler) startupRows(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	v, err := h.cfg.Engine.StartupSnapshot(c.ctx, p)
	if err != nil {
		return errOf(id, mapErr(err, CodeUnknownSnapshot))
	}
	if len(v.Rows) > MaxStartupRows {
		return errReply(id, CodeTooLarge, fmt.Sprintf("a snapshot holds at most %d rows", MaxStartupRows))
	}
	out := marshal(startupRowsOf(id, v))
	if len(out) > MaxStartupReplyBytes {
		return errReply(id, CodeTooLarge, fmt.Sprintf("a snapshot is at most %d bytes", MaxStartupReplyBytes))
	}
	return out
}

// startupChange answers op startup_change. It takes the one slot of a scan or a
// run (a change and a run exclude each other), names a snapshot and a row of the
// person's own and one of three actions, and carries nothing else. The
// confirmation of a real change is checked by the root engine.
func (h *Handler) startupChange(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	j, ctx, e := h.begin(c, OpStartupChange, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	r, err := h.cfg.Engine.StartupChange(ctx, p, root.StartupChangeRequest{Snapshot: req.Snapshot, Row: req.Row, Action: req.Action,
		Confirm: req.Confirm, DryRun: req.DryRun})
	if err != nil && r.State == "" {
		return errOf(id, mapErr(err, CodeUnknownSnapshot))
	}
	return marshal(startupDoneOf(id, req, r))
}

// btmReset answers op btm_reset: it resets macOS's background items list with
// sfltool resetbtm, or says what would run. It takes the one slot of a scan or
// a run. The request carries dry_run alone; the program and its one argument
// are fixed in package root. The reply is btm_reset_done, also when the tool
// failed. The reset does not follow the cancel of the job or the end of the
// connection: once started it runs to its end, bounded by its own time limit.
func (h *Handler) btmReset(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	j, ctx, e := h.begin(c, OpBTMReset, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	r, err := h.cfg.Engine.BTMReset(context.WithoutCancel(ctx), p, req.DryRun)
	if err != nil && r.State == "" {
		return errOf(id, mapErr(err, CodeFailed))
	}
	return marshal(btmResetDoneOf(id, req.DryRun, r))
}

// free empties the file cache. It takes the one slot like a scan or a run, so
// while one of them goes on it is busy, and the request has no field. The
// reply is free_done, also when the command failed: its state says how it
// ended.
func (h *Handler) free(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	j, ctx, e := h.begin(c, OpFree, id)
	if e != nil {
		return errOf(id, e)
	}
	defer h.end(j)
	r, err := h.cfg.Engine.Free(ctx, p)
	if err != nil && r.State == "" {
		return errOf(id, mapErr(err, CodeFailed))
	}
	return marshal(freeDoneOf(id, r))
}

// cancel stops the scan or run of this connection that the request names. It
// is the same answer whether or not something was running (a cancel and the
// end of the run can cross), but an id the person does not own is unknown.
func (h *Handler) cancel(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	h.mu.Lock()
	j := h.job
	mine := j != nil && j.conn == c
	switch {
	case req.Session != "":
		o, owned := h.owned[req.Session]
		owned = owned && o.uid == p.UID() && !o.plan
		running := mine && j.session == req.Session
		if !owned && !running {
			h.mu.Unlock()
			return errReply(id, CodeUnknownSession, "no such scan for this person")
		}
		if !running {
			j = nil
		}
	case req.Run != "":
		o, owned := h.owned[req.Run]
		owned = owned && o.uid == p.UID() && o.plan
		running := mine && j.plan == req.Run
		if !owned && !running {
			h.mu.Unlock()
			return errReply(id, CodeUnknownPlan, "no such plan for this person")
		}
		if !running {
			j = nil
		}
	default:
		if !mine || j.reqID != req.Target {
			j = nil
		}
	}
	h.mu.Unlock()
	if j != nil {
		j.cancel()
	}
	return marshal(head{ID: id, Type: "ok"})
}

// mapErr turns an error of the engine into a code of the protocol. notYours is
// the code for an id that belongs to another person: it is the same as an id
// that does not exist, so one person cannot learn another's ids.
func mapErr(err error, notYours string) *Error {
	msg := err.Error()
	switch {
	case errors.Is(err, root.ErrNoPerson):
		return &Error{CodeNoPerson, msg}
	case errors.Is(err, root.ErrNotAdmin):
		return &Error{CodeNotAdmin, msg}
	case errors.Is(err, engine.ErrBusy), errors.Is(err, root.ErrBusy):
		return &Error{CodeBusy, msg}
	case errors.Is(err, engine.ErrNotYours):
		return &Error{notYours, "no such id for this person"}
	case errors.Is(err, plan.ErrUnknownSession):
		return &Error{CodeUnknownSession, msg}
	case errors.Is(err, plan.ErrScanNotFinished):
		return &Error{CodeScanNotFinished, msg}
	case errors.Is(err, plan.ErrUnknownPlan):
		return &Error{CodeUnknownPlan, msg}
	case errors.Is(err, plan.ErrPlanUsed):
		return &Error{CodePlanUsed, msg}
	case errors.Is(err, plan.ErrPlanExpired):
		return &Error{CodePlanExpired, msg}
	case errors.Is(err, act.ErrUnknownFinding):
		return &Error{CodeUnknownFinding, msg}
	case errors.Is(err, act.ErrUsed):
		return &Error{CodePlanUsed, msg}
	case errors.Is(err, act.ErrExpired):
		return &Error{CodePlanExpired, msg}
	case errors.Is(err, act.ErrDigest):
		return &Error{CodeConfirmMismatch, msg}
	case errors.Is(err, plan.ErrRootTooLarge):
		return &Error{CodeTooLarge, msg}
	case errors.Is(err, engine.ErrRootConfirmMismatch), errors.Is(err, root.ErrStartupConfirm):
		return &Error{CodeConfirmMismatch, msg}
	case errors.Is(err, root.ErrNoSnapshot):
		// The same for a snapshot that is unknown, expired or another person's.
		return &Error{CodeUnknownSnapshot, "no such startup snapshot for this person"}
	case errors.Is(err, root.ErrUnknownRow):
		return &Error{CodeUnknownRow, "no such row in this snapshot"}
	case errors.Is(err, root.ErrBadAction):
		return &Error{CodeBadRequest, "this is not an action of a startup row"}
	case errors.Is(err, engine.ErrUnknownMove):
		return &Error{CodeUnknownMove, msg}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return &Error{CodeCancelled, "cancelled"}
	}
	return &Error{CodeFailed, msg}
}

// clip makes an error message fit: valid text, no control characters, at most
// 512 bytes.
func clip(s string) string {
	s = strings.ToValidUTF8(s, "?")
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if len(s) > 512 {
		s = strings.ToValidUTF8(s[:512], "")
	}
	return s
}
