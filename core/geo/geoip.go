// Package geo reads Preen's country tables: the IP-to-country table (data
// kind geoip) and the world map (data kind geomap). Both bodies come from a
// signed data file, but each length and offset is still checked, because a
// damaged table must never crash Preen.
package geo

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"sort"
)

// Limits. The real table holds about 370 thousand IPv4 and 350 thousand IPv6
// entries; the caps leave room to grow and stop a damaged count from asking
// for gigabytes.
const (
	maxCountries = 256 // an entry's country index is one byte
	maxV4        = 2_000_000
	maxV6        = 2_000_000
	// MaxGeoIPBody is the largest geoip body that is read.
	MaxGeoIPBody = 64 << 20
)

const (
	geoipMagic   = "AVGI"
	geoipVersion = 1
	monthLen     = 8
)

var errShort = errors.New("the table is cut short")

func bad(format string, args ...any) error {
	return fmt.Errorf("geo: "+format, args...)
}

// Table is a parsed IP-to-country table.
type Table struct {
	// Month is the DB-IP month the table was made from, such as "2026-12".
	Month string
	codes []string
	v4s   []uint32
	v4i   []uint8
	v6s   []uint64
	v6i   []uint8
}

// ParseGeoIP checks and reads a geoip body. Layout, all numbers big endian:
// "AVGI", version 1, 8 ASCII bytes with the month, u16 country count N, N two
// letter codes (code 0 is ZZ, unknown), u32 IPv4 count, u32 IPv6 count, the
// IPv4 starts (u32, strictly rising, the first 0), the IPv4 country indexes
// (one byte each), the IPv6 starts (the top 64 bits, u64, strictly rising, the
// first 0) and the IPv6 country indexes. The body must have exactly the size
// the header gives.
func ParseGeoIP(b []byte) (*Table, error) {
	if len(b) > MaxGeoIPBody {
		return nil, bad("the table is too large")
	}
	const head = len(geoipMagic) + 1 + monthLen + 2
	if len(b) < head {
		return nil, errShort
	}
	if string(b[:4]) != geoipMagic {
		return nil, bad("not a geoip table")
	}
	if b[4] != geoipVersion {
		return nil, bad("unknown table version %d", b[4])
	}
	t := &Table{}
	month, err := cleanMonth(b[5 : 5+monthLen])
	if err != nil {
		return nil, err
	}
	t.Month = month
	n := int(binary.BigEndian.Uint16(b[13:15]))
	if n < 1 || n > maxCountries {
		return nil, bad("country count %d is not valid", n)
	}
	off := head
	if len(b)-off < 2*n+8 {
		return nil, errShort
	}
	t.codes = make([]string, n)
	for i := range t.codes {
		c := b[off+2*i : off+2*i+2]
		if !upper(c[0]) || !upper(c[1]) {
			return nil, bad("country code %d is not two capital letters", i)
		}
		t.codes[i] = string(c)
	}
	if t.codes[0] != "ZZ" {
		return nil, bad("country 0 must be ZZ")
	}
	off += 2 * n
	c4 := uint64(binary.BigEndian.Uint32(b[off:]))
	c6 := uint64(binary.BigEndian.Uint32(b[off+4:]))
	off += 8
	if c4 < 1 || c4 > maxV4 || c6 < 1 || c6 > maxV6 {
		return nil, bad("entry counts are not valid")
	}
	// Both sums stay far below 2^63, so no overflow.
	need := c4*5 + c6*9
	if uint64(len(b)-off) != need {
		return nil, bad("the size does not match the header")
	}
	t.v4s = make([]uint32, c4)
	for i := range t.v4s {
		t.v4s[i] = binary.BigEndian.Uint32(b[off+4*i:])
	}
	off += 4 * int(c4)
	t.v4i = append([]uint8(nil), b[off:off+int(c4)]...)
	off += int(c4)
	t.v6s = make([]uint64, c6)
	for i := range t.v6s {
		t.v6s[i] = binary.BigEndian.Uint64(b[off+8*i:])
	}
	off += 8 * int(c6)
	t.v6i = append([]uint8(nil), b[off:off+int(c6)]...)
	if err := checkList(t.v4s, t.v4i, n); err != nil {
		return nil, bad("IPv4: %v", err)
	}
	if err := checkList(t.v6s, t.v6i, n); err != nil {
		return nil, bad("IPv6: %v", err)
	}
	return t, nil
}

func upper(c byte) bool { return c >= 'A' && c <= 'Z' }

func cleanMonth(m []byte) (string, error) {
	end := len(m)
	for end > 0 && m[end-1] == ' ' {
		end--
	}
	for _, c := range m[:end] {
		if c < 0x21 || c > 0x7e {
			return "", bad("the month is not plain text")
		}
	}
	return string(m[:end]), nil
}

func checkList[T uint32 | uint64](starts []T, idx []uint8, n int) error {
	if starts[0] != 0 {
		return errors.New("the first start is not 0")
	}
	for i := 1; i < len(starts); i++ {
		if starts[i] <= starts[i-1] {
			return fmt.Errorf("the starts are not strictly rising at entry %d", i)
		}
	}
	for i, c := range idx {
		if int(c) >= n {
			return fmt.Errorf("entry %d names a country that does not exist", i)
		}
	}
	return nil
}

// Countries is the number of codes in the table, ZZ included.
func (t *Table) Countries() int { return len(t.codes) }

// Entries is the number of IPv4 and IPv6 entries.
func (t *Table) Entries() (v4, v6 int) { return len(t.v4s), len(t.v6s) }

// Lookup gives the two-letter country code of an address. Addresses of the
// local network, loopback, link-local, multicast and other ranges that are not
// on the internet have none, and neither does an address the table marks ZZ.
func (t *Table) Lookup(a netip.Addr) (string, bool) {
	if t == nil || !a.IsValid() {
		return "", false
	}
	a = a.Unmap()
	if a.Zone() != "" {
		a = a.WithZone("")
	}
	if Local(a) {
		return "", false
	}
	var idx uint8
	if a.Is4() {
		v := a.As4()
		x := binary.BigEndian.Uint32(v[:])
		i := sort.Search(len(t.v4s), func(i int) bool { return t.v4s[i] > x }) - 1
		if i < 0 {
			return "", false
		}
		idx = t.v4i[i]
	} else {
		v := a.As16()
		x := binary.BigEndian.Uint64(v[:8])
		i := sort.Search(len(t.v6s), func(i int) bool { return t.v6s[i] > x }) - 1
		if i < 0 {
			return "", false
		}
		idx = t.v6i[i]
	}
	if idx == 0 || int(idx) >= len(t.codes) {
		return "", false
	}
	return t.codes[idx], true
}

var localPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),     // "this network"
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),  // IETF protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"), // benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),   // reserved and broadcast
	netip.MustParsePrefix("fc00::/7"),      // unique local
	netip.MustParsePrefix("fe80::/10"),     // link-local
	netip.MustParsePrefix("64:ff9b::/96"),  // NAT64
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2001:2::/48"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("100::/64"), // documentation
	netip.MustParsePrefix("::/96"),    // deprecated IPv4-compatible
}

// Local reports whether an address is not a place on the internet: loopback,
// private, link-local, multicast, unspecified, shared or reserved.
func Local(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() ||
		a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast() || a.IsMulticast() || a.IsUnspecified() {
		return true
	}
	for _, p := range localPrefixes {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
