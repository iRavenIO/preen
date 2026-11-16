package catalogue

import (
	"errors"
	"fmt"
	"strings"
)

// ErrPattern is wrapped by every error that Parse returns.
var ErrPattern = errors.New("invalid path pattern")

// Pattern is a limited glob below the home folder, or, for an entry of scope
// root, below the root of the disk ("/Library/Caches/*"). The only wildcard is
// *, which matches within one path component and never crosses a slash.
type Pattern struct {
	comps []string
	// abs says the pattern is an absolute path (ParseRoot), not one below ~.
	abs bool
}

// Absolute reports whether the pattern is an absolute path, as the entries of
// scope root have, instead of a path below the home folder.
func (p Pattern) Absolute() bool { return p.abs }

// ParseRoot checks s against the rules of Parse for an absolute path: it
// starts with /, has at least two components, and the first is literal. The
// result is an absolute pattern. Whether it is inside the root allow-list is
// a later check (see checkRootPattern).
func ParseRoot(s string) (Pattern, error) {
	rest, ok := strings.CutPrefix(s, "/")
	if !ok {
		return Pattern{}, fmt.Errorf("%w %q: a root path must start with /", ErrPattern, s)
	}
	comps, err := parseComps(s, rest, "/")
	if err != nil {
		return Pattern{}, err
	}
	return Pattern{comps: comps, abs: true}, nil
}

// Parse checks s against the pattern rules and returns the pattern.
func Parse(s string) (Pattern, error) {
	if s == "~" {
		return Pattern{}, fmt.Errorf("%w %q: bare ~ is not allowed", ErrPattern, s)
	}
	rest, ok := strings.CutPrefix(s, "~/")
	if !ok {
		return Pattern{}, fmt.Errorf("%w %q: must start with ~/", ErrPattern, s)
	}
	comps, err := parseComps(s, rest, "~/")
	if err != nil {
		return Pattern{}, err
	}
	return Pattern{comps: comps}, nil
}

// parseComps checks the part of s after its start (~/ or /) and returns its
// components.
func parseComps(s, rest, start string) ([]string, error) {
	fail := func(format string, args ...any) ([]string, error) {
		return nil, fmt.Errorf("%w %q: %s", ErrPattern, s, fmt.Sprintf(format, args...))
	}
	after := "~"
	if start == "/" {
		after = "/"
	}
	if rest == "" {
		return fail("no components after %s", start)
	}
	if strings.HasSuffix(rest, "/") {
		return fail("trailing slash")
	}
	comps := strings.Split(rest, "/")
	for _, c := range comps {
		switch {
		case c == "":
			return fail("empty component")
		case c == "." || c == "..":
			return fail("%q component", c)
		case strings.Contains(c, "**"):
			return fail("** is not supported")
		}
		for _, r := range c {
			switch {
			case r == '?' || r == '[' || r == '{' || r == '\\':
				return fail("character %q is not supported", r)
			case r == 0:
				return fail("NUL character")
			case r > 0x7e || r < 0x20:
				// The file system treats some non-ASCII spellings as equal to
				// ASCII names. Entry paths stay ASCII so matching is exact.
				return fail("character %q is not printable ASCII", r)
			}
		}
	}
	if len(comps) < 2 {
		return fail("needs at least two components after %s", after)
	}
	if strings.Contains(comps[0], "*") {
		return fail("first component after %s must be literal", after)
	}
	return comps, nil
}

// Components returns the components after ~/, as written.
func (p Pattern) Components() []string {
	return append([]string(nil), p.comps...)
}

// Literal reports whether the pattern has no wildcard.
func (p Pattern) Literal() bool {
	for _, c := range p.comps {
		if strings.Contains(c, "*") {
			return false
		}
	}
	return true
}

// String returns the pattern in its source form.
func (p Pattern) String() string {
	if p.abs {
		return "/" + strings.Join(p.comps, "/")
	}
	return "~/" + strings.Join(p.comps, "/")
}

