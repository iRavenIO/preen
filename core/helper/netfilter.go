package helper

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iRavenIO/preen/core/firewall"
)

// The third client of the helper is the network filter. It has its own service and its own decoder. Its messages
// carry no id: every answer and push goes by the event path of the connection.

// FilterBundleID is the identifier of the network filter.
const FilterBundleID = "dev.koushamad.preen.network"

// FilterProtocolVersion is the version of the filter's protocol.
const FilterProtocolVersion = 1

// What the window is told of the filter.
const (
	FilterOff     = "off"
	FilterOn      = "on"
	FilterFault   = "fault"
	FilterNoRules = "no-rules"
)

const (
	// A filter that says it holds another generation gets the rules again, but
	// not often and not without end.
	filterResendGap = 5 * time.Second
	filterResends   = 3

	// maxFilterReplies bounds the answers that wait for a filter that does not
	// read.
	maxFilterReplies = 64
	// maxFilterBatches is how many confirmed batch ids a connection keeps.
	maxFilterBatches = 64
	// maxFilterParents is how many ids of addresses the hub keeps.
	maxFilterParents = 5 * maxNameAddresses

	filterReplacedMessage = "a newer filter is connected"
)

// ErrFilterNotRoot is the error of FilterHub.Connect for a peer that is not
// root.
var ErrFilterNotRoot = errors.New("helper: the network filter does not run as root")

// FilterRecord is one ended or refused flow, as the filter told it.
type FilterRecord struct {
	Name, BundleID, Team, Address, Host, Proto, Direction, By string
	Port                                                      uint16
	BytesIn, BytesOut                                         uint64
	Blocked                                                   bool
	Time                                                      int64
}

// FilterRecordSink takes the records of the filter. A batch it fails on stays
// with the filter.
type FilterRecordSink interface {
	Take(records []FilterRecord, dropped uint64) error
	// Feed says whether a filter records the flows now.
	Feed(on bool)
}

// FilterConfig is what a FilterHub needs.
type FilterConfig struct {
	// Team is the helper's own team id.
	Team string
	// Sink takes the records; with none they are confirmed and dropped.
	Sink FilterRecordSink
	// Log takes a line for the helper's own log; standard error when nil.
	Log func(string)
	// Idle keeps the helper while a filter is connected. When nil, New of the
	// Handler that gets the hub gives it its own.
	Idle *Idle
	// Now is the clock of the resend limit; time.Now when nil.
	Now func() time.Time
	// After runs a function later; time.AfterFunc when nil.
	After func(time.Duration, func())
	// Console is the user id of the person whose session is at the screen, false
	// when nobody is there; the owner of /dev/console when nil.
	Console func() (uint32, bool)
}

// FilterStatus is what the window is told about the filter. Current says that
// the filter holds the rules now in force.
type FilterStatus struct {
	Connected bool
	State     string
	Current   bool
}

// FilterHub holds the rules for the filter and the one filter that is served.
// It is safe for concurrent use.
type FilterHub struct {
	cfg FilterConfig

	mu      sync.Mutex
	current *FilterConn
	// generation is that of the table below. It starts at a random place and
	// only grows; updated says that there was a first table.
	generation uint64
	updated    bool
	content    []byte
	// parts are the messages of the table, nil before the first one and for one
	// that is too large to send.
	parts [][]byte
	// table is each rule of the parts by id. It is replaced, never changed.
	table map[string]string
	// rules and names are what the table was made from. missing says why a rule
	// about a name is not in it. Both are replaced, never changed.
	rules   firewall.State
	names   []firewall.AppName
	missing map[string]string
	// parents is the firewall's rule of each id the table made for an address.
	parents map[string]string
	// askParts is the same table saying that somebody can be asked; nil while
	// strict mode is off. wanted is what the rules say, strict what the parts do.
	askParts       [][]byte
	wanted, strict bool

	// The open questions, oldest first, all of the current filter. lastAsk is
	// the id given last and only grows. person is the user id of who is there to
	// be asked, 0 for nobody, and seen when its window asked last.
	asks    []*openAsk
	lastAsk uint64
	person  uint32
	seen    time.Time
	ticking bool
	// What is cut (netcutfilter.go).
	cutter      *Cutter
	cutList     []filterCut
	cutRevision uint64
	// fed is what the sink was last told.
	fed bool
	// last is the batch taken last. A filter whose connection broke before it
	// heard so sends it again as the first of the next one.
	last        []FilterRecord
	lastDropped uint64

	// feedMu keeps the calls of Feed in order, and takeMu those of Take; the
	// sink is called without mu.
	feedMu, takeMu sync.Mutex
}

