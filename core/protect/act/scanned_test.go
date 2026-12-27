//go:build preentest

package act

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// Another file that stands at the path of a finding is never taken, to the
// quarantine or for good.
func TestAnotherFileAtThePathOfAFindingStays(t *testing.T) {
	for _, forGood := range []bool{false, true} {
		e := newEnv(t)
		p := e.write("Downloads/tool", 0o755, "the flagged one")
		f := finding("a", p, scan.GroupMalware)
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		e.write("Downloads/tool", 0o755, "a harmless one!")
		pl := e.plan(Options{Delete: forGood, Picks: []string{"a"}}, f)
		if it := pl.Items[0]; it.Refused != ReasonChanged {
			t.Fatalf("delete %v: %+v", forGood, it)
		}
		e.run(pl, true)
		if b, err := os.ReadFile(p); err != nil || string(b) != "a harmless one!" {
			t.Fatalf("delete %v: the other file was touched: %q %v", forGood, b, err)
		}
	}
}

func TestAnotherFileInsideTheAppOfAFindingStays(t *testing.T) {
	e := newEnv(t)
	e.write("Applications/Tool.app/Contents/Info.plist", 0o644, "<plist/>")
	inner := e.write("Applications/Tool.app/Contents/MacOS/tool", 0o755, "the flagged one")
	f := finding("a", inner, scan.GroupMalware)
	e.write("Applications/Tool.app/Contents/MacOS/tool", 0o755, "a harmless one!")
	if it := e.plan(Options{Picks: []string{"a"}}, f).Items[0]; it.Refused != ReasonChanged {
		t.Fatalf("%+v", it)
	}
	// Unchanged, it is planned with the flagged file; changed after the plan, it stays.
	f = finding("a", inner, scan.GroupMalware)
	pl := e.plan(Options{Picks: []string{"a"}}, f)
	if it := pl.Items[0]; it.Refused != "" || it.InnerPath != inner || it.InnerSHA256 != f.SHA256 {
		t.Fatalf("%+v", it)
	}
	e.write("Applications/Tool.app/Contents/MacOS/tool", 0o755, "yet another one")
	if r := e.run(pl, true)[0]; r.State != StateRefused || !exists(inner) {
		t.Fatalf("%+v", r)
	}
}

// side is one of the two that act: the person on files in the home folder, or
// root on files outside it.
type side struct {
	t      *testing.T
	name   string
	dir    string
	plan   func(scan.Finding) *Plan
	run    func(*Plan) Result
	stored func() int
}

// bothSides runs a test for the plan and run of the person and of root.
func bothSides(t *testing.T, test func(t *testing.T, s side)) {
	t.Run("person", func(t *testing.T) {
		e := newEnv(t)
		test(t, side{t: t, name: "person", dir: filepath.Join(e.home, "Downloads"),
			plan:   func(f scan.Finding) *Plan { return e.plan(Options{Picks: []string{f.ID}}, f) },
			run:    func(p *Plan) Result { return e.run(p, true)[0] },
			stored: func() int { return len(e.entries()) }})
	})
	t.Run("root", func(t *testing.T) {
		r := newRootEnv(t)
		test(t, side{t: t, name: "root", dir: r.sys,
			plan:   func(f scan.Finding) *Plan { return r.rootPlan(f) },
			run:    func(p *Plan) Result { return r.execRoot(p, &fakeOps{}, true)[0] },
			stored: func() int { return len(r.quarantined()) }})
	})
}

func (s side) write(rel, data string) string {
	s.t.Helper()
	p := filepath.Join(s.dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o755); err != nil {
		s.t.Fatal(err)
	}
	return p
}

// stays says that the plan refuses the finding as changed, with that line, and
// that a run leaves what is at its path.
func (s side) stays(f scan.Finding, line string) {
	s.t.Helper()
	p := s.plan(f)
	if it := p.Items[0]; it.Refused != ReasonChanged || line != "" && it.Line != line {
		s.t.Fatalf("not refused as changed: %q %q", it.Refused, it.Line)
	}
	if r := s.run(p); r.State != StateRefused || !exists(f.Path) || s.stored() != 0 {
		s.t.Fatalf("%+v, %d entries", r, s.stored())
	}
}

func (s side) taken(f scan.Finding, target string) {
	s.t.Helper()
	p := s.plan(f)
	if it := p.Items[0]; it.Refused != "" || it.Target != target {
		s.t.Fatalf("%q %q target %s", it.Refused, it.Line, it.Target)
	}
	if r := s.run(p); r.State != StateDone || exists(target) || s.stored() != 1 {
		s.t.Fatalf("%+v, %d entries", r, s.stored())
	}
}

