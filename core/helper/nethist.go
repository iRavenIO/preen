package helper

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"gitlab.com/koushamad/preen/core/firewall"
	"gitlab.com/koushamad/preen/core/nethist"
	"gitlab.com/koushamad/preen/core/netmon"
	"gitlab.com/koushamad/preen/core/netview"
	"gitlab.com/koushamad/preen/core/root"
)

// The network history of the helper (phase 3, section 12.2): it records every
// app, all the time, in its own root-owned folder. The window reads it only
// through the engine, with net_live and net_history, and clears it with
// net_history_clear. No op takes a path or a command: the folder is the
// helper's own.

// HistoryTick is how often the recorder looks at the connections.
const HistoryTick = 2 * time.Second

// The bounds of the history ops.
const (
	// MaxHistoryApp is the longest app key net_history takes.
	MaxHistoryApp = 1300
	// MaxHistoryCursor is the longest cursor net_history takes.
	MaxHistoryCursor = 64
)

// The fixed texts of the history ops. The error of a file can hold a path; it
// goes to the helper's log only.
const (
	historyReadText  = "the network history could not be read"
	historyClearText = "the network history could not be cleared"
)

// HistorySource is what the recorder reads at each tick. Flows is required.
type HistorySource struct {
	// Flows gives the connections of every process now.
	Flows func(ctx context.Context) ([]netview.FlowRow, error)
	// Bytes reads the socket table; no sizes when nil or when it fails.
	Bytes func() (map[netmon.FlowKey]netmon.Bytes, error)
	// Geo gives the country table and the map; none when nil.
	Geo func() netview.Geo
	// Names gives the host names the reader holds. The recorder never starts
	// it: a reader that does not run gives no names.
	Names NameSource
	// Blocked says whether the firewall drops a connection to addr and by what
	// (firewall.Service.Blocked); nothing is marked when nil.
	Blocked func(addr netip.Addr, port uint16, proto, direction string) (by firewall.BlockedBy, ok bool)
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// Log takes one line for the helper's log; none when nil.
	Log func(string)
}

// History is the helper's recorder and its store.
type History struct {
	src   HistorySource
	store *nethist.Store
	rec   *nethist.Recorder

	mu     sync.Mutex
	logged map[string]bool
	once   sync.Once
}

// OpenHistory opens the store in dir and starts a recorder with a new epoch.
func OpenHistory(dir string, src HistorySource) (*History, error) {
	if src.Flows == nil {
		return nil, errors.New("helper: the history needs a source of connections")
	}
	st, err := nethist.Open(dir, nethist.Options{Now: src.Now})
	if err != nil {
		return nil, err
	}
	rec := nethist.NewRecorder(st, nethist.RecorderOptions{Now: src.Now, Epoch: netview.NewEpoch()})
	return &History{src: src, store: st, rec: rec, logged: map[string]bool{}}, nil
}

// Tick takes the connections now and gives them to the recorder. When the
// connections cannot be read the tick is skipped, so that no request ends for
// a failed read.
func (h *History) Tick(ctx context.Context) {
	rows, err := h.src.Flows(ctx)
	if err != nil {
		h.logOnce("network history: " + err.Error())
		return
	}
	var bytes map[netmon.FlowKey]netmon.Bytes
	if h.src.Bytes != nil {
		if b, err := h.src.Bytes(); err == nil {
			bytes = b
		} else {
			h.logOnce("network history: " + err.Error())
		}
	}
	var g netview.Geo
	if h.src.Geo != nil {
		g = h.src.Geo()
	}
	flows, sizes := netview.ToFlows(rows, bytes, g, h.hosts(rows))
	h.markBlocked(flows)
	h.rec.Tick(flows, sizes)
}

// SetBlocked sets the source's Blocked. It is called before Run.
func (h *History) SetBlocked(f func(addr netip.Addr, port uint16, proto, direction string) (firewall.BlockedBy, bool)) {
	h.mu.Lock()
	h.src.Blocked = f
	h.mu.Unlock()
}

// markBlocked sets Blocked, BlockedBy and the list or rule id on each outgoing flow the firewall
// drops. A connection pf drops never connects: its socket stays in SYN-SENT,
// which the source returns, so the tick sees it. The recorder takes the marks
// only when it first sees a flow, so a flow first seen connected is never
// marked later.
func (h *History) markBlocked(flows []nethist.Flow) {
	h.mu.Lock()
	blocked := h.src.Blocked
	h.mu.Unlock()
	if blocked == nil {
		return
	}
	for i := range flows {
		f := &flows[i]
		// pf drops new packets only: an incoming socket exists because pf let
		// its first packet in, and a TCP connection that connected got
		// through. Only an outgoing attempt still connecting, or outgoing UDP,
		// can be one pf drops.
		if f.Direction != "outgoing" || !(f.Proto == "UDP" || f.Proto == "TCP" && f.Connecting) {
			continue
		}
		by, ok := blocked(f.Remote.Addr(), f.Remote.Port(), strings.ToLower(f.Proto), "out")
		if !ok {
			continue
		}
		f.Blocked, f.BlockedBy = true, cutText(by.Text, nethist.MaxBlockedBy)
		// An id that does not fit the record is left out, never cut: a cut id
		// would name another list or rule.
		switch {
		case nethist.BlockedIDOK(by.List, nethist.MaxBlockedList):
			f.BlockedList = by.List
		case by.List == "" && nethist.BlockedIDOK(by.Rule, nethist.MaxBlockedRule):
			f.BlockedRule = by.Rule
		}
	}
}

// cutText cuts s to at most max bytes on a rune border.
func cutText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}

