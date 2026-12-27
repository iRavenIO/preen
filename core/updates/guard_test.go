package updates

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// networkImports lists, for each file of the engine that is not a test, what it
// imports that can open a connection.
func networkImports(t *testing.T, root string) map[string][]string {
	out := map[string][]string{}
	files := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "testdata" || d.Name() == "vendor") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		files++
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			// netip and url only hold and read addresses.
			if path == "net" || path == "crypto/tls" ||
				strings.HasPrefix(path, "net/") && path != "net/netip" && path != "net/url" {
				out[filepath.ToSlash(rel)] = append(out[filepath.ToSlash(rel)], path)
			}
		}
		return nil
	})
	if err != nil || files < 100 {
		t.Fatal(files, err)
	}
	return out
}

// The tool that sends data packages opens connections, so it is run from the sources and never built into the app.
func TestTheSendingToolIsNotShipped(t *testing.T) {
	files, err := filepath.Glob("../../app/Tools/*.sh")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	seen := 0
	for _, file := range append(files, "../../Makefile") {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "#") {
				continue
			}
			rest := strings.ReplaceAll(line, "go run ./cmd/preen-data", "")
			if rest != line {
				seen++
			}
			if strings.Contains(rest, "preen-data") {
				t.Errorf("%s uses preen-data other than by go run: %s", file, line)
			}
		}
	}
	if seen == 0 {
		t.Error("the Makefile no longer runs preen-data: this test looks at nothing")
	}
}

// One file of the engine uses the internet.
func TestOneFileUsesTheNetwork(t *testing.T) {
	allowed := map[string][]string{
		"updates/fetch.go": {"crypto/tls", "net", "net/http", "net/netip", "net/url"},
		// These read the network interfaces and addresses of this Mac.
		"netmon/bpf_darwin.go": {"net"},
		"firewall/blocked.go":  {"net"},
		// The owner's own tool that sends data packages. It is no part of the app: TestTheSendingToolIsNotShipped.
		"cmd/preen-data/publish.go": {"crypto/tls", "net/http"},
	}
	for file, imports := range networkImports(t, "..") {
		for _, p := range imports {
			if !slices.Contains(allowed[file], p) {
				t.Errorf("%s imports %s: the network is used only in updates/fetch.go", file, p)
			}
		}
	}
}
