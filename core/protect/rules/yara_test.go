package rules

import (
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"testing"
	"time"
)

func yset(t *testing.T, src string) (*Set, Stats) {
	t.Helper()
	s, st, err := FromYARA([]byte(src), "t")
	if err != nil {
		t.Fatalf("FromYARA: %v\n%s", err, src)
	}
	return s, st
}

func hasRule(s *Set, data []byte, name string) bool {
	for _, m := range s.MatchFile(Facts{Size: int64(len(data)), Head: data}) {
		if m.Family == name {
			return true
		}
	}
	return false
}

type ycase struct {
	name string
	src  string // body of rule r: strings and condition
	yes  []string
	no   []string
}

func (c ycase) run(t *testing.T) {
	t.Run(c.name, func(t *testing.T) {
		s, st := yset(t, "rule r {\n"+c.src+"\n}")
		if st.Loaded != 1 {
			t.Fatalf("rule not loaded: %+v", st)
		}
		for _, d := range c.yes {
			if !hasRule(s, []byte(d), "r") {
				t.Errorf("must match %q", d)
			}
		}
		for _, d := range c.no {
			if hasRule(s, []byte(d), "r") {
				t.Errorf("must not match %q", d)
			}
		}
	})
}

func TestYaraStrings(t *testing.T) {
	for _, c := range []ycase{
		{"text", `strings: $a = "abc" condition: $a`, []string{"xxabcxx", "abc"}, []string{"xxabxx", "", "ABC"}},
		{"escapes", `strings: $a = "a\x41\n\t\\\"" condition: $a`, []string{"aA\n\t\\\""}, []string{"aa\n\t\\\""}},
		{"wide", `strings: $a = "ab" wide condition: $a`, []string{"x\x00a\x00b\x00"}, []string{"ab"}},
		{"ascii wide", `strings: $a = "ab" ascii wide condition: $a`, []string{"ab", "a\x00b\x00"}, []string{"a b"}},
		{"nocase", `strings: $a = "abc" nocase condition: $a`, []string{"xABCx", "aBc"}, []string{"xabx"}},
		{"fullword", `strings: $a = "abc" fullword condition: $a`, []string{" abc ", "abc", "x-abc."}, []string{"xabc", "abcd", "1abc"}},
		{"wide nocase fullword", `strings: $a = "abc" wide nocase fullword condition: $a`,
			[]string{" \x00A\x00b\x00C\x00 \x00", "A\x00b\x00C\x00"}, []string{"x\x00A\x00b\x00C\x00", "A\x00b\x00C\x00d\x00", "AbC"}},
		{"xor all", `strings: $a = "abc" xor condition: $a`, []string{xorS("abc", 0x41), "abc", xorS("abc", 0xff)}, []string{"abd"}},
		{"xor range", `strings: $a = "abc" xor(1-2) condition: $a`, []string{xorS("abc", 1), xorS("abc", 2)}, []string{xorS("abc", 3), xorS("abc", 0)}},
		{"xor wide", `strings: $a = "ab" wide xor(5) condition: $a`, []string{xorS("a\x00b\x00", 5)}, []string{xorS("ab", 5)}},
		{"base64 aligned 0", `strings: $a = "Hello World!!" base64 condition: $a`, []string{b64Of("", "Hello World!!"), b64Of("x", "Hello World!!"), b64Of("xy", "Hello World!!")}, []string{b64Of("", "Hello World!?"), "Hello World!!"}},
		{"base64wide", `strings: $a = "Hello World!!" base64wide condition: $a`, []string{wideS(b64Of("ab", "Hello World!!"))}, []string{b64Of("ab", "Hello World!!")}},
		{"hex bytes and wildcards", `strings: $a = { 48 ?? 4C 4? ?F } condition: $a`, []string{"xH?L@\x0f", "H\x00L\x4f\xff"}, []string{"H?L\x50\x0f", "H?L@\x10"}},
		{"hex jump", `strings: $a = { 41 [1-3] 42 } condition: $a`, []string{"A.B", "A...B"}, []string{"AB", "A....B"}},
		{"hex jump fixed and open", `strings: $a = { 41 [2] 42 [2-] 43 } condition: $a`, []string{"A..B..C", "A..B.......C"}, []string{"A.B..C", "A..B.C"}},
		{"hex alternation", `strings: $a = { 41 ( 42 | 43 43 | 44 [1] 45 ) 46 } condition: $a`, []string{"ABF", "ACCF", "AD.EF"}, []string{"ACF", "AF", "ADEF"}},
		{"regex", `strings: $a = /ab+c[0-9]{2}/ condition: $a`, []string{"xabbbc42"}, []string{"abc4", "ac42"}},
		{"regex flag i", `strings: $a = /ab+c/i condition: $a`, []string{"xABBc"}, []string{"ac"}},
		{"regex escaped slash and dot", `strings: $a = /a\/b.c/ condition: $a`, []string{"a/bxc"}, []string{"a/b\nc", "axbxc"}},
		{"regex flag s", `strings: $a = /a.c/s condition: $a`, []string{"a\nc"}, []string{"ac"}},
		{"regex high bytes", `strings: $a = /\xe8[\x80-\xff]{2}/ condition: $a`, []string{"\xe8\x90\xff"}, []string{"\xe8\x10\xff", "\xe8\x90"}},
		{"regex fullword", `strings: $a = /ab+/ fullword condition: $a`, []string{" abb ", "ab"}, []string{"xab", "abc"}},
	} {
		c.run(t)
	}
}

