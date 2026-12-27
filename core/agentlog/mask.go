package agentlog

import (
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/iRavenIO/preen/core/agentcheck"
)

// value is a quoted or a bare value of a command; one of the three groups.
const value = `(?:"([^"\n]*)"|'([^'\n]*)'|([^\s"';&|<>]+))`

// The secrets that the masks of agent files leave in some form. Every group of
// a match is masked. A form is only searched when the text holds one of its
// words, which are in small letters: the search costs far more than the look,
// and outputs are long.
var moreSecrets = []struct {
	words []string
	re    *regexp.Regexp
}{
	// GitLab tokens that the masks of agent files do not name, and a Google
	// refresh token.
	{[]string{"gr1348941", "glrt-", "gldt-", "glsoat-", "gloas-", "glft-", "glcbt-", "glimt-", "glagent-"},
		regexp.MustCompile(`\b((?:GR1348941|gl(?:rt|dt|soat|oas|ft|cbt|imt|agent)-)[A-Za-z0-9_.-]{8,})`)},
	{[]string{"1//"},
		regexp.MustCompile(`(?:^|[^A-Za-z0-9/])(1//[A-Za-z0-9_-]{30,})`)},
	// The whole value of a header that signs a request, whatever its scheme.
	{[]string{"authorization", "cookie"},
		regexp.MustCompile(`(?i)\b(?:authorization["']?[ \t]*:[ \t]*["']?(?:(?:bearer|basic|token|apikey|api-key|digest)[ \t]+)?|(?:set-)?cookie["']?[ \t]*:[ \t]*["']?)([^"'\r\n]+)`)},
	// NAME=value where the name says secret, however short the value.
	{[]string{"token", "secret", "passw", "passphrase"},
		regexp.MustCompile(`(?i)(?:token|secret|passwd|password|passphrase)[a-z0-9_.-]*=` + value)},
	// "key" is also a common word: it counts as a word of its own in the name, and
	// with a value long enough for a key.
	{[]string{"key"},
		regexp.MustCompile(`(?:\b|_|-)(?i:api|access|secret|private|auth|license|encryption|signing|master)?[_-]?(?i:key)=(?:"([^"\n]{8,})"|'([^'\n]{8,})'|([^\s"';&|<>]{8,}))`)},
	{[]string{"key"},
		regexp.MustCompile(`[a-z](?:Key)=(?:"([^"\n]{16,})"|'([^'\n]{16,})'|([^\s"';&|<>]{16,}))`)},
	{[]string{"password", "passwd", "passphrase", "token", "secret", "key"},
		regexp.MustCompile(`(?i)--[a-z0-9-]*(?:password|passwd|passphrase|token|secret|api-?key)(?:[ \t]+|=)` + value)},
	// -p<password> of programs that take it so.
	{[]string{"mysql", "mariadb", "sshpass", "7z", "zip", "mongo", "login"},
		regexp.MustCompile(`\b(?:mysql[a-z]*|mariadb[a-z-]*|sshpass|7z[a-z]?|zip|unzip|mongo[a-z]*|login)\b[^\n;|&]*?[ \t]-[pP][ \t]*` + value)},
}

func moreSpans(s string) [][2]int {
	// The two letters outside ASCII that match an ASCII one come out as it.
	small := strings.ToLower(strings.ToUpper(s))
	var out [][2]int
	for _, f := range moreSecrets {
		if !slices.ContainsFunc(f.words, func(w string) bool { return strings.Contains(small, w) }) {
			continue
		}
		for _, m := range f.re.FindAllStringSubmatchIndex(s, -1) {
			for g := 2; g+1 < len(m); g += 2 {
				if m[g] >= 0 && m[g+1] > m[g] {
					out = append(out, [2]int{m[g], m[g+1]})
				}
			}
		}
	}
	return out
}

// plain removes control, bidi and other format characters. Line ends and tabs
// stay, because the masks read them.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			return r
		case r == '\u2028' || r == '\u2029':
			return '\n'
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, s)
}

var oneLine = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ")

// clip cuts s to at most most bytes on a rune, and marks the cut.
func clip(s string, most int) string {
	if len(s) <= most {
		return s
	}
	const mark = "…"
	at := most - len(mark)
	for at > 0 && s[at]&0xC0 == 0x80 {
		at--
	}
	return s[:at] + mark
}

// name is a short string such as a tool or a version, safe to show.
func name(s string) string { return clip(oneLine.Replace(plain(s)), maxName) }

// colour is a terminal escape sequence. It is taken out before the masks, so
// that no colour code stands between a name and its secret.
var colour = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

var newLines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// readerTail is dropped from the end of a string that the line reader cut: a
// secret cut there may no longer look like one, and masks that shorten the
// text can bring the end into what is shown.
const readerTail = 1 << 10

// shown makes a text of several lines safe to show: line ends and tabs stay.
// cut says that the line reader cut s already, so it is not all of the text.
func shown(s string, cut bool) (out string, wasCut, did bool) {
	if cut {
		s = strings.TrimSuffix(s, "…")
		at := max(len(s)-readerTail, 0)
		for at > 0 && s[at]&0xC0 == 0x80 {
			at--
		}
		s = s[:at] + "…"
	}
	s = plain(newLines.Replace(colour.ReplaceAllString(s, "")))
	s, did = agentcheck.MaskSecrets(s, false, moreSpans(s)...)
	return clip(s, MaxText), cut || len(s) > MaxText, did
}

// Mask is s safe to show, whole and on one line: control and format characters
// are gone, line ends and tabs are spaces, and every secret that the masks of
// the log know is masked. path says that s is a file path. A caller cuts the
// answer, never s: a cut first can leave half a secret that no mask knows.
func Mask(s string, path bool) (string, bool) { return masked(s, path, math.MaxInt) }

// masked is a string that may hold a secret, safe to show. The mask comes
// before the cut, so a cut never leaves half a secret unknown to it.
func masked(s string, path bool, most int) (string, bool) {
	s = plain(colour.ReplaceAllString(s, ""))
	out, did := agentcheck.MaskSecrets(s, path, moreSpans(s)...)
	return clip(oneLine.Replace(out), most), did
}
