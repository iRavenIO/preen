package rules

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Stats counts what a loader read. Loaded + Skipped = Rules.
type Stats struct {
	Rules   int
	Loaded  int
	Skipped int
	Reasons map[string]int
}

func (s *Stats) skip(reason string) {
	s.Rules++
	s.Skipped++
	if s.Reasons == nil {
		s.Reasons = map[string]int{}
	}
	s.Reasons[reason]++
}

func (s *Stats) load() { s.Rules++; s.Loaded++ }

func (s *Stats) add(o Stats) {
	s.Rules += o.Rules
	s.Loaded += o.Loaded
	s.Skipped += o.Skipped
	for k, v := range o.Reasons {
		if s.Reasons == nil {
			s.Reasons = map[string]int{}
		}
		s.Reasons[k] += v
	}
}

type xpType uint8

const (
	xtNone xpType = iota
	xtExec
	xtOSA
	xtAny
)

type xpNode struct {
	kind    byte // 'l' leaf, 'a' MatchAny, 'A' MatchAll
	kids    []*xpNode
	typ     xpType
	name    string
	hasName bool
	size    int64
	hasSize bool
	pattern []byte
	re      *regexp.Regexp // a pattern with wildcards; read in chunks of Latin-1 text
	req     []byte         // a byte run the pattern must contain
	span    int
	sha1    *[20]byte
	fixed   *fixedPat // stands in for re when every match has one length
}

type xpEntry struct {
	rule  Rule
	nodes []*xpNode
}

// FromXProtectPlist reads Apple's XProtect.plist (XML). Entries that use
// something outside what is supported are skipped and counted.
func FromXProtectPlist(data []byte) (*Set, Stats, error) {
	var st Stats
	root, err := parsePlist(data)
	if err != nil {
		return nil, st, err
	}
	if root.kind != 'a' {
		return nil, st, errors.New("rules: XProtect.plist: top level is not an array")
	}
	set := newSet()
	seen := map[string]int{}
	for _, e := range root.arr {
		if e.kind != 'd' {
			st.skip("entry is not a dictionary")
			continue
		}
		desc, ok := e.str("Description")
		ms := e.dict["Matches"]
		if !ok || desc == "" || ms == nil || ms.kind != 'a' || len(ms.arr) == 0 {
			st.skip("entry without Description or Matches")
			continue
		}
		var nodes []*xpNode
		reason := ""
		for _, m := range ms.arr {
			n, why := compileXP(m, 0)
			if why != "" {
				reason = why
				break
			}
			nodes = append(nodes, n)
		}
		if reason != "" {
			st.skip(reason)
			continue
		}
		id := "xprotect-plist:" + desc
		if seen[desc]++; seen[desc] > 1 {
			id += fmt.Sprintf("#%d", seen[desc])
		}
		set.xp = append(set.xp, &xpEntry{
			rule: Rule{ID: id, Family: desc, Desc: "Apple XProtect signature " + desc,
				Severity: Malware, Source: SourceXProtect},
			nodes: nodes,
		})
		st.load()
	}
	set.index()
	return set, st, nil
}

