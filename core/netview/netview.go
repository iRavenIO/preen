// Package netview builds the list of network connections of the person's own
// apps: one row per connection, with the app, the address, the country, the
// port and its service, the protocol and the direction. `preen net` and
// `preen serve` share it. It reads only and changes nothing on the Mac.
package netview

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/geo"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/netmon"
)

const (
	LicenceLine = "IP geolocation by DB-IP (db-ip.com), CC BY 4.0."
	HelperLine  = "Install the helper to see every app and the names of the hosts."
	NoGeoLine   = "No IP geolocation data is installed, so countries are not shown."
)

// Geo is the country table, the map, the city table and the country shapes;
// any of them may be nil.
type Geo struct {
	Table *geo.Table
	World *geo.Map
	// City is read through a read-only memory map that stays open while the
	// program lives.
	City   *geo.Cities
	Shapes *geo.Shapes
}

// LoadGeo loads the country table and the map from the installed data files.
// A file that is missing or unusable leaves its field nil.
func LoadGeo(version string) Geo { return loadGeo(defaultPlaces(false), true, version) }

// LoadRootGeo is LoadGeo from root's places only, for the helper.
func LoadRootGeo(version string) Geo { return loadGeo(defaultPlaces(true), true, version) }

// LoadRootGeoNoCity is LoadRootGeo without the city table, for the helper,
// which keeps that table in a watch of its own.
func LoadRootGeoNoCity(version string) Geo { return loadGeo(defaultPlaces(true), false, version) }

// LoadGeoNoCity is LoadRootGeoNoCity from the places given.
func LoadGeoNoCity(places func(kind string) datafile.Places, version string) Geo {
	return loadGeo(places, false, version)
}

func defaultPlaces(asRoot bool) func(string) datafile.Places {
	return func(kind string) datafile.Places { return datafile.DefaultPlaces(kind, asRoot) }
}

func loadGeo(places func(kind string) datafile.Places, cities bool, version string) Geo {
	var g Geo
	if l, err := datafile.LoadSpec(places(datafile.GeoIPKind), datafile.GeoIPKind, version); err == nil {
		g.Table, _ = geo.ParseGeoIP(l.Raw)
	}
	if l, err := datafile.LoadSpec(places(datafile.GeoMapKind), datafile.GeoMapKind, version); err == nil {
		g.World, _ = geo.ParseGeoMap(l.Raw)
	}
	if l, err := datafile.LoadSpec(places(datafile.GeoShapesKind), datafile.GeoShapesKind, version); err == nil {
		g.Shapes, _ = geo.ParseShapes(l.Raw)
	}
	if !cities {
		return g
	}
	if c, _, err := datafile.LoadCities(places(datafile.GeoCityKind), version); err == nil {
		g.City = c // the map stays open with the table
	}
	return g
}

// CityPoint gives the city of an address when g's city table knows it and the
// city has a point: its name and its point in degrees.
func (g Geo) CityPoint(ip netip.Addr) (name string, lon, lat float64, ok bool) {
	if g.City == nil {
		return "", 0, 0, false
	}
	c, found := g.City.Lookup(ip)
	if !found || !c.HasPoint {
		return "", 0, 0, false
	}
	return c.Name, c.Lon, c.Lat, true
}

// Row is one connection of one app.
type Row struct {
	App      string `json:"app"`
	BundleID string `json:"bundle_id,omitempty"`
	// AppPath is the outermost .app bundle of the process, for its icon only;
	// it is never opened or run.
	AppPath string `json:"app_path,omitempty"`
	PID     int    `json:"pid"`
	// Host is empty until the helper supplies names.
	Host        string `json:"host,omitempty"`
	IP          string `json:"ip"`
	Country     string `json:"country,omitempty"`
	CountryName string `json:"country_name,omitempty"`
	// Place is the city of the address, when the city table knows it and the
	// city has a point.
	Place     string `json:"place,omitempty"`
	Port      uint16 `json:"port"`
	Service   string `json:"service,omitempty"`
	Proto     string `json:"proto"`
	Direction string `json:"direction"`
	State     string `json:"state,omitempty"`
}

