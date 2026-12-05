package datafile

import "gitlab.com/koushamad/preen/core/geo"

// The kinds of the network data: the IP-to-country table and the world map.
// Both have a binary body that package geo reads.
const (
	GeoIPKind  = "geoip"
	GeoMapKind = "geomap"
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

// GeoIPSpec and GeoMapSpec are the specs of the two kinds.
var (
	GeoIPSpec  = Spec{Encoding: EncodingBinary, Raw: GeoIPValidator}
	GeoMapSpec = Spec{Encoding: EncodingBinary, Raw: GeoMapValidator}
)

// Kinds lists every kind of data file this version knows.
func Kinds() []string {
	return []string{MalwareKind, GeoIPKind, GeoMapKind, BlocklistTrackersKind, BlocklistMalwareKind}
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
	case BlocklistTrackersKind, BlocklistMalwareKind:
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