func compileXP(d *pval, depth int) (*xpNode, string) {
	if depth > 8 {
		return nil, "matches nested too deep"
	}
	if d == nil || d.kind != 'd' {
		return nil, "match is not a dictionary"
	}
	mt, _ := d.str("MatchType")
	if mt == "" {
		mt = "Match"
	}
	if sub := d.dict["Matches"]; sub != nil {
		if sub.kind != 'a' || len(sub.arr) == 0 || (mt != "MatchAny" && mt != "MatchAll") {
			return nil, "unsupported group " + mt
		}
		n := &xpNode{kind: 'a'}
		if mt == "MatchAll" {
			n.kind = 'A'
		}
		for _, k := range sub.arr {
			c, why := compileXP(k, depth+1)
			if why != "" {
				return nil, why
			}
			n.kids = append(n.kids, c)
		}
		return n, ""
	}
	if mt != "Match" {
		return nil, "unsupported MatchType " + mt
	}
	n := &xpNode{kind: 'l'}
	content := false
	if mf := d.dict["MatchFile"]; mf != nil {
		if mf.kind != 'd' {
			return nil, "MatchFile is not a dictionary"
		}
		if t, ok := mf.str("NSURLTypeIdentifierKey"); ok {
			switch t {
			case "public.unix-executable", "com.apple.mach-o-dylib":
				n.typ = xtExec
			case "com.apple.applescript.script":
				n.typ = xtOSA
			case "public.data":
				n.typ = xtAny
			default:
				return nil, "type identifier " + t
			}
		}
		if nm, ok := mf.str("NSURLNameKey"); ok {
			n.name, n.hasName, content = nm, true, true
		}
		if sz := mf.dict["NSURLFileSizeKey"]; sz != nil {
			if sz.kind != 'i' || sz.n < 0 {
				return nil, "bad NSURLFileSizeKey"
			}
			n.size, n.hasSize, content = sz.n, true, true
		}
	}
	if p, ok := d.str("Pattern"); ok {
		lit, re, err := compileXPPattern(p)
		if err != nil {
			return nil, "bad Pattern"
		}
		n.pattern, n.re, content = lit, re, true
		if re != nil {
			n.req, _ = requiredBytes(re.String())
			n.span, n.fixed = reSpan(re.String()), fixedOf(re)
		}
	}
	if id := d.dict["Identity"]; id != nil {
		var raw []byte
		switch id.kind {
		case 'x':
			raw = id.data
		case 's':
			raw, _ = hex.DecodeString(id.s)
		}
		if len(raw) != 20 {
			return nil, "bad Identity"
		}
		var a [20]byte
		copy(a[:], raw)
		n.sha1, content = &a, true
	}
	if !content {
		return nil, "match with no content condition"
	}
	return n, ""
}

func isMachO(h []byte) bool {
	if len(h) < 4 {
		return false
	}
	switch [4]byte{h[0], h[1], h[2], h[3]} {
	case [4]byte{0xfe, 0xed, 0xfa, 0xce}, [4]byte{0xfe, 0xed, 0xfa, 0xcf},
		[4]byte{0xce, 0xfa, 0xed, 0xfe}, [4]byte{0xcf, 0xfa, 0xed, 0xfe},
		[4]byte{0xca, 0xfe, 0xba, 0xbe}, [4]byte{0xbe, 0xba, 0xfe, 0xca}:
		return true
	}
	return false
}

// compileXPPattern reads a pattern of the plist: hex pairs, "??" for any one
// byte, "*" for any run (also none), "{n}" or "{n-m}" for any run of bytes. A plain hex pattern comes back
// as bytes; one with wildcards as a regular expression over Latin-1 text.
func compileXPPattern(p string) ([]byte, *regexp.Regexp, error) {
	if lit, err := hex.DecodeString(p); err == nil && len(lit) > 0 {
		return lit, nil, nil
	}
	var sb strings.Builder
	put(&sb, "(?s)")
	solid := 0
	for i := 0; i < len(p); {
		switch {
		case strings.HasPrefix(p[i:], "??"):
			put(&sb, "(?s:.)")
			i += 2
		case p[i] == '*':
			put(&sb, "(?s:.)*")
			i++
		case p[i] == '{':
			j := strings.IndexByte(p[i:], '}')
			if j < 0 {
				return nil, nil, errors.New("bad jump")
			}
			lo, hi, err := parseJump(p[i+1 : i+j])
			if err != nil {
				return nil, nil, err
			}
			if lo < 0 || hi < lo || hi > 1000 {
				return nil, nil, errors.New("bad jump")
			}
			fmt.Fprintf(&sb, "(?s:.){%d,%d}", lo, hi)
			i += j + 1
		case i+1 < len(p) && hexDigit(p[i]) && hexDigit(p[i+1]):
			b, _ := hex.DecodeString(p[i : i+2])
			fmt.Fprintf(&sb, `\x{%02x}`, b[0])
			solid++
			i += 2
		default:
			return nil, nil, errors.New("bad pattern")
		}
	}
	if solid == 0 {
		return nil, nil, errors.New("pattern without a fixed byte")
	}
	re, err := regexp.Compile(sb.String())
	if err != nil {
		return nil, nil, err
	}
	return nil, re, nil
}

