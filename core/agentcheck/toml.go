package agentcheck

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// bareValue is how a value without quotes starts: true, false, a number or a
// date. Any other word is a syntax error.
var bareValue = regexp.MustCompile(`^(true$|false$|[+-]?([0-9]|inf$|nan$))`)

var (
	tomlDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	tomlTime = regexp.MustCompile(`^\d{2}:\d{2}(:\d{2}(\.\d+)?)?([Zz]|[+-]\d{2}:\d{2})?`)
)

// parseTOML reads a Codex config.toml into the same node tree as JSON. It
// reads tables, dotted keys, strings (also multi-line ones), arrays (also over
// several lines) and inline tables. Anything it cannot read is skipped to the
// end of the line and marks the result incomplete; it never fails. Values under a table it cannot place are
// listed in info.hidden, so they are masked whole.
func parseTOML(b string, stop func() bool) (*node, parseInfo) {
	t := &tparser{b: b}
	root := &node{kind: 'o', start: 0, end: len(b)}
	cur, curDepth := root, 0
	var orphans []*node
	lost := func() *node {
		n := &node{kind: 'o'}
		orphans = append(orphans, n)
		t.info.incomplete = true
		return n
	}
	for steps := 0; !t.dead; steps++ {
		t.wsNL()
		if t.i >= len(t.b) || steps > len(t.b)+1 {
			break
		}
		if steps%checkEvery == checkEvery-1 && stop != nil && stop() {
			t.info.incomplete = true
			break
		}
		if t.b[t.i] == '[' {
			t.i++
			array := false
			if t.i < len(t.b) && t.b[t.i] == '[' {
				array = true
				t.i++
			}
			keys, ok := t.dotted(']')
			if !ok || len(keys) > maxDepth/2 {
				t.eol()
				cur, curDepth = lost(), 0
				continue
			}
			t.i++ // the first ]
			if array {
				if t.i < len(t.b) && t.b[t.i] == ']' {
					t.i++
				} else {
					t.info.incomplete = true
				}
			}
			cur, curDepth = t.table(root, keys, array), len(keys)
			t.rest()
			continue
		}
		keys, ok := t.dotted('=')
		if !ok {
			t.info.incomplete = true
			t.eol()
			continue
		}
		t.i++ // =
		t.ws()
		v := t.value(0)
		if v == nil {
			t.info.incomplete = true
			t.eol()
			continue
		}
		into := cur
		if curDepth+len(keys) > maxDepth/2 {
			into = lost()
		}
		t.assign(into, keys, v)
		t.rest()
	}
	for _, o := range orphans {
		t.hide(o)
	}
	return root, t.info
}

type tparser struct {
	b    string
	i    int
	dead bool // an unterminated multi-line string: the rest is not read
	info parseInfo
}

// hide lists the string contents below n in info.hidden.
func (t *tparser) hide(n *node) {
	stack := []*node{n}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch n.kind {
		case 's':
			if cs, ce := n.content(); cs < ce {
				t.info.hidden = append(t.info.hidden, [2]int{cs, ce})
			}
		case 'o':
			stack = append(stack, n.vals...)
		case 'a':
			stack = append(stack, n.arr...)
		}
	}
}

func (t *tparser) ws() {
	for t.i < len(t.b) && (t.b[t.i] == ' ' || t.b[t.i] == '\t') {
		t.i++
	}
}

// rest skips what follows a header or a value on its line. Only blanks and a
// comment may stand there.
func (t *tparser) rest() {
	t.ws()
	if t.i < len(t.b) && !strings.ContainsRune("\r\n#", rune(t.b[t.i])) {
		t.info.incomplete = true
	}
	t.eol()
}

// wsNL skips blanks, newlines and comments.
func (t *tparser) wsNL() {
	for t.i < len(t.b) {
		switch t.b[t.i] {
		case ' ', '\t', '\r', '\n':
			t.i++
		case '#':
			t.eol()
		default:
			return
		}
	}
}

