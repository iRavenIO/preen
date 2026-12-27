package agentcheck

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

func isAlnum(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}

func isWord(c byte) bool { return isAlnum(c) || c == '_' }

// runOf returns the end of the run of bytes at s[i:] that satisfy ok.
func runOf(s string, i int, ok func(byte) bool) int {
	for i < len(s) && ok(s[i]) {
		i++
	}
	return i
}

// memo remembers the last run it measured. A run is maximal, so every start
// inside it ends at the same place: a scan that meets many starts inside one
// run measures it once, and the cost stays linear.
type memo struct {
	start, end int
	ok         bool
}

func (m *memo) run(s string, i int, class func(byte) bool) int {
	if m.ok && i >= m.start && i <= m.end {
		return m.end
	}
	e := runOf(s, i, class)
	m.start, m.end, m.ok = i, e, true
	return e
}

func classAlnum(c byte) bool    { return isAlnum(c) }
func classUpperNum(c byte) bool { return c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' }
func classDash(c byte) bool     { return isAlnum(c) || c == '_' || c == '-' }
func classUnder(c byte) bool    { return isAlnum(c) || c == '_' }
func classHyph(c byte) bool     { return isAlnum(c) || c == '-' }
func classB64(c byte) bool {
	return isAlnum(c) || c == '+' || c == '/' || c == '=' || c == '_' || c == '-'
}
func classToken(c byte) bool {
	return isAlnum(c) || c == '.' || c == '_' || c == '~' || c == '+' || c == '/' || c == '=' || c == '-'
}
func isBlank(c byte) bool { return c == ' ' || c == '\t' }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isHex(c byte) bool   { return isDigit(c) || c >= 'A' && c <= 'F' || c >= 'a' && c <= 'f' }

// isValue holds the bytes of a value written after a name such as password=.
func isValue(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '\v', '\f', '"', '\'', ',', '}', '`':
		return false
	}
	return true
}

// isAuthority holds the bytes of the part of a URL between :// and the path.
func isAuthority(c byte) bool {
	switch c {
	case '/', '?', '#', '\\', ' ', '\t', '\r', '\n', '\v', '\f', '"', '\'', '`', '<', '>':
		return false
	}
	return true
}

func isPath(c byte) bool { return c != '?' && c != '#' && isQuery(c) }

// isQuery holds a backslash, so a query written in a JSON string with
// \u0026 for & is read to its end; the backslash also starts a new value.
func isQuery(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '\v', '\f', '"', '\'', '`', '<', '>':
		return false
	}
	return true
}

func isFlagName(c byte) bool { return isAlnum(c) || c == '_' || c == '-' }

type tokenForm struct {
	prefix string
	min    int
	class  func(byte) bool
}

var tokenForms = []tokenForm{
	{"sk-", 8, classDash}, {"sk_live_", 8, classAlnum}, {"sk_test_", 8, classAlnum}, {"rk_live_", 8, classAlnum},
	{"github_pat_", 8, classUnder}, {"ghp_", 8, classAlnum}, {"gho_", 8, classAlnum}, {"ghs_", 8, classAlnum},
	{"ghu_", 8, classAlnum}, {"ghr_", 8, classAlnum}, {"glpat-", 8, classDash}, {"xapp-", 8, classHyph},
	{"AKIA", 12, classUpperNum}, {"AIza", 20, classDash}, {"npm_", 20, classAlnum}, {"hf_", 20, classAlnum},
	{"pypi-", 20, classDash}, {"ASIA", 12, classUpperNum}, {"SG.", 16, classToken}, {"ya29.", 16, classToken},
}

func lowerAt(s string, i int, word string) bool {
	return i+len(word) <= len(s) && strings.EqualFold(s[i:i+len(word)], word)
}

