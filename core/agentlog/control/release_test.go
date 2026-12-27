//go:build !preentest

package control

import (
	"os"
	"strings"
	"testing"
)

// A test build without the seam never signals: signal 0 is sent nowhere even if
// this failed.
func TestSignalSeamRefusesStrangers(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a signal left a test binary")
		}
	}()
	_ = send(os.Getppid(), 1, 0)
}

// A release build has no seam: the signal goes to the system and nothing can
// swap it.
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
		if n != "seams_release.go" && strings.Contains(s, "unix.Kill") {
			t.Errorf("%s signals past the seam", n)
		}
	}
	for n, tag := range map[string]string{"seams_test_tag.go": "preentest", "seams_release.go": "!preentest"} {
		if b, _ := os.ReadFile(n); !strings.HasPrefix(string(b), "//go:build "+tag+"\n") {
			t.Errorf("%s is not built only with %s", n, tag)
		}
	}
}
