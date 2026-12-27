//go:build preentest

package rules

import (
	"math/rand/v2"
	"reflect"
	"regexp"
	"testing"
	"time"
)

// The search around the required word finds what the search of the whole file
// finds: the expressions of the shipped rules and of XProtect with a short
// word, and made-up ones, on random files with pieces planted in them.
func TestSearchAroundTheWordEqualsWholeSearch(t *testing.T) {
	type one struct {
		re    *regexp.Regexp
		req   []byte
		fold  bool
		span  int
		parts []string
	}
	var all []one
	for _, x := range []struct{ re, part string }{
		{`(?s)\x{50}\x{58}(?:\x{90}\x{90}|\x{90}\x{90}\x{90})\x{50}`, "PX\x90\x90\x90P"},
		{`(?s)ab(?s:.){0,6}cd`, "abxxcd"},
		{`(?i)(?s)a2.{2,5}zz`, "A2...ZZ"},
		{`(?s)q{1,3}k9`, "qqqk9"},
	} {
		req, fold := requiredBytes(x.re)
		all = append(all, one{regexp.MustCompile(x.re), req, fold, reSpan(x.re), []string{x.part}})
	}
	q, _ := speedRules(t)
	for _, r := range q.yr {
		for _, s := range r.strs {
			if s.re != nil && s.req != nil && len(s.req) < 4 {
				all = append(all, one{s.re, s.req, s.reqFold, s.span, []string{string(s.req), string(s.anchor)}})
			}
		}
	}
	rnd := rand.New(rand.NewPCG(11, 12))
	found := 0
	for i := range 40 {
		x := all[i%4]
		if i >= 8 && len(all) > 4 {
			x = all[4+rnd.IntN(len(all)-4)]
		}
		size := 1 + rnd.IntN(3*chunkSize/2)
		if i%4 == 3 {
			size = 1 + rnd.IntN(64)
		}
		data := make([]byte, 0, size+64)
		for len(data) < size {
			if rnd.IntN(2000) == 0 || size < 100 {
				data = append(data, x.parts[0]...)
			}
			data = append(data, byte(rnd.IntN(256)))
		}
		type hit struct{ off, ln int }
		run := func(plain bool) (out []hit) {
			c := &ectx{data: data, plain: plain, deadline: time.Now().Add(time.Hour)}
			c.scanFor(x.re, x.req, x.fold, x.span, func(off, ln int) bool {
				out = append(out, hit{off, ln})
				return len(out) < 500
			})
			return out
		}
		want := run(true)
		if got := run(false); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s on %d bytes: %d matches, want %d", x.re, len(data), len(got), len(want))
		}
		found += len(want)
	}
	if found == 0 {
		t.Fatal("nothing was compared")
	}
}
