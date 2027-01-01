package maintain

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Without the tag preentest package owner would run the real tools, so only a
// test file with that tag may call a function that runs one.
func TestOnlyTaggedTestsRunATool(t *testing.T) {
	runs := regexp.MustCompile(`\b(run|step|SpotlightState|Snapshots|snapshotSet|RebuildLaunchServices|FlushDNS|ReindexSpotlight|DeleteSnapshots)\((ctx|c\b|context\.|cancelDuring)`)
	files, err := filepath.Glob("*_test.go")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if runs.Match(b) && !strings.HasPrefix(string(b), "//go:build preentest\n") {
			t.Errorf("%s runs a tool without the tag preentest", f)
		}
	}
}
