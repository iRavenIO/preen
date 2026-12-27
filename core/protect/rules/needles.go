package rules

// Two things make the search quick. Neither takes a match away: the first only
// skips a search that could find nothing, and the second finds what the regular
// expression would find. speed_test.go compares both with the plain way.

import (
	"regexp"
	"regexp/syntax"
	"strings"
)

const (
	filterBits = 19 // of the first look, small enough to stay in the processor's cache
	mix        = 2654435761
)

// foldMask sets one bit in each byte of a run, so that the two cases of a letter
// are one. It makes some other bytes the same too, which only means that a run
// is taken to be there more often.
const foldMask = 0x20202020

func gram(p []byte) uint32 {
	_ = p[3] // one load of four bytes
	return uint32(p[0]) | uint32(p[1])<<8 | uint32(p[2])<<16 | uint32(p[3])<<24 | foldMask
}

// needles are runs of four bytes of what the rules of a set look for. One
// pass over a file says which of them it holds.
type needles struct {
	filter [1 << filterBits / 64]uint64
	keys   []uint64 // the gram with bit 32 set; 0 is an empty place
	mask   uint32
}

func newNeedles(pats [][]byte) *needles {
	grams := map[uint32]bool{}
	for _, p := range pats {
		for _, i := range tellingRuns(p) {
			grams[gram(p[i:])] = true
		}
	}
	size := 1 << 10
	for size < 2*len(grams) {
		size *= 2
	}
	t := &needles{keys: make([]uint64, size), mask: uint32(size - 1)}
	for g := range grams {
		at, _ := t.place(g)
		t.keys[at] = uint64(g) | 1<<32
		h := (g * mix) >> (32 - filterBits)
		t.filter[h>>6] |= 1 << (h & 63)
	}
	return t
}

// perPattern is how many runs of one pattern are looked for. Fewer of them
// make the pass over a file quicker, and one that is absent is enough to skip.
const perPattern = 3

// tellingRuns gives where the runs of p start that the fewest files hold: those
// with the most bytes that are not zero, a space or a letter seen everywhere,
// spread over the pattern.
func tellingRuns(p []byte) []int {
	var out []int
	for part := range perPattern {
		from, to := part*(len(p)-3)/perPattern, (part+1)*(len(p)-3)/perPattern
		best, score := -1, -1
		for i := from; i < to; i++ {
			n := 0
			for j, b := range p[i : i+4] {
				if b != 0 && b != 0xff && b != ' ' && strings.IndexByte("etaoinsr", b|0x20) < 0 {
					n += 2
				}
				if j > 0 && b != p[i+j-1] {
					n++
				}
			}
			if n > score {
				best, score = i, n
			}
		}
		if best >= 0 {
			out = append(out, best)
		}
	}
	return out
}

// place gives where g stands, or where it would.
func (t *needles) place(g uint32) (uint32, bool) {
	at := (g ^ g>>15) * 0x2c1b3c6d >> 7 & t.mask
	for {
		switch t.keys[at] {
		case 0:
			return at, false
		case uint64(g) | 1<<32:
			return at, true
		}
		at = (at + 1) & t.mask
	}
}

// needleSet is made at the first file of a set.
func (s *Set) needleSet() *needles {
	if t := s.needles.Load(); t != nil {
		return t
	}
	var pats [][]byte
	for _, r := range s.yr {
		for _, y := range r.strs {
			for _, f := range y.forms {
				pats = append(pats, f.pat)
			}
			pats = append(pats, y.req, y.anchor)
			if y.fixed != nil {
				pats = append(pats, y.fixed.run)
			}
		}
	}
	for _, r := range s.byts {
		for _, p := range r.patterns {
			pats = append(pats, p.b)
		}
	}
	var walk func(n *xpNode)
	walk = func(n *xpNode) {
		pats = append(pats, n.pattern, n.req)
		if n.fixed != nil {
			pats = append(pats, n.fixed.run)
		}
		for _, k := range n.kids {
			walk(k)
		}
	}
	for _, e := range s.xp {
		for _, n := range e.nodes {
			walk(n)
		}
	}
	// Two files at once may make it twice; the first one stays.
	s.needles.CompareAndSwap(nil, newNeedles(pats))
	return s.needles.Load()
}