// FilterConn is one connection of the filter. Its fields are guarded by the
// mutex of the hub, except where said.
type FilterConn struct {
	h                       *FilterHub
	closed, replaced, hello bool

	// states counts filter_state. The first one answers the helper's hello,
	// before any rules of this connection, so it claims nothing.
	states uint64
	state  string
	claim  uint64
	sent   uint64

	resentGen uint64
	resends   int
	resentAt  time.Time
	// later says that a resend asked for too early is still to come.
	later bool
	// told is whether this connection was last told that somebody is there.
	told   bool
	toldAt time.Time

	// cuts says that the filter knows cuts; checks counts its cut_check since
	// checksFrom.
	cuts       bool
	checks     int
	checksFrom time.Time

	taking    map[uint64]bool
	confirmed []uint64

	// Answers and pushes wait in queue for the one sender of the connection, so
	// that a filter that does not read holds up no one else. pushMu is held
	// while event is called.
	queue  []filterOut
	event  func([]byte)
	wake   chan struct{}
	gone   chan struct{}
	dead   atomic.Bool
	pushMu sync.Mutex
}

// filterOut is one answer, or all parts of one table: a table that has started
// is never cut by another message.
type filterOut struct {
	kind filterOutKind
	msgs [][]byte
	// present is the value of a filter_present.
	present bool
}

type filterOutKind int

const (
	outReply filterOutKind = iota
	outTable
	outAnswer
	outPresent
	outCuts
	outCut
)

// NewFilterHub makes the hub.
func NewFilterHub(cfg FilterConfig) (*FilterHub, error) {
	if !teamText(cfg.Team) {
		return nil, errors.New("helper: the team id is not 10 upper-case letters and digits")
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Console == nil {
		cfg.Console = consoleUser
	}
	if cfg.After == nil {
		cfg.After = func(d time.Duration, f func()) { time.AfterFunc(d, f) }
	}
	return &FilterHub{cfg: cfg, generation: randomBase(), cutRevision: randomBase(), lastAsk: randomBase()}, nil
}

// SetSink gives the hub what takes the records. It is called before the
// filter is served.
func (h *FilterHub) SetSink(s FilterRecordSink) {
	h.mu.Lock()
	h.cfg.Sink = s
	h.mu.Unlock()
}

// tellFeed tells the sink when a filter began or stopped recording: it is
// connected, was greeted and says it is on.
func (h *FilterHub) tellFeed() {
	h.feedMu.Lock()
	defer h.feedMu.Unlock()
	h.mu.Lock()
	c := h.current
	on := c != nil && c.hello && c.state == FilterOn
	changed, sink := on != h.fed, h.cfg.Sink
	h.fed = on
	h.mu.Unlock()
	if changed && sink != nil {
		sink.Feed(on)
	}
}

// Update takes the rules of the firewall as they now are. A table that differs
// gets the next generation and goes to the filter.
func (h *FilterHub) Update(s firewall.State) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.rules = s
	h.tableLocked()
}

// Names takes the addresses seen for the rules about one app and a name.
func (h *FilterHub) Names(names []firewall.AppName) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.names = names
	// Before the first rules there is no table that could say anything.
	if h.updated {
		h.tableLocked()
	}
}

