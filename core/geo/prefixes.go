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
	v4 := func(i int) uint64 { return uint64(t.v4s[i]) }
	v6 := func(i int) uint64 { return t.v6s[i] }
	return toPrefixes(
		ranges(len(t.v4s), v4, func(i int) bool { return want[t.v4i[i]] }, math.MaxUint32),
		ranges(len(t.v6s), v6, func(i int) bool { return want[t.v6i[i]] }, math.MaxUint64))
}

// toPrefixes turns IPv4 ranges and IPv6 ranges (of the top 64 bits) into CIDR
// prefixes, IPv4 first.
func toPrefixes(r4, r6 [][2]uint64) []netip.Prefix {
	var out []netip.Prefix
	for _, r := range r4 {
		for _, p := range split(r[0], r[1], 32) {
			var a [4]byte
			binary.BigEndian.PutUint32(a[:], uint32(p.start))
			out = append(out, netip.PrefixFrom(netip.AddrFrom4(a), p.bits))
		}
	}
	for _, r := range r6 {
		for _, p := range split(r[0], r[1], 64) {
			var a [16]byte
			binary.BigEndian.PutUint64(a[:8], p.start)
			out = append(out, netip.PrefixFrom(netip.AddrFrom16(a), p.bits))
		}
	}
	return out
}

// ranges gives the first and last value of each run of the n entries that
// want keeps. Entry i starts at start(i) and ends where the next one starts;
// the last ends at max. It works for any index type: the caller's want reads
// the entry's own index.
func ranges(n int, start func(int) uint64, want func(int) bool, max uint64) [][2]uint64 {
	var out [][2]uint64
	for i := 0; i < n; i++ {
		if !want(i) {
			continue
		}
		s := start(i)
		end := max
		if i+1 < n {
			next := start(i + 1)
			if next <= s {
				// Starts that do not rise: a checked table never has them, a
				// mapped file changed under Preen might. Never cover more.
				continue
			}
			end = next - 1
		}
		if k := len(out); k > 0 && out[k-1][1]+1 == s && out[k-1][1] != max {
			out[k-1][1] = end
			continue
		}
		out = append(out, [2]uint64{s, end})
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
