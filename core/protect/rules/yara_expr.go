package rules

import "strings"

var (
	readFns = map[string]struct {
		w      int
		be     bool
		signed bool
	}{
		"uint8": {1, false, false}, "uint16": {2, false, false}, "uint32": {4, false, false},
		"uint8be": {1, true, false}, "uint16be": {2, true, false}, "uint32be": {4, true, false},
		"int8": {1, false, true}, "int16": {2, false, true}, "int32": {4, false, true},
		"int8be": {1, true, true}, "int16be": {2, true, true}, "int32be": {4, true, true},
	}
	moduleNames = map[string]bool{"pe": true, "math": true, "elf": true, "macho": true, "dotnet": true,
		"cuckoo": true, "magic": true, "time": true, "console": true, "string": true, "vt": true,
		"androguard": true, "hash": true}
	unsupportedWords = map[string]bool{"entrypoint": true, "defined": true, "matches": true, "contains": true,
		"icontains": true, "startswith": true, "endswith": true, "istartswith": true, "iendswith": true,
		"iequals": true}
)

func (p *yparser) enter() {
	p.depth++
	if p.depth > 120 {
		p.syntax("expression nested too deeply")
	}
}
func (p *yparser) leave() { p.depth-- }

func (p *yparser) expr() node {
	p.enter()
	defer p.leave()
	l := p.andExpr()
	for p.isWord("or") {
		p.advance()
		l = &orN{l, p.andExpr()}
	}
	return l
}

func (p *yparser) andExpr() node {
	l := p.notExpr()
	for p.isWord("and") {
		p.advance()
		l = &andN{l, p.notExpr()}
	}
	return l
}

func (p *yparser) notExpr() node {
	if p.isWord("not") {
		p.advance()
		p.enter()
		defer p.leave()
		return &notN{p.notExpr()}
	}
	return p.relExpr()
}

func (p *yparser) relExpr() node {
	l := p.addExpr()
	for {
		if p.cur.k == tIdent && unsupportedWords[p.cur.s] {
			p.unsupported("operator " + p.cur.s)
		}
		if p.cur.k == tOp {
			switch p.cur.s {
			case "==", "!=", "<", "<=", ">", ">=":
				op := p.cur.s
				p.advance()
				l = &binN{op, l, p.addExpr()}
				continue
			case "&", "|", "^", "<<", ">>", "~":
				p.unsupported("bitwise operator " + p.cur.s)
			}
		}
		return l
	}
}

func (p *yparser) addExpr() node {
	l := p.mulExpr()
	for p.isOp("+") || p.isOp("-") {
		op := p.cur.s
		p.advance()
		l = &binN{op, l, p.mulExpr()}
	}
	return l
}

func (p *yparser) mulExpr() node {
	l := p.unary()
	for p.isOp("*") || p.isOp("\\") || p.isOp("%") {
		op := p.cur.s
		p.advance()
		l = &binN{op, l, p.unary()}
	}
	return l
}

func (p *yparser) unary() node {
	if p.isOp("-") {
		p.advance()
		p.enter()
		defer p.leave()
		return &negN{p.unary()}
	}
	return p.primary()
}

func (p *yparser) lookupStr(name string) *ystr {
	for _, s := range p.cr.strs {
		if s.name == name {
			return s
		}
	}
	p.syntax("unknown string $" + name)
	return nil
}

func (p *yparser) strRef(t token) strRef {
	if t.s == "" {
		if !p.inForOf {
			p.syntax("anonymous string reference outside for")
		}
		return strRef{anon: true}
	}
	return strRef{s: p.lookupStr(t.s)}
}

