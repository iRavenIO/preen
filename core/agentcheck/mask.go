package agentcheck

import (
	"regexp"
	"slices"
	"strings"
)

var (
	// plainPath is a long path of ordinary names, with or without its first '/'.
	plainPath = regexp.MustCompile(`^/?[A-Za-z0-9_-]+(?:/[A-Za-z0-9_-]+){2,}/?$`)
	// countOf stands before a number of tokens, which is no secret.
	countOf  = regexp.MustCompile(`(?i)tokens[a-z_]*\\?["']?[ \t]*[:=][ \t]*$`)
	countNum = regexp.MustCompile(`^[0-9]{1,12}$`)
)

// harmless says whether the part a to b of s, which the checks took for a
// secret, is a file path or a number of tokens. In doubt it says no.
func harmless(s string, a, b int) bool {
	part, before := s[a:b], s[max(0, a-200):a]
	if countNum.MatchString(part) {
		return countOf.MatchString(before)
	}
	// The name of a hidden folder starts after its dot.
	inPath := part[0] == '/' || strings.HasSuffix(before, "/") || strings.HasSuffix(before, "/.")
	if !inPath || !plainPath.MatchString(part) {
		return false
	}
	// The path of an address can hold a key: a web hook, for example.
	if k := strings.LastIndexAny(before, " \t\n\"'`<>()"); strings.Contains(before[k+1:], ":") {
		return false
	}
	return !slices.ContainsFunc(strings.FieldsFunc(part, func(r rune) bool { return r == '/' || r == '-' || r == '_' }), random)
}

// random says whether a word mixes small letters, capitals and digits as a key
// does and a name does not, or is too long for a name.
func random(w string) bool {
	return len(w) > 64 || len(w) >= 16 && strings.ContainsAny(w, "0123456789") &&
		strings.ToLower(w) != w && strings.ToUpper(w) != w
}

// MaskSecrets masks in s every secret that the checks of agent files know, and
// the byte ranges in more, which the caller found by its own rules. It says
// whether it masked anything. Nothing else in s changes, and a mark that s
// already holds is not trusted: s is data from outside. path says that s is a
// file path, where a '/' ends a base64 run, so a long path is not taken for a
// key. A long path inside another text and a number of tokens are left too,
// unless more names them.
func MaskSecrets(s string, path bool, more ...[2]int) (string, bool) {
	spans := slices.DeleteFunc(secretSpans(s, path), func(r [2]int) bool { return harmless(s, r[0], r[1]) })
	for _, r := range more {
		if r[0] >= 0 && r[1] <= len(s) && r[0] < r[1] {
			spans = append(spans, r)
		}
	}
	rs := mergeRanges(spans)
	if len(rs) == 0 {
		return s, false
	}
	var out []byte
	pos := 0
	for _, r := range rs {
		out = append(out, s[pos:r[0]]...)
		part := s[r[0]:r[1]]
		out = append(out, maskMark(part, runeCount(part))...)
		pos = r[1]
	}
	return string(append(out, s[pos:]...)), true
}
