package datafile

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// DropsRune says whether CleanText removes r: a control character, the line
// and paragraph separators, a bidirectional control, a zero-width character,
// and any rune of the categories Cf (format) and Co (private use).
func DropsRune(r rune) bool {
	switch {
	case unicode.IsControl(r):
		return true
	case r == 0x2028 || r == 0x2029:
		return true
	case r == 0x061C || r == 0x200E || r == 0x200F:
		return true
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	case r >= 0x200B && r <= 0x200D, r == 0xFEFF:
		return true
	}
	return unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Co, r)
}

// CleanText is the one cleaner for text that came from the network or from a
// list file and is shown or stored. It drops every rune DropsRune names and
// turns each run of invalid UTF-8 bytes into one U+FFFD. Length limits stay
// with the caller.
func CleanText(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	bad := false
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		i += n
		if r == utf8.RuneError && n == 1 {
			if !bad {
				sb.WriteRune(utf8.RuneError)
				bad = true
			}
			continue
		}
		bad = false
		if DropsRune(r) {
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// IsCleanText says whether CleanText would leave s as it is.
func IsCleanText(s string) bool { return CleanText(s) == s }
