package rules

import (
	"bytes"
	"strconv"
	"strings"
)

type tk uint8

const (
	tEOF tk = iota
	tIdent
	tInt
	tStr
	tSID // $name
	tCnt // #name
	tOff // @name
	tLen // !name
	tOp
)

type token struct {
	k    tk
	s    string
	n    int64
	pos  int
	wild bool // $name*
}

// skipErr ends the current rule. The rest of the file is still read.
type skipErr struct {
	reason string
	pos    int
	noSync bool // the rule was read to its end; no need to look for the next one
}

// fileErr ends the whole file.
type fileErr struct{ msg string }

func (p *yparser) failAt(pos int, reason string) {
	panic(&skipErr{reason: reason, pos: pos})
}

func (p *yparser) syntax(msg string) { p.failAt(p.cur.pos, "syntax error: "+msg) }

func (p *yparser) unsupported(reason string) { p.failAt(p.cur.pos, reason) }

func (p *yparser) fileFail(msg string) { panic(&fileErr{msg}) }

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
func isDigit(c byte) bool     { return c >= '0' && c <= '9' }
func isIdentChar(c byte) bool { return isIdentStart(c) || isDigit(c) }
func isAlnum(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// skipSpace skips white space and comments.
func (p *yparser) skipSpace() {
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			p.pos++
		case c == '/' && p.pos+1 < len(p.src) && p.src[p.pos+1] == '/':
			for p.pos < len(p.src) && p.src[p.pos] != '\n' {
				p.pos++
			}
		case c == '/' && p.pos+1 < len(p.src) && p.src[p.pos+1] == '*':
			end := bytes.Index(p.src[p.pos+2:], []byte("*/"))
			if end < 0 {
				p.fileFail("unterminated comment")
			}
			p.pos += 2 + end + 2
		default:
			return
		}
	}
}

// advance reads the next token into p.cur.
func (p *yparser) advance() {
	p.skipSpace()
	start := p.pos
	if p.pos >= len(p.src) {
		p.cur = token{k: tEOF, pos: start}
		return
	}
	c := p.src[p.pos]
	switch {
	case isIdentStart(c):
		for p.pos < len(p.src) && isIdentChar(p.src[p.pos]) {
			p.pos++
		}
		p.cur = token{k: tIdent, s: string(p.src[start:p.pos]), pos: start}
	case isDigit(c):
		p.cur = token{k: tInt, n: p.number(), pos: start}
	case c == '"':
		b, np := p.stringLit(p.pos)
		p.pos = np
		p.cur = token{k: tStr, s: string(b), pos: start}
	case c == '$' || c == '#' || c == '@' || c == '!':
		if c == '!' && p.pos+1 < len(p.src) && p.src[p.pos+1] == '=' {
			p.pos += 2
			p.cur = token{k: tOp, s: "!=", pos: start}
			return
		}
		p.pos++
		ns := p.pos
		for p.pos < len(p.src) && isIdentChar(p.src[p.pos]) {
			p.pos++
		}
		t := token{s: string(p.src[ns:p.pos]), pos: start}
		switch c {
		case '$':
			t.k = tSID
			if p.pos < len(p.src) && p.src[p.pos] == '*' {
				t.wild = true
				p.pos++
			}
		case '#':
			t.k = tCnt
		case '@':
			t.k = tOff
		default:
			t.k = tLen
		}
		p.cur = t
	default:
		if p.pos+1 < len(p.src) {
			two := string(p.src[p.pos : p.pos+2])
			switch two {
			case "==", "!=", "<=", ">=", "..", "<<", ">>":
				p.pos += 2
				p.cur = token{k: tOp, s: two, pos: start}
				return
			}
		}
		switch c {
		case '(', ')', '[', ']', '{', '}', ',', ':', '=', '<', '>', '+', '-', '*', '\\', '%', '.', '|', '&', '^', '~', '/':
			p.pos++
			p.cur = token{k: tOp, s: string(c), pos: start}
		default:
			p.failAt(start, "syntax error: unexpected character")
		}
	}
}

func (p *yparser) number() int64 {
	start := p.pos
	var n uint64
	var err error
	if p.src[p.pos] == '0' && p.pos+1 < len(p.src) && (p.src[p.pos+1] == 'x' || p.src[p.pos+1] == 'X') {
		p.pos += 2
		hs := p.pos
		for p.pos < len(p.src) && strings.IndexByte("0123456789abcdefABCDEF", p.src[p.pos]) >= 0 {
			p.pos++
		}
		n, err = strconv.ParseUint(string(p.src[hs:p.pos]), 16, 63)
	} else {
		for p.pos < len(p.src) && isDigit(p.src[p.pos]) {
			p.pos++
		}
		n, err = strconv.ParseUint(string(p.src[start:p.pos]), 10, 63)
	}
	if err != nil {
		p.failAt(start, "syntax error: bad number")
	}
	if p.pos+1 < len(p.src) && p.src[p.pos+1] == 'B' && (p.src[p.pos] == 'K' || p.src[p.pos] == 'M') {
		mul := uint64(1 << 10)
		if p.src[p.pos] == 'M' {
			mul = 1 << 20
		}
		p.pos += 2
		if n > (1<<62)/mul {
			p.failAt(start, "syntax error: number too large")
		}
		n *= mul
	}
	if p.pos < len(p.src) && isIdentChar(p.src[p.pos]) {
		p.failAt(start, "syntax error: bad number")
	}
	return int64(n)
}

// stringLit reads a quoted string that starts at pos and returns its bytes and
// the position after the closing quote.
func (p *yparser) stringLit(pos int) ([]byte, int) {
	start := pos
	pos++
	var out []byte
	for {
		if pos >= len(p.src) || p.src[pos] == '\n' {
			p.failAt(start, "syntax error: unterminated string")
		}
		c := p.src[pos]
		if c == '"' {
			return out, pos + 1
		}
		if c != '\\' {
			out = append(out, c)
			pos++
			continue
		}
		pos++
		if pos >= len(p.src) {
			p.failAt(start, "syntax error: unterminated string")
		}
		switch p.src[pos] {
		case '"':
			out = append(out, '"')
		case '\\':
			out = append(out, '\\')
		case 'n':
			out = append(out, '\n')
		case 't':
			out = append(out, '\t')
		case 'r':
			out = append(out, '\r')
		case 'x':
			if pos+2 >= len(p.src) {
				p.failAt(start, "syntax error: bad \\x escape")
			}
			v, err := strconv.ParseUint(string(p.src[pos+1:pos+3]), 16, 8)
			if err != nil {
				p.failAt(start, "syntax error: bad \\x escape")
			}
			out = append(out, byte(v))
			pos += 2
		default:
			p.failAt(start, "syntax error: unknown escape in string")
		}
		pos++
	}
}
