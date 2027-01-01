package store

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/agentlog"
	watcher "github.com/iRavenIO/preen/core/agentlog/seen"
	"github.com/iRavenIO/preen/core/speedtest"
)

func seenFile(path, op string, sec int) watcher.FileSeen {
	return watcher.FileSeen{Program: "p1", Root: "p1", Path: path, Op: op, Count: 1, At: at(sec)}
}

func joined(t *testing.T, list ...watcher.FileSeen) map[string]*fileLine {
	t.Helper()
	b := &programBook{files: map[string]*fileBook{}, filesOf: map[string]int{}}
	out := map[string]*fileLine{}
	_, err := b.putFiles(list, at(100), time.Time{}, time.Time{}, func(_, id string, _ time.Time, p *programLine) error {
		out[id] = p.File
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFileEventsAreJoined(t *testing.T) {
	got := joined(t, seenFile("/w/a", "create", 1), seenFile("/w/a", "modify", 2), seenFile("/w/a", "modify", 3))
	if len(got) != 1 {
		t.Fatalf("%d lines", len(got))
	}
	for _, l := range got {
		if l.Count != 3 || len(l.Ops) != 2 || !l.First.Equal(at(1)) || !l.Last.Equal(at(3)) {
			t.Fatalf("%+v", l)
		}
	}
}

func TestNoiseFoldersAreCounted(t *testing.T) {
	want := []string{"node_modules", ".git", ".cache", "Caches", "__pycache__", "build", "dist", "target", ".build", "DerivedData"}
	var list []watcher.FileSeen
	for _, n := range want {
		list = append(list, seenFile("/w/"+n+"/x/a", "create", 1), seenFile("/w/"+n+"/b", "create", 1))
	}
	got := joined(t, list...)
	if len(got) != len(want) || len(noiseFolders) != len(want) {
		t.Fatalf("%d lines", len(got))
	}
	for _, l := range got {
		if !l.Folder || l.Count != 2 {
			t.Fatalf("%+v", l)
		}
	}
	// A file that only has such a name is a file.
	if p, folder := noise("/w/build"); folder || p != "/w/build" {
		t.Fatal(p)
	}
}

// withFiles is a session with one command in its log, the agent's program with
// one child, and what the child was seen to do to files.
func withFiles(t *testing.T, list ...watcher.FileSeen) *talk {
	t.Helper()
	k := newTalk(t, Options{})
	k.act("s", "", "1", at(100), func(a *agentlog.Action) {
		a.Kind, a.Tool, a.Target = agentlog.KindFileChange, "Write", "/w/logged"
	})
	k.put()
	root := proc("root", "", 90, 500, func(g *watcher.Program) { g.SessionIDs = []string{"s"} })
	ch := watcher.Changes{New: []watcher.Program{root, proc("kid", "root", 100, 101)}, Files: list}
	if err := k.e.PutPrograms(sctx, ch, nil); err != nil {
		t.Fatal(err)
	}
	return k
}

func ofKid(path, op string, sec int) watcher.FileSeen {
	f := seenFile(path, op, sec)
	f.Program, f.Root = "kid", "root"
	return f
}

func files(t *testing.T, k *talk) map[string]File {
	t.Helper()
	got, err := k.e.Files(sctx, SessionKey{Agent: "A", Session: "s"}, Span{})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]File{}
	for _, f := range got.Files {
		out[f.Path] = f
	}
	return out
}

func TestFilesNotInTheLog(t *testing.T) {
	stranger := ofKid("/w/stranger", "create", 100)
	stranger.Program = "nobody"
	got := files(t, withFiles(t, ofKid("/w/logged", "modify", 100), ofKid("/w/hidden", "create", 100), stranger))
	if f := got["/w/hidden"]; f.State != FileSeenByMac || f.ByProgram != "kid" || f.Changes != 1 {
		t.Fatalf("%+v", got)
	}
	if f := got["/w/logged"]; f.State != "" || f.ByProgram != "kid" || f.Changes != 1 {
		t.Fatalf("%+v", f)
	}
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
}

func TestKeepingTimeDropsFileLines(t *testing.T) {
	k := withFiles(t, ofKid("/w/hidden", "create", 100))
	day := filepath.Join(k.e.dir, dayName(at(100)))
	if b, err := os.ReadFile(day); err != nil || !bytes.Contains(b, []byte(`"id":"file:`)) {
		t.Fatalf("%v %s", err, b)
	}
	k.e.now = k.e.now.AddDate(0, 0, Days)
	k.collect(t)
	if _, err := os.Lstat(day); !os.IsNotExist(err) {
		t.Fatalf("after the keeping time: %v", err)
	}
	// And one that is older than the kept days is not written at all.
	if err := k.e.PutPrograms(sctx, watcher.Changes{Files: []watcher.FileSeen{ofKid("/w/old", "create", 100)}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(day); !os.IsNotExist(err) {
		t.Fatalf("written: %v", err)
	}
}

func TestFilesOfFiveThousandLines(t *testing.T) {
	var list []watcher.FileSeen
	for i := range 5000 {
		list = append(list, ofKid("/w/f"+strconv.Itoa(i), "create", 100))
	}
	k := withFiles(t, list...)
	files(t, k)
	from := time.Now()
	got := files(t, k)
	took := time.Since(from)
	t.Logf("%d files in %v", len(got), took)
	if len(got) != 5000 {
		t.Fatalf("%d files", len(got))
	}
	if speedtest.Over(took, 2*time.Second) && !raceOn {
		speedtest.Slow(t, "5,000 files took %v", took)
	}
}
