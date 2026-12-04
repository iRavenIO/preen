package helper

import (
	"fmt"
	"net/netip"
	"os"
	"strings"
	"unicode"

	"gitlab.com/koushamad/preen/core/netview"
	"gitlab.com/koushamad/preen/core/root"
)

// The bounds of a net_snapshot reply (phase 3, section 9).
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

// netRowMsg is one connection. It is written out field by field: no host name
// and no country, which the engine works out itself.
type netRowMsg struct {
	App       string `json:"app"`
	BundleID  string `json:"bundle_id,omitempty"`
	PID       int    `json:"pid"`
	IP        string `json:"ip"`
	Port      uint16 `json:"port"`
	Service   string `json:"service,omitempty"`
	Proto     string `json:"proto"`
	Direction string `json:"direction"`
	State     string `json:"state,omitempty"`
}

type netSnapshotMsg struct {
	head
	Rows      []netRowMsg `json:"rows"`
	Unread    int         `json:"unread"`
	Partial   int         `json:"partial,omitempty"`
	Truncated bool        `json:"truncated,omitempty"`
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
	return netSnapshotReply(id, rep)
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
// whole reply for it.
func netSnapshotReply(id string, rep netview.Report) []byte {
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
	out := marshal(m)
	for len(out) > MaxNetReplyBytes {
		m.Rows = m.Rows[:len(m.Rows)/2]
		m.Truncated = true
		out = marshal(m)
	}
	return out
}

// netClip is clipTo that also turns the C1 control characters into spaces,
// as the engine refuses any control character.
func netClip(s string, n int) string {
	return clipTo(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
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
	return netRowMsg{App: app, BundleID: netClip(r.BundleID, maxNetNameBytes), PID: r.PID, IP: r.IP, Port: r.Port,
		Service: netClip(r.Service, maxNetShortBytes), Proto: r.Proto, Direction: r.Direction, State: netClip(r.State, maxNetShortBytes)}
}
