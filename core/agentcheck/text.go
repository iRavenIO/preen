package agentcheck

import (
	"errors"
	"fmt"
	"regexp"
	"sort"

	"strings"
	"unicode"
	"unicode/utf8"
)

func runeCount(s string) int { return utf8.RuneCountInString(s) }

// byteOfRune returns the byte offset of rune number n of s (or len(s)).
func byteOfRune(s string, n int) int {
	for i := range s {
		if n == 0 {
			return i
		}
		n--
	}
	return len(s)
}

// isHidden says whether a character is invisible or changes how text is
// read: tag characters, zero-width and bidirectional controls and marks,
// variation selectors and filler characters.
func isHidden(r rune) bool {
	switch {
	case r >= 0xE0000 && r <= 0xE007F:
	case r >= 0x200B && r <= 0x200F:
	case r >= 0x202A && r <= 0x202E:
	case r >= 0x2060 && r <= 0x2064:
	case r >= 0x2066 && r <= 0x2069:
	case r >= 0xFE00 && r <= 0xFE0F:
	case r >= 0xE0100 && r <= 0xE01EF:
	case r == 0xFEFF, r == 0x061C, r == 0x180E, r == 0x00AD, r == 0x3164, r == 0x115F, r == 0x1160, r == 0xFFA0:
	default:
		return false
	}
	return true
}

// needsEscape says whether a character is written as <U+XXXX> in anything the
// package returns for display: control characters (C0, DEL, C1), format
// characters, line and paragraph separators and every hidden character.
func needsEscape(r rune) bool {
	if r == '\t' {
		return false
	}
	return isHidden(r) || r == 0x2028 || r == 0x2029 || unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r)
}

func appendEscaped(out []byte, s string) []byte {
	for _, r := range s {
		if needsEscape(r) {
			out = append(out, fmt.Sprintf("<U+%04X>", r)...)
			continue
		}
		out = utf8.AppendRune(out, r)
	}
	return out
}

// escapeString writes the control and hidden characters of s as <U+XXXX>,
// and a byte that is not UTF-8 as U+FFFD.
func escapeString(s string) string {
	if !utf8.ValidString(s) {
		return string(appendEscaped(nil, s))
	}
	for _, r := range s {
		if needsEscape(r) {
			return string(appendEscaped(nil, s))
		}
	}
	return s
}

