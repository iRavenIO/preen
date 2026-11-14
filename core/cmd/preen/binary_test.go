package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// buildRelease builds the command the way a release is built: no test tag.
func buildRelease(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "preen")
	build := exec.Command("go", "build", "-tags", "", "-ldflags", "-X main.version=v9.9.9-test", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

// This test runs only `version` and `--help` of the built binary. It never
// runs scan, clean or doctor, which would read the real home folder.
func TestBinaryVersionAndHelp(t *testing.T) {
	bin := buildRelease(t)

	for _, arg := range []string{"version", "--version"} {
		out, err := exec.Command(bin, arg).Output()
		if err != nil {
			t.Fatalf("%s: %v", arg, err)
		}
		if want := "preen v9.9.9-test\n"; string(out) != want {
			t.Errorf("%s output = %q, want %q", arg, out, want)
		}
	}

	out, err := exec.Command(bin, "--help").Output()
	if err != nil {
		t.Fatalf("--help: %v", err)
	}
	help := string(out)
	for _, cmd := range []string{"scan", "clean", "rules", "ignore", "log", "doctor", "memory", "version"} {
		if !regexp.MustCompile(`(?m)^\s+` + cmd + `\s`).MatchString(help) {
			t.Errorf("--help does not list %q", cmd)
		}
	}
	if !strings.Contains(help, "cached files") || !strings.Contains(help, "app memory + wired + compressed") {
		t.Error("--help does not say how used and cached files are worked out")
	}
	// No flag or variable may move the root or the home folder.
	flagRE := regexp.MustCompile(`(?m)^\s+(-\w, )?--[\w-]+`)
	for _, f := range flagRE.FindAllString(help, -1) {
		if l := strings.ToLower(f); strings.Contains(l, "root") || strings.Contains(l, "home") {
			t.Errorf("--help lists a flag %q", f)
		}
	}
	if strings.Contains(help, "PREEN_") {
		t.Error("--help mentions an environment variable")
	}
}

// The command line reads no environment variable, so none can move where
// paths resolve.
func TestSourceReadsNoEnvironment(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`os\.(Getenv|LookupEnv|Environ|ExpandEnv|Setenv)\b`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := re.Find(src); m != nil {
			t.Errorf("%s uses %s", f, m)
		}
	}
}