// secretIdent says whether a name (of a variable, a key or a field) names a
// secret: it holds token, secret, password or credential, or it ends in key.
func secretIdent(name string) bool {
	l := strings.ToLower(name)
	for _, w := range []string{"token", "secret", "passw", "credential", "apikey", "api_key", "private_key", "privatekey"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	for _, w := range []string{"passphrase", "cookie", "session"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	switch l {
	case "auth", "authorization":
		return true
	case "bypass", "compass", "surpass", "pwd", "oldpwd": // words, and the shell's working folder
		return false
	}
	return strings.HasSuffix(l, "key") || strings.HasSuffix(l, "pass") || strings.HasSuffix(l, "pwd")
}

// passName names a password: its value is masked even when it is short.
func passName(name string) bool {
	l := strings.ToLower(name)
	return strings.Contains(l, "passw") || strings.Contains(l, "passphrase")
}

// wholeLineName names a secret whose value may hold blanks, such as a pass
// phrase: a password name, or a name that ends in _pass or in PASS or Pass
// after another letter (DB_PASS, PGPASS, dbPass), not bypass or compass.
func wholeLineName(name string) bool {
	if passName(name) || strings.HasSuffix(strings.ToLower(name), "_pass") {
		return true
	}
	n := len(name)
	return n > 4 && (strings.HasSuffix(name, "PASS") || strings.HasSuffix(name, "Pass")) && isAlnum(name[n-5])
}

// commonWords follow the word password in prose; they are not its value.
var commonWords = map[string]bool{
	"that": true, "this": true, "with": true, "from": true, "here": true, "there": true, "must": true,
	"should": true, "will": true, "when": true, "then": true, "into": true, "field": true, "prompt": true,
	"manager": true, "reset": true, "file": true, "value": true, "policy": true, "length": true, "required": true,
	"again": true, "your": true, "have": true, "only": true, "used": true, "change": true, "login": true,
	"hash": true, "entry": true, "store": true, "protected": true, "less": true, "based": true, "auth": true,
	"appears": true, "is": true, "for": true, "and": true, "the": true, "was": true, "are": true, "not": true,
	"input": true, "dialog": true, "check": true, "rules": true, "authentication": true, "after": true,
	"before": true, "each": true, "every": true, "where": true, "which": true, "while": true, "also": true,
}

// commonWord says whether w is a common word, not a password.
func commonWord(w string) bool { return len(w) <= 16 && commonWords[strings.ToLower(w)] }

// isLineBlank is a blank, or the carriage return of a line end.
func isLineBlank(c byte) bool { return c == ' ' || c == '\t' || c == '\r' }

// yamlBlock gives the end of a YAML block or list under a secret name
// (api_key: |, then indented lines or "- " items), or 0. The value starts at
// v, and its line ends at eol. Only the bytes up to the first one that is not
// a blank, |, > or - are read, so a run of trailing blanks is read once.
func yamlBlock(s string, v, eol int) int {
	i := runOf(s[:eol], v, isLineBlank)
	if i < eol && (s[i] == '|' || s[i] == '>') {
		i++
		if i < eol && s[i] == '-' {
			i++
		}
		i = runOf(s[:eol], i, isLineBlank)
	}
	if i < eol {
		return 0
	}
	end := 0
	for i := eol + 1; i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '-' && i+1 < len(s) && s[i+1] == ' '); {
		k := strings.IndexByte(s[i:], '\n')
		if k < 0 {
			k = len(s) - i
		}
		end = i + k
		i = end + 1
	}
	return end
}

// nextAt finds the next c at or after j, and keeps the answer, so a scan that
// asks again from a later point in the same stretch does not read it twice.
type nextAt struct{ from, at int }

func (n *nextAt) find(s string, j int, c byte) int {
	if n.at == 0 || j < n.from || j > n.at {
		n.from, n.at = j, len(s)
		if k := strings.IndexByte(s[j:], c); k >= 0 {
			n.at = j + k
		}
	}
	return n.at
}

// nextStr is nextAt for a string.
type nextStr struct {
	from, at int
	ok       bool
}

func (n *nextStr) find(s string, j int, sub string) int {
	if !n.ok || j < n.from || j > n.at {
		n.from, n.at, n.ok = j, len(s), true
		if k := strings.Index(s[j:], sub); k >= 0 {
			n.at = j + k
		}
	}
	return n.at
}

// shellCmd follows a text from start to end and gives the last command word
// of interest (mysql, sshpass, security, ...) in the command at a point: a
// line break, ;, | or & starts a new command. It only moves forward, so its
// cost is linear in the text.
type shellCmd struct {
	pos  int
	name string
}

var shellCmdWords = map[string]bool{"mysql": true, "mysqldump": true, "mariadb": true, "psql": true, "sshpass": true, "security": true}

func (c *shellCmd) at(s string, i int) string {
	for c.pos < i {
		ch := s[c.pos]
		switch {
		case ch == '\n' || ch == ';' || ch == '|' || ch == '&':
			c.name = ""
			c.pos++
		case isWord(ch) && (c.pos == 0 || !isWord(s[c.pos-1])):
			e := runOf(s, c.pos, isWord)
			if e-c.pos <= 9 && shellCmdWords[strings.ToLower(s[c.pos:e])] {
				c.name = strings.ToLower(s[c.pos:e])
			}
			c.pos = e
		default:
			c.pos++
		}
	}
	return c.name
}

// flagStart says whether a - at i starts a flag: it follows a blank, a quote
// or the start of a line, and is not the second - of a long flag.
func flagStart(s string, i int) bool {
	if i == 0 {
		return true
	}
	switch s[i-1] {
	case ' ', '\t', '\n', '"', '\'':
		return true
	}
	return false
}

// quoteAfter gives the end of a quote, with any backslashes before it, at j
// (\" in JSON written inside a shell string), the quote, and whether it was
// escaped; or j and 0.
func quoteAfter(s string, j int) (int, byte, bool) {
	k := j
	for k < len(s) && k-j < 8 && s[k] == '\\' {
		k++
	}
	if k < len(s) && (s[k] == '"' || s[k] == '\'') {
		return k + 1, s[k], k > j
	}
	return j, 0, false
}

// highEntropy says whether a run of base64 characters looks like a key: 32
// characters or more, with digits and both cases, and not a path.
func highEntropy(r string) bool {
	if len(r) < 32 || strings.Count(r, "/") > 2 || strings.Contains(r, "//") {
		return false
	}
	up, lo, dig := false, false, false
	for i := 0; i < len(r); i++ {
		c := r[i]
		up = up || c >= 'A' && c <= 'Z'
		lo = lo || c >= 'a' && c <= 'z'
		dig = dig || c >= '0' && c <= '9'
	}
	return up && lo && dig
}

// slashKey says whether a run is a cloud secret with more slashes than a key
// usually has. It must look random and not like a path: 40 characters, not
// started by a slash, no empty part, digits and both cases, no more than four
// small letters in a row, and at least 12 changes between small letter,
// capital and digit.
func slashKey(r string) bool {
	if len(r) != 40 || r[0] == '/' || strings.Contains(r, "//") || strings.Count(r, "/") < 3 {
		return false
	}
	var seen [4]bool
	last, small, changes := 0, 0, 0
	for i := 0; i < len(r); i++ {
		c, k := r[i], 0
		switch {
		case c >= 'a' && c <= 'z':
			k = 1
		case c >= 'A' && c <= 'Z':
			k = 2
		case isDigit(c):
			k = 3
		case c == '/' || c == '+':
		default:
			return false
		}
		if k == 1 {
			if small++; small > 4 {
				return false
			}
		} else {
			small = 0
		}
		if k != 0 && last != 0 && k != last {
			changes++
		}
		seen[k], last = true, k
	}
	return seen[1] && seen[2] && seen[3] && changes >= 12
}

var (
	// passIsRe is a password named in a sentence, in English or Persian; the
	// last group is the value.
	passIsRe  = regexp.MustCompile(`(?i)\b(?:password|passwd|passphrase)[ \t]+is[ \t]+["'\x60]?([^\s"'\x60,]{4,})`)
	passFaRe  = regexp.MustCompile(`(?:رمز(?:[ \t\x{200C}]*عبور)?|گذر[ \t\x{200C}]?واژه|پسورد)(?:[ \t]+(?:من|ما|آن))?[ \t]*(?:(:|：)|=|[ \t](?:is|است))[ \t]*["'\x60]?([!-~]{4,})`)
	uuidRe    = regexp.MustCompile(`\b[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\b`)
	keyNameRe = regexp.MustCompile(`(?i)(?:key|token|secret|password|کلید|توکن)["']?[ \t]*(?:[:=]|is\b|است)?[ \t]*["'\x60]?$`)
)

// notAWord says whether v can be no plain word of a sentence.
func notAWord(v string) bool {
	for i := 0; i < len(v); i++ {
		if c := v[i]; isDigit(c) || i > 0 && c >= 'A' && c <= 'Z' || !isAlnum(c) && c != '-' && c != '.' {
			return true
		}
	}
	return false
}

// wordSecretSpans gives the passwords that a sentence names and the keys in
// the form of a UUID that follow the name of a key.
func wordSecretSpans(s string, add func(a, b int)) {
	value := func(a, b int, strict bool) {
		for b > a && strings.IndexByte(";,.):!?", s[b-1]) >= 0 {
			b--
		}
		if v := s[a:b]; len(v) >= 4 && !commonWord(v) && (!strict || notAWord(v)) {
			add(a, b)
		}
	}
	// Each pattern is read over a text only when the text holds what it needs.
	low := strings.ToLower(s)
	if strings.Contains(low, "pass") {
		for _, m := range passIsRe.FindAllStringSubmatchIndex(s, -1) {
			value(m[2], m[3], true)
		}
	}
	if containsAny(s, []string{"رمز", "واژه", "پسورد"}) {
		for _, m := range passFaRe.FindAllStringSubmatchIndex(s, -1) {
			value(m[4], m[5], m[2] < 0)
		}
	}
	if containsAny(low, []string{"key", "token", "secret", "password", "کلید", "توکن"}) {
		for _, m := range uuidRe.FindAllStringIndex(s, -1) {
			if keyNameRe.MatchString(s[max(0, m[0]-40):m[0]]) {
				add(m[0], m[1])
			}
		}
	}
}

// findSecrets lists the byte ranges of s that look like a secret: a key with a
// well-known prefix, a JWT, a private key, a bearer or basic value, the value
// after a name such as password or API_KEY, the value of curl -u and of a flag
// such as --token, the user part and the query values of a URL, and any run
// of 64 or more base64 characters. Each pass is linear in s.
func findSecrets(s string) [][2]int { return secretSpans(s, false) }

// secretSpans is findSecrets; in a path, a '/' ends a base64 run, so a long
// path is not taken for a key, while a URL or a key in a name still is.
func secretSpans(s string, path bool) [][2]int {
	var out [][2]int
	add := func(a, b int) {
		if b > a {
			out = append(out, [2]int{a, b})
		}
	}
	var jwtA, jwtB, jwtE, val, valP, flag memo
	var dq, sq, nl nextAt
	var lfEsc, crEsc nextStr
	var cmd shellCmd
	// quotedEnd is the end of a value that opened with quote q at j: the
	// closing quote, or the end of the line. A \" inside "..." does not close it.
	quotedEnd := func(j int, q byte) int {
		e := nl.find(s, j, '\n')
		if q == '"' {
			d := dq.find(s, j, '"')
			for d < e && d > j && s[d-1] == '\\' {
				d = dq.find(s, d+1, '"')
			}
			return min(e, d)
		}
		return min(e, sq.find(s, j, '\''))
	}
	// escQuotedEnd is the end of a value that opened with an escaped quote
	// (\"): the backslashes before the next quote q, or the end of the line.
	escQuotedEnd := func(j int, q byte) int {
		e := nl.find(s, j, '\n')
		d := sq.find(s, j, q)
		if q == '"' {
			d = dq.find(s, j, q)
		}
		e = min(e, d)
		for e > j && s[e-1] == '\\' {
			e--
		}
		return e
	}
	valueClass := isValue
	if path {
		valueClass = func(c byte) bool { return isValue(c) && c != '/' }
	}
	colonFrom, colonAt := -1, -1 // the next ':' at or after colonFrom is at colonAt
	nextColon := func(j int) int {
		if colonFrom < 0 || j < colonFrom || j > colonAt {
			colonFrom, colonAt = j, len(s)
			if k := strings.IndexByte(s[j:], ':'); k >= 0 {
				colonAt = j + k
			}
		}
		return colonAt
	}
	for i := 0; i < len(s); {
		c := s[i]
		next := i + 1
		wordStart := i == 0 || !isWord(s[i-1])
		switch {
		case c == '-' && strings.HasPrefix(s[i:], "-----BEGIN "):
			j := runOf(s, i+11, func(c byte) bool { return c >= 'A' && c <= 'Z' || c == ' ' })
			if strings.HasPrefix(s[j:], "PRIVATE KEY-----") || (j > i+11 && (strings.HasSuffix(s[i+11:j], "PRIVATE KEY") || strings.HasSuffix(s[i+11:j], "PRIVATE KEY BLOCK"))) {
				// The whole key, to the END line, or to the end of the text.
				e := len(s)
				if k := strings.Index(s[i+11:], "-----END "); k >= 0 {
					e = i + 11 + k
					e += runOf(s, e+9, func(c byte) bool { return c != '\n' && c != '\r' }) - e
				}
				add(i, e)
				next = e
			}
		case wordStart && c == 'x' && strings.HasPrefix(s[i:], "xox") && i+4 < len(s) && isAlnum(s[i+3]) && s[i+4] == '-':
			if e := runOf(s, i+5, classHyph); e-(i+5) >= 8 {
				add(i, e)
				next = e
			}
		case wordStart && c == 'e' && strings.HasPrefix(s[i:], "eyJ"):
			a := jwtA.run(s, i+3, classDash)
			if a > i+3 && a < len(s) && s[a] == '.' {
				b := jwtB.run(s, a+1, classDash)
				if b > a+1 && b < len(s) && s[b] == '.' {
					e := jwtE.run(s, b+1, classDash)
					add(i, e)
					next = e
				}
			}
		}
		if next == i+1 && wordStart {
			for _, f := range tokenForms {
				if c == f.prefix[0] && strings.HasPrefix(s[i:], f.prefix) {
					if e := runOf(s, i+len(f.prefix), f.class); e-(i+len(f.prefix)) >= f.min {
						add(i, e)
						next = e
					}
					break
				}
			}
		}
		if next == i+1 && wordStart && (c == 'B' || c == 'b') {
			for _, w := range []string{"bearer", "basic"} {
				if lowerAt(s, i, w) {
					j := runOf(s, i+len(w), isBlank)
					if j > i+len(w) {
						if e := runOf(s, j, classToken); e-j >= 8 {
							add(j, e)
							next = e
						}
					}
				}
			}
		}
		// A name of a secret, then = or :, then the value.
		if next == i+1 && wordStart && isWord(c) {
			ie := runOf(s, i, isWord)
			if secretIdent(s[i:ie]) {
				j, _, _ := quoteAfter(s, ie)
				k := runOf(s, j, isBlank)
				if k < len(s) && (s[k] == ':' || s[k] == '=') && !strings.HasPrefix(s[k:], "==") {
					j = runOf(s, k+1, isBlank)
					j, q, esc := quoteAfter(s, j)
					// Authorization: Bearer <token> masks the token.
					for _, w := range []string{"bearer", "basic"} {
						if lowerAt(s, j, w) && j+len(w) < len(s) && isBlank(s[j+len(w)]) {
							j = runOf(s, j+len(w), isBlank)
						}
					}
					var e int
					switch {
					case esc && !path:
						e = escQuotedEnd(j, q) // {\"api_key\":\"...\"} in a shell string
					case q != 0 && !path:
						e = quotedEnd(j, q) // a quoted value is masked to its closing quote
					case wholeLineName(s[i:ie]) && !path:
						// A pass phrase may hold blanks. It ends at the line end,
						// also when the line end is already written as <U+000A>.
						e = min(nl.find(s, j, '\n'), lfEsc.find(s, j, "<U+000A>"), crEsc.find(s, j, "<U+000D>"))
						for e > j && (s[e-1] == '\r' || isBlank(s[e-1])) {
							e--
						}
					case path:
						e = valP.run(s, j, valueClass)
					default:
						e = val.run(s, j, isValue)
					}
					if e-j >= 4 {
						add(j, e)
						next = e
					} else if b := yamlBlock(s, j, nl.find(s, j, '\n')); b > 0 && !path {
						add(j, b)
						next = b
					}
				} else if k > j && k < len(s) {
					// aws_secret_access_key <value>: a name, a blank and a key;
					// password <value>: a name, a blank and a word that is no
					// common word (netrc, prose).
					e := val.run(s, k, isValue)
					for e > k && strings.IndexByte(";,.):", s[e-1]) >= 0 { // the end of a command or sentence
						e--
					}
					if tokenLike(s[k:e]) || !path && passName(s[i:ie]) && e-k >= 4 && s[k] != '-' && !commonWord(s[k:e]) {
						add(k, e)
						next = e
					}
				}
			}
		}
		// curl -u user:password, --user user:password, --token value.
		if next == i+1 && wordStart && c == '-' && i+1 < len(s) && flagStart(s, i) {
			j, ok := -1, false
			if s[i+1] == '-' {
				ne := flag.run(s, i+2, isFlagName)
				name := ""
				if ne-(i+2) <= 64 { // a longer run is no flag; lowering it at each '-' would be quadratic
					name = strings.ToLower(s[i+2 : ne])
				}
				if name == "user" || name == "proxy-user" || secretFlag(name) {
					switch {
					case ne < len(s) && s[ne] == '=':
						j = ne + 1
					default:
						if k := runOf(s, ne, isBlank); k > ne && k < len(s) && s[k] != '-' {
							j = k
						}
					}
					ok = name != "user" && name != "proxy-user"
				}
			} else if s[i+1] == 'u' || s[i+1] == 'U' {
				j = i + 2
				if k := runOf(s, j, isBlank); k > j {
					j = k
				}
			} else if (s[i+1] == 'p' || s[i+1] == 'w') && i+2 < len(s) {
				// mysql -p<password>, sshpass -p <password>, security -w
				// <password>; any other -p<value> only when the value is key-like.
				name := cmd.at(s, i)
				attached := !isBlank(s[i+2]) && s[i+2] != '\n'
				pw := s[i+1] == 'p' && name != "" && name != "security" || s[i+1] == 'w' && name == "security"
				switch {
				case pw && attached && (name != "sshpass" || s[i+1] == 'p'):
					j, ok = i+2, true
				case pw && (name == "sshpass" || name == "security"):
					if k := runOf(s, i+2, isBlank); k < len(s) && s[k] != '-' {
						j, ok = k, true
					}
				case s[i+1] == 'p' && attached:
					if e := val.run(s, i+2, isValue); tokenLike(s[i+2 : e]) {
						j, ok = i+2, true
					}
				}
			}
			if j >= 0 && j < len(s) {
				var e int
				if s[j] == '"' || s[j] == '\'' {
					e = quotedEnd(j+1, s[j])
					j++
				} else {
					e = val.run(s, j, isValue)
				}
				if ok && e-j >= 4 || !ok && e > j && nextColon(j+1) < e {
					add(j, e)
					next = e
				}
			}
		}
		i = next
	}
	urlSecretSpans(s, add)
	wordSecretSpans(s, add)
	// Long base64 runs.
	b64 := func(c byte) bool { return classB64(c) && !(path && c == '/') }
	for i := 0; i < len(s); {
		if !b64(s[i]) {
			i++
			continue
		}
		e := runOf(s, i, b64)
		if e-i >= 64 || highEntropy(s[i:e]) || !path && slashKey(s[i:e]) {
			add(i, e)
		}
		i = e
	}
	return out
}

// urlSecretSpans gives the user part (user name and password) and every query
// and fragment value of each URL in s, by offset in s, so a percent-encoded
// value is masked as written.
func urlSecretSpans(s string, add func(a, b int)) {
	tail := 0 // the end of the path and query of the last URL read
	for from := 0; from < len(s); {
		k := strings.Index(s[from:], "://")
		if k < 0 {
			return
		}
		p := from + k
		a := p + 3
		ae := runOf(s, a, isAuthority)
		if at := strings.LastIndexByte(s[a:ae], '@'); at > 0 {
			add(a, a+at)
		}
		if p >= tail {
			// A URL inside the path or query of the last one has the same query,
			// which is already read.
			pe := runOf(s, ae, isPath)
			urlPathSpans(s, a, ae, pe, add)
			qe := runOf(s, pe, isQuery)
			for q := pe; q < qe; {
				ve := q + 1
				for ve < qe && s[ve] != '&' && s[ve] != ';' && s[ve] != '#' && s[ve] != '?' && s[ve] != '\\' {
					ve++
				}
				vs := q + 1
				if eq := strings.IndexByte(s[vs:ve], '='); eq >= 0 {
					vs += eq + 1
				}
				add(vs, ve)
				q = ve
			}
			tail = qe
		}
		from = a
	}
}

// webhookPaths are services whose URL path past the prefix is the secret.
var webhookPaths = []struct{ host, prefix string }{
	{"hooks.slack.com", "/services/"}, {"hooks.slack.com", "/workflows/"}, {"discord.com", "/api/webhooks/"},
	{"discordapp.com", "/api/webhooks/"}, {"api.telegram.org", "/bot"}, {"api.telegram.org", "/file/bot"},
	{"outlook.office.com", "/webhook/"},
}

// urlPathSpans masks the secret parts of a URL path s[ae:pe] whose
// authority is s[a:ae]: everything after a webhook prefix, and every segment
// that looks like a key.
func urlPathSpans(s string, a, ae, pe int, add func(a, b int)) {
	host := s[a:ae]
	if at := strings.LastIndexByte(host, '@'); at >= 0 {
		host = host[at+1:]
	}
	if c := strings.IndexByte(host, ':'); c >= 0 {
		host = host[:c]
	}
	for _, w := range webhookPaths {
		if strings.EqualFold(host, w.host) && lowerAt(s, ae, w.prefix) {
			add(ae+len(w.prefix), pe)
			return
		}
	}
	for q := ae; q < pe; {
		e := q + 1
		for e < pe && s[e] != '/' {
			e++
		}
		if seg := s[q+1 : e]; tokenLike(seg) || highEntropy(seg) {
			add(q+1, e)
		}
		q = e
	}
}

func hasSecret(s string) bool { return len(findSecrets(s)) > 0 }

// maskMark is how a secret is shown: its length, and of a secret of 12
// characters or more, its first quarter, at most 4 characters.
func maskMark(s string, n int) string {
	h := n / 4
	if h > 4 {
		h = 4
	}
	if n < 12 {
		h = 0
	}
	return s[:byteOfRune(s, h)] + "…(" + strconv.Itoa(n) + " chars)"
}

// markEnd says whether s holds a mask mark at a: at most 4 characters, then
// "…(", a number and " chars)". It returns the end of the mark.
func markEnd(s string, a int) (int, bool) {
	i := a
	for k := 0; k <= 4 && i <= len(s); k++ {
		if strings.HasPrefix(s[i:], "…(") {
			j := runOf(s, i+len("…("), isDigit)
			if j > i+len("…(") && strings.HasPrefix(s[j:], " chars)") {
				return j + len(" chars)"), true
			}
			return 0, false
		}
		if i == len(s) {
			break
		}
		_, w := utf8.DecodeRuneInString(s[i:])
		i += w
	}
	return 0, false
}

// mergeRanges sorts ranges and joins those that touch.
func mergeRanges(rs [][2]int) [][2]int {
	sort.Slice(rs, func(i, j int) bool { return rs[i][0] < rs[j][0] })
	out := rs[:0]
	for _, r := range rs {
		if n := len(out); n > 0 && r[0] <= out[n-1][1] {
			if r[1] > out[n-1][1] {
				out[n-1][1] = r[1]
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// redact is the one way a string leaves the package for display: every
// secret findSecrets knows is masked, a mark already in the string is kept,
// and every control or hidden character is written as <U+XXXX>.
func redact(s string) string { return redactSpans(s, findSecrets(s)) }

// redactPath is redact for a file path.
func redactPath(s string) string { return redactSpans(s, secretSpans(s, true)) }

func redactSpans(s string, spans [][2]int) string {
	rs := mergeRanges(spans)
	if len(rs) == 0 {
		return escapeString(s)
	}
	var out []byte
	pos := 0
	for _, r := range rs {
		a, b := r[0], r[1]
		if a < pos {
			a = pos
		}
		if me, ok := markEnd(s, a); ok {
			// A mark, and the <U+XXXX> escapes written after it, are already
			// safe output.
			for strings.HasPrefix(s[me:], "<U+") {
				h := runOf(s[:min(len(s), me+9)], me+3, isHex)
				if h-(me+3) < 4 || h >= len(s) || s[h] != '>' {
					break
				}
				me = h + 1
			}
			if me >= b {
				continue
			}
			a = me
		}
		if a >= b {
			continue
		}
		out = appendEscaped(out, s[pos:a])
		out = appendEscaped(out, maskMark(s[a:b], runeCount(s[a:b])))
		pos = b
	}
	out = appendEscaped(out, s[pos:])
	return string(out)
}
