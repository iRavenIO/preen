package rules

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const maxHits = 10000

// val is the value of an expression. k is 0 for undefined (a read beyond the
// input, a missing string in cut-off data, a timeout), 1 for an integer, 2 for
// a boolean and 3 for a string.
type val struct {
	k uint8
	n int64
	s string
}

var undef = val{}

func vint(n int64) val { return val{k: 1, n: n} }
func vbool(b bool) val {
	if b {
		return val{k: 2, n: 1}
	}
	return val{k: 2}
}

func (v val) truth() (b, ok bool) {
	switch v.k {
	case 0:
		return false, false
	case 3:
		return v.s != "", true
	}
	return v.n != 0, true
}

type node interface{ eval(c *ectx) val }

type loopVar struct {
	name string
	n    int64
}

type mres struct {
	offs []int
	lens []int
	ok   bool
	full bool // the search ran to the end of the data (or to the cap)
}

// ectx is the state of one file against a set of rules.
type ectx struct {
	f        *Facts
	data     []byte
	size     int64
	complete bool
	deadline time.Time
	timedOut bool
	hist     *[256]int
	tri      []uint64 // bit set of the hashed 4-byte runs of the data, folded to lower case
	lg       uint
	cache    map[*ystr]*mres
	memo     map[*yrule]val
	vars     []loopVar
	anon     *ystr
}

// newCtx starts the work and time budget of one file. Every kind of rule
// (plist patterns, regular expressions, hex strings, counts) shares it.
func newCtx(f *Facts, head []byte, budget time.Duration) *ectx {
	size := f.Size
	if size < int64(len(head)) {
		size = int64(len(head))
	}
	return &ectx{f: f, data: head, size: size, complete: int64(len(head)) >= size,
		deadline: time.Now().Add(budget), cache: map[*ystr]*mres{}, memo: map[*yrule]val{}}
}

func (c *ectx) expired() bool {
	if c.timedOut {
		return true
	}
	if time.Now().After(c.deadline) {
		c.timedOut = true
	}
	return c.timedOut
}

const (
	blockSize = 1 << 20   // one step of a byte search
	chunkSize = 256 << 10 // one step of a regular expression
	spanCap   = 256 << 10 // how far one match of an unbounded pattern may reach
)

// histOf counts the bytes of the data, a block at a time.
func (c *ectx) histOf() *[256]int {
	if c.hist == nil {
		var h [256]int
		for base := 0; base < len(c.data); base += 4 << 20 {
			if c.expired() {
				break
			}
			end := base + 4<<20
			if end > len(c.data) {
				end = len(c.data)
			}
			for _, b := range c.data[base:end] {
				h[b]++
			}
		}
		c.hist = &h
	}
	return c.hist
}

func foldByte(x byte) byte {
	if x >= 'A' && x <= 'Z' {
		return x + 'a' - 'A'
	}
	return x
}

// quadSet builds, once per file, a bit set of the hashed 4-byte runs of the
// data (letters folded to lower case), sized to the file. A pattern with a run
// that is not in it cannot occur, so it is not searched for.
func (c *ectx) quadSet() []uint64 {
	if c.tri == nil {
		lg := uint(16)
		for lg < 28 && 1<<lg < len(c.data)*8 {
			lg++
		}
		c.lg = lg
		t := make([]uint64, 1<<lg/64)
		d := c.data
		for base := 0; base < len(d); base += 4 << 20 {
			if c.expired() {
				break
			}
			end := base + 4<<20 + 3
			if end > len(d) {
				end = len(d)
			}
			seg := d[base:end]
			if len(seg) < 4 {
				break
			}
			k := uint32(foldByte(seg[0]))<<16 | uint32(foldByte(seg[1]))<<8 | uint32(foldByte(seg[2]))
			for _, x := range seg[3:] {
				k = k<<8 | uint32(foldByte(x))
				h := (k * 2654435761) >> (32 - lg)
				t[h>>6] |= 1 << (h & 63)
			}
		}
		c.tri = t
	}
	return c.tri
}

