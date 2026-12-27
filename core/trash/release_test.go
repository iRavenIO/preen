//go:build !preentest

package trash

import (
	"strings"
	"testing"
)

// A release build uses the system's mover, never a stand-in.
func TestReleaseUsesTheSystem(t *testing.T) {
	if _, ok := Default().(system); !ok {
		t.Errorf("Default() is %T, want the system mover", Default())
	}
}

// Such paths are refused before the system is asked.
func TestReleaseMoverRefusesPathsThatAreNotClean(t *testing.T) {
	for _, p := range []string{"", "relative/x", "/a/../b", "/a//b", "/a/b/", "/a\x00b"} {
		_, err := Default().Move(p)
		if err == nil || !strings.Contains(err.Error(), "not a clean absolute path") {
			t.Errorf("Move(%q) = %v", p, err)
		}
	}
}

func TestReasonIsNeverEmptyOrBroken(t *testing.T) {
	for in, want := range map[string]string{
		"":         "macOS gave no reason",
		"\xd8":     "macOS gave no reason",
		"no\x00zz": "no",
		"cut \xd8": "cut ",
	} {
		if got := reason([]byte(in)); got != want {
			t.Errorf("reason(%q) = %q, want %q", in, got, want)
		}
	}
}