// secretRe is the reference form of what findSecrets looks for; the tests hold
// the excerpts against it.
var secretRe = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}|\bsk_(?:live|test)_[A-Za-z0-9]{8,}|\brk_live_[A-Za-z0-9]{8,}` +
	`|\bgithub_pat_[A-Za-z0-9_]{8,}|\bgh[opsur]_[A-Za-z0-9]{8,}|\bglpat-[A-Za-z0-9_-]{8,}` +
	`|\bxox[A-Za-z0-9]-[A-Za-z0-9-]{8,}|\bxapp-[A-Za-z0-9-]{8,}|\bAKIA[A-Z0-9]{12,}|\bAIza[A-Za-z0-9_-]{20,}` +
	`|\bnpm_[A-Za-z0-9]{20,}|\bhf_[A-Za-z0-9]{20,}|\bpypi-[A-Za-z0-9_-]{20,}` +
	`|\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*` +
	`|-----BEGIN [A-Z ]*PRIVATE KEY-----[^\n]*` +
	`|(?i:\b(?:bearer|basic)[ \t]+[A-Za-z0-9._~+/=-]{8,})` +
	`|(?i:(?:password|passwd|secret|token|api[_-]?key)["']?[ \t]*[:=][ \t]*["']?[^\s"',}]{4,})` +
	`|[A-Za-z0-9+/=_-]{64,}`)

type span struct{ s, e, n int }

// doc is the file under check: its text, the offsets of its lines and the
// spans that hold a secret.
type doc struct {
	text  string
	ls    []int
	spans []span
}

func lineStarts(text string) []int {
	ls := []int{0}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			ls = append(ls, i+1)
		}
	}
	return ls
}

// lineAt returns the index (from 0) of the line that holds offset off.
func (d *doc) lineAt(off int) int {
	return sort.Search(len(d.ls), func(i int) bool { return d.ls[i] > off }) - 1
}

// lineBounds returns the start and end of line i, without the line break.
func (d *doc) lineBounds(i int) (int, int) {
	s := d.ls[i]
	e := len(d.text)
	if i+1 < len(d.ls) {
		e = d.ls[i+1] - 1
	}
	if e > s && d.text[e-1] == '\r' {
		e--
	}
	return s, e
}

func (d *doc) line(i int) string {
	s, e := d.lineBounds(i)
	return d.text[s:e]
}

func (d *doc) addSpan(s, e int) {
	if s < 0 || e > len(d.text) || s >= e {
		return
	}
	d.spans = append(d.spans, span{s: s, e: e, n: -1})
}

func (d *doc) mergeSpans() {
	sort.Slice(d.spans, func(i, j int) bool { return d.spans[i].s < d.spans[j].s })
	out := d.spans[:0]
	for _, s := range d.spans {
		if n := len(out); n > 0 && s.s <= out[n-1].e {
			if s.e > out[n-1].e {
				out[n-1].e = s.e
			}
			continue
		}
		out = append(out, s)
	}
	d.spans = out
}

// maskNode masks the content of a string node.
func (d *doc) maskNode(n *node) {
	if n != nil && n.kind == 's' {
		s, e := n.content()
		d.addSpan(s, e)
	}
}

// maskSub masks bytes [i,j) of the decoded value of a string node. A string
// written with escapes has no plain mapping to its raw bytes: it is masked
// whole.
func (d *doc) maskSub(n *node, i, j int) {
	if n == nil || n.kind != 's' || i >= j {
		return
	}
	cs, ce := n.content()
	if n.esc || cs+j > ce {
		d.maskNode(n)
		return
	}
	d.addSpan(cs+i, cs+j)
}

// containerKey names an object whose every string is a secret: environment
// variables and request headers.
func containerKey(k string) bool {
	switch strings.ToLower(k) {
	case "env", "environment", "headers", "http_headers", "env_vars":
		return true
	}
	return false
}

// maskUnparsed masks every word of a JSON text that did not parse: each run
// of characters other than JSON punctuation and blanks, but true, false, null
// and numbers. A quote that is out of place cannot turn a value into a key.
func (d *doc) maskUnparsed() {
	t := d.text
	word := func(c byte) bool {
		switch c {
		case '{', '}', '[', ']', ':', ',', '"', ' ', '\t', '\r', '\n':
			return false
		}
		return true
	}
	for i := 0; i < len(t); {
		if !word(t[i]) {
			i++
			continue
		}
		e := runOf(t, i, word)
		switch w := t[i:e]; {
		case w == "true" || w == "false" || w == "null":
		case strings.Trim(w, "0123456789.-+eE") == "":
		default:
			d.addSpan(i, e)
		}
		i = e
	}
}

// commandKey names a member that holds a command, not a secret, even when its
// name holds "key".
func commandKey(k string) bool {
	if k == "command" {
		return true
	}
	for _, c := range settingsCommandKeys {
		if k == c {
			return true
		}
	}
	return false
}

// maskTree masks by structure, wherever it sits in a JSON or TOML document:
// every string under env or headers, the string value of a member whose name
// names a secret, the secret parts of an argument list, and a string written
// with escapes that holds a secret once decoded.
func (d *doc) maskTree(root *node) {
	var walk func(n *node, depth int, all bool, parent string)
	walk = func(n *node, depth int, all bool, parent string) {
		if n == nil || depth > maxDepth+1 {
			return
		}
		switch n.kind {
		case 's':
			if all || tokenLike(n.s) || n.esc && hasSecret(n.s) {
				d.maskNode(n)
			}
		case 'o':
			for i, k := range n.keys {
				v := n.vals[i]
				set := k == "set" && parent == "shell_environment_policy" // Codex environment values
				walk(v, depth+1, all || set || containerKey(k) || v.kind == 's' && !commandKey(k) && (secretIdent(k) || secretName(k)), k)
			}
		case 'a':
			d.maskArgs(n.arr)
			for _, v := range n.arr {
				walk(v, depth+1, all, "")
			}
		}
	}
	walk(root, 0, false, "")
}

// maskArgs masks the secret parts of a list of arguments: the value of a
// flag whose name names a secret (--token x, --api-key=x), NAME=value where
// NAME names a secret, the value of -p (mysql, sshpass) unless it is a port
// map (docker -p 3000:3000), and a key-like argument by itself.
func (d *doc) maskArgs(arr []*node) {
	for j, a := range arr {
		if a.kind != 's' {
			continue
		}
		v := a.s
		var next *node
		if j+1 < len(arr) && arr[j+1].kind == 's' {
			next = arr[j+1]
		}
		eq := strings.IndexByte(v, '=')
		switch {
		case strings.HasPrefix(v, "-") && eq > 0 && secretFlag(v[:eq]):
			d.maskSub(a, eq+1, len(v))
		case strings.HasPrefix(v, "-") && eq < 0 && secretFlag(v) && next != nil:
			d.maskNode(next)
		case v == "-p" && next != nil && len(next.s) >= 4 && !portMap(next.s): // a password flag of mysql and sshpass
			d.maskNode(next)
		case envArgRe.MatchString(v):
			d.maskSub(a, eq+1, len(v))
		case tokenLike(v):
			d.maskNode(a)
		}
	}
}

// portMap says whether v holds only digits and ':', as docker -p 3000:3000.
func portMap(v string) bool {
	for i := 0; i < len(v); i++ {
		if !isDigit(v[i]) && v[i] != ':' {
			return false
		}
	}
	return true
}

func walkF(s string, from, limit, runes int) int {
	for runes > 0 && from < limit {
		_, w := utf8.DecodeRuneInString(s[from:limit])
		from += w
		runes--
	}
	return from
}

func walkB(s string, from, limit, runes int) int {
	for runes > 0 && from > limit {
		_, w := utf8.DecodeLastRuneInString(s[limit:from])
		from -= w
		runes--
	}
	return from
}

// excerpt returns at most 200 runes of the line around [off,end), with every
// secret masked and every control or hidden character written as <U+XXXX>.
func (d *doc) excerpt(off, end, lo, hi int) string {
	li := d.lineAt(off)
	lb, le := d.lineBounds(li)
	if lo > lb {
		lb = lo
	}
	if hi < le {
		le = hi
	}
	if off < lb {
		off = lb
	}
	if off > le {
		off = le
	}
	if end < off {
		end = off
	}
	if end > le {
		end = le
	}
	me := walkF(d.text, off, end, 200)
	budget := (200 - runeCount(d.text[off:me])) / 2
	ws, we := walkB(d.text, off, lb, budget), walkF(d.text, me, le, budget)
	first := sort.Search(len(d.spans), func(i int) bool { return d.spans[i].e > ws })
	last := first
	for last < len(d.spans) && d.spans[last].s < we && d.spans[last].s < le {
		s, e := d.spans[last].s, d.spans[last].e
		if s < lb {
			s = lb
		}
		if e > le {
			e = le
		}
		if s < ws {
			ws = s
		}
		if e > we {
			we = e
		}
		last++
	}
	var out []byte
	pos := ws
	for i := first; i < last; i++ {
		sp := &d.spans[i]
		s, e := sp.s, sp.e
		clipped := false
		if s < lb {
			s, clipped = lb, true
		}
		if e > le {
			e, clipped = le, true
		}
		if s >= e || e <= ws {
			continue
		}
		out = appendEscaped(out, d.text[pos:s])
		n := sp.n
		if clipped || n < 0 {
			n = runeCount(d.text[s:e])
			if !clipped {
				sp.n = n
			}
		}
		out = appendEscaped(out, maskMark(d.text[s:e], n))
		pos = e
	}
	if pos < we {
		out = appendEscaped(out, d.text[pos:we])
	}
	return string(out)
}

var (
	skipFlagRe    = regexp.MustCompile(`(?i)--dangerously-skip-permissions`)
	downloadRunRe = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(?:curl|wget|fetch)\b[^|;&\n]*(?:\|[^|;&\n]*)*\|\s*(?:sudo\s+(?:-\S+\s+)*)?(?:(?:\S*/)?env\s+(?:\S+\s+)*)?(?:\S*/)?(?:sh|bash|zsh|dash|ksh|python3?|perl|ruby|node|osascript)\b`),
		regexp.MustCompile(`(?i)\b(?:sh|bash|zsh|dash|ksh|python3?|perl|ruby|node)\b[^\n]*(?:\$\(|<\(|\x60)\s*(?:curl|wget)\b`),
		regexp.MustCompile(`(?i)\b(?:curl|wget)\b[^\n]*(?:&&|;)\s*(?:chmod\s+\+x|(?:sudo\s+)?(?:sh|bash|zsh|source))\s`),
	}
)