// Match reports whether the path made of rel (components below the home
// folder) is matched by the pattern. Comparison ignores case, like the
// default Mac file system.
func (p Pattern) Match(rel []string) bool {
	if len(rel) != len(p.comps) {
		return false
	}
	for i, c := range p.comps {
		if !globMatch(strings.ToLower(c), strings.ToLower(rel[i])) {
			return false
		}
	}
	return true
}

// prefix returns the leading components that contain no wildcard.
func (p Pattern) prefix() []string {
	for i, c := range p.comps {
		if strings.Contains(c, "*") {
			return p.comps[:i]
		}
	}
	return p.comps
}

// globMatch matches name against a component pattern whose only wildcard is *.
func globMatch(pat, name string) bool {
	px, nx := 0, 0
	star, mark := -1, 0
	for nx < len(name) {
		switch {
		case px < len(pat) && pat[px] == '*':
			star, mark = px, nx
			px++
		case px < len(pat) && pat[px] == name[nx]:
			px++
			nx++
		case star >= 0:
			mark++
			nx = mark
			px = star + 1
		default:
			return false
		}
	}
	for px < len(pat) && pat[px] == '*' {
		px++
	}
	return px == len(pat)
}

// compIntersect reports whether two component patterns can match a common name.
func compIntersect(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	memo := map[[2]int]bool{}
	seen := map[[2]int]bool{}
	var f func(i, j int) bool
	f = func(i, j int) bool {
		k := [2]int{i, j}
		if seen[k] {
			return memo[k]
		}
		seen[k] = true
		la, lb := len(a), len(b)
		res := i == la && j == lb
		if i < la && a[i] == '*' {
			res = res || f(i+1, j)
			if j < lb && b[j] != '*' {
				res = res || f(i, j+1)
			}
		}
		if j < lb && b[j] == '*' {
			res = res || f(i, j+1)
			if i < la && a[i] != '*' {
				res = res || f(i+1, j)
			}
		}
		if i < la && j < lb && a[i] != '*' && b[j] != '*' && a[i] == b[j] {
			res = res || f(i+1, j+1)
		}
		memo[k] = res
		return res
	}
	return f(0, 0)
}

// compCmp orders two component patterns by specificity: a literal beats any
// wildcard, and a wildcard with more literal characters beats one with fewer.
// It returns 1, 0 or -1.
func compCmp(a, b string) int {
	la, lb := !strings.Contains(a, "*"), !strings.Contains(b, "*")
	switch {
	case la && !lb:
		return 1
	case lb && !la:
		return -1
	case la && lb:
		return 0
	}
	na, nb := len(a)-strings.Count(a, "*"), len(b)-strings.Count(b, "*")
	switch {
	case na > nb:
		return 1
	case na < nb:
		return -1
	}
	return 0
}

// intersects reports whether two patterns of equal depth can match a common path.
func intersects(p, q Pattern) bool {
	if len(p.comps) != len(q.comps) {
		return false
	}
	return prefixIntersects(p, q, len(p.comps))
}

// prefixIntersects compares the first n components of p and q.
func prefixIntersects(p, q Pattern, n int) bool {
	for i := 0; i < n; i++ {
		if !compIntersect(p.comps[i], q.comps[i]) {
			return false
		}
	}
	return true
}

// moreSpecific compares two intersecting patterns of equal depth. It returns
// 1 if p wins, -1 if q wins and 0 if neither is strictly more specific.
func moreSpecific(p, q Pattern) int {
	pGreater, qGreater := false, false
	for i := range p.comps {
		switch compCmp(strings.ToLower(p.comps[i]), strings.ToLower(q.comps[i])) {
		case 1:
			pGreater = true
		case -1:
			qGreater = true
		}
	}
	switch {
	case pGreater && !qGreater:
		return 1
	case qGreater && !pGreater:
		return -1
	}
	return 0
}
