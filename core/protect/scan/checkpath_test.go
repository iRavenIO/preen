//go:build preentest

package scan

import (
	"context"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	evil   = "harm-in-a-folder"
	folder = testHome + "/Elsewhere/thing" // no place of the full scan
)

func (x *fx) checkPath(o topts, path string) Result {
	x.t.Helper()
	r, err := checkPath(context.Background(), o.Options, path, o.seams)
	if err != nil {
		x.t.Fatal(err)
	}
	return r
}

func setLimit[T any](t *testing.T, v *T, to T) {
	old := *v
	*v = to
	t.Cleanup(func() { *v = old })
}

func paths(r Result) []string {
	out := []string{}
	for _, f := range r.Findings {
		out = append(out, f.Path)
	}
	return out
}

func notes(r Result) string { return strings.Join(r.Notes, "\n") }

// Every kind of file is judged, whatever its head or its place in an app, and
// each gives the finding the check of that one file gives.
func TestCheckPathFindsWhatOneFileGives(t *testing.T) {
	x := newFx(t)
	app := folder + "/Bad.app/Contents"
	want := []string{app + "/MacOS/Bad", app + "/Resources/deep/helper", folder + "/readme.txt"}
	for _, p := range want {
		x.put(p, macho(evil), 0o755)
	}
	x.put(folder+"/readme.txt", []byte("text "+evil), 0o644)
	x.put(app+"/Info.plist", bundlePlist("com.bad.app"), 0o644)
	x.put(folder+"/honest", macho("honest"), 0o755)
	x.put(testHome+"/Elsewhere/thing2/evil", macho(evil), 0o755) // beside it
	x.put(testHome+"/Library/LaunchAgents/com.bad.plist", launchPlist("com.bad", want[0], true), 0o644)
	o := x.opts(hashRule("r1", string(macho(evil))), hashRule("r2", "text "+evil))
	o.Processes = func() ([]Proc, int, error) {
		return []Proc{{PID: 1234, PPID: 1, User: "me", Exe: want[0]}}, 0, nil
	}
	r := x.checkPath(o, folder)
	if got := paths(r); r.Verdict != VerdictFound || !slices.Equal(got, want) {
		t.Fatalf("verdict %s, found %v, want %v; %v %v", r.Verdict, got, want, r.NotRead, r.Incomplete)
	}
	if one := x.checkPath(o, want[0]); one.Counts.Files != 1 || r.Counts.Files != 5 {
		t.Errorf("one file counts as %d files, the folder as %d", one.Counts.Files, r.Counts.Files)
	}
	if f := find(r, want[0]); !f.Running || f.StartedBy == "" {
		t.Errorf("the process or the launch item is missing: %+v", f)
	}
	for _, p := range want {
		one := x.checkPath(o, p)
		if len(one.Findings) != 1 || !reflect.DeepEqual(one.Findings[0], *find(r, p)) {
			t.Errorf("alone %+v\nin the folder %+v", one.Findings, find(r, p))
		}
	}
	if _, err := os.Lstat(x.disk(want[0])); err != nil {
		t.Error("the check moved a file")
	}
}

func TestCheckPathFollowsNoLink(t *testing.T) {
	x := newFx(t)
	out := testHome + "/Outside"
	x.put(out+"/evil", macho(evil), 0o755)
	x.put(folder+"/fine", macho("fine"), 0o755)
	x.link(folder+"/file", x.disk(out+"/evil"))
	x.link(folder+"/dir", x.disk(out))
	o := x.opts(hashRule("r1", string(macho(evil))))
	r := x.checkPath(o, folder)
	if r.Verdict != VerdictClean || len(r.Findings) != 0 || !strings.Contains(notes(r), "2 links were not followed.") {
		t.Errorf("%+v", r)
	}
	for _, p := range []string{folder + "/dir", folder + "/file"} {
		if r := x.checkPath(o, p); r.Verdict != VerdictIncomplete || !strings.Contains(strings.Join(append(r.NotRead, r.Incomplete...), ""), p+" (a link, not followed)") {
			t.Errorf("%s: %+v", p, r)
		}
	}
}

// A part that cannot be read is named with its reason, and only that part.
func TestCheckPathNamesWhatItCouldNotRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	x := newFx(t)
	x.put(folder+"/fine", macho("fine"), 0o755)
	x.put(folder+"/locked", macho(evil), 0)
	x.put(folder+"/shut/evil", macho(evil), 0o755)
	if err := os.Chmod(x.disk(folder+"/shut"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(x.disk(folder+"/shut"), 0o755) })
	r := x.checkPath(x.opts(hashRule("r1", string(macho(evil)))), folder)
	if r.Verdict != VerdictIncomplete || !slices.Equal(r.Incomplete, []string{folder + "/locked (no permission)"}) ||
		!slices.Equal(r.NotRead, []string{folder + "/shut (no permission)"}) {
		t.Errorf("%+v", r)
	}
	if r := x.checkPath(x.opts(), folder+"/none"); r.Verdict != VerdictIncomplete || !slices.Equal(r.NotRead, []string{folder + "/none (gone)"}) {
		t.Errorf("nothing there: %+v", r)
	}
}

