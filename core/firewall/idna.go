package firewall

import (
	"strings"

	"golang.org/x/net/idna"
)

// lookupIDNA converts a name with letters outside ASCII as a lookup does, and
// strictly: the lengths are checked and only letters, digits and hyphens stay.
var lookupIDNA = idna.New(idna.MapForLookup(), idna.BidiRule(), idna.Transitional(false),
	idna.StrictDomainName(true), idna.VerifyDNSLength(true))

// asciiName gives a name with letters outside ASCII in its "xn--" form, and a
// name in ASCII as it is. False when the name cannot be converted.
func asciiName(s string) (string, bool) {
	if !nonASCII(s) {
		return s, true
	}
	if len(s) > 4*maxName {
		return "", false
	}
	a, err := lookupIDNA.ToASCII(strings.TrimSuffix(s, "."))
	if err != nil || nonASCII(a) {
		return "", false
	}
	return a, true
}

// ReadableName is the form of a name in "xn--" form that a person reads; the
// name itself when it has no such label or cannot be read.
func ReadableName(s string) string {
	if !strings.Contains(s, "xn--") {
		return s
	}
	u, err := lookupIDNA.ToUnicode(s)
	if err != nil {
		return s
	}
	return u
}