// swap puts another object at path, so that its inode differs too.
func (s side) swap(path string, make func()) {
	s.t.Helper()
	if err := os.Rename(path, filepath.Join(s.t.TempDir(), "old")); err != nil {
		s.t.Fatal(err)
	}
	make()
}

func noHash(id, path string) scan.Finding {
	f := finding(id, path, scan.GroupMalware)
	f.SHA256 = ""
	return f
}

// appex writes an app with a Safari extension and gives the app, the folder of
// the extension and the finding of a scan: its path is the folder, its hash that of
// the program.
func (s side) appex(program string) (app, prog string, f scan.Finding) {
	s.t.Helper()
	app = filepath.Join(s.dir, "Tool.app")
	s.write("Tool.app/Contents/Info.plist", "<plist/>")
	s.write("Tool.app/Contents/PlugIns/X.appex/Contents/Info.plist", "<plist/>")
	prog = s.write("Tool.app/Contents/PlugIns/X.appex/Contents/MacOS/X", program)
	f = finding("a", filepath.Join(app, "Contents/PlugIns/X.appex"), scan.GroupMalware)
	f.SHA256, f.HashOf = sumOf(program), prog
	return app, prog, f
}

func TestAnUnchangedSafariExtensionIsTaken(t *testing.T) {
	bothSides(t, func(t *testing.T, s side) {
		app, prog, f := s.appex("the flagged one")
		if it := s.plan(f).Items[0]; it.InnerPath != prog || it.InnerSHA256 != f.SHA256 {
			t.Fatalf("%q %q inner %s", it.Refused, it.Line, it.InnerPath)
		}
		s.taken(f, app)
	})
}

func TestAnotherProgramInASafariExtensionStays(t *testing.T) {
	bothSides(t, func(t *testing.T, s side) {
		_, prog, f := s.appex("the flagged one")
		p := s.plan(f)
		rewriteSameShape(t, prog, "a harmless one!")
		// After the plan, and before a new one.
		if r := s.run(p); r.State != StateRefused || r.Reason != ReasonChanged || !exists(prog) || s.stored() != 0 {
			t.Fatalf("%+v", r)
		}
		s.stays(f, changedLine)
	})
}

// The program changes between the first look of the run and the move.
func TestTheFlaggedPartIsLookedAtRightBeforeTheMove(t *testing.T) {
	for _, hashed := range []bool{true, false} {
		bothSides(t, func(t *testing.T, s side) {
			_, prog, f := s.appex("the flagged one")
			if !hashed {
				f = noHash("a", prog)
			}
			it := s.plan(f).Items[0]
			if it.Refused != "" || it.InnerPath != prog || (it.InnerSHA256 != "") != hashed {
				t.Fatalf("hashed %v: %+v", hashed, it)
			}
			pfd, r, line := verifyTarget(&it)
			if r != "" {
				t.Fatalf("hashed %v: %s", hashed, line)
			}
			unix.Close(pfd)
			s.swap(prog, func() { s.write("Tool.app/Contents/PlugIns/X.appex/Contents/MacOS/X", "a harmless one!") })
			q := t.TempDir()
			_, _, r, line, _ = moveToQuarantineIn(func() (int, error) { return unix.Open(q, unix.O_RDONLY|unix.O_DIRECTORY, 0) },
				&Plan{}, &it, RunOptions{Apply: true}, true, false)
			if r != ReasonChanged || !exists(prog) {
				t.Fatalf("hashed %v: %q %q", hashed, r, line)
			}
		})
	}
}

// A folder is never the file that was hashed, whatever its name says.
func TestAFolderAtThePathOfAFlaggedFileStays(t *testing.T) {
	bothSides(t, func(t *testing.T, s side) {
		for _, name := range []string{"tool", "tool.appex"} {
			p := s.write(name, "the flagged one")
			f := finding("a", p, scan.GroupMalware)
			s.swap(p, func() { s.write(name+"/notes.txt", "mine") })
			s.stays(f, changedLine)
		}
	})
}