// Report is the connections now, with what limits the list.
type Report struct {
	Rows      []Row `json:"rows"`
	GeoData   bool  `json:"geo_data"`
	Helper    bool  `json:"helper"`
	Unread    int   `json:"unread"`
	Truncated bool  `json:"truncated,omitempty"`
	// LeftOut counts the connections that Rows does not hold, as far as they
	// were seen; len(Rows) is the number kept.
	LeftOut int `json:"left_out,omitempty"`
	// Partial counts processes that hold more open files than are read.
	Partial int      `json:"partial,omitempty"`
	Notes   []string `json:"notes"`
}

// Source is where the facts come from. Tests replace the fields.
type Source struct {
	// Processes names the person's processes and their apps, as the Memory
	// screen does.
	Processes func(ctx context.Context) (*memory.Snapshot, error)
	// Sockets lists the sockets of the given processes.
	Sockets func(pids []int) (netmon.Result, error)
	// UID is the user whose processes are shown.
	UID func() uint32
}

// DefaultSource reads the real process list and sockets of the user the
// program runs as.
func DefaultSource() Source {
	return Source{
		Processes: func(ctx context.Context) (*memory.Snapshot, error) { return memory.Take(ctx) },
		Sockets:   netmon.SnapshotInfo,
		UID:       func() uint32 { return uint32(os.Getuid()) },
	}
}

// Take reads the processes of the source's user and their sockets and builds
// the report, with countries from g.
func Take(ctx context.Context, src Source, g Geo) (Report, error) {
	uid := src.UID()
	rep, err := take(ctx, src, func(u uint32) bool { return u == uid }) // only the caller's own, also under sudo
	if err != nil {
		return Report{}, err
	}
	FillGeo(rep.Rows, g)
	rep.GeoData = g.Table != nil
	if g.Table != nil {
		rep.Notes = append(rep.Notes, LicenceLine)
	} else {
		rep.Notes = append(rep.Notes, NoGeoLine)
	}
	rep.Notes = append(rep.Notes, HelperLine)
	return rep, nil
}

// TakeAll reads every process and its sockets, whatever its user. It is the
// root helper's view: rows have no country, GeoData is false and there are no
// notes; the engine that shows the list adds them.
func TakeAll(ctx context.Context, src Source) (Report, error) {
	return take(ctx, src, func(uint32) bool { return true })
}

// take builds the rows of the processes whose user passes keep.
func take(ctx context.Context, src Source, keep func(uid uint32) bool) (Report, error) {
	conns, res, err := collect(ctx, src, keep)
	if err != nil {
		return Report{}, err
	}
	rep := Report{Rows: []Row{}, Unread: res.Unread, Truncated: res.Truncated, LeftOut: res.LeftOut, Partial: res.PartialPIDs, Notes: []string{}}
	for _, c := range conns {
		rep.Rows = append(rep.Rows, makeNetRow(c.conn, c.owner, c.incoming))
	}
	sortNetRows(rep.Rows)
	return rep, nil
}

// ownedConn is one socket with the app and the process that hold it.
type ownedConn struct {
	conn     netmon.Conn
	owner    *memory.Row
	proc     memory.ProcRef
	incoming bool
}

// collect reads the processes whose user passes keep and their sockets, and
// gives each socket with its owner, in the order of the socket list.
func collect(ctx context.Context, src Source, keep func(uid uint32) bool) ([]ownedConn, netmon.Result, error) {
	snap, err := src.Processes(ctx)
	if err != nil {
		return nil, netmon.Result{}, fmt.Errorf("cannot read the process list: %w", err)
	}
	type owner struct {
		row  *memory.Row
		proc memory.ProcRef
	}
	byPID := map[int]owner{}
	var pids []int
	for i := range snap.Rows {
		for _, p := range snap.Rows[i].PIDs {
			if !keep(p.UID) {
				continue
			}
			if _, dup := byPID[p.PID]; !dup {
				byPID[p.PID] = owner{row: &snap.Rows[i], proc: p}
				pids = append(pids, p.PID)
			}
		}
	}
	res, err := src.Sockets(pids)
	if err != nil {
		return nil, netmon.Result{}, fmt.Errorf("cannot read the connections: %w", err)
	}
	listeners := map[int][]netmon.Conn{}
	for _, c := range res.Conns {
		if c.Proto == "tcp" && c.State == "listen" {
			listeners[c.PID] = append(listeners[c.PID], c)
		}
	}
	var out []ownedConn
	for _, c := range res.Conns {
		o, ok := byPID[c.PID]
		if !ok {
			continue
		}
		out = append(out, ownedConn{conn: c, owner: o.row, proc: o.proc, incoming: isIncoming(c, listeners[c.PID])})
	}
	return out, res, nil
}