// mayContain is false when some 4-byte run of pat is absent from the data.
func (c *ectx) mayContain(pat []byte) bool {
	if len(pat) < 4 {
		return true
	}
	t := c.quadSet()
	for i := 0; i+4 <= len(pat); i++ {
		k := uint32(foldByte(pat[i]))<<24 | uint32(foldByte(pat[i+1]))<<16 | uint32(foldByte(pat[i+2]))<<8 | uint32(foldByte(pat[i+3]))
		h := (k * 2654435761) >> (32 - c.lg)
		if t[h>>6]&(1<<(h&63)) == 0 {
			return false
		}
	}
	return true
}

// occurrences calls f with the offset of each occurrence of pat (they may
// overlap) until f returns false. With nocase, pat is lower-case and the data
// is folded one block at a time, so no copy of the whole data is made. It
// looks for the byte of pat that is rarest in this data and verifies around
// it, which is fast on binary data. It stops when the budget is spent.
func (c *ectx) occurrences(nocase bool, pat []byte, f func(off int) bool) {
	data := c.data
	if len(pat) == 0 || len(pat) > len(data) {
		return
	}
	if !c.mayContain(pat) {
		return
	}
	h := c.histOf()
	cnt := func(b byte) int {
		if nocase && b >= 'a' && b <= 'z' {
			return h[b] + h[b-32]
		}
		return h[b]
	}
	k := 0
	for i, b := range pat {
		if cnt(b) < cnt(pat[k]) {
			k = i
		}
	}
	if c.timedOut || cnt(pat[k]) == 0 {
		return
	}
	b := pat[k]
	up := b
	if nocase && b >= 'a' && b <= 'z' {
		up = b - 32
	}
	const inf = int(^uint(0) >> 1)
	next := func(seg []byte, x byte, from int) int {
		if from >= len(seg) {
			return inf
		}
		j := bytes.IndexByte(seg[from:], x)
		if j < 0 {
			return inf
		}
		return from + j
	}
	eq := func(seg []byte) bool {
		if !nocase {
			return bytes.Equal(seg, pat)
		}
		for i, x := range seg {
			if x >= 'A' && x <= 'Z' {
				x += 'a' - 'A'
			}
			if x != pat[i] {
				return false
			}
		}
		return true
	}
	for base := 0; base < len(data); base += blockSize {
		if c.expired() {
			return
		}
		end := base + blockSize + len(pat) - 1
		if end > len(data) {
			end = len(data)
		}
		seg := data[base:end]
		pl := next(seg, b, k)
		pu := inf
		if up != b {
			pu = next(seg, up, k)
		}
		for {
			p := pl
			if pu < p {
				p = pu
			}
			if p == inf {
				break
			}
			cand := p - k
			if cand >= blockSize {
				break
			}
			if cand+len(pat) <= len(seg) && eq(seg[cand:cand+len(pat)]) {
				if !f(base + cand) {
					return
				}
			}
			if p == pl {
				pl = next(seg, b, p+1)
			} else {
				pu = next(seg, up, p+1)
			}
		}
	}
}

// scanRe calls f with the start and length of each match of re (starts may
// overlap), reading the data in chunks of Latin-1 text so that no step is
// long and no whole-file copy is made. A match is read at most span bytes
// past its chunk. It stops when f returns false or the budget is spent.
func (c *ectx) scanRe(re *regexp.Regexp, span int, f func(off, ln int) bool) {
	n := len(c.data)
	for base := 0; base < n; base += chunkSize {
		if c.expired() {
			return
		}
		end := base + chunkSize + span
		if end > n {
			end = n
		}
		w := latin1(c.data[base:end])
		pos, orig := 0, 0
		for pos < len(w) {
			loc := re.FindStringIndex(w[pos:])
			if loc == nil {
				break
			}
			st, en := pos+loc[0], pos+loc[1]
			off := orig + utf8.RuneCountInString(w[pos:st])
			if off >= chunkSize {
				break
			}
			if !f(base+off, utf8.RuneCountInString(w[st:en])) {
				return
			}
			_, wd := utf8.DecodeRuneInString(w[st:])
			pos, orig = st+wd, off+1
			if c.expired() {
				return
			}
		}
	}
}

