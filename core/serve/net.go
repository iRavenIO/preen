package serve

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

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

// Limits of net_shapes and geo_search.
const (
	maxShapeCodes  = 300
	maxGeoQuery    = 64
	maxGeoPlaces   = 20
	netShapesType  = "net_shapes"
	geoSearchType  = "geo_search"
	geoPlacesType  = "geo_places"
	geoKindCountry = "country"
	geoKindCity    = "city"
)

// geoCheck checks the fields of a net_shapes or a geo_search request: each
// field of the line must be one the request takes, and each value in range.
// It gives the message of the refusal, "" when the request is good.
func geoCheck(req request, raw map[string]json.RawMessage) string {
	allowed := map[string][]string{
		netShapesType: {"codes"},
		geoSearchType: {"query", "limit"},
	}[req.Type]
	for f := range raw {
		if f != "type" && f != "request_id" && !containsString(allowed, f) {
			return fwNotHereText
		}
	}
	switch req.Type {
	case netShapesType:
		if len(req.Codes) < 1 || len(req.Codes) > maxShapeCodes {
			return "codes holds 1 to 300 country codes"
		}
		seen := make(map[string]bool, len(req.Codes))
		for _, c := range req.Codes {
			if len(c) != 2 || c[0] < 'A' || c[0] > 'Z' || c[1] < 'A' || c[1] > 'Z' {
				return "a country code is two capital letters"
			}
			if seen[c] {
				return "a country code is named twice"
			}
			seen[c] = true
		}
	case geoSearchType:
		if req.Query == nil || len(*req.Query) < 1 || len(*req.Query) > maxGeoQuery {
			return "query is 1 to 64 bytes"
		}
		if !utf8.ValidString(*req.Query) {
			return "query is not valid text"
		}
		for _, r := range *req.Query {
			if unicode.IsControl(r) {
				return "query holds a control character"
			}
		}
		if req.Limit != nil && (*req.Limit < 1 || *req.Limit > maxGeoPlaces) {
			return "limit is 1 to 20"
		}
	}
	return ""
}

type netShapesEvent struct {
	Type      string     `json:"type"`
	RequestID string     `json:"request_id"`
	Shapes    []netShape `json:"shapes"` // never null
}

// netShape is the outline of one country: each ring a flat list of
// lon, lat, lon, lat ... in degrees.
type netShape struct {
	Code  string      `json:"code"`
	Rings [][]float64 `json:"rings"`
}

// netShapes answers with the outlines of the countries asked for. A code with
// no shape is left out; with no shapes data the list is empty.
func (s *server) netShapes(req request, raw map[string]json.RawMessage) {
	if bad := geoCheck(req, raw); bad != "" {
		s.sendError(req.RequestID, codeBadRequest, bad)
		return
	}
	ev := netShapesEvent{Type: netShapesType, RequestID: req.RequestID, Shapes: []netShape{}}
	if sh := s.net.Geo().Shapes; sh != nil {
		for _, code := range req.Codes {
			rings := sh.Rings(code)
			if len(rings) == 0 {
				continue
			}
			out := netShape{Code: code, Rings: make([][]float64, 0, len(rings))}
			for _, ring := range rings {
				flat := make([]float64, 0, 2*len(ring))
				for _, p := range ring {
					flat = append(flat, degrees(p.Lon), degrees(p.Lat))
				}
				out.Rings = append(out.Rings, flat)
			}
			ev.Shapes = append(ev.Shapes, out)
		}
	}
	s.send(ev)
}

type geoPlacesEvent struct {
	Type      string     `json:"type"`
	RequestID string     `json:"request_id"`
	Places    []geoPlace `json:"places"` // never null
}

// geoPlace is a country or a city that a search found. Value is what a rule
// names: the code of a country, "CC/Name" for a city. Lon and Lat are left
// out when the point is not known.
type geoPlace struct {
	Kind        string   `json:"kind"`
	Value       string   `json:"value"`
	Name        string   `json:"name"`
	Country     string   `json:"country"`
	CountryName string   `json:"country_name"`
	Lon         *float64 `json:"lon,omitempty"`
	Lat         *float64 `json:"lat,omitempty"`
}

// geoSearch answers with the countries and the cities whose name matches the
// query, with no case and no accents: the countries first, from the map's
// names, then the cities. In each, names that start with the query come before
// names that only hold it.
func (s *server) geoSearch(req request, raw map[string]json.RawMessage) {
	if bad := geoCheck(req, raw); bad != "" {
		s.sendError(req.RequestID, codeBadRequest, bad)
		return
	}
	limit := maxGeoPlaces
	if req.Limit != nil {
		limit = *req.Limit
	}
	g := s.net.Geo()
	ev := geoPlacesEvent{Type: geoPlacesType, RequestID: req.RequestID, Places: []geoPlace{}}
	q := geo.Fold(*req.Query)
	if q != "" && g.World != nil {
		var starts, holds []geoPlace
		for _, c := range g.World.Countries {
			name := geo.Fold(c.Name)
			if !strings.Contains(name, q) {
				continue
			}
			lon, lat := degrees(c.Dot.Lon), degrees(c.Dot.Lat)
			p := geoPlace{Kind: geoKindCountry, Value: c.Code, Name: c.Name, Country: c.Code, CountryName: c.Name, Lon: &lon, Lat: &lat}
			if strings.HasPrefix(name, q) {
				starts = append(starts, p)
			} else {
				holds = append(holds, p)
			}
		}
		for _, p := range append(starts, holds...) {
			if len(ev.Places) == limit {
				break
			}
			ev.Places = append(ev.Places, p)
		}
	}
	if left := limit - len(ev.Places); left > 0 && g.City != nil {
		for _, c := range g.City.Search(*req.Query, left) {
			p := geoPlace{Kind: geoKindCity, Value: c.Country + "/" + c.Name, Name: c.Name, Country: c.Country}
			if g.World != nil {
				if wc, ok := g.World.Country(c.Country); ok {
					p.CountryName = wc.Name
				}
			}
			if c.HasPoint {
				lon, lat := c.Lon, c.Lat
				p.Lon, p.Lat = &lon, &lat
			}
			ev.Places = append(ev.Places, p)
		}
	}
	s.send(ev)
}