func TestAFolderAtThePathOfAFirefoxExtensionStays(t *testing.T) {
	defer SetBrowserRunningForTest(func(string) (bool, error) { return false, nil })()
	e := newEnv(t)
	rel := "Library/Application Support/Firefox/Profiles/p.default/extensions/x@example.xpi"
	p := e.write(rel, 0o644, "the flagged one")
	f := finding("a", p, scan.GroupMalware)
	if it := e.plan(Options{Picks: []string{"a"}}, f).Items[0]; it.Refused != "" {
		t.Fatalf("unchanged: %+v", it)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	e.write(rel+"/notes.txt", 0o644, "mine")
	pl := e.plan(Options{Picks: []string{"a"}}, f)
	if it := pl.Items[0]; it.Refused != ReasonChanged {
		t.Fatalf("%+v", it)
	}
	if e.run(pl, true); !exists(filepath.Join(p, "notes.txt")) {
		t.Fatal("the folder was taken")
	}
}

// The folder of a Chromium extension is taken only while the manifest the scan
// read is in it.
func TestAChromiumExtensionIsHeldToItsManifest(t *testing.T) {
	defer SetBrowserRunningForTest(func(string) (bool, error) { return false, nil })()
	e := newEnv(t)
	rel := "Library/Application Support/Google/Chrome/Default/Extensions/abcdefghijklmnopabcdefghijklmnop"
	m := e.write(rel+"/1.0_0/manifest.json", 0o644, `{"name":"one"}`)
	f := finding("a", filepath.Join(e.home, rel), scan.GroupAdware)
	f.SHA256, f.HashOf = sumOf(`{"name":"one"}`), m
	if it := e.plan(Options{Picks: []string{"a"}}, f).Items[0]; it.Refused != "" || it.InnerPath != m {
		t.Fatalf("unchanged: %+v", it)
	}
	rewriteSameShape(t, m, `{"name":"two"}`)
	if it := e.plan(Options{Picks: []string{"a"}}, f).Items[0]; it.Refused != ReasonChanged {
		t.Fatalf("%+v", it)
	}
}

// The file a hash is of must lie in the finding: a hash of any other file says
// nothing about it.
func TestAHashOfAFileElsewhereIsNotTaken(t *testing.T) {
	bothSides(t, func(t *testing.T, s side) {
		_, _, f := s.appex("the flagged one")
		out := s.write("other", "the flagged one")
		for _, of := range []string{out, f.Path + "/../../../../other", f.Path + "x"} {
			f.HashOf = of
			s.stays(f, changedLine)
		}
	})
}

func TestAFindingWithNoHashIsHeldToTheObjectTheScanSaw(t *testing.T) {
	bothSides(t, func(t *testing.T, s side) {
		// A file, another file of the same content, and a folder.
		p := s.write("tool", "the flagged one")
		f := noHash("a", p)
		if it := s.plan(f).Items[0]; it.Refused != "" {
			t.Fatalf("unchanged: %+v", it)
		}
		s.swap(p, func() { s.write("tool", "the flagged one") })
		s.stays(f, changedLine)
		s.swap(p, func() { s.write("tool/notes.txt", "mine") })
		s.stays(f, changedLine)
		// The same file with other content.
		p = s.write("again", "the flagged one")
		f = noHash("b", p)
		s.write("again", "a longer and harmless one")
		s.stays(f, changedLine)
		// Another folder in place of a folder, and of a bundle inside an app.
		d := filepath.Dir(s.write("Folder/x", "x"))
		f = noHash("c", d)
		s.swap(d, func() { s.write("Folder/x", "x") })
		s.stays(f, changedLine)
		_, _, x := s.appex("the flagged one")
		x.SHA256, x.HashOf = "", ""
		s.swap(x.Path, func() { s.write("Tool.app/Contents/PlugIns/X.appex/Contents/Info.plist", "<plist/>") })
		s.stays(x, changedLine)
	})
}

func TestAFolderWithNoHashIsTakenAfterItsContentsChange(t *testing.T) {
	bothSides(t, func(t *testing.T, s side) {
		d := filepath.Dir(s.write("Folder/x", "x"))
		f := noHash("a", d)
		s.write("Folder/y", "y")
		s.taken(f, d)
	})
}

// The scan clears both when the file changed while it was read.
func TestAFileThatChangedDuringTheScanStays(t *testing.T) {
	bothSides(t, func(t *testing.T, s side) {
		f := noHash("a", s.write("tool", "the flagged one"))
		f.Seen = scan.Seen{}
		s.stays(f, scanChangedLine)
		_, _, x := s.appex("the flagged one")
		x.SHA256, x.HashOf, x.Seen = "", "", scan.Seen{}
		s.stays(x, scanChangedLine)
	})
}

// A file mode does not protect malware: a file nobody may read is taken while
// it is the object the scan saw, and only then.
func TestAnUnreadableFlaggedFileIsTaken(t *testing.T) {
	bothSides(t, func(t *testing.T, s side) {
		if os.Geteuid() == 0 {
			t.Skip("root reads every file")
		}
		p := s.write("tool", "the flagged one")
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
		f := noHash("a", p)
		s.swap(p, func() {
			s.write("tool", "a harmless one!")
			if err := os.Chmod(p, 0); err != nil {
				t.Fatal(err)
			}
		})
		s.stays(f, changedLine)
		// A hash the plan cannot compare is no reason to take the file.
		h := noHash("b", p)
		h.SHA256 = sumOf("a harmless one!")
		s.stays(h, "")
		s.taken(noHash("c", p), p)
	})
}
