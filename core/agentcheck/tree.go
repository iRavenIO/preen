package agentcheck

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// node is one value of a JSON or TOML document, with the byte span it has in
// the file on disk, so a finding can name the real line.
type node struct {
	kind       byte   // 'o' object, 'a' array, 's' string, 'x' other
	s          string // decoded string; the raw token for kind 'x'
	start, end int    // span of the whole value in the file; strings include the quotes
	q          int    // the width of the quotes of a string: 1, or 3 for a TOML multi-line string
	esc        bool   // the string was written with escapes, so its raw bytes differ from s
	keys       []string
	kpos       []int
	vals       []*node
	arr        []*node
	idx        map[string]int // key -> index of its last value, once the object has many keys
}

const indexFrom = 8

// put adds a member to an object.
func (n *node) put(key string, kp int, v *node) {
	n.keys, n.kpos, n.vals = append(n.keys, key), append(n.kpos, kp), append(n.vals, v)
	switch {
	case n.idx != nil:
		n.idx[key] = len(n.keys) - 1
	case len(n.keys) > indexFrom:
		n.idx = make(map[string]int, len(n.keys))
		for i, k := range n.keys {
			n.idx[k] = i
		}
	}
}

// get returns the last value stored under key.
func (n *node) get(key string) *node {
	if n == nil || n.kind != 'o' {
		return nil
	}
	if n.idx != nil {
		if i, ok := n.idx[key]; ok {
			return n.vals[i]
		}
		return nil
	}
	for i := len(n.keys) - 1; i >= 0; i-- {
		if n.keys[i] == key {
			return n.vals[i]
		}
	}
	return nil
}

// all returns every value stored under key, in the order of the file. Readers
// differ on which one of a key written twice counts, so each is judged.
func (n *node) all(key string) []*node {
	if n == nil || n.kind != 'o' {
		return nil
	}
	var out []*node
	for i, k := range n.keys {
		if k == key {
			out = append(out, n.vals[i])
		}
	}
	return out
}

func (n *node) str() (string, bool) {
	if n == nil || n.kind != 's' {
		return "", false
	}
	return n.s, true
}

// content is the span of a string value without its quotes.
func (n *node) content() (int, int) { return n.start + n.q, n.end - n.q }

var (
	errSyntax = errors.New("agentcheck: syntax")
	errStop   = errors.New("agentcheck: out of time")
)

const (
	maxDepth   = 64
	checkEvery = 4096 // parse steps between two looks at the clock
)

// parseInfo is what a reader reports besides the tree.
type parseInfo struct {
	broken bool // the document has a syntax error
	// incomplete: a part was too deep or the time ran out, so not every
	// value was read.
	incomplete bool
	// hidden holds the string contents in parts that were not read; they are
	// masked whole.
	hidden [][2]int
}

type jparser struct {
	b     string
	i     int
	depth int
	steps int
	want  func(path []string, key string) bool
	stop  func() bool
	info  parseInfo
}

// parseJSON parses one JSON document. want, when set, says which members to
// keep; the others are skipped without being built. A value nested deeper
// than maxDepth is skipped, its strings are listed in info.hidden, and the
// rest of the document is read. stop, when set, is asked now and then
// whether to give up.
func parseJSON(b string, want func(path []string, key string) bool, stop func() bool) (*node, parseInfo, error) {
	p := &jparser{b: b, want: want, stop: stop}
	if strings.HasPrefix(b, "\ufeff") {
		p.i = len("\ufeff")
	}
	p.ws()
	n, err := p.value(nil)
	if err == nil {
		p.ws()
		if p.i != len(p.b) {
			err = errSyntax
		}
	}
	if err != nil {
		if err == errStop {
			p.info.incomplete = true
		}
		return nil, p.info, err
	}
	return n, p.info, nil
}

// ws skips blanks and, as VS Code's settings file allows, comments.
func (p *jparser) ws() {
	for p.i < len(p.b) {
		switch p.b[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
		case '/':
			if p.i+1 < len(p.b) && p.b[p.i+1] == '/' {
				for p.i < len(p.b) && p.b[p.i] != '\n' {
					p.i++
				}
			} else if p.i+1 < len(p.b) && p.b[p.i+1] == '*' {
				j := strings.Index(p.b[p.i+2:], "*/")
				if j < 0 {
					p.i = len(p.b)
					return
				}
				p.i += j + 4
			} else {
				return
			}
		default:
			return
		}
	}
}

func (p *jparser) value(path []string) (*node, error) {
	if p.i >= len(p.b) {
		return nil, errSyntax
	}
	if p.steps++; p.steps%checkEvery == 0 && p.stop != nil && p.stop() {
		return nil, errStop
	}
	switch c := p.b[p.i]; {
	case (c == '{' || c == '[') && p.depth >= maxDepth:
		// Too deep: step over it, keep its strings masked, read on.
		start := p.i
		if err := p.skip(true); err != nil {
			return nil, err
		}
		p.info.incomplete = true
		return &node{kind: 'x', start: start, end: p.i}, nil
	case c == '{':
		return p.object(path)
	case c == '[':
		return p.array(path)
	case c == '"':
		start := p.i
		s, esc, err := p.str()
		if err != nil {
			return nil, err
		}
		return &node{kind: 's', s: s, start: start, end: p.i, q: 1, esc: esc}, nil
	default:
		start := p.i
		for p.i < len(p.b) {
			c := p.b[p.i]
			if c == ',' || c == '}' || c == ']' || c == ' ' || c == '\n' || c == '\r' || c == '\t' {
				break
			}
			p.i++
		}
		if p.i == start {
			return nil, errSyntax
		}
		return &node{kind: 'x', s: p.b[start:p.i], start: start, end: p.i}, nil
	}
}

