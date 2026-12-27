package rules

import (
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"
)

// The YARA subset: see FromYARA.

type yrule struct {
	name    string
	private bool
	rule    Rule
	strs    []*ystr
	cond    node
}

type sform struct {
	pat    []byte
	wide   bool
	nocase bool
}

type ystr struct {
	name     string
	kind     byte // 't' text, 'h' hex, 'r' regex
	forms    []sform
	re       *regexp.Regexp
	span     int    // how far one match reaches
	req      []byte // a byte run every match must contain, to skip the regexp when it is absent
	reqFold  bool   // req is lower-case and searched in lower-cased data
	fullword bool
	// hex strings: a fixed byte run (anchor) and how far a match can reach
	// before and after it, so the regular expression only reads windows
	win    bool
	anchor []byte
	maxBef int
	maxAft int
	// fixed stands in for the expression when every match has one length.
	fixed *fixedPat
}

// hpiece is one item of the top level of a hex string.
type hpiece struct {
	min, max int // width in bytes; max -1 is unbounded
	lit      int // the byte when the piece is one fixed byte, else -1
}

type yparser struct {
	src     []byte
	pos     int
	cur     token
	file    string
	rules   map[string]*yrule
	skipped map[string]bool
	out     []*yrule
	stats   Stats

	cr       *yrule
	vars     []string
	inForOf  bool
	depth    int
	rulesCnt int
}

var (
	ruleStartRE = regexp.MustCompile(`(?m)^[ \t]*(?:(?:private|global)[ \t]+)*rule[ \t]+[A-Za-z_]`)
	ruleAnyRE   = regexp.MustCompile(`\brule\s+[A-Za-z_]\w*\s*[:{]`)
)

// FromYARA reads a fixed subset of YARA (see the package notes in yara.go).
// A rule outside the subset is skipped and counted with a reason. A rule with
// a syntax error is skipped too, when the next rule can be found at the start
// of a line; otherwise the whole file fails.
func FromYARA(src []byte, name string) (set *Set, st Stats, err error) {
	defer func() {
		if r := recover(); r != nil {
			set, err = nil, fmt.Errorf("rules: %s: internal error: %v", name, r)
		}
	}()
	return parseYARA(src, name)
}

// parseYARA is FromYARA without the last-resort recover, so fuzzing sees bugs.
func parseYARA(src []byte, name string) (set *Set, st Stats, err error) {
	p := &yparser{src: src, file: name, rules: map[string]*yrule{}, skipped: map[string]bool{}}
	defer func() {
		if r := recover(); r != nil {
			switch e := r.(type) {
			case *fileErr:
				set, st, err = nil, p.stats, fmt.Errorf("rules: %s: %s", name, e.msg)
			case *skipErr: // a bad token between rules: not inside one, so the file fails
				set, st, err = nil, p.stats, fmt.Errorf("rules: %s: %s", name, e.reason)
			default:
				panic(r)
			}
		}
	}()
	p.top()
	set = newSet()
	set.yr = p.out
	return set, p.stats, nil
}

func (p *yparser) isOp(s string) bool   { return p.cur.k == tOp && p.cur.s == s }
func (p *yparser) isWord(s string) bool { return p.cur.k == tIdent && p.cur.s == s }
func (p *yparser) expectOp(s string)    { p.mustOp(s); p.advance() }
func (p *yparser) mustOp(s string) {
	if !p.isOp(s) {
		p.syntax("expected " + s)
	}
}
func (p *yparser) expectWord(s string) {
	if !p.isWord(s) {
		p.syntax("expected " + s)
	}
	p.advance()
}

func (p *yparser) top() {
	p.advance()
	for p.cur.k != tEOF {
		if p.cur.k != tIdent {
			p.fileFail("unexpected text outside a rule")
		}
		switch p.cur.s {
		case "import":
			p.advance()
			if p.cur.k != tStr {
				p.fileFail("import without a module name")
			}
			p.advance()
		case "private", "global", "rule":
			p.oneRule()
		default:
			p.fileFail("unexpected word " + p.cur.s + " outside a rule")
		}
	}
}

