package helper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The handler and the program start no command and read no environment: the
// only things root does for a client are the engine's own, and the engine's
// start of launchctl, purge and tccutil is by fixed forms in package root.
func TestTheHelperSourcesRunNoCommandAndReadNoEnvironment(t *testing.T) {
	bad := []string{"os/exec", "exec.Command", "StartProcess", "syscall.Exec", "ForkExec", "os.Getenv", "os.Environ", "LookupEnv", "os.ExpandEnv", "os/user"}
	for _, dir := range []string{".", "../cmd/preen-helper"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: %v", dir, err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range bad {
				if strings.Contains(string(b), w) {
					t.Errorf("%s uses %s", f, w)
				}
			}
		}
	}
}

// The handler's only way to name a place is an id the engine made: nothing in
// its sources opens a file by a name that came from a request, except the
// floor file in the log folder, which has a fixed name.
func TestTheHandlerTouchesNoFile(t *testing.T) {
	b, err := os.ReadFile("handler.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"os.Open", "os.ReadFile", "os.Create", "unix.Open", "ioutil", "os.Remove", "os.Rename"} {
		if strings.Contains(string(b), w) {
			t.Errorf("handler.go uses %s", w)
		}
	}
}