func (p *jparser) object(path []string) (*node, error) {
	p.depth++
	defer func() { p.depth-- }()
	n := &node{kind: 'o', start: p.i}
	p.i++
	p.ws()
	if p.i < len(p.b) && p.b[p.i] == '}' {
		p.i++
		n.end = p.i
		return n, nil
	}
	for {
		p.ws()
		if len(n.keys) > 0 && p.i < len(p.b) && p.b[p.i] == '}' { // a trailing comma
			p.i++
			n.end = p.i
			return n, nil
		}
		if p.i >= len(p.b) || p.b[p.i] != '"' {
			return nil, errSyntax
		}
		kp := p.i
		key, _, err := p.str()
		if err != nil {
			return nil, err
		}
		p.ws()
		if p.i >= len(p.b) || p.b[p.i] != ':' {
			return nil, errSyntax
		}
		p.i++
		p.ws()
		if p.want == nil || p.want(path, key) {
			v, err := p.value(append(path[:len(path):len(path)], key))
			if err != nil {
				return nil, err
			}
			n.put(key, kp, v)
		} else if err := p.skip(false); err != nil {
			return nil, err
		}
		p.ws()
		if p.i >= len(p.b) {
			return nil, errSyntax
		}
		if p.b[p.i] == ',' {
			p.i++
			continue
		}
		if p.b[p.i] == '}' {
			p.i++
			n.end = p.i
			return n, nil
		}
		return nil, errSyntax
	}
}

func (p *jparser) array(path []string) (*node, error) {
	p.depth++
	defer func() { p.depth-- }()
	n := &node{kind: 'a', start: p.i}
	p.i++
	p.ws()
	if p.i < len(p.b) && p.b[p.i] == ']' {
		p.i++
		n.end = p.i
		return n, nil
	}
	for {
		p.ws()
		if len(n.arr) > 0 && p.i < len(p.b) && p.b[p.i] == ']' { // a trailing comma
			p.i++
			n.end = p.i
			return n, nil
		}
		v, err := p.value(path)
		if err != nil {
			return nil, err
		}
		n.arr = append(n.arr, v)
		p.ws()
		if p.i >= len(p.b) {
			return nil, errSyntax
		}
		if p.b[p.i] == ',' {
			p.i++
			continue
		}
		if p.b[p.i] == ']' {
			p.i++
			n.end = p.i
			return n, nil
		}
		return nil, errSyntax
	}
}

// skip steps over one value without building it, at any depth. With keep,
// the contents of its strings are listed in info.hidden.
func (p *jparser) skip(keep bool) error {
	if p.i >= len(p.b) {
		return errSyntax
	}
	str := func() error {
		start := p.i
		if _, err := p.rawStr(); err != nil {
			return err
		}
		if keep {
			p.info.hidden = append(p.info.hidden, [2]int{start + 1, p.i - 1})
		}
		return nil
	}
	switch p.b[p.i] {
	case '"':
		return str()
	case '{', '[':
		depth := 0
		for p.i < len(p.b) {
			switch p.b[p.i] {
			case '"':
				if err := str(); err != nil {
					return err
				}
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					p.i++
					return nil
				}
			}
			p.i++
		}
		return errSyntax
	}
	start := p.i
	for p.i < len(p.b) {
		c := p.b[p.i]
		if c == ',' || c == '}' || c == ']' || c == ' ' || c == '\n' || c == '\r' || c == '\t' {
			break
		}
		p.i++
	}
	if p.i == start {
		return errSyntax
	}
	return nil
}

// rawStr steps over a string and returns its raw bytes.
func (p *jparser) rawStr() (string, error) {
	start := p.i
	p.i++
	for p.i < len(p.b) {
		switch p.b[p.i] {
		case '\\':
			p.i += 2
			continue
		case '"':
			p.i++
			return p.b[start:p.i], nil
		case '\n':
			return "", errSyntax
		}
		p.i++
	}
	return "", errSyntax
}

func hex4(b string) (rune, bool) {
	if len(b) < 4 {
		return 0, false
	}
	v, err := strconv.ParseUint(b[:4], 16, 32)
	return rune(v), err == nil
}

// str decodes the string at p.i.
func (p *jparser) str() (s string, esc bool, err error) {
	raw, err := p.rawStr()
	if err != nil {
		return "", false, err
	}
	body := raw[1 : len(raw)-1]
	if strings.IndexByte(body, '\\') < 0 {
		return body, false, nil
	}
	out := make([]byte, 0, len(body))
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c != '\\' {
			out = append(out, c)
			continue
		}
		i++
		if i >= len(body) {
			return "", true, errSyntax
		}
		switch body[i] {
		case '"', '\\', '/':
			out = append(out, body[i])
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'u':
			r, ok := hex4(body[i+1:])
			if !ok {
				return "", true, errSyntax
			}
			i += 4
			if utf16.IsSurrogate(r) {
				if i+6 < len(body)+0 && body[i+1] == '\\' && body[i+2] == 'u' {
					if r2, ok := hex4(body[i+3:]); ok {
						if d := utf16.DecodeRune(r, r2); d != utf8.RuneError {
							out = utf8.AppendRune(out, d)
							i += 6
							continue
						}
					}
				}
				r = utf8.RuneError
			}
			out = utf8.AppendRune(out, r)
		default:
			return "", true, errSyntax
		}
	}
	return string(out), true, nil
}
