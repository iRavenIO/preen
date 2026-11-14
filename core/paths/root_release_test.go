//go:build !preentest

package paths

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// In a release build the system root is "/" and the environment cannot move
// it: the child starts with every plausible variable set.
func TestSystemRootIsSlashInRelease(t *testing.T) {
	if got, err := SystemRoot(); err != nil || got != "/" {
		t.Fatalf("SystemRoot() = %q, %v, want /", got, err)
	}
	if got, err := SystemPath("/Applications"); err != nil || got != "/Applications" {
		t.Fatalf("SystemPath(/Applications) = %q, %v", got, err)
	}
	if got, err := SystemPath("/System"); err != nil || got != "/System" {
		t.Fatalf("SystemPath(/System) = %q, %v", got, err)
	}
	fake := t.TempDir()
	cmd := exec.Command(os.Args[0])
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"PREEN_PATHS_TEST_CHILD=system",
		"PREEN_SYSTEM_ROOT=" + fake, "PREEN_ROOT=" + fake, "SYSTEM_ROOT=" + fake,
		"PREENTEST_SYSTEM_ROOT=" + fake, "HOME=" + fake,
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != "/" {
		t.Fatalf("child SystemRoot() = %q, want /: the environment moved it", got)
	}
}

// A release build refuses a bundle under any folder but the real ones, and
// a bundle path outside the home is still refused by Check.
//
// There is no positive release test here on purpose: allowing a real bundle
// would need a real /Applications or the real home, which tests never read.
// A release CheckBundle that refused everything would pass these tests, so
// the dry run on the real machine (part 4 step 10) is what covers it.
func TestReleaseCheckBundleUsesRealRoots(t *testing.T) {
	fake := t.TempDir()
	for _, p := range []string{
		fake + "/Applications/X.app",
		"relative/Applications/X.app",
		"/Applications/../tmp/X.app",
		"/System/Applications/Calculator.app",
		"/Applications",
	} {
		if v := CheckBundle(p); v.Allowed {
			t.Errorf("CheckBundle(%q) allowed", p)
		}
	}
	if v := Check("/Applications/X.app"); v.Allowed {
		t.Errorf("Check allowed a path outside the home: %+v", v)
	}
}