func (p *yparser) oneRule() {
	start := p.cur.pos
	p.cr = nil
	p.vars = nil
	p.inForOf = false
	p.depth = 0
	var se *skipErr
	func() {
		defer func() {
			if r := recover(); r != nil {
				e, ok := r.(*skipErr)
				if !ok {
					panic(r)
				}
				se = e
			}
		}()
		p.ruleBody()
	}()
	if se == nil {
		p.stats.Rules++
		p.stats.Loaded++
		return
	}
	p.stats.skip(se.reason)
	if p.cr != nil && p.cr.name != "" {
		p.skipped[p.cr.name] = true
	}
	if se.noSync {
		return
	}
	p.resync(start, se.pos)
}

// resync moves to the next rule keyword at the start of a line.
func (p *yparser) resync(start, errPos int) {
	from := errPos
	if from < start+1 {
		from = start + 1
	}
	if from > len(p.src) {
		from = len(p.src)
	}
	anyFrom := from
	if from > 0 && p.src[from-1] != '\n' {
		nl := strings.IndexByte(string(p.src[from:]), '\n')
		if nl < 0 {
			from = len(p.src)
		} else {
			from += nl + 1
		}
	}
	rest := p.src[from:]
	if loc := ruleStartRE.FindIndex(rest); loc != nil {
		p.pos = from + loc[0]
		p.advance()
		return
	}
	if ruleAnyRE.Match(p.src[anyFrom:]) {
		p.fileFail("cannot find the next rule safely after an error")
	}
	p.pos = len(p.src)
	p.advance()
}

func (p *yparser) ruleBody() {
	r := &yrule{}
	p.cr = r
	global := false
	for p.isWord("private") || p.isWord("global") {
		if p.cur.s == "private" {
			r.private = true
		} else {
			global = true
			p.fileFail("global rule: the file is skipped, a global rule gates every other rule")
		}
		p.advance()
	}
	p.expectWord("rule")
	if p.cur.k != tIdent {
		p.syntax("rule name expected")
	}
	r.name = p.cur.s
	p.advance()
	if _, dup := p.rules[r.name]; dup {
		p.failAt(p.cur.pos, "duplicate rule name")
	}
	if p.isOp(":") {
		p.advance()
		for p.cur.k == tIdent {
			p.advance()
		}
	}
	p.expectOp("{")
	haveCond := false
	for !p.isOp("}") {
		switch {
		case p.isWord("meta"):
			p.advance()
			p.expectOp(":")
			p.meta(r)
		case p.isWord("strings"):
			p.advance()
			p.expectOp(":")
			p.strings(r)
		case p.isWord("condition"):
			p.advance()
			p.expectOp(":")
			r.cond = p.expr()
			haveCond = true
		default:
			p.syntax("unexpected text in a rule")
		}
	}
	if !haveCond {
		p.syntax("rule without a condition")
	}
	p.advance() // the closing brace
	if global {
		p.fileFail("global rule: the file is skipped, a global rule gates every other rule")
	}
	if r.rule.Desc == "" {
		r.rule.Desc = "Apple XProtect rule " + r.name
	}
	r.rule.ID = p.file + ":" + r.name
	r.rule.Family = r.name
	r.rule.Severity = Malware
	r.rule.Source = SourceXProtect
	p.rules[r.name] = r
	p.out = append(p.out, r)
}

func (p *yparser) meta(r *yrule) {
	for p.cur.k == tIdent && !p.isWord("strings") && !p.isWord("condition") {
		key := p.cur.s
		p.advance()
		p.expectOp("=")
		switch {
		case p.cur.k == tStr:
			if key == "description" {
				r.rule.Desc = p.cur.s
			}
		case p.cur.k == tInt, p.isWord("true"), p.isWord("false"):
		case p.isOp("-"):
			p.advance()
			if p.cur.k != tInt {
				p.syntax("bad meta value")
			}
		default:
			p.syntax("bad meta value")
		}
		p.advance()
	}
}

