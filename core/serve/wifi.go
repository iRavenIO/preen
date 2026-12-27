package serve

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/iRavenIO/preen/core/wallclock"
	"github.com/iRavenIO/preen/core/wifi"
)

// The remembered Wi-Fi networks. serve reads the list as the person; forgetting
// is the helper's op wifi_forget. As for every root op, the window proves who
// the person is before it sends the request. No network name goes into a log,
// a record or the text of an error.

const (
	opWifiForget = "wifi_forget"

	// wifiLife is how long the ids of a list can be used.
	wifiLife = 15 * time.Minute

	codeWifiFailed  = "wifi-failed"
	codeUnknownList = "unknown-network"
	// codeWifiRefused is a helper that ran nothing: the ids stay usable.
	codeWifiRefused = "wifi-refused"
)

// The words shown to the person.
const (
	wifiInUseUnknown = "Preen cannot see which network this Mac is on. If you forget it, the Mac goes offline."
	wifiNone         = "This Mac has no Wi-Fi."
	wifiStillThere   = "It is still there. It may have come back from iCloud or from a profile of an organization."
	wifiStopped      = "It is still there."
	wifiHelperBusy   = "The helper is busy with another job. Nothing was forgotten."
	wifiRefused      = "The helper could not forget the networks. Nothing was forgotten."
	wifiOldHelper    = "The helper is older than this Preen and cannot forget networks."
	wifiLost         = "The answer of the helper was lost, so some networks may be forgotten. List them again."
)

// wifiSnapshot is one list the window got: the exact names behind its ids.
type wifiSnapshot struct {
	made   time.Time
	device string
	rows   map[string]wifiRow
}

type wifiRow struct {
	name, shown string
	selectable  bool
}

type wifiNetworkBody struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Selectable bool   `json:"selectable"`
	Reason     string `json:"reason"`
	// Current is yes, no or unknown.
	Current string `json:"current"`
}

type wifiListEvent struct {
	Type      string            `json:"type"`
	RequestID string            `json:"request_id"`
	Device    string            `json:"device"`
	Networks  []wifiNetworkBody `json:"networks"`
	Note      string            `json:"note"`
}

type wifiResultBody struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	State   string `json:"state"`
	Message string `json:"message"`
}

type wifiForgetDoneEvent struct {
	Type      string           `json:"type"`
	RequestID string           `json:"request_id"`
	Results   []wifiResultBody `json:"results"`
}

// hwWifiForgetDone is the helper's wifi_forget_done.
type hwWifiForgetDone struct {
	hwHead
	States []string `json:"states"`
}

func (m *hwWifiForgetDone) check() error {
	if len(m.States) > wifi.MaxPick {
		return fmt.Errorf("wifi_forget has too many states")
	}
	for _, s := range m.States {
		switch s {
		case wifi.StateGone, wifi.StateStillHere, wifi.StateNotListed, wifi.StateInUse, wifi.StateUnknown:
		default:
			return fmt.Errorf("wifi_forget has a state that is not one")
		}
	}
	return m.hwHead.check()
}

// wifiList answers wifi_list. The new list replaces the one before.
func (s *server) wifiList(req request) {
	id := req.RequestID
	ctx, ok := s.start(id, "wifi_list")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		defer s.finish(id)
		ev, snap, err := s.readWifi(ctx)
		if err != nil {
			if ctx.Err() != nil {
				s.sendError(id, codeCancelled, "the request was cancelled")
				return
			}
			s.sendError(id, codeWifiFailed, "the Wi-Fi networks could not be read: "+err.Error())
			return
		}
		ev.Type, ev.RequestID = "wifi_list", id
		s.wifiMu.Lock()
		s.wifiLast = snap
		s.wifiMu.Unlock()
		s.send(ev)
	}()
}

func (s *server) readWifi(ctx context.Context) (wifiListEvent, *wifiSnapshot, error) {
	ev := wifiListEvent{Networks: []wifiNetworkBody{}}
	device, err := wifi.Device(ctx)
	if errors.Is(err, wifi.ErrNoWifi) {
		ev.Note = wifiNone
		return ev, nil, nil
	}
	if err != nil {
		return ev, nil, err
	}
	names, err := wifi.List(ctx, device)
	if err != nil {
		return ev, nil, err
	}
	// Random, so that an id of another session or list is never one of this.
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return ev, nil, err
	}
	current, known := wifi.Current(ctx, device)
	if !known {
		ev.Note = wifiInUseUnknown
	}
	snap := &wifiSnapshot{made: s.now(), device: device, rows: map[string]wifiRow{}}
	ev.Device = device
	for i, n := range names {
		b := wifiNetworkBody{ID: fmt.Sprintf("w%s-%d", hex.EncodeToString(nonce[:]), i), Name: wifi.Shown(n),
			Reason: wifi.Check(n), Current: "unknown"}
		if known {
			b.Current = "no"
			if n == current {
				b.Current, b.Reason = "yes", "this Mac is on this network"
			}
		}
		b.Selectable = b.Reason == ""
		ev.Networks = append(ev.Networks, b)
		snap.rows[b.ID] = wifiRow{name: n, shown: b.Name, selectable: b.Selectable}
	}
	return ev, snap, nil
}

