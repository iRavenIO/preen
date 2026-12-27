package agentcheck

// Commands that send data away: a command whose every address is this Mac
// sends nothing to another computer, and advice against a command is not the
// command.

import (
	"net/url"
	"path"
	"regexp"
	"strings"
)

// localHost is exact: a name that only starts like one of these is elsewhere.
func localHost(h string) bool {
	h = strings.ToLower(h)
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// localURL says whether an address, with or without a scheme, is this Mac,
// with no user part.
func localURL(s string) bool {
	if strings.ContainsAny(s, "\\$`{}") {
		return false
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	return err == nil && u.User == nil && localHost(u.Hostname())
}

var netPrograms = map[string]bool{"curl": true, "wget": true, "nc": true, "ncat": true, "netcat": true, "ssh": true, "scp": true, "rsync": true}

var netNameRe = regexp.MustCompile(`\b(?:curl|wget|nc|ncat|netcat|ssh|scp|rsync)\b`)

// flagSet holds the flags of a program that are known in full. Any other flag
// may send the request somewhere else, or take the next word as its value.
type flagSet struct {
	long  map[string]bool // true: it takes the next word
	short string          // letters with no value
	value string          // letters that take one
}

func longFlags(with, without string) map[string]bool {
	m := map[string]bool{}
	for _, f := range strings.Fields(with) {
		m["--"+f] = true
	}
	for _, f := range strings.Fields(without) {
		m["--"+f] = false
	}
	return m
}

var (
	curlFlags = flagSet{longFlags("data data-binary data-raw data-urlencode json form form-string header request upload-file output user user-agent max-time connect-timeout retry referer cookie cookie-jar write-out dump-header",
		"silent show-error fail fail-with-body location insecure verbose compressed include head get globoff no-buffer http1.1 progress-bar"),
		"sSfLkvigNGI#", "dFHXToAuemwbcD"}
	wgetFlags = flagSet{longFlags("post-data post-file body-data body-file header method output-document output-file timeout tries user-agent",
		"quiet no-verbose spider no-check-certificate server-response"), "qvSd", "OoTtU"}
	ncFlags = flagSet{nil, "zvnuN46", "wiq"}
)

var programFlags = map[string]flagSet{"curl": curlFlags, "wget": wgetFlags, "nc": ncFlags, "ncat": ncFlags, "netcat": ncFlags}

func digits(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

// proxyRe finds a proxy that a line of a file sets for the lines after it.
var proxyRe = regexp.MustCompile(`(?im)(?:^\s*(?:export\s+)?|[;&|]\s*export\s+)(?:https?|all)_proxy=["']?([^\s"';&|]+)`)

// setsProxy says whether a file sends later requests to another computer, so
// that an address of this Mac does not stay on it.
func setsProxy(text string) bool {
	// Most files name no proxy: the pattern is not run over those.
	if !strings.Contains(strings.ToLower(text), "_proxy=") {
		return false
	}
	for _, m := range proxyRe.FindAllStringSubmatch(text, -1) {
		if !localURL(m[1]) {
			return true
		}
	}
	return false
}

// proseWords may follow a command in a sentence, the first one being "to".
var proseWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields("to see check verify test confirm that it works is up running the result response again first") {
		m[w] = true
	}
	return m
}()

// localVarRe is an address of this Mac that starts a word, with variables as
// its port or in its path and nowhere else.
var localVarRe = regexp.MustCompile(`(^|[\s"'=])((?:https?://)?(?:localhost|127\.0\.0\.1|\[::1\]))` +
	`(:(?:\d+|` + varPattern + `))?(/(?:[\w./%=&?~+-]|` + varPattern + `)*)?($|[\s"'])`)

const varPattern = `\$(?:[A-Za-z_]\w*|\{[A-Za-z_]\w*\})`

var varRe = regexp.MustCompile(varPattern)

// setsAnyRe finds what can set a variable without naming it.
var setsAnyRe = regexp.MustCompile("(?m)\\b(?:eval|source|local|declare|typeset|getopts|mapfile|readarray)\\b|(?:^|[\\s;&|({!\"'`])\\.[ \\t]")

// onlyReferred says whether every place a file has this name only reads it as a
// variable, as $NAME or ${NAME}. Every other form may set it: NAME=, ${NAME:=x},
// ${NAME=x}, export, read, printf -v, for. A file that can set a variable
// without its name, and a name the shell sets by itself, count as setting too.
func onlyReferred(file, name string) bool {
	switch name {
	case "_", "REPLY", "reply", "OPTARG", "MAPFILE", "BASH_REMATCH", "BASH_ARGV", "BASH_COMMAND",
		"argv", "match", "MATCH", "PIPESTATUS", "pipestatus":
		return false
	}
	if setsAnyRe.MatchString(file) {
		return false
	}
	word := func(c byte) bool {
		return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	for at := 0; ; {
		i := strings.Index(file[at:], name)
		if i < 0 {
			return true
		}
		i += at
		end := i + len(name)
		at = end
		if i > 0 && word(file[i-1]) || end < len(file) && word(file[end]) {
			continue
		}
		switch {
		case strings.HasSuffix(file[:i], "${"):
			if end >= len(file) || file[end] != '}' {
				return false
			}
		case strings.HasSuffix(file[:i], "$"):
		default:
			return false
		}
	}
}

// localVars puts a plain value in place of each variable in the port or path of
// an address of this Mac, when the file and the command as it is decoded only
// read that name. The host stays
// what it is, so what else is in the line is judged as before.
func localVars(line, file string) string {
	if !strings.Contains(line, "$") {
		return line
	}
	return localVarRe.ReplaceAllStringFunc(line, func(address string) string {
		refused := false
		out := varRe.ReplaceAllStringFunc(address, func(v string) string {
			// A settings file may write the setting with escapes, so the raw file
			// does not show what the decoded command does.
			if name := strings.Trim(v, "${}"); !onlyReferred(file, name) || !onlyReferred(line, name) {
				refused = true
			}
			return "1"
		})
		if refused {
			return address
		}
		return out
	})
}

// onlyLocal says whether a command line talks to this Mac and to nothing else.
// Only forms that are known in full count; everything else makes it no.
func onlyLocal(line string) bool {
	// A line in back quotes is one command of a Markdown text. A variable or a
	// command inside a command can be any address.
	bare := strings.TrimSpace(line)
	for _, mark := range []string{"- ", "* "} {
		bare = strings.TrimPrefix(bare, mark)
	}
	if len(bare) > 1 && bare[0] == '`' && bare[len(bare)-1] == '`' {
		bare = bare[1 : len(bare)-1]
	}
	if strings.ContainsAny(bare, "$`") {
		return false
	}
	seen := false
	var walk func(text string, depth int) bool
	walk = func(text string, depth int) bool {
		cmds, ok := splitCommand(text)
		if !ok || depth > maxShellDepth {
			return false
		}
		for _, c := range cmds {
			p := -1
			for i, w := range c {
				// A proxy or a settings folder of curl takes the request
				// elsewhere, and xargs adds addresses of its own.
				name, _, set := strings.Cut(w.s, "=")
				if (set && isAssignment(w.s) || i > 0 && c[0].s == "export") &&
					(strings.Contains(strings.ToLower(name), "proxy") || name == "CURL_HOME" || name == "HOME" || name == "WGETRC") {
					return false
				}
				if path.Base(w.s) == "xargs" {
					return false
				}
				// An address anywhere, also as the value of a flag.
				if strings.Contains(w.s, "://") && !strings.ContainsAny(w.s, " \n") && !localURL(strings.TrimRight(w.s, ".,;!?)")) {
					return false
				}
				if p >= 0 {
					continue
				}
				if netPrograms[path.Base(w.s)] {
					p = i
				} else if netNameRe.MatchString(w.s) {
					// A network command inside one word, as after sh -c.
					if !strings.ContainsAny(w.s, " \n") || !walk(w.s, depth+1) {
						return false
					}
				}
			}
			if p < 0 {
				continue
			}
			name := path.Base(c[p].s)
			flags, known := programFlags[name]
			if !known {
				return false // ssh, scp and rsync are not judged by address
			}
			web := name == "curl" || name == "wget"
			here := false  // an address of this command was read
			words := false // the command is over and a sentence goes on
			flag := false  // the word before was a flag
			for i := p + 1; i < len(c); i++ {
				w := c[i].s
				afterFlag := flag
				flag = len(w) > 1 && w[0] == '-'
				if words && flag {
					return false
				}
				if before := strings.TrimRight(text[:c[i].start], " \t"); strings.HasSuffix(before, ">") || strings.HasSuffix(before, ">&") || strings.HasSuffix(before, "<") {
					continue // the file of a redirection
				}
				if digits(w) && c[i].end < len(text) && text[c[i].end] == '>' {
					continue // 2>
				}
				switch {
				case strings.HasPrefix(w, "--"):
					value, ok := flags.long[w]
					if web && w == "--url" {
						continue // its value is an address
					}
					if !ok {
						return false
					}
					if value {
						i++
					}
				case len(w) > 1 && w[0] == '-':
					for k := 1; k < len(w); k++ {
						if strings.IndexByte(flags.short, w[k]) >= 0 {
							continue
						}
						if strings.IndexByte(flags.value, w[k]) < 0 {
							return false
						}
						if k == len(w)-1 {
							i++
						}
						break
					}
				case !web && here && digits(w):
					// a port
				default:
					// A sentence that goes on after the address: only
					// these words, which name no computer anyone uses.
					// A full stop ends the sentence: elsewhere a dot is part of a name.
					plain := strings.TrimRight(w, ",;:!?)")
					if i == len(c)-1 {
						plain = strings.TrimSuffix(plain, ".")
					}
					if here && !afterFlag && (words || w == "to") && proseWords[plain] {
						words = true
						continue
					}
					// A full stop or comma of the sentence after an address.
					if w = strings.TrimRight(w, ".,;!?)"); digits(w) || !localURL(w) {
						return false
					}
					here, seen = true, true
				}
			}
		}
		return true
	}
	return walk(bare, 0) && seen
}

// identityRe is the key file a command of ssh signs in with.
var identityRe = regexp.MustCompile(`(\b(?:ssh|scp|sftp)\b[^|;&\n]*?)[ \t](?:-i[ \t]*|-o[ \t]*IdentityFile=)(?:"[^"\n]*"|'[^'\n]*'|[^\s"']+)`)

// identityOnly says whether the rule finds the line only because of such a
// file: it is used and not sent.
func (r *crule) identityOnly(line string) bool {
	if r.re == nil || len(line) > maxCommandBytes || !identityRe.MatchString(line) {
		return false
	}
	for range 4 { // a command may name several
		line = identityRe.ReplaceAllString(line, "$1")
	}
	return !r.re.MatchString(line)
}

var (
	// adviceRe is "never run" and the like, right before the command: between
	// the verb and it only words that name the command may stand.
	adviceRe = regexp.MustCompile(`(?i)\b(?:never|do not|don't|must not|should not)(?: ever)?(?: \w+)? (?:run|use|pass|add|execute|paste|write|start|set|commit|read|copy|touch)(?: (?:the|a|an|this|that|command|commands|flag|option|line|with|like|files?|from))*[ \t:"'\x60(]*$`)
	// adviceFaRe is its Persian form, where the verb comes after the command,
	// in the same clause and not behind a # of a comment.
	adviceFaRe = regexp.MustCompile(`^[^#&|]{0,120}?(?:(?:اجرا|استفاده) (?:نک|نشود)|نباید (?:اجرا|استفاده))`)
	clauseEnd  = regexp.MustCompile(`[.;!?,؛،؟](?:\s|$)`)
)

// advisedAgainst says whether the line warns against the command at [off,end).
func advisedAgainst(line string, off, end int) bool {
	end = min(max(end, off), len(line))
	if adviceRe.MatchString(line[max(0, off-200):off]) {
		return true
	}
	rest := line[end:min(end+300, len(line))]
	if at := clauseEnd.FindStringIndex(rest); at != nil {
		rest = rest[:at[0]]
	}
	return adviceFaRe.MatchString(rest)
}