type mods struct {
	ascii, wide, nocase, fullword, xor, b64, b64w bool
	xlo, xhi                                      int
}

func (p *yparser) strings(r *yrule) {
	for p.cur.k == tSID {
		name := p.cur.s
		for _, o := range r.strs {
			if o.name == name {
				p.syntax("string defined twice")
			}
		}
		p.advance()
		p.mustOp("=")
		// the value is read raw: it may be a string, a regex or a hex string
		p.skipSpace()
		if p.pos >= len(p.src) {
			p.syntax("string value expected")
		}
		s := &ystr{name: name}
		var text []byte
		var reSrc string
		var flags string
		switch p.src[p.pos] {
		case '"':
			text, p.pos = p.stringLit(p.pos)
			s.kind = 't'
		case '/':
			reSrc, flags, p.pos = p.regexLit(p.pos)
			s.kind = 'r'
		case '{':
			var hx string
			var pieces []hpiece
			hx, p.pos, pieces = p.hexLit(p.pos + 1)
			s.kind = 'h'
			re, err := regexp.Compile("(?s)" + hx)
			if err != nil {
				p.failAt(p.pos, "hex string too complex for the matcher")
			}
			s.re, s.fixed = re, fixedOf(re)
			s.req, s.reqFold = requiredBytes("(?s)" + hx)
			s.span = reSpan("(?s)" + hx)
			s.setWindow(pieces)
		default:
			p.syntax("string value expected")
		}
		p.advance()
		var m mods
		for p.cur.k == tIdent && !p.isWord("condition") {
			switch p.cur.s {
			case "ascii":
				m.ascii = true
			case "wide":
				m.wide = true
			case "nocase":
				m.nocase = true
			case "fullword":
				m.fullword = true
			case "private":
			case "xor":
				m.xor, m.xlo, m.xhi = true, 0, 255
				p.advance()
				if p.isOp("(") {
					p.advance()
					if p.cur.k != tInt {
						p.syntax("xor range")
					}
					m.xlo = int(p.cur.n)
					m.xhi = m.xlo
					p.advance()
					if p.isOp("-") {
						p.advance()
						if p.cur.k != tInt {
							p.syntax("xor range")
						}
						m.xhi = int(p.cur.n)
						p.advance()
					}
					if m.xlo < 0 || m.xhi > 255 || m.xlo > m.xhi {
						p.syntax("xor range out of bounds")
					}
					p.mustOp(")")
					p.advance()
				}
				continue
			case "base64", "base64wide":
				w := p.cur.s == "base64wide"
				p.advance()
				if p.isOp("(") {
					p.unsupported("base64 with a custom alphabet")
				}
				if w {
					m.b64w = true
				} else {
					m.b64 = true
				}
				continue
			default:
				p.syntax("unknown string modifier " + p.cur.s)
			}
			p.advance()
		}
		s.fullword = m.fullword
		switch s.kind {
		case 't':
			p.textForms(s, text, m)
		case 'r':
			p.regexString(s, reSrc, flags, m)
		case 'h':
			if m.nocase || m.wide || m.xor || m.b64 || m.b64w || m.fullword {
				p.unsupported("modifier on a hex string")
			}
		}
		r.strs = append(r.strs, s)
	}
}

func wideOf(b []byte) []byte {
	out := make([]byte, 0, 2*len(b))
	for _, c := range b {
		out = append(out, c, 0)
	}
	return out
}

func lowerOf(b []byte) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return out
}