// One file that is too large does not stain the files after it.
func TestCheckPathKeepsReasonsApart(t *testing.T) {
	setLimit(t, &bigFile, 100)
	x := newFx(t)
	x.put(folder+"/a-large", macho(strings.Repeat("x", 200)), 0o755)
	x.put(folder+"/b-small", macho("small"), 0o755)
	r := x.checkPath(x.opts(), folder)
	if !slices.Equal(r.Incomplete, []string{folder + "/a-large (the file is too large)"}) {
		t.Errorf("incomplete = %v", r.Incomplete)
	}
}

func TestCheckPathStopsAtTheLimitAndSaysSo(t *testing.T) {
	setLimit(t, &maxCheckEntries, 4)
	x := newFx(t)
	app := folder + "/Big.app"
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		x.put(app+"/Contents/Frameworks/"+n, macho(n), 0o755)
	}
	x.put(app+"/Contents/MacOS/Big", macho(evil), 0o755)
	r := x.checkPath(x.opts(hashRule("r1", string(macho(evil)))), app)
	if len(r.Findings) != 1 || !strings.Contains(notes(r), "Not everything in it was checked") {
		t.Errorf("the program of a large app: %+v", r)
	}
	if r := x.checkPath(x.opts(), app); r.Verdict != VerdictIncomplete {
		t.Errorf("a cut check is %s", r.Verdict)
	}
}

func TestCheckPathEnds(t *testing.T) {
	x := newFx(t)
	x.put(folder+"/a", macho(evil), 0o755)
	x.put(folder+"/b", macho("b"), 0o755)
	x.put(folder+"/c", macho("c"), 0o755)
	o := x.opts(hashRule("r1", string(macho(evil))))

	// On request, while the second file is opened.
	ctx, cancel := context.WithCancel(context.Background())
	var opened []string
	o.Opened = func(p string) {
		if opened = append(opened, p); len(opened) == 2 {
			cancel()
		}
	}
	r, err := checkPath(ctx, o.Options, folder, o.seams)
	if err != nil || !r.Cancelled || len(opened) != 2 {
		t.Errorf("err %v, cancelled %v, opened %v", err, r.Cancelled, opened)
	}

	// Out of time: what was found stands, and it is no stop by the person.
	setLimit(t, &checkTimeout, time.Second)
	o.Opened = func(p string) {
		if strings.HasSuffix(p, "/b") {
			time.Sleep(1100 * time.Millisecond)
		}
	}
	r = x.checkPath(o, folder)
	if r.Cancelled || len(r.Findings) != 1 || !strings.Contains(notes(r), "it took too long") {
		t.Errorf("out of time: %+v", r)
	}
}

func TestCheckPathTellsProgressAndArchives(t *testing.T) {
	x := newFx(t)
	x.put(folder+"/a.zip", []byte("PK"), 0o644)
	x.put(folder+"/b", []byte("b"), 0o644)
	o := x.opts()
	var files []int
	o.Progress = func(p Progress) { files = append(files, p.Counts.Files) }
	r := x.checkPath(o, folder)
	if len(files) < 2 || !slices.Equal(files[len(files)-2:], []int{1, 2}) || !strings.Contains(notes(r), "1 archive or disk image was checked only as a whole") {
		t.Errorf("progress %v, notes %v", files, r.Notes)
	}
	if r := x.checkPath(o, folder+"/a.zip"); !strings.Contains(notes(r), "checked only as a whole") {
		t.Errorf("one archive: %v", r.Notes)
	}
}

// The quarantine is no place to call clean.
func TestCheckPathLeavesTheQuarantine(t *testing.T) {
	x := newFx(t)
	q := QuarantineDir(testHome)
	x.put(q+"/id/evil", macho(evil), 0o755)
	o := x.opts(hashRule("r1", string(macho(evil))))
	if r := x.checkPath(o, q); r.Verdict != VerdictIncomplete || len(r.Findings) != 0 {
		t.Errorf("%+v", r)
	}
	if r := x.checkPath(o, testHome+"/Library"); len(r.Findings) != 0 || !strings.Contains(notes(r), "quarantine") {
		t.Errorf("%+v", r)
	}
}

func TestCheckPathRefusesBadPaths(t *testing.T) {
	x := newFx(t)
	o := x.opts()
	for _, p := range []string{"", "a/b", "/a/../b", "/a\x00b"} {
		if _, err := checkPath(context.Background(), o.Options, p, o.seams); !errors.Is(err, ErrPath) {
			t.Errorf("%q: %v", p, err)
		}
	}
}