func (p *yparser) primary() node {
	p.enter()
	defer p.leave()
	t := p.cur
	switch t.k {
	case tInt:
		p.advance()
		if p.isWord("of") {
			if t.n == 0 { // "0 of" is "none of"
				return p.ofExpr('n', 0)
			}
			return p.ofExpr('N', int(min64(t.n, 1<<30)))
		}
		return &litN{vint(t.n)}
	case tStr:
		p.advance()
		return &litN{val{k: 3, s: t.s}}
	case tSID:
		if t.wild {
			p.syntax("string wildcard outside a set")
		}
		p.advance()
		ref := p.strRef(t)
		if p.isWord("at") {
			p.advance()
			return &atN{ref, p.addExpr()}
		}
		if p.isWord("in") {
			p.advance()
			p.expectOp("(")
			lo := p.addExpr()
			p.expectOp("..")
			hi := p.addExpr()
			p.expectOp(")")
			return &inN{ref, lo, hi}
		}
		return &presN{ref}
	case tCnt:
		p.advance()
		return &countN{p.strRef(t)}
	case tOff, tLen:
		p.advance()
		ref := p.strRef(t)
		var idx node
		if p.isOp("[") {
			p.advance()
			idx = p.expr()
			p.expectOp("]")
		}
		return &posN{ref: ref, idx: idx, length: t.k == tLen}
	case tOp:
		if t.s == "(" {
			p.advance()
			e := p.expr()
			p.expectOp(")")
			return e
		}
		p.syntax("unexpected " + t.s)
	case tIdent:
		return p.identExpr(t)
	}
	p.syntax("unexpected end of condition")
	return nil
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func (p *yparser) identExpr(t token) node {
	name := t.s
	switch name {
	case "filesize":
		p.advance()
		return &sizeN{}
	case "true", "false":
		p.advance()
		return &litN{vbool(name == "true")}
	case "all":
		p.advance()
		return p.ofExpr('A', 0)
	case "any":
		p.advance()
		return p.ofExpr('a', 0)
	case "none":
		p.advance()
		return p.ofExpr('n', 0)
	case "for":
		p.advance()
		return p.forExpr()
	case "hash":
		return p.hashExpr()
	}
	if rf, ok := readFns[name]; ok {
		p.advance()
		p.expectOp("(")
		off := p.expr()
		p.expectOp(")")
		return &readN{w: rf.w, be: rf.be, signed: rf.signed, off: off}
	}
	if unsupportedWords[name] {
		p.unsupported("keyword " + name)
	}
	for i := len(p.vars) - 1; i >= 0; i-- {
		if p.vars[i] == name {
			p.advance()
			return &varN{name}
		}
	}
	p.advance()
	if p.isOp(".") || moduleNames[name] {
		p.unsupported("module " + name)
	}
	if r, ok := p.rules[name]; ok {
		return &ruleN{r}
	}
	if p.skipped[name] {
		p.unsupported("depends on a skipped rule")
	}
	p.unsupported("unknown rule reference")
	return nil
}

// hashExpr reads hash.sha256(0, filesize), the only hash call supported.
func (p *yparser) hashExpr() node {
	p.advance()
	if !p.isOp(".") {
		p.unsupported("module hash")
	}
	p.advance()
	if !p.isWord("sha256") {
		p.unsupported("hash function other than sha256")
	}
	p.advance()
	p.expectOp("(")
	if p.cur.k != tInt || p.cur.n != 0 {
		p.unsupported("hash.sha256 over a part of the file")
	}
	p.advance()
	p.expectOp(",")
	if !p.isWord("filesize") {
		p.unsupported("hash.sha256 over a part of the file")
	}
	p.advance()
	p.expectOp(")")
	return &hashN{}
}

// ofExpr reads "of them" or "of (set)" after the quantifier.
func (p *yparser) ofExpr(kind byte, n int) node {
	p.expectWord("of")
	set := p.strSet()
	return &ofN{kind: kind, n: n, set: set}
}

func (p *yparser) strSet() []*ystr {
	if p.isWord("them") {
		p.advance()
		if len(p.cr.strs) == 0 {
			p.syntax("them without strings")
		}
		return append([]*ystr(nil), p.cr.strs...)
	}
	p.expectOp("(")
	var set []*ystr
	for {
		if p.cur.k == tIdent {
			p.unsupported("set of rules")
		}
		if p.cur.k != tSID {
			p.syntax("string set expected")
		}
		t := p.cur
		found := false
		for _, s := range p.cr.strs {
			if (t.wild && strings.HasPrefix(s.name, t.s)) || (!t.wild && s.name == t.s) {
				set = append(set, s)
				found = true
			}
		}
		if !found {
			p.syntax("string set matches no string")
		}
		p.advance()
		if p.isOp(",") {
			p.advance()
			continue
		}
		break
	}
	p.expectOp(")")
	return set
}

func (p *yparser) forExpr() node {
	kind, n := byte(0), 0
	switch {
	case p.isWord("all"):
		kind = 'A'
	case p.isWord("any"):
		kind = 'a'
	case p.isWord("none"):
		kind = 'n'
	case p.cur.k == tInt:
		kind, n = 'N', int(min64(p.cur.n, 1<<30))
		if p.cur.n == 0 {
			kind = 'n'
		}
	default:
		p.unsupported("for with this quantifier")
	}
	p.advance()
	if p.isWord("of") {
		p.advance()
		set := p.strSet()
		p.expectOp(":")
		p.expectOp("(")
		old := p.inForOf
		p.inForOf = true
		body := p.expr()
		p.inForOf = old
		p.expectOp(")")
		return &forOfN{kind: kind, n: n, set: set, body: body}
	}
	if p.cur.k != tIdent {
		p.syntax("loop variable expected")
	}
	v := p.cur.s
	p.advance()
	p.expectWord("in")
	p.expectOp("(")
	lo := p.addExpr()
	if !p.isOp("..") {
		p.unsupported("for over a list")
	}
	p.advance()
	hi := p.addExpr()
	p.expectOp(")")
	p.expectOp(":")
	p.expectOp("(")
	p.vars = append(p.vars, v)
	body := p.expr()
	p.vars = p.vars[:len(p.vars)-1]
	p.expectOp(")")
	return &forInN{kind: kind, n: n, name: v, lo: lo, hi: hi, body: body}
}
