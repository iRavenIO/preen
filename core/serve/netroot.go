package serve

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/netview"
)

// The helper's net_snapshot: the connections of every
// process. The helper says no country; the engine looks the countries up
// itself. Host names come from the helper only when the request asked for
// them (section 10). Any failure of the helper falls back to the person's own
// connections, never to an error.

// netRelayWait is how long the helper has to answer. Tests shorten it.
var netRelayWait = 5 * time.Second

const (
	opNetSnapshot = "net_snapshot"
	// The bounds of the helper's reply, as the helper keeps them.
	maxNetReply     = 1 << 20
	maxNetRows      = 4000
	maxNetNameBytes = 256
	maxNetShort     = 32
)

func init() { replyTypes[opNetSnapshot] = []string{"net_snapshot"} }

// netRelaying holds the servers that wait for a net_snapshot of the helper:
// one relayed call at a time per server.
var netRelaying sync.Map // *server -> struct{}

type hwNetRow struct {
	App       string `json:"app"`
	BundleID  string `json:"bundle_id"`
	AppPath   string `json:"app_path,omitempty"`
	PID       int    `json:"pid"`
	IP        string `json:"ip"`
	Port      uint16 `json:"port"`
	Service   string `json:"service"`
	Proto     string `json:"proto"`
	Direction string `json:"direction"`
	State     string `json:"state"`
	Host      string `json:"host"`
}

type hwNetSnapshot struct {
	hwHead
	Rows      []hwNetRow `json:"rows"`
	Unread    int        `json:"unread"`
	Partial   int        `json:"partial"`
	Truncated bool       `json:"truncated"`
	LeftOut   int        `json:"left_out"`
}

func (m *hwNetSnapshot) check() error {
	if err := firstErr(m.hwHead.check(), nonNeg("unread", int64(m.Unread)), nonNeg("partial", int64(m.Partial)), nonNeg("left_out", int64(m.LeftOut))); err != nil {
		return err
	}
	if m.Rows == nil {
		return errors.New("rows is missing")
	}
	if len(m.Rows) > maxNetRows {
		return fmt.Errorf("rows holds more than %d entries", maxNetRows)
	}
	for i := range m.Rows {
		if err := m.Rows[i].check(); err != nil {
			return fmt.Errorf("row %d: %w", i, err)
		}
	}
	return nil
}

func (r *hwNetRow) check() error {
	if _, err := netip.ParseAddr(r.IP); err != nil {
		return errors.New("ip is not an address")
	}
	if r.Proto != "TCP" && r.Proto != "UDP" {
		return errors.New("proto is not TCP or UDP")
	}
	switch r.Direction {
	case "outgoing", "incoming", "listening":
	default:
		return errors.New("direction is not one of outgoing, incoming, listening")
	}
	if len(r.State) > maxNetShort {
		return fmt.Errorf("state is over %d bytes", maxNetShort)
	}
	for _, c := range r.State {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return errors.New("state has a character a state does not have")
		}
	}
	if r.PID <= 0 {
		return errors.New("pid is not above 0")
	}
	if r.App == "" {
		return errors.New("app is missing")
	}
	if r.AppPath != "" && !netview.ValidAppPath(r.AppPath) {
		return errors.New("app_path is not the path of an app")
	}
	if r.Host != "" {
		if r.Direction == "listening" {
			return errors.New("a listening row has a host")
		}
		if !netHost(r.Host) {
			return errors.New("host is not a host name")
		}
	}
	return firstErr(netText("app", r.App, maxNetNameBytes), netText("bundle_id", r.BundleID, maxNetNameBytes),
		netText("service", r.Service, maxNetShort))
}

// netHost says whether s is a host name the window may show: at most 253
// bytes, lower case, dot-separated labels of 1 to 63 letters, digits, '-' or
// '_', at least one dot, and not an address.
func netHost(s string) bool {
	if len(s) > 253 || !strings.Contains(s, ".") {
		return false
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return false
	}
	for _, l := range strings.Split(s, ".") {
		if len(l) < 1 || len(l) > 63 {
			return false
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

// netText refuses a string over max bytes, of invalid text or with a control
// character.
func netText(name, s string, max int) error {
	if len(s) > max {
		return fmt.Errorf("%s is over %d bytes", name, max)
	}
	if !utf8.ValidString(s) {
		return fmt.Errorf("%s is not valid text", name)
	}
	if !datafile.IsCleanText(s) {
		return fmt.Errorf("%s has a control or format character", name)
	}
	return nil
}

// helperNet asks the helper for every process's connections, with host names
// when names is set. ok is false when the helper is not ready, another
// relayed snapshot waits, or the call failed; the caller then reads the
// person's own. A failure of a call that was tried writes one line to the
// diagnostics.
func (s *server) helperNet(ctx context.Context, id string, names bool) (rep netview.Report, ok bool) {
	if !s.relay.ready() {
		return netview.Report{}, false
	}
	if _, busy := netRelaying.LoadOrStore(s, struct{}{}); busy {
		return netview.Report{}, false
	}
	defer netRelaying.Delete(s)
	call := s.relayBegin(opNetSnapshot, id, rootCallEvent{Names: names}, netRelayWait, nil, nil)
	// The wait is its own: after a cancel relayAwait would give a silent helper
	// 30 more seconds, and the read holds no job at the helper to stop.
	var end callEnd
	select {
	case end = <-call.done:
	case <-ctx.Done():
		s.relayCancel(call)
		s.relayFinish(call, callEnd{code: codeCancelled, msg: "the request was cancelled"})
		return netview.Report{}, false
	case <-s.ctx.Done():
		end = s.relayAwait(ctx, call)
	}
	if ctx.Err() != nil {
		return netview.Report{}, false
	}
	if end.failed() {
		s.diag("net_snapshot: the helper did not give the connections (%s), showing your own", end.code)
		return netview.Report{}, false
	}
	m, good := end.reply.v.(*hwNetSnapshot)
	if !good {
		s.diag("net_snapshot: the helper's reply was not a net_snapshot, showing your own")
		return netview.Report{}, false
	}
	if !names {
		for i := range m.Rows {
			if m.Rows[i].Host != "" {
				s.diag("net_snapshot: the helper did not give the connections (%s), showing your own", codeBadReply)
				return netview.Report{}, false
			}
		}
	}
	return s.netReportOf(m), true
}

// netReportOf makes the window's report of a checked reply. The countries are
// the engine's own lookup; the notes say what the geo data is and never ask
// for the helper.
func (s *server) netReportOf(m *hwNetSnapshot) netview.Report {
	g := s.net.Geo()
	rep := netview.Report{Rows: make([]netview.Row, 0, len(m.Rows)), GeoData: g.Table != nil, Helper: true,
		Unread: m.Unread, Partial: m.Partial, Truncated: m.Truncated, LeftOut: m.LeftOut, Notes: []string{}}
	for _, r := range m.Rows {
		rep.Rows = append(rep.Rows, netview.Row{App: r.App, BundleID: r.BundleID, AppPath: r.AppPath, PID: r.PID, IP: r.IP, Port: r.Port,
			Service: r.Service, Proto: r.Proto, Direction: r.Direction, State: r.State, Host: r.Host})
	}
	netview.FillGeo(rep.Rows, g)
	if g.Table != nil {
		rep.Notes = append(rep.Notes, netview.LicenceLine)
	} else {
		rep.Notes = append(rep.Notes, netview.NoGeoLine)
	}
	return rep
}