// hosts looks up the names of the rows' addresses once, and gives the ones
// the engine would accept.
func (h *History) hosts(rows []netview.FlowRow) func(string) string {
	if h.src.Names == nil || len(rows) == 0 {
		return nil
	}
	seen := map[netip.Addr]bool{}
	var ips []netip.Addr
	for _, r := range rows {
		a := r.Remote.Addr().Unmap()
		if a.IsValid() && !seen[a] {
			seen[a] = true
			ips = append(ips, a)
		}
	}
	got := h.src.Names.Lookup(ips)
	return func(ip string) string {
		a, err := netip.ParseAddr(ip)
		if err != nil {
			return ""
		}
		if n := got[a]; netHostOK(n) {
			return n
		}
		return ""
	}
}

// Run ticks every interval (HistoryTick when zero) until ctx ends, the first
// time at once.
func (h *History) Run(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = HistoryTick
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for ctx.Err() == nil {
		h.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Close stores the open requests as ended and closes the store. Later ticks
// do nothing.
func (h *History) Close() error {
	var err error
	h.once.Do(func() {
		err = h.rec.Close()
		if cerr := h.store.Close(); err == nil {
			err = cerr
		}
	})
	return err
}

func (h *History) logOnce(line string) {
	h.mu.Lock()
	if h.logged[line] {
		h.mu.Unlock()
		return
	}
	if len(h.logged) >= 64 {
		h.logged = map[string]bool{}
	}
	h.logged[line] = true
	h.mu.Unlock()
	if h.src.Log != nil {
		h.src.Log(line)
	}
}

// netLiveMsg is the reply of net_live and net_history_clear.
type netLiveMsg struct {
	head
	netview.Live
}

// netHistoryMsg is the reply of net_history.
type netHistoryMsg struct {
	head
	netview.HistoryPage
}

// netLive answers op net_live: the state of the recording now, with the
// requests after the client's last seq. Without a store it answers recording
// false. It takes no job slot.
func (h *Handler) netLive(c *Conn, p root.Person, req Request) []byte {
	if h.cfg.History == nil {
		return liveReply(req.ID, netview.NotRecording(h.epoch))
	}
	return liveReply(req.ID, netview.LiveOf(h.cfg.History.rec.Live(req.After)))
}

// netHistory answers op net_history: one page of an app's requests, newest
// first. A bad cursor or limit is bad-request.
func (h *Handler) netHistory(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	if h.cfg.History == nil {
		return marshal(netHistoryMsg{head: head{ID: id, Type: OpNetHistory}, HistoryPage: netview.HistoryPage{Requests: []netview.LiveRequest{}}})
	}
	page, err := h.cfg.History.store.History(req.App, nethist.Cursor(req.Before), req.Limit)
	switch {
	case err == nil:
	case errors.Is(err, nethist.ErrBadCursor):
		return errReply(id, CodeBadRequest, "the cursor is not valid")
	case errors.Is(err, nethist.ErrBadLimit):
		return errReply(id, CodeBadRequest, "limit is 1 to 200")
	case errors.Is(err, nethist.ErrBadApp):
		return errReply(id, CodeBadRequest, "the app key is not valid")
	case errors.Is(err, nethist.ErrClosed):
		return errReply(id, CodeBusy, "the helper is leaving")
	default:
		h.logf("net_history: %v", err)
		return errReply(id, CodeFailed, historyReadText)
	}
	return marshal(netHistoryMsg{head: head{ID: id, Type: OpNetHistory}, HistoryPage: netview.PageOf(page)})
}

// netHistoryClear answers op net_history_clear: the store removes its own
// files, and nothing else, and the reply is the empty net_live.
func (h *Handler) netHistoryClear(c *Conn, p root.Person, req Request) []byte {
	if h.cfg.History == nil {
		return liveReply(req.ID, netview.NotRecording(h.epoch))
	}
	rec := h.cfg.History.rec
	if err := rec.Clear(); err != nil {
		h.logf("net_history_clear: %v", err)
		if errors.Is(err, nethist.ErrClosed) {
			return errReply(req.ID, CodeBusy, "the helper is leaving")
		}
		return errReply(req.ID, CodeFailed, historyClearText)
	}
	return liveReply(req.ID, netview.LiveOf(rec.Live(0)))
}

// liveReply makes the net_live reply within MaxNetReplyBytes. A larger one
// first drops the last requests of the apps listed last, then the older
// half of the events, then the older half of the blocked requests, then the
// apps listed last, again, until it fits, and
// says truncated.
func liveReply(id string, l netview.Live) []byte {
	m := netLiveMsg{head: head{ID: id, Type: OpNetLive}, Live: l}
	out := marshal(m)
	for len(out) > MaxNetReplyBytes {
		m.Truncated = true
		switch {
		case dropRecent(m.Apps):
		case len(m.Events) > 0:
			// The newer half stays; the last one goes too.
			m.Events = m.Events[(len(m.Events)+1)/2:]
		case len(m.Blocked) > 0:
			// Newest first: the newer half stays.
			m.Blocked = m.Blocked[:len(m.Blocked)/2]
		case len(m.Apps) > 0:
			m.Apps = m.Apps[:len(m.Apps)/2]
		default:
			return out
		}
		out = marshal(m)
	}
	return out
}

// dropRecent empties the recent requests of the later half of the apps that
// still have some. It reports whether it dropped any.
func dropRecent(apps []netview.LiveApp) bool {
	var with []int
	for i := range apps {
		if len(apps[i].Recent) > 0 {
			with = append(with, i)
		}
	}
	if len(with) == 0 {
		return false
	}
	for _, i := range with[len(with)/2:] {
		apps[i].Recent = []netview.LiveRequest{}
	}
	return true
}

// hasControl says whether s holds a control character.
func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}
