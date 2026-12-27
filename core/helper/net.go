package helper

import (
	"fmt"
	"net/netip"
	"os"
	"strings"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/netview"
	"github.com/iRavenIO/preen/core/root"
)

// The bounds of a net_snapshot reply.
const (
	// MaxNetRows is the most rows one reply holds; more are cut and the reply
	// says truncated.
	MaxNetRows = 4000
	// MaxNetReplyBytes is the most bytes one reply holds as sent. A larger
	// one keeps half its rows, again, until it fits, and says truncated.
	// The window carries at most 512 KiB of one helper message.
	MaxNetReplyBytes = 512 << 10
	// The longest app name and bundle id, and the longest service name and
	// state, that the engine accepts.
	maxNetNameBytes  = 256
	maxNetShortBytes = 32
)

// netFailedText is the one text of a failed read. The engine's error can hold
// a path; it goes to the helper's log only.
const netFailedText = "the connections could not be read"

// NameSource is where net_snapshot takes host names from: the reader of DNS
// answers and TLS hellos (netmon.Reader). Start begins reading if it does not
// read yet and never blocks; Lookup gives the names held for the addresses.
type NameSource interface {
	Start()
	Lookup([]netip.Addr) map[netip.Addr]string
}

// netRowMsg is one connection. It is written out field by field: no country,
// which the engine works out itself, and a host only when the request asked
// for names and the helper holds one.
type netRowMsg struct {
	App       string `json:"app"`
	BundleID  string `json:"bundle_id,omitempty"`
	AppPath   string `json:"app_path,omitempty"`
	PID       int    `json:"pid"`
	IP        string `json:"ip"`
	Port      uint16 `json:"port"`
	Service   string `json:"service,omitempty"`
	Proto     string `json:"proto"`
	Direction string `json:"direction"`
	State     string `json:"state,omitempty"`
	Host      string `json:"host,omitempty"`
}

type netSnapshotMsg struct {
	head
	Rows      []netRowMsg `json:"rows"`
	Unread    int         `json:"unread"`
	Partial   int         `json:"partial,omitempty"`
	Truncated bool        `json:"truncated,omitempty"`
	LeftOut   int         `json:"left_out,omitempty"`
}

// netSnapshot answers op net_snapshot: the connections of every process. It
// passed the gate of every op (floor, person, administrator) and takes no job
// slot, so it answers while a scan or a run goes on.
func (h *Handler) netSnapshot(c *Conn, p root.Person, req Request) []byte {
	id := req.ID
	rep, err := h.cfg.Engine.NetSnapshot(c.ctx, p)
	if err != nil {
		h.logf("net_snapshot: %v", err)
		return errReply(id, CodeFailed, netFailedText)
	}
	var names NameSource
	if req.Names {
		names = h.cfg.Names
	} else if st, ok := h.cfg.Names.(interface{ Stop() }); ok && !h.keepNames() {
		// "Show host names" is off: the reader ends and its names are dropped
		// now, not when the helper leaves. Stop waits for the read loops, so
		// it does not hold the reply. While the firewall needs names the
		// reader stays on for it; the reply still carries no host.
		go st.Stop()
	}
	return netSnapshotReply(id, rep, names)
}

// keepNames says whether the firewall needs the reader to stay on.
func (h *Handler) keepNames() bool {
	return h.cfg.KeepNames != nil && h.cfg.KeepNames()
}

func (h *Handler) logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	if h.cfg.Log != nil {
		h.cfg.Log(line)
		return
	}
	fmt.Fprintln(os.Stderr, "preen-helper:", line)
}

// netSnapshotReply makes the reply within MaxNetRows and MaxNetReplyBytes. A
// row whose address does not parse is left out: the engine would refuse the
// whole reply for it. With names, the reader is started and each row that is
// not listening gets the name held for its address, if that name is one the
// engine accepts.
func netSnapshotReply(id string, rep netview.Report, names NameSource) []byte {
	m := netSnapshotMsg{head: head{ID: id, Type: OpNetSnapshot}, Rows: []netRowMsg{}, Unread: max(rep.Unread, 0),
		Partial: max(rep.Partial, 0), Truncated: rep.Truncated}
	for _, r := range rep.Rows {
		if _, err := netip.ParseAddr(r.IP); err != nil || r.PID <= 0 {
			continue
		}
		if len(m.Rows) == MaxNetRows {
			m.Truncated = true
			break
		}
		m.Rows = append(m.Rows, netRowOf(r))
	}
	if names != nil {
		fillHosts(m.Rows, names)
	}
	// Every row of the report that the reply does not hold is left out.
	leftOut := func() int { return max(rep.LeftOut, 0) + len(rep.Rows) - len(m.Rows) }
	m.LeftOut = leftOut()
	out := marshal(m)
	for len(out) > MaxNetReplyBytes {
		m.Rows = m.Rows[:len(m.Rows)/2]
		m.Truncated = true
		m.LeftOut = leftOut()
		out = marshal(m)
	}
	return out
}

// netClip is clipTo that also turns the C1 control characters into spaces,
// as the engine refuses any control character.
func netClip(s string, n int) string {
	return clipTo(strings.Map(func(r rune) rune {
		if datafile.DropsRune(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "?")), n)
}

func netRowOf(r netview.Row) netRowMsg {
	app := netClip(r.App, maxNetNameBytes)
	if app == "" {
		app = fmt.Sprintf("process %d", r.PID)
	}
	path := ""
	if netview.ValidAppPath(r.AppPath) {
		path = r.AppPath
	}
	return netRowMsg{AppPath: path, App: app, BundleID: netClip(r.BundleID, maxNetNameBytes), PID: r.PID, IP: r.IP, Port: r.Port,
		Service: netClip(r.Service, maxNetShortBytes), Proto: r.Proto, Direction: r.Direction, State: netClip(r.State, maxNetShortBytes)}
}

// fillHosts sets host on each row that is not listening, from one lookup of
// their addresses.
func fillHosts(rows []netRowMsg, names NameSource) {
	names.Start()
	var ips []netip.Addr
	seen := map[netip.Addr]bool{}
	for _, r := range rows {
		a, err := netip.ParseAddr(r.IP)
		if err != nil || r.Direction == "listening" || seen[a] {
			continue
		}
		seen[a] = true
		ips = append(ips, a)
	}
	if len(ips) == 0 {
		return
	}
	got := names.Lookup(ips)
	for i := range rows {
		if rows[i].Direction == "listening" {
			continue
		}
		a, err := netip.ParseAddr(rows[i].IP)
		if err != nil {
			continue
		}
		if h := got[a]; netHostOK(h) {
			rows[i].Host = h
		}
	}
}

// netHostOK is the engine's check of a host: at most 253 bytes, lower case,
// labels of 1 to 63 letters, digits, '-' or '_', at least one dot, and not an
// address. A name that fails it is left out rather than sent, as the engine
// would refuse the whole reply for it.
func netHostOK(s string) bool {
	if s == "" || len(s) > 253 || !strings.Contains(s, ".") {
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