// tableLocked makes the table from the rules and the names.
func (h *FilterHub) tableLocked() {
	s := h.rules
	t := filterTable(s, h.names)
	rules, table := t.rules, t.table
	h.missing = t.missing
	// A flow can end after its rule changed, so the ids of earlier addresses
	// are kept for a while.
	if len(h.parents)+len(t.parents) > maxFilterParents {
		h.parents = nil
	}
	if h.parents == nil {
		h.parents = map[string]string{}
	}
	maps.Copy(h.parents, t.parents)
	content := bytes.Join(rules, []byte{','})
	// The filter gets strict only while the firewall is on.
	strict := s.Enabled && s.Strict
	if h.updated && strict == h.wanted && bytes.Equal(content, h.content) {
		return
	}
	h.generation++
	h.updated = true
	h.content, h.table, h.wanted = content, table, strict
	parts, err := filterParts(h.generation, strict, false, rules)
	var askParts [][]byte
	if err == nil && strict {
		askParts, err = filterParts(h.generation, true, true, rules)
	}
	if err != nil {
		h.parts, h.askParts, h.table, h.strict = nil, nil, nil, false
		h.log("network filter: " + err.Error())
		// The filter keeps its old rules, which may still say strict.
		h.syncLocked()
		return
	}
	h.parts, h.askParts, h.strict = parts, askParts, strict
	h.expireLocked()
	if c := h.current; c != nil && c.hello {
		h.pushLocked(c)
	}
	h.tellLocked()
}

// Connect makes the connection of a filter. It takes the place of the one
// before it, as with the monitor.
func (h *FilterHub) Connect(peer Peer) (*FilterConn, error) {
	if !peer.Trusted {
		return nil, ErrUntrusted
	}
	if peer.UID != 0 {
		return nil, ErrFilterNotRoot
	}
	c := &FilterConn{h: h, taking: map[uint64]bool{}, wake: make(chan struct{}, 1), gone: make(chan struct{})}
	if h.cfg.Idle != nil {
		h.cfg.Idle.Enter()
	}
	h.mu.Lock()
	old := h.current
	if old != nil {
		old.replaced = true
		old.dropTables()
	}
	h.current = c
	// A question belongs to the connection that asked it.
	h.asks = nil
	h.mu.Unlock()
	if old != nil {
		h.log("a newer network filter took the place of the one before it")
	}
	h.tellFeed()
	return c, nil
}

// Accept is Connect for a listener.
func (h *FilterHub) Accept(peer Peer) (PeerConn, error) {
	c, err := h.Connect(peer)
	if err != nil {
		// An untyped nil: a nil *FilterConn would not compare equal to nil.
		return nil, err
	}
	return c, nil
}

func (h *FilterHub) log(line string) {
	if h.cfg.Log != nil {
		h.cfg.Log(line)
		return
	}
	fmt.Fprintln(os.Stderr, "preen-helper:", line)
}

// Status is what the window is told.
func (h *FilterHub) Status() FilterStatus {
	s, _, _ := h.snapshot()
	return s
}

// snapshot is the status, the table it speaks of and why a rule about a name is
// not in it, taken together.
func (h *FilterHub) snapshot() (FilterStatus, map[string]string, map[string]string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.current
	if c == nil || !c.hello {
		return FilterStatus{State: FilterOff}, nil, nil
	}
	s := FilterStatus{Connected: true, State: FilterNoRules,
		Current: h.parts != nil && c.claim == h.generation && c.sent == h.generation}
	switch {
	case c.state == FilterFault:
		s.State = FilterFault
	case h.parts != nil && c.claim > 0:
		s.State = FilterOn
	}
	return s, h.table, h.missing
}

