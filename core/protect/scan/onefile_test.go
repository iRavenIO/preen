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

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/protect/rules"
)

func (x *fx) one(o topts, path string) Result {
	x.t.Helper()
	r, err := scanFile(context.Background(), o.Options, path, o.seams)
	if err != nil {
		x.t.Fatal(err)
	}
	return r
}

func nothing(t *testing.T, r Result, verdict Verdict, path, why string) {
	t.Helper()
	if len(r.Findings) != 0 || r.Verdict != verdict {
		t.Fatalf("verdict %s, findings %+v, incomplete %v", r.Verdict, r.Findings, r.Incomplete)
	}
	if why == "" {
		if len(r.Incomplete) != 0 {
			t.Fatalf("incomplete = %v", r.Incomplete)
		}
		return
	}
	if len(r.Incomplete) != 1 || r.Incomplete[0] != path+" ("+why+")" {
		t.Fatalf("incomplete = %v, want %s (%s)", r.Incomplete, path, why)
	}
}

const sample = "harm-sample"

func TestScanFileFindingEqualsTheScans(t *testing.T) {
	for name, c := range map[string]struct {
		path, program  string
		named, running bool
	}{
		"walked, named and running": {path: testHome + "/Downloads/evil", named: true, running: true},
		"walked only":               {path: testHome + "/Downloads/evil"},
		"named, not walked":         {path: "/Library/Extras/evil", named: true, running: true},
		"an app's program":          {path: "/Applications/Bad.app/Contents/MacOS/Bad", named: true, running: true},
	} {
		t.Run(name, func(t *testing.T) {
			x := newFx(t)
			x.put(c.path, macho(sample), 0o755)
			if strings.Contains(c.path, ".app/") {
				x.put("/Applications/Bad.app/Contents/Info.plist", bundlePlist("com.bad.app"), 0o644)
			}
			if c.named {
				x.put(testHome+"/Library/LaunchAgents/com.bad.plist", launchPlist("com.bad", c.path, true), 0o644)
			}
			o := x.opts(hashRule("r1", string(macho(sample))))
			if c.running {
				o.Processes = func() ([]Proc, int, error) {
					return []Proc{{PID: 9, PPID: 1, Exe: "/sbin/launchd"}, {PID: 1234, PPID: 9, User: "me", Exe: c.path}}, 0, nil
				}
			}
			want := find(x.scan(o), c.path)
			if want == nil {
				t.Fatal("the scan found nothing")
			}
			got := x.one(o, c.path)
			if got.Verdict != VerdictFound || len(got.Findings) != 1 {
				t.Fatalf("result = %+v", got)
			}
			if !reflect.DeepEqual(*want, got.Findings[0]) {
				t.Fatalf("\n got %+v\nwant %+v", got.Findings[0], *want)
			}
			if c.running && (want.Parent == "" || want.User != "me") || c.named && want.StartedBy == "" {
				t.Fatalf("the process or item is missing: %+v", want)
			}
		})
	}
}

// A file that only looks suspicious, or that no rule matches, is no finding.
func TestScanFileNeedsARuleMatch(t *testing.T) {
	x := newFx(t)
	p := testHome + "/.hidden/com.apple.thing"
	x.put(p, macho("plain"), 0o755)
	x.put(testHome+"/Library/LaunchAgents/com.x.plist", launchPlist("com.apple.x", p, true), 0o644)
	o := x.opts(hashRule("r1", "something else"))
	if find(x.scan(o), p) == nil {
		t.Fatal("the scan should call this suspicious")
	}
	nothing(t, x.one(o, p), VerdictClean, p, "")
}