func xorS(s string, k byte) string {
	b := []byte(s)
	for i := range b {
		b[i] ^= k
	}
	return string(b)
}

func wideS(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		sb.WriteByte(s[i])
		sb.WriteByte(0)
	}
	return sb.String()
}

func b64Of(prefix, s string) string {
	return "<<" + base64.StdEncoding.EncodeToString([]byte(prefix+s)) + ">>"
}

func TestYaraConditions(t *testing.T) {
	for _, c := range []ycase{
		{"filesize", `condition: filesize < 4 and filesize >= 2`, []string{"ab", "abc"}, []string{"a", "abcd"}},
		{"size suffix", `condition: filesize < 1KB`, []string{"ab"}, []string{strings.Repeat("x", 1024)}},
		{"uint", `condition: uint8(0) == 0x41 and uint16(0) == 0x4241 and uint16be(0) == 0x4142 and uint32(0) == 0x44434241 and uint32be(0) == 0x41424344`, []string{"ABCD"}, []string{"ABCE", "AB"}},
		{"arith", `condition: (filesize + 2) * 3 == 15 and filesize \ 2 == 1 and 7 - filesize == 4`, []string{"abc"}, []string{"ab"}},
		{"not or paren", `strings: $a = "a" $b = "b" condition: not ($a and $b) or $a at 0`, []string{"a", "b", "ab"}, []string{"ba"}},
		{"at", `strings: $a = "ab" condition: $a at 2`, []string{"xxab"}, []string{"abxx", "xab"}},
		{"in", `strings: $a = "ab" condition: $a in (1..3)`, []string{"xab", "xxxab"}, []string{"ab", "xxxxab"}},
		{"count", `strings: $a = "ab" condition: #a == 2 and #a > 1 and #a <= 2`, []string{"abxab", "ababab"[:4]}, []string{"ab", "abxabxab"}},
		{"offset and length", `strings: $a = /xb+/ condition: @a[1] == 1 and !a[1] == 3 and @a[2] == 5 and !a[2] == 3`, []string{"axbbyxbb"}, []string{"axbbyxb", "axbyxbb"}},
		{"of them", `strings: $a = "a" $b = "b" $c = "c" condition: 2 of them`, []string{"abx", "cb"}, []string{"a", "x"}},
		{"all of them", `strings: $a = "a" $b = "b" condition: all of them`, []string{"ab"}, []string{"a"}},
		{"any of set", `strings: $a1 = "a" $a2 = "z" $b = "b" condition: any of ($a*)`, []string{"a", "z"}, []string{"b"}},
		{"none of", `strings: $a1 = "a" $b = "b" condition: none of ($a*) and $b`, []string{"b"}, []string{"ab", "x"}},
		{"set with plain and wild", `strings: $a1 = "a" $a2 = "z" $c = "c" condition: all of ($a*, $c)`, []string{"azc"}, []string{"ac", "az"}},
		{"for of at", `strings: $a1 = "ab" $a2 = "cd" condition: for any of ($a*) : ( $ at 1 )`, []string{"xab", "xcd"}, []string{"ab", "xxab"}},
		{"for all of in", `strings: $a1 = "ab" $a2 = "cd" condition: for all of ($a*) : ( $ in (0..4) )`, []string{"abcd", "cdxab"}, []string{"abxxxxcd", "ab"}},
		{"for of count", `strings: $a1 = "a" $a2 = "b" condition: for 2 of ($a*) : ( # > 1 )`, []string{"aabb"}, []string{"aab", "ab"}},
		{"for all i", `condition: for all i in (1..3) : ( uint8(i - 1) == 0x40 + i )`, []string{"ABCD", "ABC"}, []string{"ABXD", "AB"}},
		{"for N i over counts", `strings: $a = "ab" condition: for 2 i in (1..#a - 1) : ( @a[i] + 3 == @a[i+1] )`, []string{"ab.ab.ab", "ab.ab.ab.ab"}, []string{"ab.ab", "ab..ab..ab"}},
		{"nested uint offsets", `condition: uint32(uint32be(0x10)) == 0xfeedface`,
			[]string{"\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x14\xce\xfa\xed\xfe"},
			[]string{"\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x15\xce\xfa\xed\xfe", "short"}},
		{"read beyond input", `condition: uint32(0) == 0x44434241 or uint8(100) == 1`, []string{"ABCD"}, []string{"ABC", "ABCE"}},
		{"read beyond input is not true", `condition: not (uint8(100) == 1)`, nil, []string{"x"}},
		{"missing string index", `strings: $a = "a" condition: @a[2] == 5`, nil, []string{"a", "xxxxxa"}},
		{"meta and tags", "meta:\n author = \"x\"\n n = 3\n ok = true\n strings: $a = \"q\" condition: $a", []string{"q"}, nil},
	} {
		c.run(t)
	}
}

