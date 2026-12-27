package ignore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func home(t *testing.T) string {
	t.Helper()
	h, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func open(t *testing.T, h string) *Store {
	t.Helper()
	s, err := OpenAt(h)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var (
	sha1 = strings.Repeat("a1", 32)
	sha2 = strings.Repeat("b2", 32)
)

func TestAddListRemove(t *testing.T) {
	h := home(t)
	s := open(t, h)
	if es, err := s.List(); err != nil || len(es) != 0 {
		t.Fatalf("empty list: %v %v", es, err)
	}
	e := Entry{SHA256: sha1, Path: "/Users/x/Downloads/a"}
	if err := s.Add(e); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(e); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Entry{SHA256: sha2, Path: "/Users/x/Downloads/a"}); err != nil {
		t.Fatal(err)
	}
	es, err := s.List()
	if err != nil || len(es) != 2 {
		t.Fatalf("list = %v, %v", es, err)
	}
	st, err := os.Stat(s.Path())
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("the file mode is %v, want 0600 (%v)", st.Mode().Perm(), err)
	}
	if ok, err := s.Remove(e); err != nil || !ok {
		t.Fatalf("remove = %v, %v", ok, err)
	}
	if ok, _ := s.Remove(e); ok {
		t.Error("removed twice")
	}
	if es, _ := s.List(); len(es) != 1 || es[0].SHA256 != sha2 {
		t.Errorf("list after remove = %v", es)
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(s.Path()), ".*tmp*"))
	if len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestBadEntriesAreRefused(t *testing.T) {
	s := open(t, home(t))
	for _, e := range []Entry{
		{SHA256: "xyz", Path: "/a"},
		{SHA256: sha1, Path: "relative"},
		{SHA256: sha1, Path: "/a/../b"},
		{SHA256: strings.ToUpper(sha1), Path: "/a"},
		{SHA256: sha1, Path: ""},
	} {
		if err := s.Add(e); !errors.Is(err, ErrBadEntry) {
			t.Errorf("%v: err = %v", e, err)
		}
	}
}

func listFile(t *testing.T, h string) string {
	t.Helper()
	d := filepath.Join(h, dirRel)
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(d, FileName)
}