func (p *yparser) textForms(s *ystr, text []byte, m mods) {
	if len(text) == 0 {
		p.unsupported("empty string")
	}
	if (m.xor || m.b64 || m.b64w) && (m.nocase || m.fullword) || (m.xor && (m.b64 || m.b64w)) {
		p.unsupported("modifier combination")
	}
	ascii := m.ascii || (!m.wide && !m.b64 && !m.b64w)
	switch {
	case m.b64 || m.b64w:
		if m.wide || m.ascii {
			p.unsupported("base64 with ascii or wide")
		}
		for i := 0; i < 3; i++ {
			enc := b64Variant(text, i)
			if enc == "" {
				continue
			}
			if m.b64 {
				s.forms = append(s.forms, sform{pat: []byte(enc)})
			}
			if m.b64w {
				s.forms = append(s.forms, sform{pat: wideOf([]byte(enc)), wide: true})
			}
		}
		if len(s.forms) == 0 {
			p.unsupported("base64 string too short")
		}
	case m.xor:
		for k := m.xlo; k <= m.xhi; k++ {
			if ascii {
				s.forms = append(s.forms, sform{pat: xorOf(text, byte(k))})
			}
			if m.wide {
				s.forms = append(s.forms, sform{pat: xorOf(wideOf(text), byte(k)), wide: true})
			}
		}
	default:
		base := text
		if m.nocase {
			base = lowerOf(text)
		}
		if ascii {
			s.forms = append(s.forms, sform{pat: base, nocase: m.nocase})
		}
		if m.wide {
			s.forms = append(s.forms, sform{pat: wideOf(base), wide: true, nocase: m.nocase})
		}
	}
}

func xorOf(b []byte, k byte) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		out[i] = c ^ k
	}
	return out
}

// regexLit reads /.../flags that starts at pos.
func (p *yparser) regexLit(pos int) (string, string, int) {
	start := pos
	pos++
	var sb strings.Builder
	for {
		if pos >= len(p.src) || p.src[pos] == '\n' {
			p.failAt(start, "syntax error: unterminated regular expression")
		}
		c := p.src[pos]
		if c == '\\' {
			if pos+1 >= len(p.src) {
				p.failAt(start, "syntax error: unterminated regular expression")
			}
			if p.src[pos+1] == '/' {
				sb.WriteByte('/')
			} else {
				sb.WriteByte('\\')
				sb.WriteByte(p.src[pos+1])
			}
			pos += 2
			continue
		}
		if c == '/' {
			pos++
			break
		}
		sb.WriteByte(c)
		pos++
	}
	fs := pos
	for pos < len(p.src) && (p.src[pos] == 'i' || p.src[pos] == 's') {
		pos++
	}
	return sb.String(), string(p.src[fs:pos]), pos
}

func (p *yparser) regexString(s *ystr, src, flags string, m mods) {
	if m.wide || m.xor || m.b64 || m.b64w {
		p.unsupported("modifier on a regular expression")
	}
	goSrc, why := translateRegex(src)
	if why != "" {
		p.unsupported(why)
	}
	pre := ""
	if strings.Contains(flags, "i") || m.nocase {
		pre += "i"
	}
	if strings.Contains(flags, "s") {
		pre += "s"
	}
	if pre != "" {
		goSrc = "(?" + pre + ")" + goSrc
	}
	re, err := regexp.Compile(goSrc)
	if err != nil {
		p.unsupported("regular expression Go cannot express")
	}
	if re.MatchString("") {
		p.unsupported("regular expression that matches nothing")
	}
	s.re, s.fixed = re, fixedOf(re)
	s.req, s.reqFold = requiredBytes(goSrc)
	s.span = reSpan(goSrc)
}