func TestYaraRuleReferencesAndPrivate(t *testing.T) {
	s, st := yset(t, `
private rule Magic { condition: uint16(0) == 0x4241 }
rule uses { strings: $a = "zz" condition: Magic and $a }
rule both { condition: uses and filesize > 3 }
`)
	if st.Rules != 3 || st.Loaded != 3 {
		t.Fatalf("stats %+v", st)
	}
	d := []byte("ABzz")
	got := s.MatchFile(Facts{Size: 4, Head: d})
	if len(got) != 2 || got[0].Family != "uses" || got[1].Family != "both" {
		t.Errorf("matches %+v", got)
	}
	for _, m := range got {
		if m.Family == "Magic" {
			t.Error("private rule reported")
		}
	}
	if hasRule(s, []byte("xBzz"), "uses") {
		t.Error("private rule ignored")
	}
}

func TestYaraHashCondition(t *testing.T) {
	data := []byte("hello")
	h := sha256.Sum256(data)
	s, _ := yset(t, `import "hash"
rule r { condition: filesize == 5 and hash.sha256(0, filesize) == "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" }`)
	if !s.hasMatch(Facts{Size: 5, Head: data, SHA256: h}) {
		t.Error("hash rule did not match")
	}
	if s.hasMatch(Facts{Size: 5, Head: []byte("jello"), SHA256: sha256.Sum256([]byte("jello"))}) {
		t.Error("matched another hash")
	}
	if s.hasMatch(Facts{Size: 5, Head: data}) {
		t.Error("matched without a hash")
	}
}

func (s *Set) hasMatch(f Facts) bool { return len(s.MatchFile(f)) > 0 }