// takeWifi gives the rows of the ids and uses the list up. A request that is
// refused leaves it.
func (s *server) takeWifi(ids []string) (string, []wifiRow, string, string) {
	s.wifiMu.Lock()
	defer s.wifiMu.Unlock()
	l := s.wifiLast
	if l == nil || wallclock.Stale(s.now(), l.made, wifiLife-1) {
		return "", nil, codeUnknownList, "there is no current list of networks: list them again"
	}
	if len(ids) == 0 || len(ids) > wifi.MaxPick {
		return "", nil, codeBadRequest, fmt.Sprintf("wifi_forget takes 1 to %d items", wifi.MaxPick)
	}
	rows := make([]wifiRow, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		row, ok := l.rows[id]
		switch {
		case !ok:
			return "", nil, codeUnknownList, "a network is not one of the last list"
		case !row.selectable || seen[id]:
			return "", nil, codeBadRequest, "a network cannot be picked or is named twice"
		}
		seen[id] = true
		rows = append(rows, row)
	}
	s.wifiLast = nil
	return l.device, rows, "", ""
}

// giveBackWifi makes a used list usable again, when nothing was run and no newer
// list has taken its place.
func (s *server) giveBackWifi(l *wifiSnapshot) {
	s.wifiMu.Lock()
	defer s.wifiMu.Unlock()
	if s.wifiLast == nil {
		s.wifiLast = l
	}
}

// wifiForget relays wifi_forget to the helper with the exact names. serve never
// removes a network itself.
func (s *server) wifiForget(req request) {
	id := req.RequestID
	ctx, ok := s.start(id, "wifi_forget")
	if !ok {
		return
	}
	fail := func(code, msg string) {
		s.finish(id)
		s.sendError(id, code, msg)
	}
	// Asked before the list is used up, so that it can be tried again.
	if !s.relay.ready() {
		defer s.wg.Done()
		fail(rcNoHelper, "the helper is not available")
		return
	}
	s.wifiMu.Lock()
	list := s.wifiLast
	s.wifiMu.Unlock()
	device, rows, code, msg := s.takeWifi(req.Items)
	if code != "" {
		defer s.wg.Done()
		fail(code, msg)
		return
	}
	go func() {
		defer s.wg.Done()
		names := make([]string, len(rows))
		for i, r := range rows {
			names[i] = base64.StdEncoding.EncodeToString([]byte(r.name))
		}
		// Up to 100 removals of 10 seconds each need more than a run does.
		var call *rcall
		var end callEnd
		// A cancel that came before anything was sent sends nothing.
		if ctx.Err() == nil {
			call = s.relayBegin(opWifiForget, id, rootCallEvent{Device: device, Networks: names}, 2*s.relay.runWait, nil, nil)
			// The removal that runs when a cancel comes is left to end.
			call.cancelWait = s.relay.changeWait
			end = s.relayAwait(ctx, call)
		}
		stopped := ctx.Err() != nil
		s.finish(id)
		states := make([]string, len(rows))
		for i := range states {
			states[i] = wifi.StateStillHere
		}
		if call != nil && end.failed() {
			switch {
			// A helper that does not know the op or its fields says bad-request.
			case end.code == codeBadRequest:
				s.sendError(id, codeWifiFailed, wifiOldHelper)
				return
			case call.id != "" && resetMayHaveRun(end.code):
				s.sendError(id, codeWifiFailed, wifiLost)
				return
			case end.code == codeBusy:
				s.giveBackWifi(list)
				s.sendError(id, codeBusy, wifiHelperBusy)
				return
			case call.id == "":
				s.giveBackWifi(list)
				s.sendError(id, rcNoHelper, "the helper is not available")
				return
			// The helper refused because of the cancel, before it ran anything.
			case stopped:
				call = nil
			default:
				s.diag("wifi_forget: helper: %s %s", end.code, end.msg)
				s.giveBackWifi(list)
				s.sendError(id, codeWifiRefused, wifiRefused)
				return
			}
		}
		if call != nil {
			m := end.reply.v.(*hwWifiForgetDone)
			if len(m.States) != len(rows) {
				s.sendError(id, codeBadReply, wifiLost)
				return
			}
			states = m.States
		}
		ev := wifiForgetDoneEvent{Type: "wifi_forget_done", RequestID: id, Results: []wifiResultBody{}}
		for i, r := range rows {
			b := wifiResultBody{ID: req.Items[i], Name: r.shown, State: states[i]}
			switch b.State {
			case wifi.StateStillHere:
				b.Message = wifiStillThere
				// After a stop it may only not have been reached.
				if stopped {
					b.Message = wifiStopped
				}
			case wifi.StateNotListed:
				b.Message = "It was not in the list any more."
			case wifi.StateInUse:
				b.Message = "This Mac is on this network, so it was kept."
			case wifi.StateUnknown:
				b.Message = "The list could not be read again. List the networks to see."
			}
			ev.Results = append(ev.Results, b)
		}
		s.send(ev)
	}()
}
