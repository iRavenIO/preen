//go:build !preentest

package ignore

import (
	"os"
	"strings"
	"testing"
)

// A release build has no seam that moves the list: the home comes from the
// user database only.
func TestReleaseHasNoHomeSeam(t *testing.T) {
	ents, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		n := e.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") || n == "home_test_tag.go" {
			continue
		}
		b, _ := os.ReadFile(n)
		s := string(b)
		for _, bad := range []string{"SetHomeForTest", "os.Getenv", "os.UserHomeDir", "os.LookupEnv", "os/exec"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s names %s", n, bad)
			}
		}
	}
	if testHome() != "" {
		t.Error("a release build has a test home")
	}
	b, _ := os.ReadFile("home_test_tag.go")
	if !strings.HasPrefix(string(b), "//go:build preentest\n") {
		t.Error("the seam file is not limited to test builds")
	}
}
