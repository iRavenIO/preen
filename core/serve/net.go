package serve

import (
	"context"
	"sync"

	"gitlab.com/koushamad/preen/core/geo"
	"gitlab.com/koushamad/preen/core/netview"
)

// netTaker gives the connections now and the world map. The real one is
// *realNet; tests put a fake in the server's net field.
type netTaker interface {
	Take(ctx context.Context) (netview.Report, error)
	// Map is the world map, or nil when no map data is installed.
	Map() *geo.Map
	// Geo is the country table and the map, for the helper's rows.
	Geo() netview.Geo
}

// realNet reads the person's own connections. The geo data is loaded once, on
// the first net request, and both net requests share it.
type realNet struct {
	version string
	once    sync.Once
	geo     netview.Geo
}

func newRealNet(version string) *realNet { return &realNet{version: version} }

func (n *realNet) load() netview.Geo {
	n.once.Do(func() { n.geo = netview.LoadGeo(n.version) })
	return n.geo
}

func (n *realNet) Take(ctx context.Context) (netview.Report, error) {
	return netview.Take(ctx, netview.DefaultSource(), n.load())
}

func (n *realNet) Map() *geo.Map { return n.load().World }

func (n *realNet) Geo() netview.Geo { return n.load() }

// netSnapshotEvent answers a net_snapshot request. The report is embedded, so
// rows, geo_data, helper, unread, truncated, partial and notes are top-level
// keys.
type netSnapshotEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	netview.Report
}

// netFailedText is what the client sees when the connections could not be
// read. The raw error goes to the diagnostics only: it can hold a path.
const netFailedText = "the connections could not be read"

// netSnapshot answers with the connections now: of every process through the
// helper when it is ready (netroot.go), else of the person's own apps. It
// reads only and changes nothing on the Mac.
func (s *server) netSnapshot(req request) {
	ctx, ok := s.start(req.RequestID, "net_snapshot")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		id := req.RequestID
		rep, ok := s.helperNet(ctx, id, req.Names)
		var err error
		switch {
		case ok:
		case ctx.Err() != nil:
			err = ctx.Err() // cancelled while the helper was asked
		default:
			rep, err = s.net.Take(ctx)
		}
		stopped := ctx.Err() != nil
		s.finish(id)
		switch {
		case err != nil && stopped:
			s.sendError(id, codeCancelled, "the request was cancelled")
			return
		case err != nil:
			s.diag("net_snapshot: %v", err)
			s.sendError(id, codeNetFailed, netFailedText)
			return
		}
		if rep.Rows == nil {
			rep.Rows = []netview.Row{}
		}
		if rep.Notes == nil {
			rep.Notes = []string{}
		}
		s.send(netSnapshotEvent{Type: "net_snapshot", RequestID: id, Report: rep})
	}()
}

// netMapEvent answers a net_map request: the land outline and the label point
// of each country, in degrees.
type netMapEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	// Available is false when no map data is installed.
	Available bool            `json:"available"`
	Countries []netMapCountry `json:"countries"` // never null
	// Land holds rings of [lon, lat] in degrees; never null.
	Land [][][2]float64 `json:"land"`
}

type netMapCountry struct {
	Code string  `json:"code"`
	Name string  `json:"name"`
	Lon  float64 `json:"lon"` // label point, degrees
	Lat  float64 `json:"lat"`
}

// netMap answers with the world map. The window asks for it once.
func (s *server) netMap(req request) {
	ev := netMapEvent{Type: "net_map", RequestID: req.RequestID, Countries: []netMapCountry{}, Land: [][][2]float64{}}
	if m := s.net.Map(); m != nil {
		ev.Available = true
		for _, c := range m.Countries {
			ev.Countries = append(ev.Countries, netMapCountry{Code: c.Code, Name: c.Name, Lon: degrees(c.Dot.Lon), Lat: degrees(c.Dot.Lat)})
		}
		for _, ring := range m.Land {
			r := make([][2]float64, 0, len(ring))
			for _, p := range ring {
				r = append(r, [2]float64{degrees(p.Lon), degrees(p.Lat)})
			}
			ev.Land = append(ev.Land, r)
		}
	}
	s.send(ev)
}

// degrees turns hundredths of a degree into degrees.
func degrees(v int16) float64 { return float64(v) / 100 }