// held builds, once per file, the set of the needles' runs that are in the data.
func (c *ectx) held() []uint64 {
	if c.found != nil {
		return c.found
	}
	t := c.needles
	c.found = make([]uint64, (len(t.keys)+63)/64)
	d := c.data
	for base := 0; base < len(d); base += 4 << 20 {
		if c.expired() {
			break
		}
		seg := d[base:min(base+4<<20+3, len(d))]
		c.work += len(seg)
		if len(seg) < 4 {
			break
		}
		for i := 0; i+4 <= len(seg); i++ {
			k := gram(seg[i : i+4])
			h := (k * mix) >> (32 - filterBits)
			if t.filter[h>>6]&(1<<(h&63)) != 0 {
				if at, ok := t.place(k); ok {
					c.found[at>>6] |= 1 << (at & 63)
				}
			}
		}
	}
	return c.found
}

// mayContain is false when some run of four bytes of pat that the set looks for
// is absent from the data. Letters count the same in both cases. A run the set
// does not look for says nothing.
func (c *ectx) mayContain(pat []byte) bool {
	if len(pat) < 4 || c.needles == nil {
		return true
	}
	found := c.held()
	for i := 0; i+4 <= len(pat); i++ {
		if at, ok := c.needles.place(gram(pat[i:])); ok && found[at>>6]&(1<<(at&63)) == 0 {
			return false
		}
	}
	return true
}

// byteClass is the bytes one place of a pattern takes.
type byteClass [4]uint64

func (b *byteClass) add(x rune) {
	if x >= 0 && x < 256 {
		b[x>>6] |= 1 << (x & 63)
	}
}

func (b *byteClass) has(x byte) bool { return b[x>>6]&(1<<(x&63)) != 0 }

// fixedPat is an expression in which every match has one length and each of its
// places takes one byte: it needs no regular expression. Only the places of a
// byte that is in every match are searched for.
type fixedPat struct {
	places []byteClass
	// singles are the places that take exactly one byte, with that byte.
	singles []int
	bytes   []byte
	// run is the longest stretch of them, when it is two bytes or more.
	run   []byte
	runAt int
}

const maxFixed = 4096

// fixedOf gives the fixed form of re, or nil when it has none.
func fixedOf(re *regexp.Regexp) *fixedPat {
	n, err := syntax.Parse(re.String(), syntax.Perl)
	if err != nil {
		return nil
	}
	f := &fixedPat{}
	if !f.add(n.Simplify()) || len(f.places) == 0 {
		return nil
	}
	start := 0
	for i, p := range f.places {
		var one byte
		count := 0
		for x := range 256 {
			if p.has(byte(x)) {
				one, count = byte(x), count+1
			}
		}
		if count != 1 {
			start = i + 1
			continue
		}
		f.singles, f.bytes = append(f.singles, i), append(f.bytes, one)
		if l := i + 1 - start; l >= 2 && l > len(f.run) {
			f.runAt, f.run = start, f.bytes[len(f.bytes)-l:len(f.bytes):len(f.bytes)]
		}
	}
	if len(f.singles) == 0 {
		return nil
	}
	return f
}

func (f *fixedPat) add(n *syntax.Regexp) bool {
	if len(f.places) > maxFixed {
		return false
	}
	var b byteClass
	switch n.Op {
	case syntax.OpConcat, syntax.OpCapture:
		for _, s := range n.Sub {
			if !f.add(s) {
				return false
			}
		}
		return true
	case syntax.OpLiteral:
		for _, r := range n.Rune {
			var b byteClass
			b.add(r)
			if n.Flags&syntax.FoldCase != 0 {
				for x := range rune(256) {
					if strings.EqualFold(string(r), string(x)) {
						b.add(x)
					}
				}
			}
			f.places = append(f.places, b)
		}
		return true
	case syntax.OpCharClass:
		for i := 0; i+1 < len(n.Rune); i += 2 {
			for x := n.Rune[i]; x <= min(n.Rune[i+1], 255); x++ {
				b.add(x)
			}
		}
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		for x := range 256 {
			if x != '\n' || n.Op == syntax.OpAnyChar {
				b.add(rune(x))
			}
		}
	default:
		return false
	}
	f.places = append(f.places, b)
	return true
}

// findFixed calls f with the start of each match, in order, until f returns
// false.
func (c *ectx) findFixed(p *fixedPat, f func(off int) bool) {
	pat, at := p.run, p.runAt
	if pat == nil {
		h := c.histOf()
		best := 0
		for i, b := range p.bytes {
			if h[b] < h[p.bytes[best]] {
				best = i
			}
		}
		pat, at = p.bytes[best:best+1], p.singles[best]
	}
	c.occurrences(false, pat, func(off int) bool {
		start := off - at
		if start < 0 || start+len(p.places) > len(c.data) {
			return true
		}
		for i := range p.places {
			if !p.places[i].has(c.data[start+i]) {
				return true
			}
		}
		return f(start)
	})
}
