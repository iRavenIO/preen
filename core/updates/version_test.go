package updates

import (
	"strings"
	"testing"
)

func TestCompare(t *testing.T) {
	// Each line: a, the sign, b.
	for _, line := range []string{
		"1.0 = 1.0", "1.0 < 1.1", "1.1 > 1.0", "1.0 = 1.0.0", "1 = 1.0.0.0", "1.0.1 > 1.0", "1.0 < 1.0.1",
		"2 > 1.9.9", "1.9 < 1.10", "1.09 = 1.9", "10.0 > 9.9", "0.9 < 1.0", "1.0.0 < 1.1", "1.1 = 1.1.0",
		"1.0b1 < 1.0", "1.0 > 1.0b1", "1.0a1 < 1.0b1", "1.0b1 < 1.0b2", "1.0b2 < 1.0b10", "1.0rc1 > 1.0b9",
		"1.0b1 < 1.0.1", "1.0.1b1 > 1.0", "1.0b < 1.0", "1.0beta < 1.0", "1.0 < 1.1b1", "1.5b3 < 1.5",
		"1.0a < 1.0b", "1.0B < 1.0a", "1a < 1", "1.a < 1.0",
		"100 > 99", "2024.1 > 2023.12", "20240101 < 20240102", "1234 = 1234",
		"1.0-beta = 1.0", "1.0-2 = 1.0-3", "1.2-1 > 1.1-9",
		"1.0 (5) > 1.0", "1.0 (5) < 1.0 (6)", "1.0_1 > 1.0", "1.0_1 = 1.0 1", "1.0+1 < 1.0.1",
		"v2 = v2", "v1 < v2", "1,2 < 1,3", "1..0 < 1.0.0", "1.0. = 1.0",
		"99999999999999999999 = 9223372036854775807", "99999999999999999999 > 1", "1.0 > ", " = ",
	} {
		var a, b, sign string
		for _, s := range []string{" = ", " < ", " > "} {
			if x, y, found := strings.Cut(line, s); found {
				a, b, sign = x, y, strings.TrimSpace(s)
				break
			}
		}
		want := map[string]int{"=": 0, "<": -1, ">": 1}[sign]
		if got := Compare(a, b); sign == "" || got != want {
			t.Errorf("Compare(%q, %q) = %d, line %q", a, b, got, line)
		}
		if got := Compare(b, a); got != -want {
			t.Errorf("Compare(%q, %q) = %d, line %q", b, a, got, line)
		}
	}
}

func FuzzCompare(f *testing.F) {
	for _, s := range [][2]string{{"1.0", "1.0.0"}, {"1.0b1", "1.0"}, {"-1", ".1"}, {"1..a", "a--1"}, {"", "\xff"}} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, a, b string) {
		if Compare(a, a) != 0 {
			t.Fatalf("%q is not equal to itself", a)
		}
		got, back := Compare(a, b), Compare(b, a)
		// A leading "-" is the one case Sparkle does not order both ways.
		if !strings.HasPrefix(a, "-") && !strings.HasPrefix(b, "-") && got != -back {
			t.Fatalf("Compare(%q, %q) = %d and back %d", a, b, got, back)
		}
	})
}
