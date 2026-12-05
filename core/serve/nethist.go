package serve

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"path/filepath"
	"sync"
	"time"

	"gitlab.com/koushamad/preen/core/nethist"
	"gitlab.com/koushamad/preen/core/netmon"
	"gitlab.com/koushamad/preen/core/netview"
)

// The network history (phase 3, section 12): net_live, net_history and
// net_history_clear. With a helper that answers, the engine relays them and
// checks each reply strictly before the window sees it. Without one, the
// engine records the person's own apps itself, from the first net_live on.
// Never both: once the helper has answered, the engine's own recorder is
// closed and is not started again while the engine runs.

const (
	opNetLive         = "net_live"
	opNetHistory      = "net_history"
	opNetHistoryClear = "net_history_clear"

	// The bounds of the helper's replies, as the recorder keeps them.
	maxLiveApps    = 2000
	maxLiveRecent  = nethist.RecentPerApp
	maxLiveEvents  = nethist.MaxEvents
	maxLiveBlocked = nethist.MaxBlocked
	maxHistoryPage = nethist.MaxPage
	// The bounds of a request of the window.
	maxHistoryApp    = 1300
	maxHistoryCursor = 64
	// histEvery is how often the engine's own recorder looks.
	histEvery = 2 * time.Second
)

// The words of the history's errors.
const (
	histFailedText   = "the network history could not be read"
	histClearText    = "the network history could not be cleared"
	histNoHelperText = "the network history is kept by the helper, which is not available now"
	histUnknownApp   = "this app is not in the network list; ask for the list again"
)

func init() {
	replyTypes[opNetLive] = []string{opNetLive}
	replyTypes[opNetHistory] = []string{opNetHistory}
	replyTypes[opNetHistoryClear] = []string{opNetLive}
}

// hwNetLive is the helper's net_live, and its reply to net_history_clear.
type hwNetLive struct {
	hwHead
	netview.Live
}

// hwNetHistory is the helper's net_history.
type hwNetHistory struct {
	hwHead
	netview.HistoryPage
}

func (m *hwNetLive) check() error {
	if err := m.hwHead.check(); err != nil {
		return err
	}
	return checkLive(&m.Live)
}

func (m *hwNetHistory) check() error {
	if err := m.hwHead.check(); err != nil {
		return err
	}
	return checkPage(&m.HistoryPage)
}