// eol skips to the end of the line.
func (t *tparser) eol() {
	for t.i < len(t.b) && t.b[t.i] != '\n' {
		t.i++
	}
}

// dotted reads a key path up to the terminator, which it leaves unread.
func (t *tparser) dotted(term byte) ([]string, bool) {
	var keys []string
	for {
		t.ws()
		if t.i >= len(t.b) {
			return nil, false
		}
		var k string
		switch c := t.b[t.i]; c {
		case '"', '\'':
			n := t.quoted()
			if n == nil {
				return nil, false
			}
			k = n.s
		default:
			j := t.i
			for t.i < len(t.b) {
				c := t.b[t.i]
				if c == '_' || c == '-' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
					t.i++
					continue
				}
				break
			}
			if j == t.i {
				return nil, false
			}
			k = t.b[j:t.i]
		}
		keys = append(keys, k)
		t.ws()
		if t.i >= len(t.b) {
			return nil, false
		}
		switch t.b[t.i] {
		case '.':
			t.i++
		case term:
			return keys, true
		default:
			return nil, false
		}
	}
}

func (t *tparser) table(root *node, keys []string, array bool) *node {
	cur := root
	for i, k := range keys {
		next := cur.get(k)
		if next == nil || (next.kind != 'o' && next.kind != 'a') {
			next = &node{kind: 'o'}
			cur.put(k, t.i, next)
		}
		if next.kind == 'a' {
			if len(next.arr) == 0 {
				next.arr = append(next.arr, &node{kind: 'o'})
			}
			next = next.arr[len(next.arr)-1]
		}
		if array && i == len(keys)-1 {
			// [[x]]: a new element of the array x
			arr := cur.get(k)
			if arr.kind == 'o' {
				arr.kind, arr.arr = 'a', []*node{{kind: 'o'}}
			} else {
				arr.arr = append(arr.arr, &node{kind: 'o'})
			}
			next = arr.arr[len(arr.arr)-1]
		}
		cur = next
	}
	return cur
}

func (t *tparser) assign(cur *node, keys []string, v *node) {
	for _, k := range keys[:len(keys)-1] {
		next := cur.get(k)
		if next == nil || next.kind != 'o' {
			next = &node{kind: 'o'}
			cur.put(k, v.start, next)
		}
		cur = next
	}
	cur.put(keys[len(keys)-1], v.start, v)
}

// quoted reads a basic or literal string, on one line or over several.
func (t *tparser) quoted() *node {
	q := t.b[t.i]
	start := t.i
	if strings.HasPrefix(t.b[t.i:], string([]byte{q, q, q})) {
		return t.multiline(q)
	}
	t.i++
	var out []byte
	esc := false
	for t.i < len(t.b) {
		c := t.b[t.i]
		switch {
		case c == '\n':
			return nil
		case c == q:
			t.i++
			return &node{kind: 's', s: string(out), start: start, end: t.i, q: 1, esc: esc}
		case c == '\\' && q == '"':
			esc = true
			if !t.escape(&out) {
				return nil
			}
		default:
			out = append(out, c)
			t.i++
		}
	}
	return nil
}

// escape reads one escape of a basic string at t.i (the backslash).
func (t *tparser) escape(out *[]byte) bool {
	t.i++
	if t.i >= len(t.b) {
		return false
	}
	switch e := t.b[t.i]; e {
	case 'n':
		*out = append(*out, '\n')
	case 't':
		*out = append(*out, '\t')
	case 'r':
		*out = append(*out, '\r')
	case 'b':
		*out = append(*out, '\b')
	case 'f':
		*out = append(*out, '\f')
	case 'u', 'U':
		n := 4
		if e == 'U' {
			n = 8
		}
		if t.i+n >= len(t.b) {
			return false
		}
		v, err := strconv.ParseUint(t.b[t.i+1:t.i+1+n], 16, 32)
		if err != nil {
			return false
		}
		*out = utf8.AppendRune(*out, rune(v))
		t.i += n
	default:
		*out = append(*out, e)
	}
	t.i++
	return true
}

