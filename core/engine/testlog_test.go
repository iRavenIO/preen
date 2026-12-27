//go:build preentest

package engine

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
)

// The tests of this package ask about paths millions of times, mostly the
// folders above their temporary ones. Without -count=1 go test reads that log
// back to key its cache, for longer than the tests run. So no log is written
// and no result is kept: every run is a real one.
func TestMain(m *testing.M) {
	flag.Parse()
	if err := flag.Set("test.testlogfile", ""); err != nil {
		panic(err)
	}
	os.Exit(runAway(m))
}

// runAway runs the tests with an empty folder as the home of the process, so that a test that forgets to
// make one of its own never reaches the files of the person who runs it.
func runAway(m *testing.M) int {
	real := os.Getenv("HOME")
	home, err := os.MkdirTemp("", "preen-test-home")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(home)
	// A test that builds a program still needs Go's own folders.
	for name, folder := range map[string]string{"GOPATH": "go", "GOCACHE": "Library/Caches/go-build"} {
		if os.Getenv(name) == "" {
			os.Setenv(name, filepath.Join(real, folder))
		}
	}
	os.Setenv("HOME", home)
	return m.Run()
}
