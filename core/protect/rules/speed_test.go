package rules

import (
	"math/rand/v2"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// speedRules are the shipped rules and, on a Mac that has them, Apple's.
func speedRules(t *testing.T) (quick, plain *Set) {
	t.Helper()
	sets := []*Set{shippedSet(t)}
	if xp, _, _ := LoadXProtect(XProtectDir); xp != nil {
		sets = append(sets, xp)
	}
	quick, plain = Merge(sets...), Merge(sets...)
	quick.SetBudget(time.Hour)
	plain.SetBudget(time.Hour)
	plain.plain = true
	return quick, plain
}

// parts are pieces of what the rules look for: the bytes of their strings,
// whole and cut, in both cases.
func parts(s *Set) [][]byte {
	var out [][]byte
	var fixed func(p *fixedPat)
	fixed = func(p *fixedPat) {
		if p == nil {
			return
		}
		// A match of the pattern, as far as each place names its bytes.
		b := make([]byte, len(p.places))
		for i, c := range p.places {
			for x := range 256 {
				if c.has(byte(x)) {
					b[i] = byte(x)
				}
			}
		}
		out = append(out, b)
	}
	for _, r := range s.yr {
		for _, y := range r.strs {
			for _, f := range y.forms {
				out = append(out, f.pat)
			}
			out = append(out, y.req, y.anchor)
			fixed(y.fixed)
		}
	}
	for _, r := range s.byts {
		for _, p := range r.patterns {
			out = append(out, p.b)
		}
	}
	for _, e := range s.xp {
		for _, n := range e.nodes {
			out = append(out, n.pattern, n.req)
		}
	}
	return slices.DeleteFunc(out, func(b []byte) bool { return len(b) == 0 })
}

func TestQuickWaysFindTheSame(t *testing.T) {
	quick, plain := speedRules(t)
	all := parts(quick)
	r := rand.New(rand.NewPCG(3, 4))
	heads := []string{"\xcf\xfa\xed\xfe\x0c\x00\x00\x01", "#!/bin/sh\n", "FasdUAS ", "plain "}
	found, cut := 0, 0
	for i := range 160 {
		b := []byte(heads[i%len(heads)])
		n := 100 + r.IntN(1500)
		// Few pieces from a small window of the rules hold many strings of one
		// rule together, so that conditions come true.
		from := r.IntN(len(all))
		for range n / 8 {
			p := all[r.IntN(len(all))]
			if i%2 == 0 {
				p = all[(from+r.IntN(40))%len(all)]
			}
			p = slices.Clone(p)
			switch r.IntN(10) {
			case 0:
				p = p[:r.IntN(len(p))+1]
				cut++
			case 1:
				for j := range p {
					if p[j] >= 'a' && p[j] <= 'z' && r.IntN(2) == 0 {
						p[j] -= 32
					}
				}
			case 2:
				p[r.IntN(len(p))] = byte(r.IntN(256))
			}
			b = append(append(b, p...), byte(r.IntN(256)))
		}
		f := Facts{Head: b, Path: "/x/y"}
		want := plain.MatchFileResult(f)
		if got := quick.MatchFileResult(f); !reflect.DeepEqual(got, want) {
			t.Fatalf("file %d: quick %+v\nplain %+v", i, got, want)
		}
		found += len(want.Matches)
	}
	if found == 0 || cut == 0 {
		t.Fatalf("nothing was compared: %d findings, %d cut", found, cut)
	}
	// Every sample of the shipped rules, and the honest script that shares
	// words with it.
	for _, c := range shipped {
		for _, text := range []string{string(sample(c.marks)), strings.ReplaceAll(c.honest, "~", "")} {
			for _, head := range heads {
				b := []byte(head + text)
				want := plain.MatchFile(Facts{Head: b})
				if got := quick.MatchFile(Facts{Head: b}); !reflect.DeepEqual(got, want) {
					t.Fatalf("%s: quick %+v, plain %+v", c.id, got, want)
				}
			}
		}
	}
}

// Each fixed pattern finds the places its expression finds, overlapping ones too.
func TestFixedPatternEqualsExpression(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for _, src := range []string{`(?s)\x{61}.\x{62}[\x{00}-\x{02}]`, `(?s)aa`, `(?i)ab\x{00}a`, `a.a`, `(?s)[^a]b\x{ff}`,
		`(?s)\x{01}[\x{a0}-\x{af}]{3}\x{01}`, `(?i)k\x{e5}s\x{01}`} {
		p := fixedOf(regexp.MustCompile(src))
		if p == nil {
			t.Fatal(src, "has no fixed form")
		}
		re := regexp.MustCompile(src)
		for range 3000 {
			b := make([]byte, r.IntN(40))
			for i := range b {
				b[i] = []byte("aAbBkKsS\x00\x01\x02\n\xff\xa0\xaf\xc5\xe5")[r.IntN(17)]
			}
			var want, got []int
			c := newCtx(&Facts{}, b, time.Hour)
			c.scanRe(re, reSpan(src), func(off, _ int) bool { want = append(want, off); return true })
			c.findFixed(p, func(off int) bool { got = append(got, off); return true })
			if !slices.Equal(got, want) {
				t.Fatalf("%s on %q: %v, want %v", src, b, got, want)
			}
		}
	}
	for _, src := range []string{`ab+`, `a(b|cd)`, `a.{0,3}b`, `^ab`, `[ab][cd]`} {
		if fixedOf(regexp.MustCompile(src)) != nil {
			t.Error(src, "must be left to the expression")
		}
	}
}

// borderRules hold one string of each way of the search.
const borderRules = `
rule border_text { strings: $a = "zq-needle-7731" condition: $a }
rule border_case { strings: $a = "Zq-NoCase-5520" nocase condition: $a }
rule border_wide { strings: $a = "zqwide4418" wide condition: $a }
rule border_hex { strings: $a = { 7a 71 ?? 99 88 [-] 77 } $b = { 7a 71 ?? 99 88 66 } condition: any of them }
rule border_re { strings: $a = /zq\.expr[0-9]{3}/ condition: $a }
rule border_count { strings: $a = "zq-needle-7731" condition: #a == 2 }
rule border_end { strings: $a = "zq-needle-7731" condition: $a at filesize - 14 }
`

var borderParts = []string{"zq-needle-7731", "zQ-nOcASE-5520", "z\x00q\x00w\x00i\x00d\x00e\x004\x004\x001\x008\x00",
	"zq\x01\x99\x88\x66", "zq.expr123"}

func borderSets(t *testing.T) (quick, plain *Set) {
	t.Helper()
	var sets [2]*Set
	for i := range sets {
		y, st, err := FromYARA([]byte(borderRules), "test")
		if err != nil || st.Skipped != 0 {
			t.Fatal(st, err)
		}
		sets[i] = Merge(y, shippedSet(t))
		sets[i].SetBudget(time.Hour)
	}
	sets[1].plain = true
	return sets[0], sets[1]
}

// Words that lie over the borders of the blocks, and files of which only the
// start is given.
func TestQuickWaysAtBordersAndCutFiles(t *testing.T) {
	quick, plain := borderSets(t)
	found := 0
	for _, border := range []int{blockSize, chunkSize, 4 << 20} {
		for i, part := range borderParts {
			b := make([]byte, border+100)
			copy(b, "#!/bin/sh\n")
			at := border - 1 - i%len(part)
			copy(b[at:], part)
			for _, f := range []Facts{{Head: b}, {Head: b[:at+len(part)], Size: int64(len(b))}, {Head: b[:at+2], Size: int64(len(b))}} {
				want := plain.MatchFileResult(f)
				if got := quick.MatchFileResult(f); !reflect.DeepEqual(got, want) {
					t.Fatalf("border %d, %q, head %d: quick %+v, plain %+v", border, part, len(f.Head), got, want)
				}
				found += len(want.Matches)
			}
		}
	}
	if found < 2*3*len(borderParts) {
		t.Fatal("too little was found:", found)
	}
}

// A time that ends says "incomplete" and names nothing that is not there.
func TestQuickWaysAtTheEndOfTheTime(t *testing.T) {
	quick, plain := borderSets(t)
	b := []byte("#!/bin/sh\n" + strings.Join(borderParts, " ") + "\n" + string(sample(shipped[0].marks)))
	all := ids(plain.MatchFile(Facts{Head: b}))
	quick.SetBudget(time.Nanosecond)
	r := quick.MatchFileResult(Facts{Head: b})
	if !r.Incomplete {
		t.Fatal("not marked incomplete")
	}
	for _, m := range r.Matches {
		if !has(all, m.RuleID) {
			t.Error("not in the full search:", m.RuleID)
		}
	}
	// Byte rules take no part of the time.
	if !has(ids(r.Matches), shipped[0].id) {
		t.Error("the byte rule was lost:", ids(r.Matches))
	}
}

// Several files at once share the tables of a set.
func TestQuickWaysWithFilesAtOnce(t *testing.T) {
	quick, plain := borderSets(t)
	var wg sync.WaitGroup
	for i, part := range borderParts {
		b := []byte("#!/bin/sh\n" + strings.Repeat("x", i*100) + part)
		want := plain.MatchFileResult(Facts{Head: b})
		if len(want.Matches) == 0 {
			t.Fatalf("%q matched nothing", part)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				if got := quick.MatchFileResult(Facts{Head: b}); !reflect.DeepEqual(got, want) {
					t.Errorf("%q: %+v, want %+v", part, got, want)
					return
				}
			}
		}()
	}
	wg.Wait()
}
