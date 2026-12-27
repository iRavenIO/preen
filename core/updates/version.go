package updates

// Versions are compared as Sparkle 2 compares them, with its
// SUStandardVersionComparator, so that Preen and the app agree on what is
// newer. The rules:
//
//   - A version is cut into runs of digits, runs of letters and single
//     separators. A "-" ends it, unless it is the first character.
//   - The leading numbers and dots of the shorter version are filled up to
//     those of the longer with zeros, so "1.0" equals "1.0.0".
//   - Numbers compare as numbers, letters as text. Letters are below a number
//     or a separator at the same place, and a separator is below a number.
//   - Of two versions that are equal as far as both go, the longer wins, unless
//     it goes on with letters: "1.0b1" is before "1.0".

import (
	"cmp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type class int

const (
	number class = iota
	text
	dot
	separator
	dash
)

func classOf(r rune) class {
	switch {
	case r == '.':
		return dot
	case r == '-':
		return dash
	case unicode.IsDigit(r):
		return number
	case unicode.IsSpace(r), unicode.IsPunct(r):
		return separator
	}
	return text
}

func classAt(part string) class {
	r, _ := utf8.DecodeRuneInString(part)
	return classOf(r)
}

func split(v string) []string {
	var parts []string
	start := 0
	var prev class
	for i, r := range v {
		c := classOf(r)
		if i == 0 {
			prev = c
			continue
		}
		if c == dash {
			return append(parts, v[start:i])
		}
		if c != prev || prev == dot || prev == separator {
			parts = append(parts, v[start:i])
			start = i
		}
		prev = c
	}
	if v != "" {
		parts = append(parts, v[start:])
	}
	return parts
}

// leading counts the numbers and dots a version begins with.
func leading(parts []string) int {
	for i, p := range parts {
		if c := classAt(p); c != number && c != dot {
			return i
		}
	}
	return len(parts)
}

// fill gives short the numbers and dots that long has more of at its start.
func fill(short, long []string, from, to int) []string {
	out := append([]string{}, short[:from]...)
	for _, p := range long[from:to] {
		if classAt(p) == dot {
			out = append(out, ".")
		} else {
			out = append(out, "0")
		}
	}
	return append(out, short[from:]...)
}

// value of a run of digits. One too large for int64 counts as the largest, and
// digits that are not ASCII count as zero, both as in Sparkle.
func value(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil && strings.Trim(s, "0123456789") != "" {
		return 0
	}
	return n // ParseInt gives the largest value when out of range
}

// Compare gives -1, 0 or 1 as version a is before, equal to or after b.
func Compare(a, b string) int {
	x, y := split(a), split(b)
	switch i, j := leading(x), leading(y); {
	case i > j:
		y = fill(y, x, j, i)
	case j > i:
		x = fill(x, y, i, j)
	}
	n := min(len(x), len(y))
	for i := range n {
		p, q := classAt(x[i]), classAt(y[i])
		sep := func(c class) bool { return c == dot || c == separator }
		switch {
		case p == q || sep(p) && sep(q):
			var d int
			switch p {
			case number:
				d = cmp.Compare(value(x[i]), value(y[i]))
			case text:
				d = strings.Compare(x[i], y[i])
			}
			if d != 0 {
				return d
			}
		case q == text:
			return 1
		case p == text:
			return -1
		case p == number:
			return 1
		default:
			return -1
		}
	}
	switch {
	case len(x) > n:
		if classAt(x[n]) == text {
			return -1
		}
		return 1
	case len(y) > n:
		if classAt(y[n]) == text {
			return 1
		}
		return -1
	}
	return 0
}