func TestYaraSkipsOutsideTheSubset(t *testing.T) {
	src := `import "pe"
rule uses_pe { condition: pe.is_dll() }
rule backref { strings: $a = /(a)\1/ condition: $a }
rule lookahead { strings: $a = /a(?=b)/ condition: $a }
rule possessive { strings: $a = /a++b/ condition: $a }
rule matches_op { strings: $a = "x" condition: $a matches /x/ }
rule bitop { condition: (uint8(0) & 1) == 1 }
rule dep { condition: uses_pe }
rule neg_hex { strings: $a = { ~41 42 } condition: $a }
rule custom_b64 { strings: $a = "abc" base64("!@#$%^&*()_+-=[]{}|;:',./<>?abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUV") condition: $a }
rule okay { strings: $a = "ok" condition: $a }
`
	s, st := yset(t, src)
	if st.Rules != 10 || st.Loaded != 1 || st.Skipped != 9 {
		t.Fatalf("stats %+v", st)
	}
	for _, want := range []string{"module pe", "regular expression with a back reference", "regular expression with look-around",
		"regular expression with a possessive quantifier", "operator matches", "bitwise operator &",
		"depends on a skipped rule", "hex string with a negated byte", "base64 with a custom alphabet"} {
		if st.Reasons[want] != 1 {
			t.Errorf("reason %q: %v", want, st.Reasons)
		}
	}
	if !hasRule(s, []byte("ok"), "okay") || len(s.MatchFile(Facts{Size: 2, Head: []byte("ok")})) != 1 {
		t.Error("the supported rule must still load and match alone")
	}
}