// Handle takes one message. It gives no reply: every answer goes by event, in
// the order of the queue.
func (c *FilterConn) Handle(raw []byte, event func([]byte)) []byte {
	req, derr := decodeFilter(raw)
	h := c.h
	// Looked up before the lock: the tables are not part of the hub.
	var country, countryName string
	if derr == nil && req.op == opFilterAsk {
		country, countryName = h.country(req.ask.Address)
	}
	h.mu.Lock()
	if c.closed {
		h.mu.Unlock()
		return nil
	}
	if c.event == nil && event != nil {
		c.event = event
		go c.send()
	}
	switch {
	case c.replaced:
		c.failLocked(req, CodeReplaced, filterReplacedMessage)
	case derr != nil:
		c.failLocked(req, derr.Code, derr.Message)
	case req.op == opFilterHello:
		c.helloLocked()
	case !c.hello:
		c.failLocked(req, CodeBadRequest, "filter_hello comes first")
	case req.op == opCutsReady:
		if !c.cuts {
			c.cuts = true
			h.pushCutsLocked(c)
		}
	case req.op == opCutCheck:
		h.mu.Unlock()
		c.check(req)
		return nil
	case req.op == opFilterState:
		c.stateLocked(req.state, req.rules)
		h.mu.Unlock()
		// Before the next message is handled: records may follow at once.
		h.tellFeed()
		return nil
	case req.op == opFilterAsk:
		ask := req.ask
		ask.Country, ask.CountryName = country, countryName
		c.askLocked(req.question, ask)
	case req.op == opFilterAskEnd:
		h.dropAskLocked(c, req.question)
	case req.op == opFilterRecords:
		h.mu.Unlock()
		c.records(req)
		return nil
	}
	h.mu.Unlock()
	return nil
}

// failLocked refuses a message. For a question it says which one.
func (c *FilterConn) failLocked(req filterRequest, code, msg string) {
	if req.op == opFilterAsk && req.question > 0 {
		c.refuseAskLocked(req.question, code, msg)
		return
	}
	c.replyLocked(errReply("", code, msg))
}

// ownIdentifiers are those of Preen's own programs, for the filter and the
// monitor.
func ownIdentifiers() []string {
	return []string{AppBundleID, AppBundleID + ".engine", ServiceName, MonitorBundleID, FilterBundleID}
}

func (c *FilterConn) helloLocked() {
	// A second hello would push the table again without any limit.
	if c.hello {
		c.replyLocked(errReply("", CodeBadRequest, "filter_hello was said already"))
		return
	}
	c.hello = true
	c.replyLocked(marshal(filterHelloMsg{Type: opFilterHello, Team: c.h.cfg.Team,
		Identifiers: ownIdentifiers()}))
	c.h.pushLocked(c)
}

func (c *FilterConn) stateLocked(state string, rules uint64) {
	c.state = state
	if c.states++; c.states == 1 {
		return
	}
	c.claim = rules
	c.resendLocked()
}

// InOrder tells the transport to hand over the messages of this connection one
// after another: a filter_state that overtakes a newer one would make the hub
// believe in rules the filter no longer holds.
func (c *FilterConn) InOrder() {}

// resendLocked pushes the table to a filter that says it holds another one.
func (c *FilterConn) resendLocked() {
	h := c.h
	if c.closed || c.replaced || c.state != FilterOn || c.claim == h.generation || h.parts == nil {
		return
	}
	if c.resentGen != h.generation {
		c.resentGen, c.resends = h.generation, 0
	}
	now := h.cfg.Now()
	if c.resends > filterResends {
		return
	}
	if wait := filterResendGap - now.Sub(c.resentAt); !c.resentAt.IsZero() && wait > 0 {
		// Not dropped: the filter does not ask again, and its rules would stay old.
		if !c.later {
			c.later = true
			h.cfg.After(wait, func() {
				h.mu.Lock()
				defer h.mu.Unlock()
				c.later = false
				c.resendLocked()
			})
		}
		return
	}
	if c.resends++; c.resends > filterResends {
		h.log(fmt.Sprintf("network filter: it does not take the rules of generation %d; they are not sent again", h.generation))
		return
	}
	c.resentAt = now
	h.pushLocked(c)
}