// reExists reports whether re matches anywhere; req, when set, is a byte run
// every match contains and is searched first.
func (c *ectx) reExists(re *regexp.Regexp, req []byte, fold bool, span int) bool {
	if req != nil {
		found := false
		c.occurrences(fold, req, func(int) bool { found = true; return false })
		if !found {
			return false
		}
	}
	found := false
	c.scanRe(re, span, func(int, int) bool { found = true; return false })
	return found
}

func evalYara(rs []*yrule, c *ectx) []Match {
	var out []Match
	for _, r := range rs {
		if r.private {
			continue
		}
		if c.expired() {
			break
		}
		if b, ok := c.rule(r).truth(); ok && b && !c.timedOut {
			out = append(out, r.rule.match())
		}
	}
	return out
}

func (c *ectx) rule(r *yrule) val {
	if v, ok := c.memo[r]; ok {
		return v
	}
	v := undef
	if b, ok := r.cond.eval(c).truth(); ok {
		v = vbool(b)
	}
	if !c.timedOut {
		c.memo[r] = v
	}
	return v
}

func isAlnumB(c byte) bool { return isAlnum(c) }

func fullwordOK(data []byte, off, ln int, wide bool) bool {
	end := off + ln
	if wide {
		if off >= 2 && data[off-1] == 0 && isAlnumB(data[off-2]) {
			return false
		}
		if end+1 < len(data) && data[end+1] == 0 && isAlnumB(data[end]) {
			return false
		}
		return true
	}
	if off >= 1 && isAlnumB(data[off-1]) {
		return false
	}
	if end < len(data) && isAlnumB(data[end]) {
		return false
	}
	return true
}

type hit struct{ off, ln int }

func (c *ectx) matchesOf(s *ystr) *mres { return c.find(s, maxHits) }

// find returns the matches of a string, at most limit of them when limit is
// small. m.full says the search reached the end without hitting the limit;
// when it did not, counts and absence are not known.
func (c *ectx) find(s *ystr, limit int) *mres {
	if m := c.cache[s]; m != nil && (m.full || len(m.offs) >= limit) {
		return m
	}
	m := &mres{ok: true}
	var hits []hit
	if c.expired() {
		m.ok = false
		return m
	}
	if s.kind == 't' {
		for _, fm := range s.forms {
			n := 0
			c.occurrences(fm.nocase, fm.pat, func(off int) bool {
				if !s.fullword || fullwordOK(c.data, off, len(fm.pat), fm.wide) {
					hits = append(hits, hit{off, len(fm.pat)})
					n++
				}
				return n < limit
			})
		}
		if len(s.forms) > 1 {
			sort.SliceStable(hits, func(i, j int) bool { return hits[i].off < hits[j].off })
			w := 0
			for i, h := range hits {
				if i == 0 || h.off != hits[w-1].off {
					hits[w] = h
					w++
				}
			}
			hits = hits[:w]
		}
	} else {
		done := false
		if s.win {
			hits, done = c.hexWindows(s, limit)
		}
		if !done {
			hits = nil
			present := true
			if s.req != nil {
				present = false
				c.occurrences(s.reqFold, s.req, func(int) bool { present = true; return false })
			}
			if present {
				c.scanRe(s.re, s.span, func(off, ln int) bool {
					if !s.fullword || fullwordOK(c.data, off, ln, false) {
						hits = append(hits, hit{off, ln})
					}
					return len(hits) < limit
				})
			}
		}
	}
	if c.timedOut {
		m.ok = false
		return m
	}
	m.full = len(hits) < limit
	if len(hits) > maxHits {
		hits = hits[:maxHits]
	}
	for _, h := range hits {
		m.offs = append(m.offs, h.off)
		m.lens = append(m.lens, h.ln)
	}
	c.cache[s] = m
	return m
}