// requiredBytes finds the longest literal that every match of the regular
// expression must contain, as bytes. It is only a filter: the regular
// expression still decides.
func requiredBytes(src string) ([]byte, bool) {
	n, err := syntax.Parse(src, syntax.Perl)
	if err != nil {
		return nil, false
	}
	rs, fold := longestLit(n.Simplify())
	if len(rs) == 0 {
		return nil, false
	}
	out := make([]byte, len(rs))
	for i, r := range rs {
		if r > 0xFF || (fold && r > 0x7F) {
			return nil, false
		}
		out[i] = byte(r)
	}
	if fold {
		out = lowerOf(out)
	}
	return out, fold
}

func longestLit(n *syntax.Regexp) ([]rune, bool) {
	switch n.Op {
	case syntax.OpLiteral:
		return n.Rune, n.Flags&syntax.FoldCase != 0
	case syntax.OpCapture, syntax.OpPlus:
		return longestLit(n.Sub[0])
	case syntax.OpRepeat:
		if n.Min >= 1 {
			return longestLit(n.Sub[0])
		}
	case syntax.OpConcat:
		var best []rune
		bf := false
		for _, c := range n.Sub {
			if r, f := longestLit(c); len(r) > len(best) {
				best, bf = r, f
			}
		}
		return best, bf
	}
	return nil, false
}

// translateRegex turns the source of a YARA regular expression into Go
// syntax. Bytes of 0x80 and above become \x{HH}, which the matcher sees as one
// rune each. It reports why it cannot, as a reason, for back references,
// look-around and possessive quantifiers.
func translateRegex(src string) (string, string) {
	var sb strings.Builder
	inClass := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if c >= 0x80 {
			fmt.Fprintf(&sb, `\x{%02x}`, c)
			continue
		}
		if c == '\\' {
			if i+1 >= len(src) {
				return "", "regular expression Go cannot express"
			}
			n := src[i+1]
			if n >= '1' && n <= '9' {
				return "", "regular expression with a back reference"
			}
			if strings.IndexByte("bBAzZ", n) >= 0 {
				return "", "regular expression with an anchor or word boundary"
			}
			if n == 'S' && !inClass {
				put(&sb, `[^\t\n\v\f\r\x20]`)
				i++
				continue
			}
			if n == 's' {
				if inClass {
					put(&sb, `\t\n\v\f\r\x20`)
				} else {
					put(&sb, `[\t\n\v\f\r\x20]`)
				}
				i++
				continue
			}
			if n >= 0x80 {
				return "", "regular expression Go cannot express"
			}
			sb.WriteByte('\\')
			sb.WriteByte(n)
			i++
			continue
		}
		if inClass {
			if c == ']' {
				inClass = false
			}
			sb.WriteByte(c)
			continue
		}
		switch c {
		case '^', '$':
			return "", "regular expression with an anchor or word boundary"
		case '{':
			if i+1 < len(src) && src[i+1] == ',' {
				put(&sb, "{0")
				continue
			}
		case '[':
			inClass = true
			sb.WriteByte(c)
			if i+1 < len(src) && src[i+1] == '^' {
				sb.WriteByte('^')
				i++
			}
			if i+1 < len(src) && src[i+1] == ']' { // a leading ] is literal
				put(&sb, `\]`)
				i++
			}
			continue
		case '(':
			if strings.HasPrefix(src[i:], "(?=") || strings.HasPrefix(src[i:], "(?!") ||
				strings.HasPrefix(src[i:], "(?<=") || strings.HasPrefix(src[i:], "(?<!") {
				return "", "regular expression with look-around"
			}
		case '+':
			if i > 0 && strings.IndexByte("*+?}", src[i-1]) >= 0 && !(i > 1 && src[i-2] == '\\') {
				return "", "regular expression with a possessive quantifier"
			}
		}
		sb.WriteByte(c)
	}
	return sb.String(), ""
}