// multiline reads a ”' or """ string. A string with no end stops the
// reader: the rest of the file is one string.
func (t *tparser) multiline(q byte) *node {
	start := t.i
	t.i += 3
	esc := false
	if strings.HasPrefix(t.b[t.i:], "\n") || strings.HasPrefix(t.b[t.i:], "\r\n") {
		// A line break right after the opening quotes is not part of the value.
		t.i = strings.IndexByte(t.b[t.i:], '\n') + t.i + 1
		esc = true
	}
	var out []byte
	for t.i < len(t.b) {
		c := t.b[t.i]
		switch {
		case c == q && strings.HasPrefix(t.b[t.i:], string([]byte{q, q, q})):
			// Up to two more quotes belong to the value.
			k := runOf(t.b, t.i, func(x byte) bool { return x == q }) - t.i
			if k > 5 {
				k = 5
			}
			out = append(out, t.b[t.i:t.i+k-3]...)
			t.i += k
			return &node{kind: 's', s: string(out), start: start, end: t.i, q: 3, esc: esc || k > 3}
		case c == '\\' && q == '"':
			esc = true
			if j := runOf(t.b, t.i+1, func(x byte) bool { return x == ' ' || x == '\t' || x == '\r' }); j < len(t.b) && t.b[j] == '\n' {
				// A backslash at the end of a line joins the next one.
				t.i = runOf(t.b, j, func(x byte) bool { return x == ' ' || x == '\t' || x == '\r' || x == '\n' })
				continue
			}
			if !t.escape(&out) {
				t.dead = true
				t.info.incomplete = true
				return nil
			}
		default:
			out = append(out, c)
			t.i++
		}
	}
	t.dead = true
	t.info.incomplete = true
	return nil
}

func (t *tparser) value(depth int) *node {
	if t.i >= len(t.b) {
		return nil
	}
	if depth > maxDepth {
		t.info.incomplete = true
		return nil
	}
	switch c := t.b[t.i]; c {
	case '"', '\'':
		return t.quoted()
	case '[':
		n := &node{kind: 'a', start: t.i}
		t.i++
		for {
			t.wsNL()
			if t.i >= len(t.b) {
				return nil
			}
			if t.b[t.i] == ']' {
				t.i++
				n.end = t.i
				return n
			}
			v := t.value(depth + 1)
			if v == nil {
				return nil
			}
			n.arr = append(n.arr, v)
			t.wsNL()
			if t.i < len(t.b) && t.b[t.i] == ',' {
				t.i++
			} else if t.i < len(t.b) && t.b[t.i] != ']' {
				t.info.incomplete = true
			}
		}
	case '{':
		n := &node{kind: 'o', start: t.i}
		t.i++
		for {
			t.ws()
			if t.i >= len(t.b) {
				return nil
			}
			if t.b[t.i] == '}' {
				t.i++
				n.end = t.i
				return n
			}
			keys, ok := t.dotted('=')
			if !ok {
				return nil
			}
			t.i++
			t.ws()
			v := t.value(depth + 1)
			if v == nil {
				return nil
			}
			t.assign(n, keys, v)
			t.ws()
			if t.i < len(t.b) && t.b[t.i] == ',' {
				t.i++
			} else if t.i < len(t.b) && t.b[t.i] != '}' {
				t.info.incomplete = true
			}
		}
	}
	j := t.i
	for t.i < len(t.b) {
		c := t.b[t.i]
		if c == ',' || c == ']' || c == '}' || c == '\n' || c == '#' || c == ' ' || c == '\t' || c == '\r' {
			break
		}
		t.i++
	}
	if j == t.i || !bareValue.MatchString(t.b[j:t.i]) {
		return nil
	}
	// A date and a time may stand with one space between them.
	if tomlDate.MatchString(t.b[j:t.i]) && t.i < len(t.b) && t.b[t.i] == ' ' {
		if m := tomlTime.FindString(t.b[t.i+1:]); m != "" {
			t.i += 1 + len(m)
		}
	}
	return &node{kind: 'x', s: t.b[j:t.i], start: j, end: t.i}
}