// Hostile files are refused with a plain error and never followed.
func TestSymlinkedListFileIsNotFollowed(t *testing.T) {
	h := home(t)
	p := listFile(t, h)
	target := filepath.Join(h, "elsewhere.json")
	if err := os.WriteFile(target, []byte(`{"version":1,"entries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	s := open(t, h)
	if _, err := s.List(); !errors.Is(err, ErrUnsafe) {
		t.Errorf("List through a link: err = %v", err)
	}
	if err := s.Add(Entry{SHA256: sha1, Path: "/a"}); err == nil {
		t.Error("Add replaced a link without complaint")
	}
	if b, _ := os.ReadFile(target); string(b) != `{"version":1,"entries":[]}` {
		t.Error("the link target was written")
	}
}

func TestSymlinkedFolderIsNotFollowed(t *testing.T) {
	h := home(t)
	other := filepath.Join(h, "other")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(h, "Library", "Application Support"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(h, dirRel)); err != nil {
		t.Fatal(err)
	}
	s := open(t, h)
	if _, err := s.List(); !errors.Is(err, ErrUnsafe) {
		t.Errorf("List through a linked folder: err = %v", err)
	}
	if err := s.Add(Entry{SHA256: sha1, Path: "/a"}); !errors.Is(err, ErrUnsafe) {
		t.Errorf("Add through a linked folder: err = %v", err)
	}
	if es, _ := os.ReadDir(other); len(es) != 0 {
		t.Error("something was written through the link")
	}
}

func TestWritableFolderIsRefused(t *testing.T) {
	h := home(t)
	p := listFile(t, h)
	if err := os.Chmod(filepath.Dir(p), 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := open(t, h).List(); !errors.Is(err, ErrUnsafe) {
		t.Errorf("err = %v", err)
	}
}

func TestHugeListIsRefused(t *testing.T) {
	h := home(t)
	p := listFile(t, h)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxFileBytes + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := open(t, h).List(); !errors.Is(err, ErrTooBig) {
		t.Errorf("err = %v", err)
	}
}

func TestHardLinkedListIsRefused(t *testing.T) {
	h := home(t)
	p := listFile(t, h)
	if err := os.WriteFile(p, []byte(`{"version":1,"entries":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(p, filepath.Join(h, "second")); err != nil {
		t.Fatal(err)
	}
	if _, err := open(t, h).List(); !errors.Is(err, ErrUnsafe) {
		t.Errorf("err = %v", err)
	}
}

func TestBadListsAreRefused(t *testing.T) {
	h := home(t)
	p := listFile(t, h)
	for name, body := range map[string]string{
		"not json":      `{"version":1,`,
		"wrong version": `{"version":2,"entries":[]}`,
		"unknown field": `{"version":1,"entries":[],"x":1}`,
		"trailing":      `{"version":1,"entries":[]} {}`,
		"bad entry":     `{"version":1,"entries":[{"sha256":"zz","path":"/a"}]}`,
		"duplicate":     `{"version":1,"entries":[{"sha256":"` + sha1 + `","path":"/a"},{"sha256":"` + sha1 + `","path":"/a"}]}`,
		"empty":         ``,
	} {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := open(t, h).List(); !errors.Is(err, ErrBadList) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(`{"version":1,"entries":[{"sha256":"` + sha1 + `","path":"/a"}]}`))
	f.Add([]byte(`{`))
	f.Fuzz(func(t *testing.T, b []byte) {
		es, err := Parse(b)
		if err != nil {
			return
		}
		for _, e := range es {
			if Check(e) != nil {
				t.Fatalf("accepted a bad entry %v", e)
			}
		}
	})
}

// Add refuses an entry that would make the file larger than the read cap, so
// the list can always be read again.
func TestAddCannotOutgrowTheReadCap(t *testing.T) {
	s := open(t, home(t))
	long := "/" + strings.Repeat("p", 3900)
	var es []Entry
	for i := 0; len(es)*4030 < MaxFileBytes-2000; i++ {
		es = append(es, Entry{SHA256: strings.Repeat("ab", 32), Path: long + fmt.Sprintf("%06d", i)})
	}
	if err := s.write(es); err != nil {
		t.Fatal(err)
	}
	var err error
	for i := 0; i < 40 && err == nil; i++ {
		err = s.Add(Entry{SHA256: strings.Repeat("cd", 32), Path: long + fmt.Sprintf("x%03d", i)})
		if _, lerr := s.List(); lerr != nil {
			t.Fatalf("the list cannot be read after Add: %v", lerr)
		}
	}
	if !errors.Is(err, ErrFull) {
		t.Errorf("err = %v, want ErrFull", err)
	}
}

func TestKeyEntries(t *testing.T) {
	good := Entry{Key: "rule|firefox|p|ext@x"}
	if err := Check(good); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Entry{
		{Key: "k", SHA256: strings.Repeat("a", 64), Path: "/x"},
		{Key: "k", Path: "/x"},
		{Key: "bad\nkey"},
		{Key: strings.Repeat("k", MaxKeyBytes+1)},
		{},
	} {
		if Check(bad) == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
	st := open(t, home(t))
	if err := st.Add(good); err != nil {
		t.Fatal(err)
	}
	m, err := st.Matcher()
	if err != nil || !m.HasKey(good.Key) || m.HasKey("") || m.Has("", "") {
		t.Fatalf("matcher: %v", err)
	}
}

func TestAgentsListIsItsOwnAndReplaceKeepsOneHashPerPath(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m, err := OpenAt(home)
	if err != nil {
		t.Fatal(err)
	}
	a, err := OpenAgentsAt(home)
	if err != nil {
		t.Fatal(err)
	}
	one, two := strings.Repeat("1", 64), strings.Repeat("2", 64)
	if err := m.Add(Entry{SHA256: one, Path: "/m"}); err != nil {
		t.Fatal(err)
	}
	for _, sha := range []string{one, two} {
		if err := a.Replace(Entry{SHA256: sha, Path: "/a"}); err != nil {
			t.Fatal(err)
		}
	}
	as, _ := a.List()
	ms, _ := m.List()
	if len(as) != 1 || as[0].SHA256 != two || len(ms) != 1 || ms[0].Path != "/m" {
		t.Errorf("agents %v, malware %v", as, ms)
	}
	st, err := os.Stat(a.Path())
	if err != nil || st.Mode().Perm() != 0o600 || filepath.Base(a.Path()) != "agents-ignore.json" || filepath.Dir(a.Path()) != filepath.Dir(m.Path()) {
		t.Errorf("%s %v %v", a.Path(), st, err)
	}
	if err := a.Replace(Entry{Key: "k"}); err == nil {
		t.Error("a key entry was taken")
	}
	if err := os.Chmod(filepath.Dir(a.Path()), 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := a.List(); !errors.Is(err, ErrUnsafe) {
		t.Errorf("unsafe folder: %v", err)
	}
}

// A list written before jobs could be kept has no key. It is still read, and a
// key is added beside its entries.
func TestAgentsListWithoutKeysIsRead(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := OpenAgentsAt(home)
	if err != nil {
		t.Fatal(err)
	}
	old := Entry{SHA256: strings.Repeat("a", 64), Path: "/fake/CLAUDE.md"}
	if err := os.MkdirAll(filepath.Dir(st.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"version":1,"entries":[{"sha256":"` + old.SHA256 + `","path":"` + old.Path + `"}]}`
	if err := os.WriteFile(st.Path(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if es, err := st.List(); err != nil || len(es) != 1 || es[0] != old {
		t.Fatalf("%v %v", es, err)
	}
	line := Entry{Key: "cron:" + strings.Repeat("b", 64)}
	if err := st.Add(line); err != nil {
		t.Fatal(err)
	}
	if es, err := st.List(); err != nil || len(es) != 2 || es[0] != line || es[1] != old {
		t.Fatalf("%v %v", es, err)
	}
}
