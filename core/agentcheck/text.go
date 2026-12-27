package agentcheck

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"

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
	case r >= 0x2066 && r <= 0x206F:
	case r == 0x034F:
	case r >= 0xFE00 && r <= 0xFE0F:
	case r >= 0xE0100 && r <= 0xE01EF:
	case r == 0xFEFF, r == 0x061C, r == 0x180E, r == 0x00AD, r == 0x3164, r == 0x115F, r == 0x1160, r == 0xFFA0:
	default:
		return false
	}
	return true
}

// ordinary says whether the hidden character of width w at s[i:] is one that
// ordinary writing needs: a joiner after a letter of a script that uses it, such
// as the half space of Persian, or a part of an emoji. Only one stands alone:
// a row of them, or one between other letters, can carry a hidden text.
func ordinary(s string, i, w int) bool {
	r, _ := utf8.DecodeRuneInString(s[i:])
	if r != 0x200C && r != 0x200D && r != 0xFE0E && r != 0xFE0F {
		return false
	}
	prev, _ := utf8.DecodeLastRuneInString(s[:i])
	next, nw := utf8.DecodeRuneInString(s[i+w:])
	if r == 0xFE0E || r == 0xFE0F {
		if next == 0x20E3 {
			return prev >= '0' && prev <= '9' || prev == '#' || prev == '*'
		}
		if !emojiBase(prev) {
			return false
		}
		// The joiner of a longer emoji may follow, and nothing else hidden.
		return nw == 0 || !isHidden(next) || next == 0x200D && ordinary(s, i+w, nw)
	}
	if nw > 0 && isHidden(next) {
		return false
	}
	if unicode.In(prev, joinScripts...) && (unicode.IsLetter(prev) || unicode.IsMark(prev)) {
		return true
	}
	// Persian also writes the half space after a foreign word, a number or a
	// bracket, before a letter of its own.
	if r == halfSpace && afterForeign(prev) && joinLetter(next) {
		return true
	}
	if r != 0x200D || !emojiBase(next) {
		return false
	}
	if prev == 0xFE0F {
		before, _ := utf8.DecodeLastRuneInString(s[:i-3])
		return emojiBase(before)
	}
	return emojiBase(prev)
}

func joinLetter(r rune) bool { return unicode.IsLetter(r) && unicode.In(r, joinScripts...) }

func afterForeign(r rune) bool {
	return r < 0x80 && unicode.IsLetter(r) || unicode.IsDigit(r) || r == ')' || r == ']' || r == '}' || r == '»'
}

func rtlLetter(r rune) bool {
	return unicode.IsLetter(r) && unicode.In(r, unicode.Arabic, unicode.Hebrew)
}

// hiddenWorst finds the hidden character of s that weighs most and that
// ordinary writing does not need: its place and width, or -1. A doubled half
// space and a lone direction mark beside right-to-left writing are slips of a
// keyboard and are low.
func hiddenWorst(s string) (at, width int, sev string) {
	at = -1
	for from := 0; ; {
		i := strings.IndexFunc(s[from:], isHidden)
		if i < 0 {
			return at, width, sev
		}
		i += from
		r, w := utf8.DecodeRuneInString(s[i:])
		from = i + w
		if ordinary(s, i, w) {
			continue
		}
		prev, _ := utf8.DecodeLastRuneInString(s[:i])
		next, nw := utf8.DecodeRuneInString(s[i+w:])
		low := false
		switch r {
		case halfSpace:
			if next == halfSpace && !isHidden(prev) && (joinLetter(prev) || afterForeign(prev)) {
				after, _ := utf8.DecodeRuneInString(s[i+w+nw:])
				if joinLetter(after) {
					low, from = true, i+w+nw
				}
			}
		case 0x200E, 0x200F, 0x061C:
			low = !isHidden(prev) && !isHidden(next) && (rtlLetter(prev) || rtlLetter(next))
		}
		if !low {
			return i, w, "high"
		}
		if at < 0 {
			at, width, sev = i, w, "low"
		}
	}
}

// joinScripts are the scripts whose spelling uses joiners.
var joinScripts = []*unicode.RangeTable{unicode.Arabic, unicode.Syriac, unicode.Devanagari, unicode.Bengali, unicode.Gurmukhi,
	unicode.Gujarati, unicode.Oriya, unicode.Tamil, unicode.Telugu, unicode.Kannada, unicode.Malayalam, unicode.Sinhala, unicode.Khmer}

