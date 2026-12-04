package geo

import (
	"encoding/binary"
	"math"
	"math/bits"
	"net/netip"
)

// Prefixes gives every range of a country (two upper-case letters) as CIDR
// prefixes, IPv4 first and then IPv6, each in rising order. Neighbouring
// entries of the same country are joined first, and a range that is not one
// prefix is split into the fewest prefixes. An unknown code, ZZ or a nil table
// gives nil.
func (t *Table) Prefixes(code string) []netip.Prefix {
	if t == nil || len(code) != 2 || !upper(code[0]) || !upper(code[1]) || code == "ZZ" {
		return nil
	}
	want := make(map[uint8]bool)
	for i, c := range t.codes {
		if i > 0 && c == code {
			want[uint8(i)] = true
		}
	}
	if len(want) == 0 {
		return nil
	}
	var out []netip.Prefix
	v4 := make([]uint64, len(t.v4s))
	for i, s := range t.v4s {
		v4[i] = uint64(s)
	}
	for _, r := range ranges(v4, t.v4i, want, math.MaxUint32) {
		for _, p := range split(r[0], r[1], 32) {
			var a [4]byte
			binary.BigEndian.PutUint32(a[:], uint32(p.start))
			out = append(out, netip.PrefixFrom(netip.AddrFrom4(a), p.bits))
		}
	}
	for _, r := range ranges(t.v6s, t.v6i, want, math.MaxUint64) {
		for _, p := range split(r[0], r[1], 64) {
			var a [16]byte
			binary.BigEndian.PutUint64(a[:8], p.start)
			out = append(out, netip.PrefixFrom(netip.AddrFrom16(a), p.bits))
		}
	}
	return out
}

// ranges gives the first and last value of each run of entries whose country
// is wanted. An entry ends where the next one starts; the last ends at max.
func ranges(starts []uint64, idx []uint8, want map[uint8]bool, max uint64) [][2]uint64 {
	var out [][2]uint64
	for i := 0; i < len(starts) && i < len(idx); i++ {
		if !want[idx[i]] {
			continue
		}
		end := max
		if i+1 < len(starts) {
			end = starts[i+1] - 1
		}
		if n := len(out); n > 0 && out[n-1][1]+1 == starts[i] && out[n-1][1] != max {
			out[n-1][1] = end
			continue
		}
		out = append(out, [2]uint64{starts[i], end})
	}
	return out
}

type block struct {
	start uint64
	bits  int
}

// split covers lo..hi (both included) in a space of width bits with the
// fewest aligned blocks, in rising order.
func split(lo, hi uint64, width int) []block {
	var out []block
	for {
		k := width
		if lo != 0 {
			k = min(bits.TrailingZeros64(lo), width)
		}
		for k > 0 && mask(k) > hi-lo {
			k--
		}
		out = append(out, block{lo, width - k})
		last := lo + mask(k)
		if last >= hi {
			return out
		}
		lo = last + 1
	}
}

// mask is 2^k - 1 for k from 0 to 64.
func mask(k int) uint64 {
	if k == 0 {
		return 0
	}
	return ^uint64(0) >> (64 - k)
}
