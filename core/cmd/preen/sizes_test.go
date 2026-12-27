//go:build preentest

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/engine"
)

// sizesHome is a home with a folder of three files of different sizes, a
// hidden file, a package, a subfolder with a file of its own and a folder that
// cannot be read.
func sizesHome(t *testing.T) string {
	t.Helper()
	home := fakeHome(t)
	dir := filepath.Join(home, "Work")
	put(t, filepath.Join(dir, "big.bin"), 100)
	put(t, filepath.Join(dir, "mid.bin"), 30)
	put(t, filepath.Join(dir, "small.bin"), 8)
	put(t, filepath.Join(dir, ".hidden.bin"), 15)
	put(t, filepath.Join(dir, "Tool.app", "Contents", "body.bin"), 50)
	put(t, filepath.Join(dir, "Sub", "inner.bin"), 4)
	put(t, filepath.Join(dir, "Sub", "Deeper", "deep.bin"), 2)
	put(t, filepath.Join(home, "Documents", "note.txt"), 1)
	locked := filepath.Join(dir, "Locked")
	put(t, filepath.Join(locked, "x.bin"), 1)
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	return home
}

func TestSizesDepthOneGolden(t *testing.T) {
	home := sizesHome(t)
	r := runCmd(t, opts{}, "sizes")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	golden(t, "sizes-depth1.txt", normalise(r.stdout, home))
	if !strings.Contains(strings.SplitN(r.stdout, "\n", 2)[0], home+"/") {
		t.Errorf("the first line is not the home with its full path:\n%s", r.stdout)
	}
}

func TestSizesDepthTwoGolden(t *testing.T) {
	home := sizesHome(t)
	r := runCmd(t, opts{}, "sizes", filepath.Join(home, "Work"), "--depth", "2")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	golden(t, "sizes-depth2.txt", normalise(r.stdout, home))
	for _, want := range []string{".hidden.bin", "Tool.app/  (package)", "at least", "kB  Deeper/"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("no %q in:\n%s", want, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "body.bin") || strings.Contains(r.stdout, "deep.bin") {
		t.Errorf("the inside of a package, or a level below the depth, was listed:\n%s", r.stdout)
	}
}

func TestSizesJSON(t *testing.T) {
	home := sizesHome(t)
	r := runCmd(t, opts{}, "sizes", filepath.Join(home, "Work"), "--json")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	var nodes []map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &nodes); err != nil {
		t.Fatalf("not a JSON array: %v\n%s", err, r.stdout)
	}
	if len(nodes) == 0 || nodes[0]["id"] != float64(1) || nodes[0]["name"] != "Work" || nodes[0]["kind"] != "folder" {
		t.Fatalf("the first node is not the root: %v", nodes)
	}
	if _, ok := nodes[0]["parent"]; ok {
		t.Errorf("the root carries a parent: %v", nodes[0])
	}
	kinds := map[string]bool{}
	for _, n := range nodes {
		kinds[n["kind"].(string)] = true
		for _, k := range []string{"id", "name", "kind", "size_on_disk", "size", "entries"} {
			if _, ok := n[k]; !ok {
				t.Errorf("node without %s: %v", k, n)
			}
		}
		if n["name"] == "Locked" && n["partial"] != true {
			t.Errorf("the folder that cannot be read is not partial: %v", n)
		}
	}
	for _, k := range []string{"folder", "file", "package"} {
		if !kinds[k] {
			t.Errorf("no node of kind %s", k)
		}
	}
	if strings.Contains(r.stdout, `"item`) {
		t.Errorf("a node carries an item id:\n%s", r.stdout)
	}
}