// records hands a batch to the sink, without the mutex of the hub.
func (c *FilterConn) records(req filterRequest) {
	h := c.h
	h.mu.Lock()
	// The person knows the rule about the name, not the one made for an address.
	for i, r := range req.records {
		if id, ok := h.parents[r.By]; ok {
			req.records[i].By = id
		}
	}
	done := false
	for _, b := range c.confirmed {
		done = done || b == req.batch
	}
	if !done && c.taking[req.batch] {
		h.mu.Unlock()
		return
	}
	c.taking[req.batch] = true
	h.mu.Unlock()
	h.takeMu.Lock()
	defer h.takeMu.Unlock()
	h.mu.Lock()
	sink := h.cfg.Sink
	// Batch ids mean nothing across connections, so the content decides.
	again := len(c.confirmed) == 0 && h.last != nil && h.lastDropped == req.dropped && slices.Equal(h.last, req.records)
	h.mu.Unlock()
	var err error
	if !done && !again && sink != nil {
		err = sink.Take(req.records, req.dropped)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(c.taking, req.batch)
	if err != nil {
		h.log("network filter: the records were not taken: " + err.Error())
		c.replyLocked(errReply("", CodeFailed, "the records were not taken"))
		return
	}
	if !done {
		h.last, h.lastDropped = req.records, req.dropped
		c.confirmed = append(c.confirmed, req.batch)
		if len(c.confirmed) > maxFilterBatches {
			c.confirmed = c.confirmed[1:]
		}
	}
	c.replyLocked(marshal(filterRecordsOKMsg{Type: "filter_records_ok", Batch: req.batch}))
}

// pushLocked puts the table in line. A table still waiting is out of date and
// goes.
func (h *FilterHub) pushLocked(c *FilterConn) {
	if h.parts == nil || c.replaced || c.closed {
		return
	}
	c.dropTables()
	c.sent = h.generation
	parts := h.parts
	c.told, c.toldAt = h.askingLocked(), h.cfg.Now()
	if c.told {
		parts = h.askParts
	}
	c.queue = append(c.queue, filterOut{kind: outTable, msgs: parts})
	c.kick()
}

func (c *FilterConn) dropTables() {
	kept := c.queue[:0]
	for _, o := range c.queue {
		if o.kind != outTable {
			kept = append(kept, o)
		}
	}
	c.queue = kept
}

func (c *FilterConn) replyLocked(b []byte) {
	n := 0
	for _, o := range c.queue {
		if o.kind == outReply {
			n++
		}
	}
	if n >= maxFilterReplies {
		return
	}
	c.queue = append(c.queue, filterOut{msgs: [][]byte{b}})
	c.kick()
}

func (c *FilterConn) kick() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// send is the one sender of the connection, until Close.
func (c *FilterConn) send() {
	for {
		c.h.mu.Lock()
		var next filterOut
		if len(c.queue) > 0 {
			next, c.queue = c.queue[0], c.queue[1:]
		}
		event := c.event
		c.h.mu.Unlock()
		if next.msgs == nil {
			select {
			case <-c.wake:
				continue
			case <-c.gone:
				return
			}
		}
		for _, b := range next.msgs {
			c.pushMu.Lock()
			if c.dead.Load() {
				c.pushMu.Unlock()
				return
			}
			event(b)
			c.pushMu.Unlock()
		}
	}
}

// Close is called when the filter goes away. No push is going on when it
// returns and none starts after: the transport frees the connection right
// after. It is safe to call twice.
func (c *FilterConn) Close() {
	h := c.h
	c.dead.Store(true)
	c.pushMu.Lock()
	// Nothing to do under it: a push that was going on has ended.
	c.pushMu.Unlock()
	h.mu.Lock()
	if c.closed {
		h.mu.Unlock()
		return
	}
	c.closed = true
	c.queue = nil
	close(c.gone)
	if h.current == c {
		h.current = nil
		h.asks = nil
	}
	h.mu.Unlock()
	h.tellFeed()
	if h.cfg.Idle != nil {
		h.cfg.Idle.Leave()
	}
}