// epochText says whether s is an epoch: 16 lower-case hex characters.
func epochText(s string) bool {
	if len(s) != 16 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// checkLive refuses a net_live with any field the window must not get.
func checkLive(l *netview.Live) error {
	if !epochText(l.Epoch) {
		return errors.New("epoch is not 16 hex characters")
	}
	if err := firstErr(nonNeg("since", l.Since), nonNeg("unreadable", int64(l.Unreadable)), nonNeg("missed", int64(l.Missed))); err != nil {
		return err
	}
	if tooBig(l.Seq, l.TotalIn, l.TotalOut) {
		return errors.New("a number is past what the window can read")
	}
	if l.Apps == nil || l.Events == nil {
		return errors.New("apps or events is missing")
	}
	if len(l.Apps) > maxLiveApps {
		return fmt.Errorf("apps holds more than %d entries", maxLiveApps)
	}
	if len(l.Events) > maxLiveEvents {
		return fmt.Errorf("events holds more than %d entries", maxLiveEvents)
	}
	if len(l.Blocked) > maxLiveBlocked {
		return fmt.Errorf("blocked holds more than %d entries", maxLiveBlocked)
	}
	for i := range l.Apps {
		a := &l.Apps[i]
		if err := firstErr(nonNeg("last_at", a.LastAt), nonNeg("open", int64(a.Open))); err != nil {
			return fmt.Errorf("app %d: %w", i, err)
		}
		if tooBig(a.Requests, a.Blocked, a.BytesIn, a.BytesOut) {
			return fmt.Errorf("app %d: a number is past what the window can read", i)
		}
		if a.Blocked > a.Requests {
			return fmt.Errorf("app %d: blocked is above requests", i)
		}
		if a.Recent == nil {
			return fmt.Errorf("app %d: recent is missing", i)
		}
		if len(a.Recent) > maxLiveRecent {
			return fmt.Errorf("app %d: recent holds more than %d entries", i, maxLiveRecent)
		}
		app := nethist.Request{AppKey: a.Key, App: a.Name, BundleID: a.BundleID, Path: a.Path}
		if err := checkLiveRequest(placeholder(app), l.Seq); err != nil {
			return fmt.Errorf("app %d: %w", i, err)
		}
		for j, r := range a.Recent {
			if err := checkLiveRequest(withApp(r, app), l.Seq); err != nil {
				return fmt.Errorf("app %d request %d: %w", i, j, err)
			}
		}
	}
	for i, r := range l.Events {
		if err := checkLiveRequest(withApp(r, nethist.Request{AppKey: "x", App: "x"}), l.Seq); err != nil {
			return fmt.Errorf("event %d: %w", i, err)
		}
	}
	for i, r := range l.Blocked {
		if !r.Blocked {
			return fmt.Errorf("blocked %d: blocked is not true", i)
		}
		if err := checkLiveRequest(withApp(r.LiveRequest, nethist.Request{AppKey: r.App, App: r.Name}), l.Seq); err != nil {
			return fmt.Errorf("blocked %d: %w", i, err)
		}
	}
	// A helper of an earlier build sends no list: the window gets an empty one.
	if l.Blocked == nil {
		l.Blocked = []netview.BlockedRequest{}
	}
	return nil
}

// checkPage refuses a net_history with any field the window must not get.
func checkPage(p *netview.HistoryPage) error {
	if p.Requests == nil {
		return errors.New("requests is missing")
	}
	if len(p.Requests) > maxHistoryPage {
		return fmt.Errorf("requests holds more than %d entries", maxHistoryPage)
	}
	if err := firstErr(netText("next", p.Next, maxHistoryCursor), nonNeg("dropped_before", p.DroppedBefore),
		nonNeg("unreadable", int64(p.Unreadable))); err != nil {
		return err
	}
	for i, r := range p.Requests {
		if err := checkLiveRequest(withApp(r, nethist.Request{AppKey: "x", App: "x"}), ^uint64(0)); err != nil {
			return fmt.Errorf("request %d: %w", i, err)
		}
	}
	return nil
}

// withApp is the stored form of a request of the wire with the app fields of
// app, so that nethist.Request.Valid checks it as the recorder would.
func withApp(r netview.LiveRequest, app nethist.Request) nethist.Request {
	return nethist.Request{Seq: r.Seq, At: r.At, Ended: r.Ended, AppKey: app.AppKey, App: app.App, BundleID: app.BundleID,
		Path: app.Path, Host: r.Host, IP: r.IP, Port: r.Port, Proto: r.Proto, Direction: r.Direction, Country: r.Country,
		CountryName: r.CountryName, Place: r.Place, Lon: r.Lon, Lat: r.Lat, BytesIn: r.BytesIn, BytesOut: r.BytesOut,
		Blocked: r.Blocked, BlockedBy: r.BlockedBy, BlockedList: r.BlockedList, BlockedRule: r.BlockedRule}
}

// placeholder fills the request fields of app with good values, so that
// Valid checks only the app's own fields.
func placeholder(app nethist.Request) nethist.Request {
	app.Seq, app.At, app.IP, app.Port, app.Proto, app.Direction = 1, 1, "8.8.8.8", 443, "TCP", "outgoing"
	return app
}

// checkLiveRequest is Valid with what the engine adds: an address the window
// may show as a remote one (Valid refuses loopback, private, link-local,
// unspecified and multicast), a host the window may show, and a seq from 1 to
// the reply's.
func checkLiveRequest(r nethist.Request, seq uint64) error {
	if err := r.Valid(); err != nil {
		return errors.New(trimNethist(err.Error()))
	}
	if a, err := netip.ParseAddr(r.IP); err != nil || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() ||
		a.IsUnspecified() || a.IsMulticast() {
		return errors.New("ip is not a remote address")
	}
	if r.Host != "" && !netHost(r.Host) {
		return errors.New("host is not a host name")
	}
	if tooBig(r.Seq, r.BytesIn, r.BytesOut) {
		return errors.New("a number is past what the window can read")
	}
	if r.Seq == 0 || r.Seq > seq {
		return errors.New("seq is 0 or above the reply's seq")
	}
	return nil
}

// tooBig reports a count the window, which reads signed 64-bit numbers, cannot hold.
func tooBig(ns ...uint64) bool {
	for _, n := range ns {
		if n > math.MaxInt64 {
			return true
		}
	}
	return false
}

func trimNethist(s string) string {
	const p = "nethist: invalid request: "
	if len(s) > len(p) && s[:len(p)] == p {
		return s[len(p):]
	}
	return s
}

// histState is the network history of one engine: which way it goes, the
// engine's own recorder, and the app keys of the last net_live sent.
type histState struct {
	// histDir is the folder of the engine's own store; histSource reads the
	// person's own connections and histBytes the socket table. Tests set them.
	histDir    func() (string, error)
	histSource func(ctx context.Context) ([]netview.FlowRow, error)
	histBytes  func() (map[netmon.FlowKey]netmon.Bytes, error)
	histNow    func() time.Time
	histEvery  time.Duration

	histMu sync.Mutex
	// helperAnswered is set when the helper answered a history request; the
	// own recorder is then closed and not started again.
	helperAnswered bool
	own            *ownHistory
	// ownFailed is set when the own store could not be opened: net_live then
	// says not recording, with ownEpoch.
	ownFailed bool
	ownEpoch  string
	// lastKeys are the app keys of the last net_live sent to the window.
	lastKeys map[string]bool
}

// ownHistory is the engine's own recorder and its ticking.
type ownHistory struct {
	store  *nethist.Store
	rec    *nethist.Recorder
	cancel context.CancelFunc
	done   chan struct{}
}

func (s *server) histDefaults() {
	if s.histDir == nil {
		s.histDir = func() (string, error) {
			home, err := s.home()
			if err != nil {
				return "", err
			}
			return filepath.Join(home, "Library", "Application Support", "Preen", "nethist"), nil
		}
	}
	if s.histSource == nil {
		s.histSource = func(ctx context.Context) ([]netview.FlowRow, error) {
			return netview.Flows(ctx, netview.DefaultSource(), false)
		}
	}
	if s.histBytes == nil {
		s.histBytes = netmon.SocketBytes
	}
	if s.histEvery <= 0 {
		s.histEvery = histEvery
	}
	if s.ownEpoch == "" {
		s.ownEpoch = netview.NewEpoch()
	}
}

// ownRecorder gives the engine's own recorder, started on the first call. nil
// when the helper has answered or the store cannot be opened.
func (s *server) ownRecorder() *ownHistory {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	if s.helperAnswered || s.ownFailed {
		return nil
	}
	if s.own != nil {
		return s.own
	}
	if s.ctx.Err() != nil {
		return nil
	}
	dir, err := s.histDir()
	var st *nethist.Store
	if err == nil {
		st, err = nethist.Open(dir, nethist.Options{Now: s.histNow})
	}
	if err != nil {
		s.diag("net_live: the network history cannot be kept: %v", err)
		s.ownFailed = true
		return nil
	}
	o := &ownHistory{store: st, rec: nethist.NewRecorder(st, nethist.RecorderOptions{Now: s.histNow, Epoch: netview.NewEpoch()}),
		done: make(chan struct{})}
	ctx, cancel := context.WithCancel(s.ctx)
	o.cancel = cancel
	s.own = o
	every := s.histEvery
	go func() {
		defer close(o.done)
		t := time.NewTicker(every)
		defer t.Stop()
		for ctx.Err() == nil {
			s.ownTick(ctx, o)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return o
}

// ownTick records the person's own connections once. A failed read skips the
// tick, so that no request ends for it.
func (s *server) ownTick(ctx context.Context, o *ownHistory) {
	rows, err := s.histSource(ctx)
	if err != nil {
		return
	}
	bytes, err := s.histBytes()
	if err != nil {
		bytes = nil
	}
	flows, sizes := netview.ToFlows(rows, bytes, s.net.Geo(), nil)
	o.rec.Tick(flows, sizes)
}

// closeOwn stops the own recorder and stores what is open as ended. With
// helper set it is closed for good.
func (s *server) closeOwn(helper bool) {
	s.histMu.Lock()
	o := s.own
	s.own = nil
	if helper {
		s.helperAnswered = true
	}
	s.histMu.Unlock()
	if o == nil {
		return
	}
	o.cancel()
	<-o.done
	if err := o.rec.Close(); err != nil {
		s.diag("net_live: the network history was not stored in full: %v", err)
	}
	o.store.Close()
}

func (s *server) histHelperAnswered() bool {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	return s.helperAnswered
}

// setKeys keeps the app keys of the net_live sent.
func (s *server) setKeys(l *netview.Live) {
	keys := make(map[string]bool, len(l.Apps))
	for _, a := range l.Apps {
		keys[a.Key] = true
	}
	s.histMu.Lock()
	s.lastKeys = keys
	s.histMu.Unlock()
}

func (s *server) knownKey(k string) bool {
	s.histMu.Lock()
	defer s.histMu.Unlock()
	return s.lastKeys[k]
}

// netLiveEvent answers net_live and net_history_clear.
type netLiveEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	netview.Live
}

// netHistoryEvent answers net_history.
type netHistoryEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	netview.HistoryPage
}

// histRelay asks the helper and waits netRelayWait. relayed is false when the
// helper is not ready; the caller then uses the engine's own.
func (s *server) histRelay(ctx context.Context, op, id string, ev rootCallEvent) (end callEnd, relayed bool) {
	if !s.relay.ready() {
		return callEnd{}, false
	}
	call := s.relayBegin(op, id, ev, netRelayWait, nil, nil)
	select {
	case end = <-call.done:
	case <-ctx.Done():
		s.relayCancel(call)
		s.relayFinish(call, callEnd{code: codeCancelled, msg: "the request was cancelled"})
		end = callEnd{code: codeCancelled}
	case <-s.ctx.Done():
		end = s.relayAwait(ctx, call)
	}
	return end, true
}

// histErr is an error to send in place of an answer.
type histErr struct{ code, msg string }

// histFailure is the error of a relayed history request that failed.
func histFailure(ctx context.Context, base string, end callEnd) histErr {
	switch {
	case ctx.Err() != nil || end.code == codeCancelled:
		return histErr{codeCancelled, "the request was cancelled"}
	case end.code == rcBadReply:
		return histErr{codeBadReply, base + ": " + reasonText(rcBadReply, "")}
	case end.code == codeBadRequest && end.msg != "":
		// The helper refused the request: its words are about the request.
		return histErr{codeBadRequest, end.msg}
	case end.code == "busy":
		return histErr{codeBusy, base + ": " + reasonText("busy", "")}
	}
	// The helper's own words can name a file: they go to the diagnostics
	// only, as the error of a file does in the helper's log.
	return histErr{codeNetFailed, base + ": " + reasonText(end.code, "")}
}

// histJob runs answer on its own goroutine and sends what it gives: an event,
// or a histErr. The job ends before its last event, as every job does.
func (s *server) histJob(id string, answer func() any) {
	go func() {
		defer s.wg.Done()
		out := answer()
		s.finish(id)
		if e, ok := out.(histErr); ok {
			s.sendError(id, e.code, e.msg)
			return
		}
		s.send(out)
	}()
}

// netLive answers net_live: through the helper when it answers, else from the
// engine's own recorder.
func (s *server) netLive(req request) {
	id := req.RequestID
	ctx, ok := s.start(id, req.Type)
	if !ok {
		return
	}
	var after uint64
	if req.After != nil {
		after = *req.After
	}
	s.histJob(id, func() any {
		end, relayed := s.histRelay(ctx, opNetLive, id, rootCallEvent{After: &after})
		if relayed && !end.failed() {
			m, good := end.reply.v.(*hwNetLive)
			if !good {
				return histErr{codeBadReply, histFailedText + ": " + reasonText(rcBadReply, "")}
			}
			s.closeOwn(true)
			s.setKeys(&m.Live)
			return netLiveEvent{Type: opNetLive, RequestID: id, Live: m.Live}
		}
		// A bad reply is refused, never replaced. A helper that answered
		// before and fails now gives an error: the engine does not record
		// beside it.
		if relayed && (end.code == rcBadReply || ctx.Err() != nil || end.code == codeCancelled || s.histHelperAnswered()) {
			if end.code != rcBadReply && ctx.Err() == nil && end.code != codeCancelled {
				s.diag("net_live: %s %s", end.code, end.msg)
			}
			return histFailure(ctx, histFailedText, end)
		}
		if s.histHelperAnswered() {
			return histErr{codeNetFailed, histNoHelperText}
		}
		return s.ownLive(id, after)
	})
}

// ownLive is the answer of the engine's own recorder.
func (s *server) ownLive(id string, after uint64) netLiveEvent {
	var l netview.Live
	if o := s.ownRecorder(); o != nil {
		l = netview.LiveOf(o.rec.Live(after))
	} else {
		l = netview.NotRecording(s.ownEpoch)
	}
	s.setKeys(&l)
	return netLiveEvent{Type: opNetLive, RequestID: id, Live: l}
}

// historyCheck refuses a net_history of the window that the helper would
// refuse too, and an app that the last net_live did not hold.
func (s *server) historyCheck(req request) string {
	if req.App == "" || netText("app", req.App, maxHistoryApp) != nil {
		return fmt.Sprintf("app is 1 to %d bytes of text", maxHistoryApp)
	}
	if req.Before != nil && netText("before", *req.Before, maxHistoryCursor) != nil {
		return fmt.Sprintf("before is at most %d bytes of text", maxHistoryCursor)
	}
	if req.Limit == nil || *req.Limit < 1 || *req.Limit > maxHistoryPage {
		return fmt.Sprintf("limit is 1 to %d", maxHistoryPage)
	}
	if !s.knownKey(req.App) {
		return histUnknownApp
	}
	return ""
}

// netHistory answers net_history: one page of an app's requests, newest first.
func (s *server) netHistory(req request) {
	id := req.RequestID
	ctx, ok := s.start(id, req.Type)
	if !ok {
		return
	}
	if bad := s.historyCheck(req); bad != "" {
		s.finish(id)
		s.sendError(id, codeBadRequest, bad)
		s.wg.Done()
		return
	}
	before := ""
	if req.Before != nil {
		before = *req.Before
	}
	limit := *req.Limit
	s.histJob(id, func() any {
		if s.histHelperAnswered() {
			end, relayed := s.histRelay(ctx, opNetHistory, id, rootCallEvent{App: req.App, Before: &before, Limit: limit})
			if !relayed {
				return histErr{codeNetFailed, histNoHelperText}
			}
			if end.failed() {
				return histFailure(ctx, histFailedText, end)
			}
			m, good := end.reply.v.(*hwNetHistory)
			if !good || len(m.Requests) > limit {
				return histErr{codeBadReply, histFailedText + ": " + reasonText(rcBadReply, "")}
			}
			return netHistoryEvent{Type: opNetHistory, RequestID: id, HistoryPage: m.HistoryPage}
		}
		page := netview.HistoryPage{Requests: []netview.LiveRequest{}}
		if o := s.ownRecorder(); o != nil {
			p, err := o.store.History(req.App, nethist.Cursor(before), limit)
			switch {
			case errors.Is(err, nethist.ErrBadCursor):
				return histErr{codeBadRequest, "the cursor is not valid"}
			case errors.Is(err, nethist.ErrBadLimit), errors.Is(err, nethist.ErrBadApp):
				return histErr{codeBadRequest, "the app or the limit is not valid"}
			case err != nil:
				s.diag("net_history: %v", err)
				return histErr{codeNetFailed, histFailedText}
			}
			page = netview.PageOf(p)
		}
		return netHistoryEvent{Type: opNetHistory, RequestID: id, HistoryPage: page}
	})
}

// netHistoryClear answers net_history_clear: the store removes its own files
// and nothing else; the answer is the empty net_live.
func (s *server) netHistoryClear(req request) {
	id := req.RequestID
	ctx, ok := s.start(id, req.Type)
	if !ok {
		return
	}
	s.histJob(id, func() any {
		if s.histHelperAnswered() {
			end, relayed := s.histRelay(ctx, opNetHistoryClear, id, rootCallEvent{})
			if !relayed {
				return histErr{codeNetFailed, histNoHelperText}
			}
			if end.failed() {
				return histFailure(ctx, histClearText, end)
			}
			m, good := end.reply.v.(*hwNetLive)
			if !good {
				return histErr{codeBadReply, histClearText + ": " + reasonText(rcBadReply, "")}
			}
			s.setKeys(&m.Live)
			return netLiveEvent{Type: opNetLive, RequestID: id, Live: m.Live}
		}
		if o := s.ownRecorder(); o != nil {
			if err := o.rec.Clear(); err != nil {
				s.diag("net_history_clear: %v", err)
				return histErr{codeNetFailed, histClearText}
			}
		}
		return s.ownLive(id, 0)
	})
}