func hexDigit(c byte) bool { return hexVal(c) >= 0 }

func (n *xpNode) holds(c *ectx) bool {
	f, head := c.f, c.data
	switch n.kind {
	case 'a':
		for _, k := range n.kids {
			if k.holds(c) {
				return true
			}
		}
		return false
	case 'A':
		for _, k := range n.kids {
			if !k.holds(c) {
				return false
			}
		}
		return len(n.kids) > 0
	}
	switch n.typ {
	case xtExec:
		if !isMachO(head) && !bytes.HasPrefix(head, []byte("#!")) {
			return false
		}
	case xtOSA:
		if !bytes.HasPrefix(head, []byte("FasdUAS")) {
			return false
		}
	}
	if n.hasName && (f.Path == "" || filepath.Base(f.Path) != n.name) {
		return false
	}
	if n.hasSize && f.Size != n.size {
		return false
	}
	if n.sha1 != nil && (isZero20(f.SHA1) || f.SHA1 != *n.sha1) {
		return false
	}
	if n.pattern != nil {
		found := false
		c.occurrences(false, n.pattern, func(int) bool { found = true; return false })
		if !found {
			return false
		}
	}
	switch {
	case n.re == nil:
	case n.fixed != nil && !c.plain:
		found := false
		c.findFixed(n.fixed, func(int) bool { found = true; return false })
		return found
	default:
		return c.reExists(n.re, n.req, false, n.span)
	}
	return true
}

func (e *xpEntry) matches(c *ectx) bool {
	for _, n := range e.nodes {
		if !n.holds(c) {
			return false
		}
	}
	return len(e.nodes) > 0
}

// FromXProtectMeta reads Apple's XProtect.meta.plist: the blocked Safari
// extensions become name rules that need both the bundle id and the Team ID.
// Every other key is ignored and counted as skipped.
func FromXProtectMeta(data []byte) (*Set, Stats, error) {
	var st Stats
	root, err := parsePlist(data)
	if err != nil {
		return nil, st, err
	}
	if root.kind != 'd' {
		return nil, st, errors.New("rules: XProtect.meta.plist: top level is not a dictionary")
	}
	set := newSet()
	for k, v := range root.dict {
		if k != "ExtensionBlacklist" {
			st.skip("ignored key")
			continue
		}
		if v.kind != 'd' {
			st.skip("ExtensionBlacklist is not a dictionary")
			continue
		}
		for k2, v2 := range v.dict {
			if k2 != "Extensions" {
				st.skip("ignored key")
				continue
			}
			if v2.kind != 'a' {
				st.skip("Extensions is not an array")
				continue
			}
			for _, x := range v2.arr {
				id, ok1 := x.str("CFBundleIdentifier")
				team, ok2 := x.str("Developer Identifier")
				if !ok1 || !ok2 || id == "" || team == "" {
					st.skip("extension without bundle id or Team ID")
					continue
				}
				set.pre = append(set.pre, &Rule{
					ID: "xprotect-ext:" + id, Family: id, Desc: "Safari extension that Apple blocks.",
					Severity: Adware, Source: SourceXProtect, kind: kName, text: id, needTeam: team,
					ord: len(set.pre),
				})
				st.load()
			}
		}
	}
	set.index()
	return set, st, nil
}

// parseJump reads "n" or "n-m" of a jump, digits only.
func parseJump(body string) (int, int, error) {
	a, b, two := strings.Cut(body, "-")
	lo, err := strconv.Atoi(a)
	if err != nil || lo < 0 || a[0] == '+' {
		return 0, 0, errors.New("bad jump")
	}
	if !two {
		return lo, lo, nil
	}
	hi, err := strconv.Atoi(b)
	if err != nil || hi < 0 || b[0] == '+' {
		return 0, 0, errors.New("bad jump")
	}
	return lo, hi, nil
}