func TestSizesRefusesFolderOutsideHome(t *testing.T) {
	home := sizesHome(t)
	other := t.TempDir()
	for _, c := range []struct{ arg, words string }{
		{other, "not inside the home folder"},
		{filepath.Join(home, ".config"), "scanner: files option"},
		{filepath.Join(home, "Work", "Tool.app"), "search folder refused"},
	} {
		os.MkdirAll(c.arg, 0o755)
		r := runCmd(t, opts{}, "sizes", c.arg)
		if r.code != exitUsage || !strings.Contains(r.err, c.words) {
			t.Errorf("%s: exit %d, %q", c.arg, r.code, r.err)
		}
		if r.stdout != "" {
			t.Errorf("%s: printed %q", c.arg, r.stdout)
		}
	}
	// The words are those of preen scan files --in.
	t.Cleanup(engine.SetAllowNotReadyForTest(true))
	r := runCmd(t, opts{}, "sizes", other)
	s := runCmd(t, opts{}, "scan", "files", "--in", other)
	if s.code != exitUsage || r.err != s.err {
		t.Errorf("the words differ from scan --in:\n sizes: %q\n  scan: %q (exit %d)", r.err, s.err, s.code)
	}
}

func TestSizesDepthBounds(t *testing.T) {
	sizesHome(t)
	for _, d := range []string{"0", "21", "-1"} {
		r := runCmd(t, opts{}, "sizes", "--depth", d)
		if r.code != exitUsage || !strings.Contains(r.err, "--depth is from 1 to 20") {
			t.Errorf("--depth %s: exit %d, %q", d, r.code, r.err)
		}
	}
	for _, d := range []string{"1", "20"} {
		if r := runCmd(t, opts{}, "sizes", "--depth", d); r.code != 0 {
			t.Errorf("--depth %s: exit %d, %q", d, r.code, r.err)
		}
	}
	if r := runCmd(t, opts{}, "sizes", "a", "b"); r.code != exitUsage {
		t.Errorf("two folders: exit %d", r.code)
	}
}

func TestSizesChangesNothing(t *testing.T) {
	home := sizesHome(t)
	before := snapshot(t, home)
	for _, args := range [][]string{{"sizes"}, {"sizes", "--depth", "20"}, {"sizes", filepath.Join(home, "Work"), "--json"}} {
		if r := runCmd(t, opts{}, args...); r.code != 0 {
			t.Fatalf("%v: exit %d %s", args, r.code, r.err)
		}
	}
	if after := snapshot(t, home); !reflect.DeepEqual(before, after) {
		t.Errorf("the home changed\nbefore: %v\n after: %v", before, after)
	}
}

func TestSizesShowsProgressOnATerminal(t *testing.T) {
	var errb bytes.Buffer
	a := &app{stderr: &errb, isTerminalOut: func(io.Writer) bool { return true }}
	progress, clear := a.sizesProgress(false)
	if progress == nil {
		t.Fatal("no progress callback on a terminal")
	}
	progress(1234, 5_600_000)
	if got := errb.String(); !strings.Contains(got, "Looked at 1234 items, 5.6 MB so far") {
		t.Errorf("progress line: %q", got)
	}
	clear()
	if !strings.HasSuffix(errb.String(), "\r\x1b[K") {
		t.Errorf("the line was not cleared: %q", errb.String())
	}
	// A real run on a terminal still prints the same result on stdout.
	sizesHome(t)
	plain := runCmd(t, opts{}, "sizes")
	term := runCmd(t, opts{stderrTerminal: true}, "sizes")
	if plain.stdout != term.stdout {
		t.Errorf("the result changed on a terminal:\n%s\n%s", plain.stdout, term.stdout)
	}
}

func TestSizesIsSilentWithJSON(t *testing.T) {
	var errb bytes.Buffer
	a := &app{stderr: &errb, isTerminalOut: func(io.Writer) bool { return true }}
	progress, clear := a.sizesProgress(true)
	if progress != nil {
		t.Error("a progress callback with --json")
	}
	clear()
	sizesHome(t)
	r := runCmd(t, opts{stderrTerminal: true}, "sizes", "--json")
	if r.err != "" || errb.Len() != 0 {
		t.Errorf("stderr with --json: %q", r.err)
	}
}

func TestSizesIsSilentWhenNotATerminal(t *testing.T) {
	var errb bytes.Buffer
	a := &app{stderr: &errb, isTerminalOut: func(io.Writer) bool { return false }}
	progress, clear := a.sizesProgress(false)
	if progress != nil {
		t.Error("a progress callback when stderr is not a terminal")
	}
	clear()
	sizesHome(t)
	r := runCmd(t, opts{}, "sizes")
	if r.err != "" || errb.Len() != 0 {
		t.Errorf("stderr off a terminal: %q", r.err)
	}
}