// maxWidth is the longest match of a regular expression in runes, -1 if unbounded.
func maxWidth(n *syntax.Regexp) int {
	switch n.Op {
	case syntax.OpLiteral:
		return len(n.Rune)
	case syntax.OpCharClass, syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return 1
	case syntax.OpStar, syntax.OpPlus:
		return -1
	case syntax.OpQuest, syntax.OpCapture:
		return maxWidth(n.Sub[0])
	case syntax.OpRepeat:
		w := maxWidth(n.Sub[0])
		if w < 0 || n.Max < 0 {
			return -1
		}
		return w * n.Max
	case syntax.OpConcat, syntax.OpAlternate:
		t := 0
		for _, c := range n.Sub {
			w := maxWidth(c)
			if w < 0 {
				return -1
			}
			if n.Op == syntax.OpConcat {
				t += w
			} else if w > t {
				t = w
			}
		}
		return t
	}
	return 0
}

// reSpan is how far past its start one match may be read: its longest
// width, or spanCap when the width has no bound.
func reSpan(src string) int {
	n, err := syntax.Parse(src, syntax.Perl)
	if err != nil {
		return spanCap
	}
	w := maxWidth(n.Simplify())
	if w < 0 || w > spanCap {
		return spanCap
	}
	return w
}

// hexLit reads a hex string body (after the opening brace) and returns the Go
// regular expression for it and the position after the closing brace.
func (p *yparser) hexLit(pos int) (string, int, []hpiece) {
	var sb strings.Builder
	var pieces []hpiece
	pos, _, _ = p.hexSeq(pos, &sb, 0, true, &pieces)
	return sb.String(), pos, pieces
}