func TestYaraSyntaxErrorSkipsOnlyThatRule(t *testing.T) {
	src := "rule a { strings: $x = \"a\" condition: $x }\n" +
		"rule broken { strings: $x = \"b\" condition: $x and ( }\n" +
		"rule c { strings: $x = \"c\" condition: $x }\n" +
		"rule broken2 { strings: $x = { 41 [ } condition: $x }\n" +
		"private rule d { strings: $x = \"d\" condition: $x }\n"
	s, st := yset(t, src)
	if st.Rules != 5 || st.Loaded != 3 || st.Skipped != 2 {
		t.Fatalf("stats %+v", st)
	}
	if !hasRule(s, []byte("a"), "a") || !hasRule(s, []byte("c"), "c") {
		t.Error("rules around the error were lost")
	}
	// the next rule cannot be found at a line start: the whole file fails
	if _, _, err := FromYARA([]byte(`rule a { condition: ( ) } rule b { condition: true }`), "t"); err == nil {
		t.Error("a rule that cannot be resynchronised must fail the file")
	}
	for _, bad := range []string{"garbage", "rule a { condition: true } /* open", "import 3", "\""} {
		if _, _, err := FromYARA([]byte(bad), "t"); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	// a bad last rule is skipped
	_, st = yset(t, "rule a { condition: true }\nrule b { condition: ( }")
	if st.Loaded != 1 || st.Skipped != 1 {
		t.Errorf("last rule: %+v", st)
	}
}

func TestYaraCutOffData(t *testing.T) {
	s, _ := yset(t, `rule neg { strings: $a = "zz" condition: not $a }
rule pos { strings: $a = "ab" condition: $a }
rule cnt { strings: $a = "ab" condition: #a == 1 }`)
	head := []byte("xxab")
	whole := s.MatchFile(Facts{Size: 4, Head: head})
	if len(whole) != 3 {
		t.Fatalf("whole file: %+v", whole)
	}
	cut := s.MatchFile(Facts{Size: 1000, Head: head})
	if len(cut) != 1 || cut[0].Family != "pos" {
		t.Errorf("cut-off file must match only what it saw: %+v", cut)
	}
}

func TestYaraBudgetIncomplete(t *testing.T) {
	s, _ := yset(t, `rule a { condition: true }`)
	s.SetBudget(time.Nanosecond)
	time.Sleep(time.Millisecond)
	res := s.MatchFileResult(Facts{Size: 1, Head: []byte("x")})
	if !res.Incomplete || len(res.Matches) != 0 {
		t.Errorf("budget: %+v", res)
	}
	s.SetBudget(0)
	if res := s.MatchFileResult(Facts{Size: 1, Head: []byte("x")}); res.Incomplete || len(res.Matches) != 1 {
		t.Errorf("default budget: %+v", res)
	}
}

// A count that reached the cap is not a known count: nothing may be decided
// from it (no false positive and no false negative).
func TestYaraCappedCountIsUndefined(t *testing.T) {
	d := []byte(strings.Repeat("a", 50000))
	for _, cond := range []string{`#a >= 10000 and #a < 10001`, `#a > 20000`, `not ($a at 49999)`, `#a < 20000`, `$a at 49999`} {
		s, _ := yset(t, `rule r { strings: $a = "a" condition: `+cond+` }`)
		if hasRule(s, d, "r") {
			t.Errorf("%s matched on a capped count", cond)
		}
	}
	s, _ := yset(t, `rule r { strings: $a = "a" condition: $a and @a[3] == 2 }`)
	if !hasRule(s, d, "r") {
		t.Error("the first offsets are still known")
	}
}

func TestYaraZeroOfIsNoneOf(t *testing.T) {
	// the shape of Apple's MACOS.SOMA.D: "0 of ( $c* )"
	c := ycase{"0 of", `strings: $a = "aa" $c1 = "c1" $c2 = "c2" condition: $a and 0 of ( $c* )`,
		[]string{"aa"}, []string{"aa c1", "aac2", "c1"}}
	c.run(t)
	ycase{"for 0 of", `strings: $c1 = "c1" condition: for 0 of ($c*) : ( $ at 0 )`, []string{"xc1", "zz"}, []string{"c1"}}.run(t)
}

func TestYaraRegexContextIsNotGuessed(t *testing.T) {
	// anchors and word boundaries lose their context when a long input is read
	// in pieces, so they are outside the subset
	for _, re := range []string{`/^ab/`, `/ab$/`, `/\bab/`, `/a\Bb/`, `/\Aab/`} {
		_, st := yset(t, `rule r { strings: $a = `+re+` condition: $a }`)
		if st.Skipped != 1 || st.Reasons["regular expression with an anchor or word boundary"] != 1 {
			t.Errorf("%s: %+v", re, st)
		}
	}
	ycase{"brace comma", `strings: $a = /xa{,2}y/ condition: $a`, []string{"xy", "xaay"}, []string{"xaaay"}}.run(t)
	ycase{"vertical tab is a space", `strings: $a = /a\sb/ condition: $a`, []string{"a\vb", "a b"}, []string{"ab"}}.run(t)
}

func TestYaraGlobalRuleFailsTheFile(t *testing.T) {
	// a global rule gates every other rule; dropping it would widen them
	if _, _, err := FromYARA([]byte("global rule g { condition: false }\nrule a { condition: true }"), "t"); err == nil {
		t.Error("a file with a global rule must not load")
	}
}

func TestYaraRegexAcrossChunkBorders(t *testing.T) {
	d := make([]byte, 3*chunkSize+10)
	for i := range d {
		d[i] = '.'
	}
	for _, at := range []int{chunkSize - 3, 2*chunkSize - 1, 3*chunkSize - 2} {
		copy(d[at:], "xyz123")
	}
	s, _ := yset(t, `rule r { strings: $a = /xyz[0-9]+/ condition: #a == 3 and @a[2] == `+strconv.Itoa(2*chunkSize-1)+` }`)
	if !hasRule(s, d, "r") {
		t.Error("matches on chunk borders lost or doubled")
	}
}

func TestYaraSkippedGlobalRuleFailsTheFile(t *testing.T) {
	// the global rule itself is outside the subset; the rules after it must not load alone
	src := "import \"pe\"\nglobal rule g { condition: pe.number_of_sections == 1 }\nrule a { condition: true }\n"
	if s, _, err := FromYARA([]byte(src), "t"); err == nil || s != nil {
		t.Error("rules after a skipped global rule loaded")
	}
}

func TestYaraNotSpaceClass(t *testing.T) {
	ycase{"not space", `strings: $a = /a\Sb/ condition: $a`, []string{"axb"}, []string{"a\vb", "a b"}}.run(t)
}

// Size 0 means the Head is the whole file, so a Head over the read limit is a
// cut file: the tail was never read and the size is not the limit.
func TestHeadOverTheLimitWithoutSizeIsCut(t *testing.T) {
	s, _ := yset(t, `rule neg { strings: $a = "TAILMARK" condition: not $a }
rule size { condition: filesize == 67108864 }
rule big { condition: filesize > 67108864 }`)
	d := make([]byte, YaraMax+100)
	copy(d[YaraMax+10:], "TAILMARK")
	res := s.MatchFileResult(Facts{Head: d})
	for _, m := range res.Matches {
		if m.Family != "big" {
			t.Errorf("%s matched a file that was cut", m.Family)
		}
	}
}
