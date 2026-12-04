package geo

import (
	"encoding/binary"
	"net/netip"
)

type ipSpec struct {
	codes []string
	v4s   []uint32
	v4i   []uint8
	v6s   []uint64
	v6i   []uint8
}

func (s ipSpec) body() []byte {
	b := []byte("AVGI\x01" + "2026-12 ")
	b = binary.BigEndian.AppendUint16(b, uint16(len(s.codes)))
	for _, c := range s.codes {
		b = append(b, c...)
	}
	b = binary.BigEndian.AppendUint32(b, uint32(len(s.v4s)))
	b = binary.BigEndian.AppendUint32(b, uint32(len(s.v6s)))
	for _, v := range s.v4s {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	b = append(b, s.v4i...)
	for _, v := range s.v6s {
		b = binary.BigEndian.AppendUint64(b, v)
	}
	b = append(b, s.v6i...)
	return b
}

// goodIP: 0.0.0.0-8.7.255.255 unknown; 8.8.0.0-8.8.255.255 US; then unknown;
// 9.0.0.0 (SE) .. 9.255.255.255 ; 2001:4860::/32 US; 2a00::/16 SE.
func goodIP() ipSpec {
	return ipSpec{
		codes: []string{"ZZ", "US", "SE"},
		v4s:   []uint32{0, 0x08080000, 0x08090000, 0x09000000, 0x0a000000},
		v4i:   []uint8{0, 1, 0, 2, 0},
		v6s:   []uint64{0, 0x2001486000000000, 0x2001486100000000, 0x2a00000000000000, 0x2a01000000000000},
		v6i:   []uint8{0, 1, 0, 2, 0},
	}
}

func addr(s string) netip.Addr { return netip.MustParseAddr(s) }

type mapSpec struct {
	countries []mapCountry
	rings     [][][2]int16
}

type mapCountry struct {
	code, name string
	lon, lat   int16
}

func (s mapSpec) body() []byte {
	b := []byte("AVGM\x01")
	b = binary.BigEndian.AppendUint16(b, uint16(len(s.countries)))
	for _, c := range s.countries {
		b = append(b, c.code...)
		b = append(b, byte(len(c.name)))
		b = append(b, c.name...)
		b = binary.BigEndian.AppendUint16(b, uint16(c.lon))
		b = binary.BigEndian.AppendUint16(b, uint16(c.lat))
	}
	b = binary.BigEndian.AppendUint32(b, uint32(len(s.rings)))
	for _, r := range s.rings {
		b = binary.BigEndian.AppendUint16(b, uint16(len(r)))
		for _, p := range r {
			b = binary.BigEndian.AppendUint16(b, uint16(p[0]))
			b = binary.BigEndian.AppendUint16(b, uint16(p[1]))
		}
	}
	return b
}

func goodMap() mapSpec {
	return mapSpec{
		countries: []mapCountry{{"SE", "Sweden", 1500, 6200}, {"US", "United States", -9800, 3900}},
		rings:     [][][2]int16{{{0, 0}, {1000, 0}, {1000, 1000}}, {{-100, -100}, {100, -100}, {0, 100}, {-50, 0}}},
	}
}

type netipAddr = netip.Addr