func (p *yparser) hexSpace(pos int) int {
	save := p.pos
	p.pos = pos
	p.skipSpace()
	np := p.pos
	p.pos = save
	return np
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// hexSeq reads one alternative (or the whole string at depth 0). It stops
// before "|" or ")" and, at depth 0, after "}".
func (p *yparser) hexSeq(pos int, sb *strings.Builder, depth int, top bool, pieces *[]hpiece) (int, int, int) {
	if depth > 16 {
		p.failAt(pos, "hex string nested too deeply")
	}
	items := 0
	minW, maxW := 0, 0
	add := func(lo, hi, lit int) {
		minW += lo
		if hi < 0 || maxW < 0 {
			maxW = -1
		} else {
			maxW += hi
		}
		if pieces != nil {
			*pieces = append(*pieces, hpiece{lo, hi, lit})
		}
	}
	lastJump := false
	firstJump := false
	for {
		pos = p.hexSpace(pos)
		if pos >= len(p.src) {
			p.failAt(pos, "syntax error: unterminated hex string")
		}
		c := p.src[pos]
		switch {
		case c == '}' && top:
			if items == 0 || lastJump || firstJump {
				p.failAt(pos, "syntax error: bad hex string")
			}
			return pos + 1, minW, maxW
		case c == '|' || c == ')':
			if top || items == 0 || lastJump || firstJump {
				p.failAt(pos, "syntax error: bad hex string")
			}
			return pos, minW, maxW
		case c == '[':
			pos++
			lo, hi, np := p.hexJump(pos)
			pos = np
			if items == 0 {
				firstJump = true
			}
			lastJump = true
			put(sb, "(?s:.)")
			switch {
			case hi < 0:
				fmt.Fprintf(sb, "{%d,}", lo)
			case hi == lo:
				fmt.Fprintf(sb, "{%d}", lo)
			default:
				fmt.Fprintf(sb, "{%d,%d}", lo, hi)
			}
			add(lo, hi, -1)
			items++
		case c == '(':
			put(sb, "(?:")
			var aMin, aMax int
			pos, aMin, aMax = p.hexSeq(pos+1, sb, depth+1, false, nil)
			for {
				pos = p.hexSpace(pos)
				if pos >= len(p.src) {
					p.failAt(pos, "syntax error: unterminated hex string")
				}
				if p.src[pos] == '|' {
					sb.WriteByte('|')
					var m1, m2 int
					pos, m1, m2 = p.hexSeq(pos+1, sb, depth+1, false, nil)
					if m1 < aMin {
						aMin = m1
					}
					if aMax >= 0 && (m2 < 0 || m2 > aMax) {
						aMax = m2
					}
					continue
				}
				if p.src[pos] == ')' {
					pos++
					break
				}
				p.failAt(pos, "syntax error: bad hex string")
			}
			sb.WriteByte(')')
			add(aMin, aMax, -1)
			items++
			lastJump = false
		case c == '~':
			p.failAt(pos, "hex string with a negated byte")
		default:
			if pos+1 >= len(p.src) {
				p.failAt(pos, "syntax error: bad hex string")
			}
			a, b := p.src[pos], p.src[pos+1]
			pos += 2
			ha, hb := hexVal(a), hexVal(b)
			lit := -1
			switch {
			case a == '?' && b == '?':
				put(sb, "(?s:.)")
			case b == '?' && ha >= 0:
				fmt.Fprintf(sb, `[\x{%02x}-\x{%02x}]`, ha<<4, ha<<4|15)
			case a == '?' && hb >= 0:
				sb.WriteByte('[')
				for h := 0; h < 16; h++ {
					fmt.Fprintf(sb, `\x{%02x}`, h<<4|hb)
				}
				sb.WriteByte(']')
			case ha >= 0 && hb >= 0:
				fmt.Fprintf(sb, `\x{%02x}`, ha<<4|hb)
				lit = ha<<4 | hb
			default:
				p.failAt(pos, "syntax error: bad hex string")
			}
			add(1, 1, lit)
			items++
			lastJump = false
		}
	}
}

// setWindow picks the longest run of fixed bytes at the top level of a hex
// string as its anchor, when every width around it is bounded.
func (s *ystr) setWindow(pieces []hpiece) {
	bestAt, bestLen := -1, 1
	for i := 0; i < len(pieces); {
		if pieces[i].lit < 0 {
			i++
			continue
		}
		j := i
		for j < len(pieces) && pieces[j].lit >= 0 {
			j++
		}
		if j-i > bestLen {
			bestAt, bestLen = i, j-i
		}
		i = j
	}
	if bestAt < 0 {
		return
	}
	bef, aft := 0, 0
	for i, pc := range pieces {
		if i >= bestAt && i < bestAt+bestLen {
			continue
		}
		if pc.max < 0 {
			return
		}
		if i < bestAt {
			bef += pc.max
		} else {
			aft += pc.max
		}
	}
	for _, pc := range pieces[bestAt : bestAt+bestLen] {
		s.anchor = append(s.anchor, byte(pc.lit))
	}
	s.win, s.maxBef, s.maxAft = true, bef, aft
}

// hexJump reads n], n-m], n-] or -] after the opening bracket.
func (p *yparser) hexJump(pos int) (lo, hi, np int) {
	num := func() (int, bool) {
		pos = p.hexSpace(pos)
		s := pos
		n := 0
		for pos < len(p.src) && isDigit(p.src[pos]) && pos-s < 6 {
			n = n*10 + int(p.src[pos]-'0')
			pos++
		}
		return n, pos > s
	}
	lo, haveLo := num()
	pos = p.hexSpace(pos)
	hi = lo
	if pos < len(p.src) && p.src[pos] == '-' {
		pos++
		var haveHi bool
		hi, haveHi = num()
		if !haveHi {
			hi = -1
		}
		pos = p.hexSpace(pos)
	} else if !haveLo {
		p.failAt(pos, "syntax error: bad jump")
	}
	if pos >= len(p.src) || p.src[pos] != ']' {
		p.failAt(pos, "syntax error: bad jump")
	}
	if lo > 1000 || hi > 1000 {
		p.failAt(pos, "hex jump longer than 1000")
	}
	if hi >= 0 && hi < lo {
		p.failAt(pos, "syntax error: bad jump")
	}
	return lo, hi, pos + 1
}
