// Package cattest builds small catalogues for tests of the packages that
// consume one.
package cattest

import (
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"testing/fstest"
)

var groupRE = regexp.MustCompile(`(?m)^\s*(?:- )?group:\s*"?([a-z0-9.-]+)"?\s*$`)

// FS returns a file system holding entries as e.yaml and a modules.yaml that
// describes the module "cleanup" and every group the entries use, titled
// after its id.
func FS(entries string) fs.FS {
	seen := map[string]bool{}
	var ids []string
	for _, m := range groupRE.FindAllStringSubmatch(entries, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			ids = append(ids, m[1])
		}
	}
	sort.Strings(ids)
	var b strings.Builder
	b.WriteString("modules:\n  - id: cleanup\n    title: Cleanup\n    summary: Test module.\ngroups:\n")
	for _, id := range ids {
		fmt.Fprintf(&b, "  - id: %s\n    title: Title of %s\n    module: cleanup\n", id, id)
	}
	if len(ids) == 0 {
		b.Reset()
		b.WriteString("modules:\n  - id: cleanup\n    title: Cleanup\n    summary: Test module.\n")
	}
	return fstest.MapFS{
		"e.yaml":       &fstest.MapFile{Data: []byte(entries)},
		"modules.yaml": &fstest.MapFile{Data: []byte(b.String())},
	}
}
