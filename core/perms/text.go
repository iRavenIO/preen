package perms

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// cleanText says whether s can be shown as it is: valid UTF-8 with no control
// character and no format character (a bidirectional override, a zero-width
// joiner, and the like).
func cleanText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return false
		}
	}
	return true
}

// escapeText gives a form of s that is safe to show: every byte of invalid
// UTF-8, control character and format character is written as an escape.
func escapeText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && n <= 1:
			fmt.Fprintf(&b, "\\x%02X", s[i])
			n = 1
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			fmt.Fprintf(&b, "\\u{%X}", r)
		default:
			fmt.Fprintf(&b, "%s", s[i:i+n])
		}
		i += n
	}
	return b.String()
}

// isAppleID says whether an id is in Apple's own space.
func isAppleID(id string) bool { return strings.HasPrefix(strings.ToLower(id), "com.apple.") }