// hexWindows finds the matches of a hex string by reading only the windows
// around the occurrences of its anchor. It reports false when there are too
// many occurrences; the caller then reads the whole data.
func (c *ectx) hexWindows(s *ystr, limit int) ([]hit, bool) {
	var occ []int
	c.occurrences(false, s.anchor, func(off int) bool {
		occ = append(occ, off)
		return len(occ) <= 4096
	})
	if len(occ) > 4096 {
		return nil, false
	}
	found := map[int]int{}
	for _, o := range occ {
		if len(found) >= limit || c.expired() {
			break
		}
		lo, hi := o-s.maxBef, o+len(s.anchor)+s.maxAft
		if lo < 0 {
			lo = 0
		}
		if hi > len(c.data) {
			hi = len(c.data)
		}
		w := latin1(c.data[lo:hi])
		pos, orig := 0, 0
		for pos < len(w) {
			loc := s.re.FindStringIndex(w[pos:])
			if loc == nil {
				break
			}
			st, en := pos+loc[0], pos+loc[1]
			off := orig + utf8.RuneCountInString(w[pos:st])
			found[lo+off] = utf8.RuneCountInString(w[st:en])
			_, wd := utf8.DecodeRuneInString(w[st:])
			pos, orig = st+wd, off+1
		}
	}
	if c.expired() {
		return nil, true
	}
	hits := make([]hit, 0, len(found))
	for o, l := range found {
		hits = append(hits, hit{o, l})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].off < hits[j].off })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, true
}

func latin1(b []byte) string {
	n := len(b)
	for _, x := range b {
		if x >= 0x80 {
			n++
		}
	}
	out := make([]byte, 0, n)
	for _, x := range b {
		if x < 0x80 {
			out = append(out, x)
		} else {
			out = append(out, 0xC0|x>>6, 0x80|x&0x3F)
		}
	}
	return string(out)
}

// --- nodes ---

type litN struct{ v val }

func (n *litN) eval(*ectx) val { return n.v }

type sizeN struct{}

func (*sizeN) eval(c *ectx) val { return vint(c.size) }

type hashN struct{}

func (*hashN) eval(c *ectx) val {
	if isZero32(c.f.SHA256) {
		return undef
	}
	return val{k: 3, s: hex.EncodeToString(c.f.SHA256[:])}
}

type negN struct{ x node }

func (n *negN) eval(c *ectx) val {
	v := n.x.eval(c)
	if v.k != 1 && v.k != 2 {
		return undef
	}
	return vint(-v.n)
}

type notN struct{ x node }

func (n *notN) eval(c *ectx) val {
	if b, ok := n.x.eval(c).truth(); ok {
		return vbool(!b)
	}
	return undef
}

type andN struct{ l, r node }

func (n *andN) eval(c *ectx) val {
	a, aok := n.l.eval(c).truth()
	if aok && !a {
		return vbool(false)
	}
	b, bok := n.r.eval(c).truth()
	if bok && !b {
		return vbool(false)
	}
	if aok && bok {
		return vbool(true)
	}
	return undef
}

type orN struct{ l, r node }

func (n *orN) eval(c *ectx) val {
	a, aok := n.l.eval(c).truth()
	if aok && a {
		return vbool(true)
	}
	b, bok := n.r.eval(c).truth()
	if bok && b {
		return vbool(true)
	}
	if aok && bok {
		return vbool(false)
	}
	return undef
}

type binN struct {
	op   string
	l, r node
}

