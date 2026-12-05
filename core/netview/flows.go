package netview

import (
	"context"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"gitlab.com/koushamad/preen/core/nethist"
	"gitlab.com/koushamad/preen/core/netmon"
)

// FlowRow is one connection to a remote address with what the history needs
// besides Row: the two ends of the socket, the process's user and program, and
// the app bundle that holds it. It is never sent as it is.
type FlowRow struct {
	Row
	// UID is the user the process runs as.
	UID uint32
	// Exe is the path of the process's program; "" when unknown.
	Exe string
	// BundlePath is the .app that holds the process; "" when it is in none.
	BundlePath string
	// Local and Remote are the socket's two ends, as netmon.KeyOf gives them.
	Local, Remote netip.AddrPort
}

// Flows reads the connections to a remote address now: of every process when
// all is set, else of the source's user only. A listening socket and one with
// no remote end are left out. It reads only.
func Flows(ctx context.Context, src Source, all bool) ([]FlowRow, error) {
	keep := func(uint32) bool { return true }
	if !all {
		uid := src.UID()
		keep = func(u uint32) bool { return u == uid }
	}
	conns, _, err := collect(ctx, src, keep)
	if err != nil {
		return nil, err
	}
	out := []FlowRow{}
	for _, c := range conns {
		if c.conn.State == "listen" || !c.conn.RemoteIP.IsValid() || c.conn.RemoteIP.IsUnspecified() || c.conn.RemotePort == 0 {
			continue
		}
		k := netmon.KeyOf(c.conn)
		out = append(out, FlowRow{Row: makeNetRow(c.conn, c.owner, c.incoming), UID: c.proc.UID, Exe: c.proc.Exe,
			BundlePath: c.owner.BundlePath, Local: k.Local, Remote: k.Remote})
	}
	return out, nil
}

// The limits of the texts of a flow, as nethist.Request.Valid keeps them.
const (
	flowText = 255
	flowPath = 1024
)

// selfUID is the user this program runs as. A variable so that a test can
// stand for root; nothing else changes it.
var selfUID = func() uint32 { return uint32(os.Geteuid()) }

// ToFlows turns flow rows into the recorder's flows. The app's key is its
// bundle id, else "path:" and the program's path, else "name:" and its name.
// The country comes from g's table. When g's city table knows the address and
// the city has a point, the point is the city's and Place its name; else the
// point is the country's label point from g's map and Place is empty. host
// gives the name of an address, "" when none; it may be nil.
//
// sizes is false when bytes is nil (the socket table could not be read), when
// there are flows and bytes holds none of them, and when there are flows of
// another user than this program's and bytes holds none of those: the system
// then did not show those sockets, so their sizes would read as 0.
func ToFlows(rows []FlowRow, bytes map[netmon.FlowKey]netmon.Bytes, g Geo, host func(ip string) string) ([]nethist.Flow, bool) {
	self := selfUID()
	out := make([]nethist.Flow, 0, len(rows))
	matched, others, othersMatched := 0, 0, 0
	for _, r := range rows {
		if r.Direction != "outgoing" && r.Direction != "incoming" {
			continue
		}
		if !r.Remote.IsValid() || r.Remote.Port() == 0 {
			continue
		}
		f := nethist.Flow{PID: r.PID, Proto: strings.ToUpper(r.Proto), Local: r.Local, Remote: r.Remote, Direction: r.Direction}
		f.Connecting = f.Proto == "TCP" && r.State == "syn-sent"
		f.App = cleanText(r.App, flowText)
		if f.App == "" {
			f.App = "process " + strconv.Itoa(r.PID)
		}
		f.BundleID = bundleIDText(r.BundleID)
		if p := cleanText(r.BundlePath, flowPath); p == r.BundlePath {
			f.Path = p
		}
		f.AppKey = appKey(f.BundleID, r.Exe, f.App)
		ip := r.Remote.Addr().Unmap()
		if host != nil {
			f.Host = host(ip.String())
		}
		if g.Table != nil {
			if code, ok := g.Table.Lookup(ip); ok {
				f.Country = code
				if g.World != nil {
					if c, ok := g.World.Country(code); ok {
						f.CountryName = cleanText(c.Name, flowText)
						lon, lat := float64(c.Dot.Lon)/100, float64(c.Dot.Lat)/100
						f.Lon, f.Lat = &lon, &lat
					}
				}
				if name, lon, lat, ok := g.CityPoint(ip); ok {
					f.Place = cleanText(name, flowText)
					f.Lon, f.Lat = &lon, &lat
				}
			}
		}
		other := r.UID != self
		if other {
			others++
		}
		if b, ok := bytes[netmon.FlowKey{Proto: strings.ToLower(r.Proto), Local: r.Local, Remote: r.Remote}]; ok {
			f.BytesIn, f.BytesOut = b.In, b.Out
			matched++
			if other {
				othersMatched++
			}
		}
		out = append(out, f)
	}
	sizes := bytes != nil
	if len(out) > 0 && matched == 0 {
		sizes = false
	}
	if others > 0 && othersMatched == 0 {
		sizes = false
	}
	return out, sizes
}

// appKey is the key of an app in the history: the bundle id, else "path:" and
// the program's path, else "name:" and the name. A key longer than the history
// keeps falls to the next kind.
func appKey(bundleID, exe, name string) string {
	if bundleID != "" {
		return bundleID
	}
	if exe != "" && cleanText(exe, flowPath) == exe && len("path:")+len(exe) <= flowText {
		return "path:" + exe
	}
	return "name:" + cleanText(name, flowText-len("name:"))
}

// bundleIDText is the bundle id when it has the shape of one: 1 to 255 bytes
// of letters, digits, '.', '-' and '_'. Anything else is no bundle id.
func bundleIDText(s string) string {
	if s == "" || len(s) > flowText {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return ""
		}
	}
	return s
}

// cleanText makes s valid text without control characters (each becomes a
// space) and cuts it to at most max bytes on a character boundary.
func cleanText(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
