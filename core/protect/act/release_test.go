//go:build !preentest

package act

import (
	"os"
	"strings"
	"testing"
)

// A release build has no seam: nothing can swap the signals, the process
// lookup, the signature reader, launchctl, the clock, the quarantine folder
// or the user.
func TestReleaseHasNoSeams(t *testing.T) {
	ents, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		n := e.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") || n == "seams_test_tag.go" {
			continue
		}
		b, _ := os.ReadFile(n)
		s := string(b)
		for _, bad := range []string{"ForTest", "os.Getenv", "os.LookupEnv", "os/exec", "os.UserHomeDir"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s names %s", n, bad)
			}
		}
	}
	b, _ := os.ReadFile("seams_test_tag.go")
	if !strings.HasPrefix(string(b), "//go:build preentest\n") {
		t.Error("the seam file is not limited to test builds")
	}
	b, _ = os.ReadFile("seams_release.go")
	if !strings.HasPrefix(string(b), "//go:build !preentest\n") {
		t.Error("the release seam file is not limited to release builds")
	}
	if g, _, _ := waits(); g != StopGrace || StopGrace.Seconds() != 5 {
		t.Errorf("the grace is %v", g)
	}
}

func TestEveryReasonOfSection9IsNamed(t *testing.T) {
	want := []string{"needs-helper", "protected", "no-file", "other-volume", "apple", "stop-failed", "changed", "modes-partial"}
	got := Reasons()
	if len(got) != len(want) {
		t.Fatalf("the list has %d reasons, want %d", len(got), len(want))
	}
	for i := range want {
		if string(got[i]) != want[i] {
			t.Errorf("reason %d is %q, want %q", i, got[i], want[i])
		}
	}
}