func (n *binN) eval(c *ectx) val {
	a, b := n.l.eval(c), n.r.eval(c)
	if a.k == 0 || b.k == 0 {
		return undef
	}
	if a.k == 3 || b.k == 3 {
		if a.k != b.k {
			return undef
		}
		eq := strings.EqualFold(a.s, b.s)
		switch n.op {
		case "==":
			return vbool(eq)
		case "!=":
			return vbool(!eq)
		}
		return undef
	}
	x, y := a.n, b.n
	switch n.op {
	case "==":
		return vbool(x == y)
	case "!=":
		return vbool(x != y)
	case "<":
		return vbool(x < y)
	case "<=":
		return vbool(x <= y)
	case ">":
		return vbool(x > y)
	case ">=":
		return vbool(x >= y)
	case "+":
		return vint(x + y)
	case "-":
		return vint(x - y)
	case "*":
		return vint(x * y)
	case "\\":
		if y == 0 {
			return undef
		}
		return vint(x / y)
	case "%":
		if y == 0 {
			return undef
		}
		return vint(x % y)
	}
	return undef
}

type readN struct {
	w      int
	be     bool
	signed bool
	off    node
}

func (n *readN) eval(c *ectx) val {
	o := n.off.eval(c)
	if o.k != 1 && o.k != 2 {
		return undef
	}
	l := int64(len(c.data))
	if o.n < 0 || l < int64(n.w) || o.n > l-int64(n.w) {
		return undef
	}
	b := c.data[o.n : o.n+int64(n.w)]
	var u uint64
	if n.be {
		for _, x := range b {
			u = u<<8 | uint64(x)
		}
	} else {
		for i := len(b) - 1; i >= 0; i-- {
			u = u<<8 | uint64(b[i])
		}
	}
	if n.signed {
		switch n.w {
		case 1:
			return vint(int64(int8(u)))
		case 2:
			return vint(int64(int16(u)))
		default:
			return vint(int64(int32(u)))
		}
	}
	return vint(int64(u))
}

type varN struct{ name string }

func (n *varN) eval(c *ectx) val {
	for i := len(c.vars) - 1; i >= 0; i-- {
		if c.vars[i].name == n.name {
			return vint(c.vars[i].n)
		}
	}
	return undef
}

type ruleN struct{ r *yrule }

func (n *ruleN) eval(c *ectx) val { return c.rule(n.r) }

type strRef struct {
	s    *ystr
	anon bool
}

func (r strRef) get(c *ectx) *ystr {
	if r.anon {
		return c.anon
	}
	return r.s
}

// presence of a string: true when found, false when the data is whole and it
// is not there, undefined when the data is cut off.
func (c *ectx) present(s *ystr) val {
	if s == nil {
		return undef
	}
	m := c.find(s, 1)
	switch {
	case !m.ok:
		return undef
	case len(m.offs) > 0:
		return vbool(true)
	case c.complete:
		return vbool(false)
	}
	return undef
}

type presN struct{ ref strRef }

func (n *presN) eval(c *ectx) val { return c.present(n.ref.get(c)) }

type atN struct {
	ref strRef
	at  node
}

func (n *atN) eval(c *ectx) val {
	s := n.ref.get(c)
	o := n.at.eval(c)
	if s == nil || (o.k != 1 && o.k != 2) {
		return undef
	}
	m := c.matchesOf(s)
	if !m.ok {
		return undef
	}
	for _, x := range m.offs {
		if int64(x) == o.n {
			return vbool(true)
		}
	}
	if c.complete && m.full {
		return vbool(false)
	}
	return undef
}

type inN struct {
	ref    strRef
	lo, hi node
}

func (n *inN) eval(c *ectx) val {
	s := n.ref.get(c)
	lo, hi := n.lo.eval(c), n.hi.eval(c)
	if s == nil || (lo.k != 1 && lo.k != 2) || (hi.k != 1 && hi.k != 2) {
		return undef
	}
	m := c.matchesOf(s)
	if !m.ok {
		return undef
	}
	for _, x := range m.offs {
		if int64(x) >= lo.n && int64(x) <= hi.n {
			return vbool(true)
		}
	}
	if c.complete && m.full {
		return vbool(false)
	}
	return undef
}

type countN struct{ ref strRef }

func (n *countN) eval(c *ectx) val {
	s := n.ref.get(c)
	if s == nil {
		return undef
	}
	m := c.matchesOf(s)
	if !m.ok || !c.complete || !m.full {
		return undef
	}
	return vint(int64(len(m.offs)))
}

