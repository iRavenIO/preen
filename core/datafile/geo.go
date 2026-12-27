package datafile

import "github.com/iRavenIO/preen/core/geo"

// The kinds of the network data: the IP-to-country table, the world map, the
// city table and the country shapes. Each has a binary body that package geo
// reads. The city table is stored plain, not compressed, so that it can be
// read through a memory map (LoadMapped).
const (
	GeoIPKind     = "geoip"
	GeoMapKind    = "geomap"
	GeoCityKind   = "geocity"
	GeoShapesKind = "geoshapes"
)

// GeoIPValidator is the content check of the geoip kind.
func GeoIPValidator(body []byte) error {
	if _, err := geo.ParseGeoIP(body); err != nil {
		return fail(KindBadEntry, err.Error())
	}
	return nil
}

// GeoMapValidator is the content check of the geomap kind.
func GeoMapValidator(body []byte) error {
	if _, err := geo.ParseGeoMap(body); err != nil {
		return fail(KindBadEntry, err.Error())
	}
	return nil
}

// GeoCityValidator is the content check of the geocity kind.
func GeoCityValidator(body []byte) error {
	if _, err := geo.ParseCity(body); err != nil {
		return fail(KindBadEntry, err.Error())
	}
	return nil
}

// GeoShapesValidator is the content check of the geoshapes kind.
func GeoShapesValidator(body []byte) error {
	if _, err := geo.ParseShapes(body); err != nil {
		return fail(KindBadEntry, err.Error())
	}
	return nil
}

// The specs of the four kinds.
var (
	GeoIPSpec     = Spec{Encoding: EncodingBinary, Raw: GeoIPValidator}
	GeoMapSpec    = Spec{Encoding: EncodingBinary, Raw: GeoMapValidator}
	GeoCitySpec   = Spec{Encoding: EncodingPlain, Raw: GeoCityValidator}
	GeoShapesSpec = Spec{Encoding: EncodingBinary, Raw: GeoShapesValidator}
)

// Kinds lists every kind of data file this version knows.
func Kinds() []string {
	k := append([]string{MalwareKind, GeoIPKind, GeoMapKind}, BlocklistKinds()...)
	return append(k, GeoCityKind, GeoShapesKind, AgentRulesKind)
}

// SpecOf gives the spec of a known kind. The caller chooses the spec; a file
// never does.
func SpecOf(kind string) (Spec, bool) {
	switch kind {
	case MalwareKind:
		return MalwareSpec, true
	case GeoIPKind:
		return GeoIPSpec, true
	case GeoMapKind:
		return GeoMapSpec, true
	case GeoCityKind:
		return GeoCitySpec, true
	case GeoShapesKind:
		return GeoShapesSpec, true
	case AgentRulesKind:
		return AgentRulesSpec, true
	}
	if IsBlocklistKind(kind) {
		return BlocklistSpec, true
	}
	return Spec{}, false
}

// LoadSpec loads a known kind from its places with its spec. It is Load or
// LoadRaw, chosen by the kind.
func LoadSpec(p Places, kind, preenVersion string) (Loaded, error) {
	spec, ok := SpecOf(kind)
	if !ok {
		return Loaded{}, fail(KindWrongKind, "unknown kind "+kind)
	}
	return load(p, kind, preenVersion, activeKey(), spec)
}
