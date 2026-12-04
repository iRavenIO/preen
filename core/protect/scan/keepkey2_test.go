package scan

import (
	"os"
	"testing"

	"gitlab.com/koushamad/preen/core/protect/rules"
)

// A key is kept only for a finding with no hash. When the same item has a
// hash later, the kept key hides nothing.
func TestAKeyDoesNotHideTheSameFindingOnceItHasAHash(t *testing.T) {
	x := newFx(t)
	prof := support + "/Firefox/Profiles/abc.default-release"
	x.put(prof+"/extensions.json", firefoxList("bad@example.org", "Bad One", "/anywhere/extensions/bad@example.org.xpi"), 0o644)
	r := x.scan(x.opts(nameRule("bad@example.org")))
	if len(r.Findings) != 1 || r.Findings[0].Key == "" {
		t.Fatalf("first: %+v", r.Findings)
	}
	kept := keyIgnore{r.Findings[0].Key: true}
	// The file is now there and readable: the finding has a hash.
	x.put(prof+"/extensions/bad@example.org.xpi", []byte("PK-bad-xpi-sample"), 0o644)
	o := x.opts(hashRule("test.xpi", "PK-bad-xpi-sample"))
	o.Ignore = kept
	r = x.scan(o)
	if len(r.Findings) != 1 || r.Findings[0].SHA256 == "" || r.Findings[0].Key != "" || r.Ignored != 0 {
		t.Fatalf("raised again: %+v ignored %d", r.Findings, r.Ignored)
	}
}

func TestKeysDoNotCollideOnSeparators(t *testing.T) {
	if keyOf("A|/a", "/b") == keyOf("A", "/a|/b") {
		t.Error("a separator made two keys equal")
	}
	if keyOf("ab", "c") == keyOf("a", "bc") {
		t.Error("lengths do not separate the parts")
	}
	if keyOf("a", "b") != keyOf("a", "b") {
		t.Error("a key is not stable")
	}
}

// A key kept for a folder must not hide a file that takes its place.
func TestAKeyKeptForAFolderDoesNotHideAFileAtTheSamePath(t *testing.T) {
	x := newFx(t)
	o := x.opts()
	mk := func() *scanner {
		s, err := newScanner(o.Options, o.seams)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	dir := testHome + "/Downloads/thing"
	x.dir(dir)
	m := []rules.Match{{RuleID: "r1", Family: "F", Severity: rules.Adware}}
	s := mk()
	s.cands[dir] = &cand{path: dir, matches: m, info: &fileInfo{read: true}}
	fs := s.findings()
	if len(fs) != 1 || fs[0].Key == "" {
		t.Fatalf("folder: %+v", fs)
	}
	kept := keyIgnore{fs[0].Key: true}
	s.o.Ignore = kept
	if !s.kept(fs[0]) {
		t.Fatal("the folder is not hidden by its own key")
	}
	if err := os.RemoveAll(x.disk(dir)); err != nil {
		t.Fatal(err)
	}
	x.put(dir, []byte("x"), 0o644)
	s2 := mk()
	s2.o.Ignore = kept
	s2.cands[dir] = &cand{path: dir, matches: m, info: &fileInfo{read: false}}
	fs2 := s2.findings()
	if len(fs2) != 1 || fs2[0].Key != "" || s2.kept(fs2[0]) {
		t.Fatalf("file: %+v", fs2)
	}
}
