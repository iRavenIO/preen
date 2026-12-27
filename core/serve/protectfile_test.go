package serve

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// fileServer is a server whose fake ScanFile answers with what the whole fake
// scan of the fixture finds for the path asked.
func fileServer(t *testing.T, files ...protFile) (*server, map[string]string, *[]string) {
	t.Helper()
	s, _, paths := protFixture(t, files...)
	whole := s.protScan
	var asked []string
	s.protFile = func(ctx context.Context, o scan.Options, path string) (scan.Result, error) {
		asked = append(asked, path)
		r, err := whole(ctx, o)
		r.Findings = slices.DeleteFunc(slices.Clone(r.Findings), func(f scan.Finding) bool { return f.Path != path })
		return r, err
	}
	s.protScan = func(context.Context, scan.Options) (scan.Result, error) {
		t.Error("the whole scan ran")
		return scan.Result{}, nil
	}
	return s, paths, &asked
}

func TestProtectFileRefusesBadPaths(t *testing.T) {
	s, _, asked := fileServer(t, defaultProtFiles()...)
	c := start(t, s)
	c.hello()
	for i, p := range []string{"", "a/b", "/a/../b", "/a//b", "/a/", "/a\x00b", "/" + strings.Repeat("a", 1024)} {
		id := "b" + string(rune('0'+i))
		c.sendJSON(map[string]any{"type": "protect_file", "request_id": id, "path": p})
		c.expectError(id, "bad-request")
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 0 {
		t.Errorf("scanned %q", *asked)
	}
}

func TestHelloListsProtectFile(t *testing.T) {
	s, _, _ := fileServer(t, defaultProtFiles()...)
	c := start(t, s)
	c.send(`{"type":"hello","request_id":"h","protocol":1}`)
	caps, _ := c.next()["capabilities"].([]any)
	if !slices.Contains(caps, any("protect-file")) {
		t.Errorf("capabilities = %v", caps)
	}
	if err := c.finish(); err != nil {
		t.Fatal(err)
	}
}