type posN struct {
	ref    strRef
	idx    node
	length bool
}

func (n *posN) eval(c *ectx) val {
	s := n.ref.get(c)
	if s == nil {
		return undef
	}
	i := int64(1)
	if n.idx != nil {
		v := n.idx.eval(c)
		if v.k != 1 && v.k != 2 {
			return undef
		}
		i = v.n
	}
	m := c.matchesOf(s)
	if !m.ok || i < 1 || i > int64(len(m.offs)) {
		return undef
	}
	if n.length {
		return vint(int64(m.lens[i-1]))
	}
	return vint(int64(m.offs[i-1]))
}

// quantify folds the answers of total items under a quantifier: 'a' any, 'A'
// all, 'n' none, 'N' at least n. It stops as soon as the answer is known.
func quantify(c *ectx, kind byte, n, total int, f func(i int) (bool, bool)) val {
	t, u, fl := 0, 0, 0
	for i := 0; i < total; i++ {
		if c.expired() {
			return undef
		}
		b, ok := f(i)
		switch {
		case !ok:
			u++
		case b:
			t++
		default:
			fl++
		}
		switch kind {
		case 'a':
			if t >= 1 {
				return vbool(true)
			}
		case 'A':
			if fl >= 1 {
				return vbool(false)
			}
		case 'n':
			if t >= 1 {
				return vbool(false)
			}
		case 'N':
			if t >= n {
				return vbool(true)
			}
			if t+u+(total-i-1) < n {
				return vbool(false)
			}
		}
	}
	switch kind {
	case 'a':
		if u == 0 {
			return vbool(false)
		}
	case 'A', 'n':
		if u == 0 {
			return vbool(true)
		}
	case 'N':
		if t >= n {
			return vbool(true)
		}
		if t+u < n {
			return vbool(false)
		}
	}
	return undef
}

type ofN struct {
	kind byte
	n    int
	set  []*ystr
}

func (n *ofN) eval(c *ectx) val {
	return quantify(c, n.kind, n.n, len(n.set), func(i int) (bool, bool) {
		return c.present(n.set[i]).truth()
	})
}

type forOfN struct {
	kind byte
	n    int
	set  []*ystr
	body node
}

func (n *forOfN) eval(c *ectx) val {
	old := c.anon
	defer func() { c.anon = old }()
	return quantify(c, n.kind, n.n, len(n.set), func(i int) (bool, bool) {
		c.anon = n.set[i]
		return n.body.eval(c).truth()
	})
}

type forInN struct {
	kind   byte
	n      int
	name   string
	lo, hi node
	body   node
}

const maxLoop = 1 << 20

func (n *forInN) eval(c *ectx) val {
	lo, hi := n.lo.eval(c), n.hi.eval(c)
	if (lo.k != 1 && lo.k != 2) || (hi.k != 1 && hi.k != 2) {
		return undef
	}
	total := hi.n - lo.n + 1
	if total < 0 {
		total = 0
	}
	if total > maxLoop {
		return undef
	}
	c.vars = append(c.vars, loopVar{name: n.name})
	idx := len(c.vars) - 1
	defer func() { c.vars = c.vars[:idx] }()
	return quantify(c, n.kind, n.n, int(total), func(i int) (bool, bool) {
		c.vars[idx].n = lo.n + int64(i)
		return n.body.eval(c).truth()
	})
}

// b64Variant is the base64 text that a string leaves at one of the three
// alignments, without the characters that depend on the bytes around it.
func b64Variant(text []byte, i int) string {
	buf := make([]byte, i+len(text))
	copy(buf[i:], text)
	enc := base64Std(buf)
	lead := [3]int{0, 2, 3}[i]
	trail := 0
	if len(buf)%3 != 0 {
		trail = 1
	}
	if len(enc)-lead-trail <= 0 {
		return ""
	}
	return enc[lead : len(enc)-trail]
}

func base64Std(b []byte) string {
	return strings.TrimRight(base64.StdEncoding.EncodeToString(b), "=")
}