func downloadRun(s string) bool {
	if l := strings.ToLower(s); !strings.Contains(l, "curl") && !strings.Contains(l, "wget") && !strings.Contains(l, "fetch") {
		return false
	}
	s = strings.ReplaceAll(s, "\\\n", " ")
	for _, re := range downloadRunRe {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

func isJSONName(base string) bool { return strings.HasSuffix(strings.ToLower(base), ".json") }

// docOpts carries what only some files need.
type docOpts struct {
	want func(path []string, key string) bool // keep only these members of a JSON file
	stop func() bool                          // when set and true, reading and checks stop
}

type result struct {
	findings []Finding
	counts   [3]int // high, medium, low
	more     int
	keep     string // for a partly read file: the part that was read
	cutShort bool   // the time ran out, or a part was too deep to read
}

func sevIndex(s string) int {
	switch s {
	case "high":
		return 0
	case "medium":
		return 1
	}
	return 2
}

type hit struct {
	off, end int
	lo, hi   int // the part of the file the excerpt may show
	path     string
}

// scanText checks the text of one file and returns its findings.
func scanText(rules []crule, kind, base, home, text string) []Finding {
	return analyze(rules, kind, base, home, text, docOpts{}).findings
}

func analyze(rules []crule, kind, base, home, text string, o docOpts) result {
	d := &doc{text: text, ls: lineStarts(text)}
	partial := o.want != nil
	stopped := func() bool { return o.stop != nil && o.stop() }
	var root *node
	var info parseInfo
	if isJSONName(base) {
		var err error
		if root, info, err = parseJSON(text, o.want, o.stop); err != nil {
			root = nil
			if !errors.Is(err, errStop) {
				// Not valid JSON: the structure is not known, so every word
				// is masked, keys too. Never show more when a parse fails.
				d.maskUnparsed()
			}
		}
	} else if base == "config.toml" {
		root, info = parseTOML(text, o.stop)
	}
	res := result{cutShort: info.incomplete}
	var servers []server
	if root != nil && (kind == "mcp" || kind == "settings") {
		servers = findServers(root)
	}
	if partial {
		if root == nil {
			res.keep = text
			return res
		}
		// What a Keep covers: each server, and the members read at the top
		// other than the per-project table (which also holds the cost and
		// the session of the last run).
		var kb []byte
		for _, sv := range servers {
			kb = append(append(kb, sv.path...), 0)
			kb = append(append(kb, text[sv.lo:sv.hi]...), 0)
		}
		for i, k := range root.keys {
			if k != "projects" {
				kb = append(append(kb, text[root.kpos[i]:root.vals[i].end]...), 0)
			}
		}
		res.keep = string(kb)
	}
	raw := !partial
	// Strings of the document, decoded.
	var strs []*node
	var collect func(n *node, depth int)
	collect = func(n *node, depth int) {
		if n == nil || depth > maxDepth+1 {
			return
		}
		switch n.kind {
		case 's':
			strs = append(strs, n)
		case 'o':
			for _, v := range n.vals {
				collect(v, depth+1)
			}
		case 'a':
			for _, v := range n.arr {
				collect(v, depth+1)
			}
		}
	}
	collect(root, 0)
	// Secrets: by form in the text, by structure in the document, and every
	// string in a part that was not read.
	for _, loc := range findSecrets(text) {
		d.addSpan(loc[0], loc[1])
	}
	for _, h := range info.hidden {
		d.addSpan(h[0], h[1])
	}
	d.maskTree(root)
	d.mergeSpans()

	hits := make([][]hit, len(rules))
	var total [3]int
	add := func(ri, off, end int, jp string) {
		total[sevIndex(rules[ri].Severity)]++
		if len(hits[ri]) < maxFindings {
			h := hit{off: off, end: end, lo: 0, hi: len(text), path: jp}
			if partial {
				// Only the part of the file that was read may be shown.
				h.lo, h.hi = off, end
				for i := range servers {
					if s := &servers[i]; off >= s.lo && end <= s.hi {
						h.lo, h.hi = s.lo, s.hi
						break
					}
				}
			}
			hits[ri] = append(hits[ri], h)
		}
	}
	var low string
	var lowOK bool
	if raw {
		low = strings.ToLower(text)
		lowOK = len(low) == len(text)
	}
	lowJoined := ""
	var foldText string
	var fpos, fcum []int
	foldDone := false
	var logical []int // starts of logical lines (continuations joined)

	for ri := range rules {
		r := &rules[ri]
		if !r.applies(kind) {
			continue
		}
		if stopped() {
			res.cutShort = true
			break
		}
		if r.Check == "" {
			if raw {
				if r.re == nil && lowOK {
					for from := 0; from < len(low); {
						i := strings.Index(low[from:], r.lit)
						if i < 0 {
							break
						}
						at := from + i
						add(ri, at, at+len(r.lit), "")
						li := d.lineAt(at)
						if li+1 >= len(d.ls) {
							break
						}
						from = d.ls[li+1]
					}
				} else if r.re != nil && r.mayMatch(low) {
					// One pass over the whole text, one finding per line.
					last := -1
					for _, loc := range r.re.FindAllStringIndex(text, -1) {
						if li := d.lineAt(loc[0]); li != last {
							add(ri, loc[0], loc[1], "")
							last = li
						}
					}
				} else if r.re == nil {
					for li := range d.ls {
						l := d.line(li)
						if s, e, ok := r.find(l); ok {
							add(ri, d.ls[li]+s, d.ls[li]+e, "")
						}
					}
				}
			}
			for _, n := range strs {
				if !partial && !n.esc {
					continue
				}
				if _, _, ok := r.find(n.s); !ok {
					continue
				}
				if cs, ce := n.content(); !partial {
					if _, _, rawHit := r.find(text[cs:ce]); rawHit {
						continue
					}
				}
				add(ri, n.start, n.end, "")
			}
			if raw && r.Kind == "injection" && root == nil && r.mayMatch(low) {
				if !foldDone {
					foldText, fpos, fcum = foldLines(text)
					foldDone = true
				}
				for _, loc := range foldMatches(r, foldText) {
					j := sort.SearchInts(fpos, loc[0])
					if j < len(fpos) && fpos[j] < loc[1] {
						rs := foldRaw(fpos, fcum, loc[0])
						// A match that the line by itself already gives is not new.
						if _, _, again := r.find(d.line(d.lineAt(rs))); !again {
							add(ri, rs, foldRaw(fpos, fcum, loc[1]), "")
						}
					}
				}
			}
			continue
		}
		switch r.Check {
		case "hidden-unicode":
			if raw {
				for li := range d.ls {
					l := d.line(li)
					from := 0
					if li == 0 && strings.HasPrefix(l, "\ufeff") {
						from = 3
					}
					if i := strings.IndexFunc(l[from:], isHidden); i >= 0 {
						_, w := utf8.DecodeRuneInString(l[from+i:])
						add(ri, d.ls[li]+from+i, d.ls[li]+from+i+w, "")
					}
				}
			}
			for _, n := range strs {
				if !partial {
					cs, ce := n.content()
					if !n.esc || strings.IndexFunc(text[cs:ce], isHidden) >= 0 {
						continue
					}
				}
				if strings.IndexFunc(n.s, isHidden) >= 0 {
					add(ri, n.start, n.end, "")
				}
			}
		case "html-comment-instruction":
			if !raw {
				break
			}
			// Collect the comment bodies, check them in one pass and map back.
			var starts, ends []int
			var joined []byte
			var jstart []int
			bang := -2 // the next "--!>", looked up again only when it lies behind us
			for from := 0; from < len(text); {
				i := strings.Index(text[from:], "<!--")
				if i < 0 {
					break
				}
				bs := from + i + 4
				be, next := len(text), len(text)
				c1 := strings.Index(text[bs:], "-->")
				if bang == -2 || (bang >= 0 && bang < bs) {
					bang = strings.Index(text[bs:], "--!>")
					if bang >= 0 {
						bang += bs
					}
				}
				c2 := -1
				if bang >= 0 {
					c2 = bang - bs
				}
				switch {
				case c1 >= 0 && (c2 < 0 || c1 < c2):
					be, next = bs+c1, bs+c1+3
				case c2 >= 0:
					be, next = bs+c2, bs+c2+4
				}
				starts, ends = append(starts, bs), append(ends, be)
				jstart = append(jstart, len(joined))
				joined = append(joined, text[bs:be]...)
				joined = append(joined, '\n', '\n')
				from = next
			}
			if len(starts) == 0 {
				break
			}
			js := string(joined)
			lowJoined = strings.ToLower(js)
			done := make([]bool, len(starts))
			for j := range rules {
				x := &rules[j]
				if x.Kind != "injection" || x.Check != "" || !x.mayMatch(lowJoined) {
					continue
				}
				for _, loc := range foldMatches(x, js) {
					k := sort.SearchInts(jstart, loc[0]+1) - 1
					if k < 0 || done[k] || loc[1] > jstart[k]+(ends[k]-starts[k]) {
						continue
					}
					done[k] = true
					add(ri, starts[k]+loc[0]-jstart[k], starts[k]+loc[1]-jstart[k], "")
				}
			}
		case "base64-blob":
			if !raw {
				break
			}
			runStart, runLen, runLines := -1, 0, 0
			flush := func() {
				if runLines >= 2 && runLen > 512 {
					add(ri, d.ls[runStart], d.ls[runStart]+1, "")
				}
				runStart, runLen, runLines = -1, 0, 0
			}
			for li := range d.ls {
				full := d.line(li)
				l := strings.TrimSpace(full)
				for k := 0; k < len(full); {
					if !classB64(full[k]) || full[k] == '=' {
						k++
						continue
					}
					e := runOf(full, k, func(c byte) bool { return classB64(c) && c != '=' })
					if e-k > 512 {
						for e < len(full) && full[e] == '=' && e-k < 515 {
							e++
						}
						add(ri, d.ls[li]+k, d.ls[li]+e, "")
						break
					}
					k = e
				}
				if len(l) >= 40 && b64Only(l) {
					if runStart < 0 {
						runStart = li
					}
					runLen += len(l)
					runLines++
					continue
				}
				flush()
			}
			flush()
		case "mcp-temp-command":
			for i := range servers {
				s := &servers[i]
				for _, n := range s.argv() {
					if tempPath(n.s, home) {
						add(ri, n.start, n.end, s.path)
						break
					}
				}
			}
		case "mcp-unpinned-package":
			for i := range servers {
				s := &servers[i]
				if p, ok := unpinnedPackage(s); ok {
					at := s.cmd
					for _, n := range s.argv() {
						if n.s == p {
							at = n
							break
						}
					}
					if at != nil {
						add(ri, at.start, at.end, s.path)
					}
				}
			}
		case "mcp-plain-http":
			for i := range servers {
				for _, u := range servers[i].urls {
					if plainHTTP(u.s) {
						add(ri, u.start, u.end, servers[i].path)
					}
				}
			}
		case "mcp-env-secret":
			for i := range servers {
				s := &servers[i]
				names, vals := stringMembers(s.env)
				for j, v := range vals {
					if secretEnv(names[j], v.s) {
						add(ri, v.start, v.end, jsonKey(s.path+".env", names[j]))
					}
				}
				for _, h := range s.headers {
					names, vals = stringMembers(h.obj)
					for j, v := range vals {
						if secretHeader(names[j], v.s) {
							add(ri, v.start, v.end, jsonKey(s.path+"."+h.key, names[j]))
						}
					}
				}
			}
		case "permission-bypass":
			if raw {
				const flag = "--dangerously-skip-permissions"
				if lowOK {
					for from := 0; from < len(low); {
						i := strings.Index(low[from:], flag)
						if i < 0 {
							break
						}
						add(ri, from+i, from+i+len(flag), "")
						li := d.lineAt(from + i)
						if li+1 >= len(d.ls) {
							break
						}
						from = d.ls[li+1]
					}
				} else {
					for _, loc := range skipFlagRe.FindAllStringIndex(text, -1) {
						add(ri, loc[0], loc[1], "")
					}
				}
			}
			for _, n := range strs {
				if n.esc && skipFlagRe.MatchString(n.s) {
					if cs, ce := n.content(); partial || !skipFlagRe.MatchString(text[cs:ce]) {
						add(ri, n.start, n.end, "")
					}
				}
			}
			if kind == "settings" {
				for _, n := range permissionBypass(root) {
					add(ri, n.start, n.end, "")
				}
			}
		case "hook-download-run":
			if (kind == "hook" || kind == "prompt" || (kind == "settings" && isJSONName(base) && root == nil)) && raw {
				if logical == nil {
					logical = logicalLines(d)
				}
				for _, li := range logical {
					var b []byte
					for k := li; k < len(d.ls); k++ {
						l := d.line(k)
						b = append(b, l...)
						if !strings.HasSuffix(l, "\\") {
							break
						}
						b[len(b)-1] = ' '
					}
					if downloadRun(string(b)) {
						add(ri, d.ls[li], d.ls[li]+len(d.line(li)), "")
					}
				}
			}
			if kind == "settings" {
				for _, n := range settingsCommands(root) {
					if downloadRun(n.s) {
						add(ri, n.start, n.end, "")
					}
				}
			}
			for i := range servers {
				s := &servers[i]
				argv := s.argv()
				var parts []string
				for _, n := range argv {
					parts = append(parts, n.s)
				}
				var at *node
				for _, n := range argv {
					if downloadRun(n.s) {
						at = n
						break
					}
				}
				if at == nil && len(argv) > 0 && downloadRun(strings.Join(parts, " ")) {
					at = argv[0]
				}
				if at != nil {
					add(ri, at.start, at.end, s.path)
				}
			}
		}
	}
	// Findings: the highest severity first, then by line; the cap is applied
	// after the sort, so a high finding is never pushed out by low ones.
	type fnd struct {
		ri int
		h  hit
		ln int
	}
	var all []fnd
	for ri, hs := range hits {
		for _, h := range hs {
			all = append(all, fnd{ri, h, d.lineAt(h.off)})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		si, sj := sevIndex(rules[all[i].ri].Severity), sevIndex(rules[all[j].ri].Severity)
		if si != sj {
			return si < sj
		}
		if all[i].ln != all[j].ln {
			return all[i].ln < all[j].ln
		}
		return rules[all[i].ri].ID < rules[all[j].ri].ID
	})
	shown := len(all)
	if shown > maxFindings {
		shown = maxFindings
	}
	for _, f := range all[:shown] {
		r := &rules[f.ri]
		fd := Finding{RuleID: r.ID, Kind: r.Kind, Severity: r.Severity, Reason: r.Reason,
			Line: f.ln + 1, Excerpt: d.excerpt(f.h.off, f.h.end, f.h.lo, f.h.hi), JSONPath: f.h.path}
		fd.seal()
		res.findings = append(res.findings, fd)
	}
	res.counts = total
	res.more = total[0] + total[1] + total[2] - shown
	return res
}

func b64Only(l string) bool {
	for i := 0; i < len(l); i++ {
		c := l[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '_' || c == '-' || c == '=') {
			return false
		}
	}
	return true
}

// logicalLines returns the index of each line that does not continue the
// line before it with a trailing backslash.
func logicalLines(d *doc) []int {
	var out []int
	cont := false
	for li := range d.ls {
		if !cont {
			out = append(out, li)
		}
		cont = strings.HasSuffix(d.line(li), "\\")
	}
	return out
}

// foldLines joins a single line break and the indent after it into one space,
// as a Markdown renderer and a reader do. fpos holds the folded offset of each
// join and fcum the number of bytes removed up to and including it.
func foldLines(text string) (string, []int, []int) {
	out := make([]byte, 0, len(text))
	var fpos, fcum []int
	removed := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c == '\n' && i > 0 && len(out) > 0 && out[len(out)-1] != '\n' {
			j := i + 1
			for j < len(text) && (text[j] == ' ' || text[j] == '\t') {
				j++
			}
			if j < len(text) && text[j] != '\n' && text[j] != '\r' {
				k := len(out)
				if out[k-1] == '\r' {
					out = out[:k-1]
					removed++
				}
				fpos = append(fpos, len(out))
				removed += j - i - 1
				fcum = append(fcum, removed)
				out = append(out, ' ')
				i = j - 1
				continue
			}
		}
		out = append(out, c)
	}
	return string(out), fpos, fcum
}

func foldRaw(fpos, fcum []int, f int) int {
	j := sort.SearchInts(fpos, f)
	if j > 0 {
		return f + fcum[j-1]
	}
	return f
}

func foldMatches(r *crule, s string) [][2]int {
	var out [][2]int
	if r.re != nil {
		for _, loc := range r.re.FindAllStringIndex(s, -1) {
			out = append(out, [2]int{loc[0], loc[1]})
		}
		return out
	}
	low := strings.ToLower(s)
	if len(low) != len(s) || r.lit == "" {
		return nil
	}
	for from := 0; from < len(low); {
		i := strings.Index(low[from:], r.lit)
		if i < 0 {
			break
		}
		out = append(out, [2]int{from + i, from + i + len(r.lit)})
		from += i + len(r.lit)
	}
	return out
}
