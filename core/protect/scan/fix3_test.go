package scan

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// itemFor makes a launch item that names program.
func (x *fx) itemFor(program string) {
	x.put(testHome+"/Library/LaunchAgents/com.test.q.plist", launchPlist("com.test.q", program, true), 0o644)
}

func notReadHas(r Result, parts ...string) bool {
	for _, n := range r.NotRead {
		ok := true
		for _, p := range parts {
			ok = ok && strings.Contains(n, p)
		}
		if ok {
			return true
		}
	}
	return false
}

// A program path with a space, a colon or a double slash is still read, and
// shown as the item wrote it.
func TestLaunchProgramWithOddPathIsRead(t *testing.T) {
	for _, tc := range []struct{ write, disk string }{
		{"/opt/My Dir/evil", "/opt/My Dir/evil"},
		{"/opt//d/evil", "/opt/d/evil"},
		{"/opt/a:b/evil", "/opt/a:b/evil"},
		{"/opt/a@b=c?d/evil", "/opt/a@b=c?d/evil"},
	} {
		t.Run(tc.write, func(t *testing.T) {
			x := newFx(t)
			data := macho("odd-" + tc.write)
			x.put(tc.disk, data, 0o755)
			x.itemFor(tc.write)
			r := x.scan(x.opts(hashRule("odd", string(data))))
			f := find(r, tc.write)
			if f == nil || f.Group != GroupMalware {
				t.Fatalf("findings = %+v, not read %v", r.Findings, r.NotRead)
			}
		})
	}
}

// A program that cannot be named or read is listed, and the verdict is not clean.
func TestLaunchProgramThatCannotBeReadIsListed(t *testing.T) {
	for _, prog := range []string{"/opt/Missing Dir/evil", "/opt//gone/evil", "relative/evil", "/opt/x:y/missing"} {
		t.Run(prog, func(t *testing.T) {
			x := newFx(t)
			x.itemFor(prog)
			r := x.scan(x.opts())
			if !notReadHas(r, "com.test.q.plist", "program") {
				t.Fatalf("not read = %v", r.NotRead)
			}
			if r.Verdict == VerdictClean {
				t.Error("clean")
			}
		})
	}
}

// A folder that only has the name of an app is walked like any folder.
func TestFolderNamedAppIsWalked(t *testing.T) {
	x := newFx(t)
	data := macho("stash")
	x.put(testHome+"/Downloads/stash.app/payload", data, 0o644)
	x.put(testHome+"/Library/Application Support/Evil.app/Contents/Resources/agent", data, 0o644)
	r := x.scan(x.opts(hashRule("stash", string(data))))
	if len(r.Findings) != 2 {
		t.Fatalf("findings = %+v", r.Findings)
	}
}

func TestBundleThatCannotBeOpenedIsListed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	x := newFx(t)
	x.put("/Applications/Locked.app/Contents/MacOS/Locked", macho("l"), 0o755)
	if err := os.Chmod(x.disk("/Applications/Locked.app/Contents"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(x.disk("/Applications/Locked.app/Contents"), 0o755) })
	x.put("/Applications/Linked.app/Contents/Real/Linked", macho("k"), 0o755)
	x.link("/Applications/Linked.app/Contents/MacOS", "Real")
	r := x.scan(x.opts())
	if !notReadHas(r, "Locked.app", "no permission") || !notReadHas(r, "Linked.app", "link") {
		t.Fatalf("not read = %v", r.NotRead)
	}
	if r.Verdict == VerdictClean {
		t.Error("clean")
	}
}

func manyFiles(x *fx, dir string, n int) {
	for i := 0; i < n; i++ {
		x.put(fmt.Sprintf("%s/f%02d", dir, i), macho(fmt.Sprintf("filler %d", i)), 0o755)
	}
}

// More than 32 programs and no usable name: the cut is listed.
func TestBundleCutAt32IsListed(t *testing.T) {
	x := newFx(t)
	manyFiles(x, "/Applications/Many.app/Contents/MacOS", 40)
	r := x.scan(x.opts())
	if !notReadHas(r, "Many.app", "only the first 32") || r.Verdict == VerdictClean {
		t.Fatalf("not read = %v, verdict %s", r.NotRead, r.Verdict)
	}
}

// With CFBundleExecutable naming one of many files, only that file is read.
func TestBundleExecutableNameIsUsed(t *testing.T) {
	x := newFx(t)
	data := macho("named-sample")
	manyFiles(x, "/Applications/Many.app/Contents/MacOS", 40)
	x.put("/Applications/Many.app/Contents/MacOS/zz", data, 0o755)
	x.put("/Applications/Many.app/Contents/Info.plist", []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleExecutable</key><string>zz</string></dict></plist>`), 0o644)
	r := x.scan(x.opts(hashRule("named", string(data))))
	if len(r.Findings) != 1 || r.Counts.Read != 1 || len(r.NotRead) != 0 {
		t.Fatalf("findings %d read %d not read %v", len(r.Findings), r.Counts.Read, r.NotRead)
	}
}

// The signature of a program behind /var is read at the real path.
func TestSignatureIsReadAtTheMappedPath(t *testing.T) {
	x := newFx(t)
	data := macho("sig-var")
	x.put("/private/var/db/evil", data, 0o755)
	if err := os.Symlink("private/var", x.disk("/var")); err != nil {
		t.Fatal(err)
	}
	x.itemFor("/var/db/evil")
	o := x.opts(hashRule("v", string(data)))
	var asked []string
	o.Signer = func(path string, bundle bool) (Sig, error) {
		asked = append(asked, path)
		if strings.HasPrefix(path, x.root+"/var/") {
			return Sig{}, os.ErrInvalid // like codesig: a link in the path is refused
		}
		return unsig, nil
	}
	r := x.scan(o)
	f := find(r, "/var/db/evil")
	if f == nil || f.Signature != "unsigned" {
		t.Fatalf("finding = %+v, asked %v", f, asked)
	}
}

// One file named twice is listed once.
func TestIncompleteListHasNoDuplicates(t *testing.T) {
	old := bigFile
	bigFile = 1024
	t.Cleanup(func() { bigFile = old })
	x := newFx(t)
	p := testHome + "/Downloads/big"
	x.put(p, macho(strings.Repeat("B", 2048)), 0o755)
	o := x.opts()
	o.Processes = func() ([]Proc, int, error) { return []Proc{{PID: 9, PPID: 1, Exe: p}}, 0, nil }
	if r := x.scan(o); len(r.Incomplete) != 1 {
		t.Errorf("incomplete = %v", r.Incomplete)
	}
}