// FillGeo sets the country of each row from g's table, its name from g's map,
// and the city from g's city table (CityPoint). A listening row never gets
// one, nor do the ranges the table refuses (geo.Local). A country already in a
// row is replaced or cleared.
func FillGeo(rows []Row, g Geo) {
	for i := range rows {
		r := &rows[i]
		r.Country, r.CountryName, r.Place = "", "", ""
		if r.Direction == "listening" || g.Table == nil {
			continue
		}
		ip, err := netip.ParseAddr(r.IP)
		if err != nil {
			continue
		}
		if code, ok := g.Table.Lookup(ip); ok {
			r.Country = code
			if g.World != nil {
				if country, ok := g.World.Country(code); ok {
					r.CountryName = country.Name
				}
			}
			if name, _, _, ok := g.CityPoint(ip); ok {
				r.Place = name
			}
		}
	}
}

// isIncoming reports whether a TCP connection was accepted by a listener of
// the same process: it is not listening itself and shares a local port with a
// listener on the same local address or a wildcard one.
func isIncoming(c netmon.Conn, listeners []netmon.Conn) bool {
	if c.Proto != "tcp" || c.State == "listen" || c.State == "" {
		return false
	}
	for _, l := range listeners {
		if l.LocalPort == c.LocalPort && (l.LocalIP.IsUnspecified() || l.LocalIP.Unmap() == c.LocalIP.Unmap()) {
			return true
		}
	}
	return false
}

func makeNetRow(c netmon.Conn, owner *memory.Row, incoming bool) Row {
	r := Row{App: owner.Name, BundleID: owner.BundleID, AppPath: appPathOf(owner.BundlePath), PID: c.PID, Proto: strings.ToUpper(c.Proto), State: c.State}
	ip, port := c.RemoteIP, c.RemotePort
	switch {
	case c.State == "listen":
		r.Direction = "listening"
		ip, port = c.LocalIP, c.LocalPort
	case incoming:
		// The visitor's address, and the port of the service it reached.
		r.Direction = "incoming"
		port = c.LocalPort
	default:
		r.Direction = "outgoing"
	}
	if ip.IsValid() {
		r.IP = ip.Unmap().String()
	}
	r.Port = port
	r.Service = netmon.ServiceName(c.Proto, port)
	return r
}

// MaxAppPath is the longest app path a row carries.
const MaxAppPath = 1024

// bundleIsDir says whether the bundle is there. A variable for tests.
var bundleIsDir = func(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// ValidAppPath says whether p may be sent as an app's path: an absolute, clean
// path of an .app bundle, at most MaxAppPath bytes of plain text.
func ValidAppPath(p string) bool {
	return len(p) <= MaxAppPath && filepath.IsAbs(p) && filepath.Clean(p) == p && strings.HasSuffix(p, ".app") &&
		cleanText(p, MaxAppPath) == p
}

// appPathOf is the bundle of a process when it may be sent and exists, else "".
func appPathOf(bundle string) string {
	if !ValidAppPath(bundle) || !bundleIsDir(bundle) {
		return ""
	}
	return bundle
}

// sortNetRows orders by app, then address, port, protocol and process. No time
// is known for a connection, so "most recent" cannot apply yet.
func sortNetRows(rows []Row) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if x, y := strings.ToLower(a.App), strings.ToLower(b.App); x != y {
			return x < y
		}
		if a.App != b.App {
			return a.App < b.App
		}
		if a.BundleID != b.BundleID {
			return a.BundleID < b.BundleID
		}
		if c := compareIP(a.IP, b.IP); c != 0 {
			return c < 0
		}
		if a.Port != b.Port {
			return a.Port < b.Port
		}
		if a.Proto != b.Proto {
			return a.Proto < b.Proto
		}
		if a.Direction != b.Direction {
			return a.Direction < b.Direction
		}
		return a.PID < b.PID
	})
}

func compareIP(a, b string) int {
	x, ex := netip.ParseAddr(a)
	y, ey := netip.ParseAddr(b)
	if ex != nil || ey != nil {
		return strings.Compare(a, b)
	}
	return x.Compare(y)
}