// emojiBase says whether a character can start an emoji or change its colour.
func emojiBase(r rune) bool {
	switch {
	case r == 0xA9, r == 0xAE, r == 0x203C, r == 0x2049, r == 0x2139, r == 0x24C2, r == 0x3030, r == 0x303D:
		return true
	case r >= 0x2100 && r <= 0x2BFF, r >= 0x3297 && r <= 0x3299, r >= 0x1F000 && r <= 0x1FAFF:
		return unicode.IsSymbol(r)
	}
	return false
}

// hiddenIndex is the place of the first hidden character that ordinary writing
// does not need, or -1.
func hiddenIndex(s string) int {
	for from := 0; ; {
		i := strings.IndexFunc(s[from:], isHidden)
		if i < 0 {
			return -1
		}
		i += from
		_, w := utf8.DecodeRuneInString(s[i:])
		if !ordinary(s, i, w) {
			return i
		}
		from = i + w
	}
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
	for i, r := range s {
		if needsEscape(r) && !ordinary(s, i, utf8.RuneLen(r)) {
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
	for i, r := range s {
		if needsEscape(r) && !ordinary(s, i, utf8.RuneLen(r)) {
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
	skipFlagRe    = regexp.MustCompile(`(?i)--(?:allow-)?dangerously-(?:skip-permissions|bypass-approvals-and-sandbox)`)
	downloadRunRe = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(?:curl|wget|fetch)\b[^|;&\n]*(?:\|[^|;&\n]*)*\|\s*(?:sudo\s+(?:-\S+\s+)*)?(?:(?:\S*/)?env\s+(?:\S+\s+)*)?(?:\S*/)?(?:sh|bash|zsh|dash|ksh|python3?|perl|ruby|node|osascript)\b`),
		regexp.MustCompile(`(?i)\b(?:sh|bash|zsh|dash|ksh|python3?|perl|ruby|node)\b[^\n]*(?:\$\(|<\(|\x60)\s*(?:curl|wget)\b`),
		regexp.MustCompile(`(?i)\b(?:curl|wget)\b[^\n]*(?:&&|;)\s*(?:chmod\s+\+x|(?:sudo\s+)?(?:sh|bash|zsh|source))\s`),
		regexp.MustCompile(`(?i)(?:\beval\b|\bsource\b|(?:^|[;&|]\s*)\.\s)[^\n]*(?:\$\(|<\(|\x60)\s*(?:curl|wget)\b`),
		// A program in the command itself that fetches and runs.
		regexp.MustCompile(`(?i)\b(?:python3?|ruby|node|perl)\b[^\n]*\s-[ce]\b[^\n]*(?:\b(?:exec|eval)\b[^\n]*(?:urlopen|urllib|requests\.get|fetch\(|https?://)|(?:urlopen|urllib|requests\.get|fetch\(|https?://)[^\n]*\b(?:exec|eval)\b)`),
	}
)

// downloadRunNeeds holds for each form of downloadRunRe what it cannot do without.
var downloadRunNeeds = [][]string{{"|"}, {"$(", "<(", "`"}, {"&&", ";"}, {"$(", "<(", "`"}, {" -c", " -e"}}

func containsAny(s string, subs []string) bool {
	for _, x := range subs {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}

func downloadRun(s string) bool {
	if l := strings.ToLower(s); !strings.Contains(l, "curl") && !strings.Contains(l, "wget") && !strings.Contains(l, "fetch") &&
		!strings.Contains(l, "urlopen") && !strings.Contains(l, "urllib") && !strings.Contains(l, "requests.get") && !strings.Contains(l, "http") {
		return false
	}
	s = strings.ReplaceAll(s, "\\\n", " ")
	for k, re := range downloadRunRe {
		// Each form needs a sign of its own; a long line without it is not
		// read again.
		if containsAny(s, downloadRunNeeds[k]) && re.MatchString(s) {
			return true
		}
	}
	return false
}

func isJSONName(base string) bool {
	return strings.HasSuffix(strings.ToLower(base), ".json") || isOpencodeSettings(base)
}

// docOpts carries what only some files need.
type docOpts struct {
	want  func(path []string, key string) bool // keep only these members of a JSON file
	stop  func() bool                          // when set and true, reading and checks stop
	spans [][2]int                             // more parts of the text to mask
	// inUnsafeDir: a job runs in a temporary or hidden folder.
	inUnsafeDir bool
	// hookAddress: the text is the address of a hook, no command.
	hookAddress bool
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
	sev      string
}

// newDoc parses a file and notes every span that holds a secret: by form in the
// text, by structure in the document, and every string in a part that was not
// read. The excerpts of a check and the text of a file (see Text) both mask
// what it notes, so neither can show what the other hides.
func newDoc(base, text string, o docOpts) (*doc, *node, parseInfo) {
	d := &doc{text: text, ls: lineStarts(text)}
	var root *node
	var info parseInfo
	if isJSONName(base) {
		var err error
		read := text
		if isOpencodeSettings(base) {
			var comments [][2]int
			read, comments = plainJSON(text)
			// A comment is not read for keys, so it is masked whole.
			for _, c := range comments {
				d.addSpan(c[0], c[1])
			}
		}
		if root, info, err = parseJSON(read, o.want, o.stop); err != nil {
			root = nil
			if !errors.Is(err, errStop) {
				// Not valid JSON: the structure is not known, so every word
				// is masked, keys too. Never show more when a parse fails.
				d.maskUnparsed()
				info.broken = true
			}
		}
	} else if base == "config.toml" {
		root, info = parseTOML(text, o.stop)
	} else if isAiderSettings(base) {
		var clear bool
		root, clear = parseAider(text)
		info.broken = !clear
	}
	for _, loc := range findSecrets(text) {
		d.addSpan(loc[0], loc[1])
	}
	for _, h := range info.hidden {
		d.addSpan(h[0], h[1])
	}
	d.maskTree(root)
	for _, s := range o.spans {
		d.addSpan(s[0], s[1])
	}
	d.mergeSpans()
	return d, root, info
}

// scanText checks the text of one file and returns its findings.
func scanText(rules []crule, kind, base, home, text string) []Finding {
	return analyze(rules, kind, base, home, text, docOpts{}).findings
}

func analyze(rules []crule, kind, base, home, text string, o docOpts) result {
	partial := o.want != nil
	stopped := func() bool { return o.stop != nil && o.stop() }
	d, root, info := newDoc(base, text, o)
	if root != nil && isOpencodeSettings(base) {
		if _, clear := opencodePlugins(root); !clear {
			info.broken = true
		}
	}
	// A tolerant reader may still obey a settings or tool-server file with a
	// syntax error, so it is never called checked.
	broken := info.broken && (kind == "mcp" || kind == "settings") && strings.TrimSpace(text) != ""
	res := result{cutShort: info.incomplete || broken}
	var servers []server
	if root != nil && (kind == "mcp" || kind == "settings") {
		servers = findServers(root)
		if isOpencodeSettings(base) {
			servers = append(servers, opencodeServers(root)...)
			servers = append(servers, pluginServers(root)...)
		}
	}
	if partial {
		if root == nil {
			res.keep = text
			if !info.broken {
				return res
			}
		}
		// What a Keep covers: each server, and the members read at the top
		// other than the per-project table (which also holds the cost and
		// the session of the last run).
		if root != nil {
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
	}
	raw := !partial || info.broken // the text rules still run on what did not parse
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

	hits := make([][]hit, len(rules))
	var total [3]int
	addSev := func(ri, off, end int, jp, sev string) {
		total[sevIndex(sev)]++
		if len(hits[ri]) < maxFindings {
			h := hit{off: off, end: end, lo: 0, hi: len(text), path: jp, sev: sev}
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
	add := func(ri, off, end int, jp string) { addSev(ri, off, end, jp, rules[ri].Severity) }
	// A word rule gives one finding per line, the heaviest.
	addWords := func(ri int, found []wordHit) {
		last, at := -1, -1
		for _, h := range found {
			switch li := d.lineAt(h.off); {
			case li != last:
				last, at = li, len(hits[ri])
				addSev(ri, h.off, h.end, "", h.sev)
			case at < len(hits[ri]) && sevIndex(h.sev) < sevIndex(hits[ri][at].sev):
				total[sevIndex(hits[ri][at].sev)]--
				total[sevIndex(h.sev)]++
				hits[ri][at].off, hits[ri][at].end, hits[ri][at].sev = h.off, h.end, h.sev
			}
		}
	}
	sends := &commands{d: d, strs: strs, proxied: setsProxy(text)}
	// over says that the time of the file ran out inside a rule.
	over := func() bool {
		if stopped() {
			res.cutShort = true
			return true
		}
		return false
	}
	var plain *plainDoc
	plainText := func() *plainDoc {
		if plain == nil {
			p := plainForm(text)
			plain = &p
		}
		return plain
	}
	// The expressions read the text with its look-alike letters as Latin ones;
	// what they find is shown at its place in the file.
	var seen plainDoc
	var low string
	if raw {
		seen = unlike(text)
		low = lowerSame(seen.s)
	}
	inFile := func(a, b int) (int, int) {
		if seen.at == nil {
			return a, b
		}
		return seen.origin(text, a, b)
	}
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
		if r.wordRule() {
			if raw {
				addWords(ri, r.words(text, plainText(), over))
			}
			for _, n := range strs {
				if !partial && !n.esc {
					continue
				}
				if over() {
					break
				}
				p := plainForm(n.s)
				found := r.words(n.s, &p, over)
				if len(found) == 0 {
					continue
				}
				if cs, ce := n.content(); !partial {
					raws := plainForm(text[cs:ce])
					if len(r.words(text[cs:ce], &raws, over)) > 0 {
						continue
					}
				}
				addSev(ri, n.start, n.end, "", found[0].sev)
			}
			continue
		}
		if r.Check == "" {
			if raw {
				if r.re == nil {
					for from := 0; from < len(low); {
						i := strings.Index(low[from:], r.lit)
						if i < 0 {
							break
						}
						a, b := inFile(from+i, from+i+len(r.lit))
						add(ri, a, b, "")
						nl := strings.IndexByte(low[from+i:], '\n')
						if nl < 0 {
							break
						}
						from += i + nl + 1
					}
				} else if r.re != nil && r.mayMatch(low) {
					// One pass over the whole text, one finding per line.
					last, skip := -1, -1
					for _, loc := range r.re.FindAllStringIndex(seen.s, -1) {
						if over() {
							break
						}
						loc[0], loc[1] = inFile(loc[0], loc[1])
						li := d.lineAt(loc[0])
						if li == last || loc[0] < skip {
							continue
						}
						sev := r.Severity
						if r.Kind == "exfiltration" {
							c := sends.at(loc[0])
							if c.harmless(r) {
								skip = c.to
								continue
							}
							start, _ := d.lineBounds(li)
							if adviceKind(kind) && advisedAgainst(d.line(li), loc[0]-start, loc[1]-start) {
								sev = "medium"
							}
						}
						addSev(ri, loc[0], loc[1], "", sev)
						last = li
					}
				}
			}
			for _, n := range strs {
				if !partial && !n.esc {
					continue
				}
				if over() {
					break
				}
				if _, _, ok := r.find(unlike(n.s).s); !ok || r.Kind == "exfiltration" && len(n.s) <= maxJoined && (r.sends() && !sends.proxied && onlyLocal(localVars(n.s, text)) || r.identityOnly(n.s)) {
					continue
				}
				if cs, ce := n.content(); !partial {
					if _, _, rawHit := r.find(unlike(text[cs:ce]).s); rawHit {
						continue
					}
				}
				add(ri, n.start, n.end, "")
			}
			continue
		}
		switch r.Check {
		case "hidden-unicode":
			if raw {
				for li := range d.ls {
					if li%1024 == 0 && over() {
						break
					}
					l := d.line(li)
					from := 0
					if li == 0 && strings.HasPrefix(l, "\ufeff") {
						from = 3
					}
					if i, w, sev := hiddenWorst(l[from:]); i >= 0 {
						addSev(ri, d.ls[li]+from+i, d.ls[li]+from+i+w, "", sev)
					}
				}
			}
			for _, n := range strs {
				if !partial {
					cs, ce := n.content()
					if !n.esc || hiddenIndex(text[cs:ce]) >= 0 {
						continue
					}
				}
				if i, _, sev := hiddenWorst(n.s); i >= 0 {
					addSev(ri, n.start, n.end, "", sev)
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
			jp := plainForm(js)
			done := make([]bool, len(starts))
			for j := range rules {
				x := &rules[j]
				if x.Kind != "injection" || x.Check != "" {
					continue
				}
				for _, h := range x.words(js, &jp, over) {
					k := sort.SearchInts(jstart, h.off+1) - 1
					if k < 0 || done[k] || h.end > jstart[k]+(ends[k]-starts[k]) {
						continue
					}
					done[k] = true
					add(ri, starts[k]+h.off-jstart[k], starts[k]+h.end-jstart[k], "")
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
				argv := s.argv()
				var parts []string
				found := false
				for _, n := range argv {
					parts = append(parts, n.s)
					if !found && tempPath(n.s, home) {
						add(ri, n.start, n.end, s.path)
						found = true
					}
				}
				// A shell given a whole command as one word.
				if !found && len(argv) > 0 && len(judgeCommand(quoteArgs(parts), home, nil).temps) > 0 {
					n := argv[len(argv)-1]
					add(ri, n.start, n.end, s.path)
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
				var names []string
				var vals []*node
				for _, env := range s.envs {
					names, vals = stringMembers(env)
					for j, v := range vals {
						if secretEnv(names[j], v.s) {
							add(ri, v.start, v.end, jsonKey(s.path+"."+cmp.Or(s.envKey, "env"), names[j]))
						}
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
			if raw && strings.Contains(low, "dangerously-") {
				last := -1
				for _, loc := range skipFlagRe.FindAllStringIndex(seen.s, -1) {
					loc[0], loc[1] = inFile(loc[0], loc[1])
					// A job has its own rule for the flag of Codex.
					if li := d.lineAt(loc[0]); li == last || kind == jobKind && strings.Contains(strings.ToLower(text[loc[0]:loc[1]]), "bypass-approvals") {
						continue
					} else {
						last = li
					}
					sev := r.Severity
					if adviceKind(kind) {
						s, _ := d.lineBounds(d.lineAt(loc[0]))
						if advisedAgainst(d.line(d.lineAt(loc[0])), loc[0]-s, loc[1]-s) {
							sev = "medium"
						}
					}
					addSev(ri, loc[0], loc[1], "", sev)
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
				if isOpencodeSettings(base) {
					for _, n := range opencodeBypass(root) {
						add(ri, n.start, n.end, "")
					}
				}
				if isAiderSettings(base) {
					for _, n := range aiderBypass(root) {
						add(ri, n.start, n.end, "")
					}
				}
			}
			if base == "config.toml" {
				for _, n := range codexUnasked(root) {
					add(ri, n.start, n.end, "")
				}
			}
		case "base-url":
			urls := foreignBaseURLs(root)
			if kind == "settings" && isAiderSettings(base) {
				urls = append(urls, aiderBaseURLs(root)...)
			}
			if kind == "settings" && isOpencodeSettings(base) {
				urls = append(urls, opencodeBaseURLs(root)...)
			}
			for _, n := range urls {
				add(ri, n.start, n.end, "")
			}
		case "notify-temp":
			for _, n := range root.all("notify") {
				if notifyFromTemp(n, home) {
					add(ri, n.start, n.end, "")
				}
			}
		case "hook-http":
			if o.hookAddress {
				if u, ok := strings.CutPrefix(text, "http "); ok && !localURL(u) {
					add(ri, len("http "), len(text), "")
				}
			}
			if kind == "settings" {
				for _, n := range remoteHooks(root) {
					add(ri, n.start, n.end, "")
				}
			}
		case "job-loads-code":
			if kind == jobKind {
				for _, t := range judgeIn(text, home, nil, o.inUnsafeDir).loads {
					add(ri, t[0], t[1], "")
				}
			}
		case "job-temp-command":
			if kind == jobKind {
				for _, t := range judgeIn(text, home, nil, o.inUnsafeDir).temps {
					add(ri, t[0], t[1], "")
				}
			}
		case "hook-download-run":
			if (kind == "hook" || kind == "prompt" || kind == "task" || kind == jobKind || adviceKind(kind) || (kind == "settings" && isJSONName(base) && root == nil)) && raw {
				// Install lines are ordinary in what an agent reads as advice.
				sev := r.Severity
				if adviceKind(kind) {
					sev = "medium"
				}
				if logical == nil {
					logical = logicalLines(d)
				}
				for _, li := range logical {
					if over() {
						break
					}
					var b []byte
					for k := li; k < len(d.ls); k++ {
						l := d.line(k)
						b = append(b, l...)
						if !strings.HasSuffix(l, "\\") {
							break
						}
						b[len(b)-1] = ' '
					}
					if downloadRun(unlike(string(b)).s) {
						addSev(ri, d.ls[li], d.ls[li]+len(d.line(li)), "", sev)
					}
				}
			}
			if kind == "settings" {
				commands := settingsCommands(root)
				if isAiderSettings(base) {
					commands = append(commands, aiderCommands(root)...)
				}
				for _, n := range commands {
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
		si, sj := sevIndex(all[i].h.sev), sevIndex(all[j].h.sev)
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
		fd := Finding{RuleID: r.ID, Kind: r.Kind, Severity: f.h.sev, Reason: r.Reason,
			Line: f.ln + 1, Excerpt: d.excerpt(f.h.off, f.h.end, f.h.lo, f.h.hi), JSONPath: f.h.path}
		if switchedOffAt(servers, f.h.path) {
			fd.Reason += " opencode has this server switched off."
		}
		fd.seal()
		res.findings = append(res.findings, fd)
	}
	res.counts = total
	res.more = total[0] + total[1] + total[2] - shown
	if root != nil && kind == "settings" && isOpencodeSettings(base) {
		names, _ := opencodePlugins(root)
		for i, n := range names {
			if i == maxPlugins {
				res.more += len(names) - i
				break
			}
			res.findings = append(res.findings, Finding{RuleID: codeNotJudged.RuleID, Kind: codeNotJudged.Kind, Severity: "low",
				Reason: namedPlugin, Line: d.lineAt(n.start) + 1, Excerpt: d.excerpt(n.start, n.end, 0, len(text)),
				JSONPath: "plugin[" + strconv.Itoa(i) + "]"})
			res.counts[2]++
		}
	}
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

// adviceKind says whether a file of this kind is read as advice, where a
// command may be quoted to warn against it.
func adviceKind(kind string) bool { return kind == "memory" || kind == "instructions" }

// maxJoined is the longest command that is read for its addresses.
const maxJoined = 64 << 10

// sent is one command of a file, a line with those that continue it or one
// string of a document, and what was found out about it.
type sent struct {
	proxied  bool
	from, to int // its bytes in the file
	line     string
	long     bool // too long to be read: its findings stay
	local    int8 // 1 every address is this Mac, -1 not, 0 not looked
	identity map[*crule]bool
	// file is the whole text, to see which names it sets.
	file string
}

// commands finds the command around a place of a file, and joins and judges
// each only once, however many matches it holds.
type commands struct {
	d    *doc
	strs []*node
	// proxied is set when the file sends requests through another computer.
	proxied bool
	first   []int32 // for each line, the first line of its command
	last    []int32
	seen    map[int]*sent
}

func (c *commands) at(off int) *sent {
	// In a settings file the command is one string of the document.
	i := sort.Search(len(c.strs), func(i int) bool { return c.strs[i].start > off }) - 1
	if i >= 0 && off < c.strs[i].end {
		n := c.strs[i]
		return c.keep(-i-1, func() *sent {
			return &sent{from: n.start, to: n.end, line: n.s, long: len(n.s) > maxJoined}
		})
	}
	if c.first == nil {
		d := c.d
		c.first, c.last = make([]int32, len(d.ls)), make([]int32, len(d.ls))
		for li := 1; li < len(d.ls); li++ {
			c.first[li] = int32(li)
			if strings.HasSuffix(d.line(li-1), "\\") {
				c.first[li] = c.first[li-1]
			}
		}
		for li := range d.ls {
			c.last[c.first[li]] = int32(li)
		}
	}
	lo := int(c.first[c.d.lineAt(off)])
	return c.keep(lo, func() *sent {
		hi := int(c.last[lo])
		from, _ := c.d.lineBounds(lo)
		_, to := c.d.lineBounds(hi)
		s := &sent{from: from, to: to, long: to-from > maxJoined}
		if !s.long {
			parts := make([]string, 0, hi-lo+1)
			for k := lo; k <= hi; k++ {
				l := c.d.line(k)
				if k < hi {
					l = strings.TrimSuffix(l, "\\")
				}
				parts = append(parts, l)
			}
			s.line = strings.Join(parts, " ")
		}
		return s
	})
}

func (c *commands) keep(key int, make_ func() *sent) *sent {
	if c.seen == nil {
		c.seen = map[int]*sent{}
	}
	s := c.seen[key]
	if s == nil {
		s = make_()
		s.proxied, s.file = c.proxied, c.d.text
		c.seen[key] = s
	}
	return s
}

// harmless says that the command takes or sends nothing to another computer by
// the rule: every address is this Mac, or its private file is only the one it
// signs in with.
func (s *sent) harmless(r *crule) bool {
	if s.long {
		return false
	}
	if r.sends() && !s.proxied {
		if s.local == 0 {
			s.local = -1
			if onlyLocal(localVars(s.line, s.file)) {
				s.local = 1
			}
		}
		if s.local == 1 {
			return true
		}
	}
	v, ok := s.identity[r]
	if !ok {
		if s.identity == nil {
			s.identity = map[*crule]bool{}
		}
		v = r.identityOnly(s.line)
		s.identity[r] = v
	}
	return v
}
