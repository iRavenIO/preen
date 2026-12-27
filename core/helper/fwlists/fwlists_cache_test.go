//go:build preentest

package fwlists

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
)

const cacheKind = datafile.BlocklistMalwareKind

type cacheRig struct {
	t     *testing.T
	priv  ed25519.PrivateKey
	dir   string
	path  string
	loads map[string]int
	mu    sync.Mutex
}

func newCacheRig(t *testing.T) *cacheRig {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	t.Cleanup(datafile.SetForTest(pub, ""))
	dir := t.TempDir()
	r := &cacheRig{t: t, priv: priv, dir: dir, path: filepath.Join(dir, cacheKind+".pdat"), loads: map[string]int{}}
	orig := loadBlocklist
	loadBlocklist = func(p datafile.Places, kind, v string) (datafile.Blocklist, int64, error) {
		r.mu.Lock()
		r.loads[kind]++
		r.mu.Unlock()
		return orig(p, kind, v)
	}
	t.Cleanup(func() { loadBlocklist = orig })
	return r
}

func (r *cacheRig) lists(version string) func() map[string]int {
	load := Lists(func(kind string) datafile.Places {
		return datafile.Places{BuiltIn: filepath.Join(r.dir, kind+".pdat")}
	}, version)
	return func() map[string]int {
		out := map[string]int{}
		for id, d := range load() {
			out[id] = len(d.Domains)
		}
		return out
	}
}

func (r *cacheRig) body(domains string, version int64) []byte {
	return signedList(r.t, r.priv, cacheKind, `{"name":"M","source":"S","licence":"MIT","domains":[`+domains+`]}`, version)
}

func (r *cacheRig) write(b []byte) {
	r.t.Helper()
	if err := os.WriteFile(r.path, b, 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *cacheRig) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.loads[cacheKind]
}

func TestAnUnchangedListFileIsNotReadAgain(t *testing.T) {
	r := newCacheRig(t)
	r.write(r.body(`"a.example","b.example"`, 1))
	load := r.lists("0.3.0")
	for i := 0; i < 4; i++ {
		if got := load(); got["malware"] != 2 {
			t.Fatalf("round %d: %v", i, got)
		}
	}
	if n := r.count(); n != 1 {
		t.Fatalf("the file was loaded %d times", n)
	}
}

func TestAListFileWithANewSizeIsCheckedAgain(t *testing.T) {
	r := newCacheRig(t)
	r.write(r.body(`"a.example"`, 1))
	load := r.lists("0.3.0")
	load()
	r.write(r.body(`"a.example","b.example"`, 2))
	if got := load(); got["malware"] != 2 || r.count() != 2 {
		t.Fatalf("got %v after %d loads", got, r.count())
	}
}

func TestAListFileWithTheSameSizeAndANewTimeIsCheckedAgain(t *testing.T) {
	r := newCacheRig(t)
	r.write(r.body(`"a.example"`, 1))
	load := r.lists("0.3.0")
	load()
	// Same size, new content, and the old modification time put back: only
	// the change time tells.
	old, _ := os.Lstat(r.path)
	r.write(r.body(`"b.example"`, 1))
	if err := os.Chtimes(r.path, time.Now(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got := load(); got["malware"] != 1 || r.count() != 2 {
		t.Fatalf("got %v after %d loads", got, r.count())
	}
	// A new modification time alone is enough too.
	if err := os.Chtimes(r.path, time.Now(), time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	load()
	if r.count() != 3 {
		t.Fatalf("loaded %d times", r.count())
	}
}

func TestAListFileReplacedByAnotherInodeIsCheckedAgain(t *testing.T) {
	r := newCacheRig(t)
	r.write(r.body(`"a.example"`, 1))
	load := r.lists("0.3.0")
	load()
	old, _ := os.Lstat(r.path)
	tmp := filepath.Join(r.dir, "new")
	if err := os.WriteFile(tmp, r.body(`"b.example"`, 1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tmp, time.Now(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, r.path); err != nil {
		t.Fatal(err)
	}
	if got := load(); got["malware"] != 1 || r.count() != 2 {
		t.Fatalf("got %v after %d loads", got, r.count())
	}
}

func TestARefusedListFileIsCheckedAgainEveryTime(t *testing.T) {
	r := newCacheRig(t)
	r.write(r.body(`"a.example"`, 1)[:10])
	load := r.lists("0.3.0")
	for i := 0; i < 3; i++ {
		if got := load(); len(got) != 0 {
			t.Fatalf("a refused file was used: %v", got)
		}
	}
	if n := r.count(); n != 3 {
		t.Fatalf("loaded %d times", n)
	}
}

func TestARemovedListFileDropsItsKeptResult(t *testing.T) {
	r := newCacheRig(t)
	r.write(r.body(`"a.example"`, 1))
	load := r.lists("0.3.0")
	if got := load(); got["malware"] != 1 {
		t.Fatalf("got %v", got)
	}
	if err := os.Remove(r.path); err != nil {
		t.Fatal(err)
	}
	if got := load(); len(got) != 0 {
		t.Fatalf("the list outlived its file: %v", got)
	}
	// It does not come back by itself either, and a new file is read.
	if got := load(); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	r.write(r.body(`"c.example"`, 1))
	if got := load(); got["malware"] != 1 {
		t.Fatalf("got %v", got)
	}
}

func TestAListFileSwappedForASymlinkIsNotReused(t *testing.T) {
	r := newCacheRig(t)
	good := r.body(`"a.example"`, 1)
	r.write(good)
	load := r.lists("0.3.0")
	load()
	target := filepath.Join(r.dir, "target")
	if err := os.WriteFile(target, good, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(r.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, r.path); err != nil {
		t.Fatal(err)
	}
	before := r.count()
	load()
	load()
	if n := r.count(); n != before+2 {
		t.Fatalf("a link was reused: %d loads, %d before", n, before)
	}
}

func TestAListAskedForAnotherVersionIsCheckedAgain(t *testing.T) {
	r := newCacheRig(t)
	r.write(r.body(`"a.example"`, 1))
	// Two funcs share the file but not the cache: the cache is per func and
	// per version, so a version change is a new key.
	a, b := r.lists("0.3.0"), r.lists("0.4.0")
	a()
	b()
	if r.count() != 2 {
		t.Fatalf("loaded %d times", r.count())
	}
}

func TestListsIsSafeForConcurrentUse(t *testing.T) {
	r := newCacheRig(t)
	r.write(r.body(`"a.example"`, 1))
	load := r.lists("0.3.0")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				load()
			}
		}()
	}
	wg.Wait()
	if n := r.count(); n != 1 {
		t.Fatalf("loaded %d times", n)
	}
}
