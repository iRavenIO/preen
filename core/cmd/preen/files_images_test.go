//go:build preentest

package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/scanner"
)

func TestSimilarPhotosOnTheCommandLine(t *testing.T) {
	home := filesHome(t)
	p := filepath.Join(home, "Pictures", "a.jpg")
	put(t, p, 32)
	before := snapshot(t, home)

	r := runCmd(t, opts{}, "scan", "files", "--images", "--in", filepath.Join(home, "Pictures"))
	if r.code != 0 || !strings.Contains(r.stdout, "Similar photos [similar-photos]") || !strings.HasSuffix(r.stdout, "Compare them in the window.\n") {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.err)
	}
	j := runCmd(t, opts{}, "scan", "files", "--images", "--json")
	if !strings.Contains(j.stdout, `"file_id"`) || !strings.Contains(j.stdout, `"ctime_ns"`) {
		t.Errorf("json: %s", j.stdout)
	}
	var out jsonScan
	if err := json.Unmarshal([]byte(j.stdout), &out); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Stat(p, &st); err != nil {
		t.Fatal(err)
	}
	want := scanner.FileID{Device: uint64(uint32(st.Dev)), Inode: st.Ino, Size: st.Size, CtimeNs: st.Ctim.Nano()}
	found := false
	for _, it := range out.Items {
		found = found || it.FileID != nil && *it.FileID == want
	}
	if !found {
		t.Errorf("no item has the file id %+v", want)
	}
	for _, c := range [][]string{
		{"scan", "files", "--images", "--duplicates"},
		{"scan", "cleanup", "--images"},
		{"clean", "--images"},
		{"clean", "files", "--images", "--dup-group", "x", "--keep", "y"},
	} {
		if r := runCmd(t, opts{}, c...); r.code != exitUsage {
			t.Errorf("%v: exit %d: %s", c, r.code, r.err)
		}
	}
	for _, extra := range [][]string{nil, {"--apply"}, {"--apply", "--delete-permanently"}} {
		r := runCmd(t, opts{}, append([]string{"clean", "files", "--images", "--item", p}, extra...)...)
		if all := r.stdout + r.err; !strings.Contains(all, "Compare and choose similar photos in the window.") && !strings.Contains(all, "type the number") {
			t.Errorf("%v: exit %d\n%s", extra, r.code, all)
		}
	}
	if after := snapshot(t, home); !exists(p) {
		t.Errorf("the picture is gone:\n%v\n%v", before, after)
	}
}