// A program that is harmful by its signer alone is found, as the monitor holds
// it.
func TestScanFileMatchesTheSigner(t *testing.T) {
	x := newFx(t)
	p := testHome + "/Downloads/tool"
	x.put(p, macho("signed"), 0o755)
	o := x.opts(rules.PreenEntry{ID: "t1", Family: "Bad", Severity: "malware", Desc: "d", Team: "ABCDE12345"})
	o.Signer = signs{"tool": valid}.signer()
	r := x.one(o, p)
	if len(r.Findings) != 1 || r.Findings[0].RuleID != "t1" {
		t.Fatalf("%+v", r)
	}
}

func TestScanFileCannotJudge(t *testing.T) {
	x := newFx(t)
	o := x.opts(hashRule("r1", string(macho(sample))))
	dir := testHome + "/Downloads"
	x.put(dir+"/real", macho(sample), 0o755)
	x.link(dir+"/link", x.disk(dir+"/real"))
	if err := unix.Mkfifo(x.disk(dir+"/fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	x.put(dir+"/locked", macho(sample), 0)
	for p, why := range map[string]string{
		dir + "/link":   "a link, not followed",
		dir + "/fifo":   "cannot be read",
		dir + "/locked": "no permission",
		dir + "/gone":   "gone",
	} {
		nothing(t, x.one(o, p), VerdictIncomplete, p, why)
	}
	// Changed while it is judged.
	p := dir + "/real"
	o.Processes = func() ([]Proc, int, error) {
		x.put(p, macho(sample+" and more"), 0o755)
		return nil, 0, nil
	}
	nothing(t, x.one(o, p), VerdictIncomplete, p, "the file changed")
}

func TestScanFileRefusesBadPaths(t *testing.T) {
	x := newFx(t)
	o := x.opts()
	for _, p := range []string{"", "a/b", "/a/../b", "/a//b", "/a/", "/a\x00b", "/" + strings.Repeat("a", maxCheckPath)} {
		if _, err := scanFile(context.Background(), o.Options, p, o.seams); !errors.Is(err, ErrPath) {
			t.Errorf("%q: %v", p, err)
		}
	}
}

type ignores struct{ sha, path string }

func (i ignores) Has(sha, path string) bool { return sha == i.sha && path == i.path }

func TestScanFileHonoursTheKeepList(t *testing.T) {
	x := newFx(t)
	p := testHome + "/Downloads/evil"
	x.put(p, macho(sample), 0o755)
	o := x.opts(hashRule("r1", string(macho(sample))))
	o.Ignore = ignores{sum(macho(sample)), p}
	r := x.one(o, p)
	if len(r.Findings) != 0 || r.Ignored != 1 {
		t.Fatalf("%+v", r)
	}
}

// Other programs named by items and processes, and other files beside this
// one, are not opened and their signatures are not read.
func TestScanFileReadsNoOtherFile(t *testing.T) {
	x := newFx(t)
	p := testHome + "/Downloads/evil"
	other := testHome + "/Downloads/other"
	x.put(p, macho(sample), 0o755)
	x.put(other, macho(sample), 0o755)
	x.put("/Library/LaunchDaemons/o.plist", launchPlist("o", other, true), 0o644)
	x.put("/Library/LaunchDaemons/p.plist", launchPlist("p", p, true), 0o644)
	o := x.opts(hashRule("r1", string(macho(sample))))
	o.Processes = func() ([]Proc, int, error) { return []Proc{{PID: 2, Exe: other}, {PID: 3, Exe: p}}, 0, nil }
	var opened, signed []string
	o.Opened = func(path string) { opened = append(opened, path) }
	o.Signer = func(path string, bundle bool) (Sig, error) { signed = append(signed, path); return unsig, nil }
	r := x.one(o, p)
	if len(r.Findings) != 1 {
		t.Fatalf("%+v", r)
	}
	for _, q := range opened {
		if q != p {
			t.Errorf("opened %s", q)
		}
	}
	if len(opened) == 0 || !slices.Equal(signed, []string{x.disk(p)}) {
		t.Errorf("opened %v, signed %v", opened, signed)
	}
	if _, err := os.Lstat(x.disk(p)); err != nil {
		t.Fatal("the file moved")
	}
}
