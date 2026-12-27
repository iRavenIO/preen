package datafile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func (f *fixture) src(t *testing.T, version int64) string {
	t.Helper()
	p := filepath.Join(f.dir, "new.pdat")
	f.write(t, p, version, 0o644)
	return p
}

// S1: a signed file whose entries the kind cannot read is never installed and
// never used, and the built-in file stays in use.
func TestInstallRefusesUnusableContent(t *testing.T) {
	f := newFixture(t)
	f.write(t, f.built, 10, 0o644)
	src := filepath.Join(f.dir, "bad.pdat")
	f.writeRaw(t, src, mustEncode(t, hdr("malware", 50, 1), []json.RawMessage{json.RawMessage(`{"id":"a","family":"F","severity":"malware","desc":"d","hash":"` + strings.Repeat("ab", 32) + `","xattr":"x"}`)}, f.priv), 0o644)
	_, err := install(f.places(), "malware", "dev", src, malSpec, f.pub)
	wantKind(t, err, ErrBadEntry)
	if _, err := os.Stat(f.slotPath()); err == nil {
		t.Fatal("slot file written")
	}
}

// S3: the kind decides the encoding, not the file.
func TestInstallRefusesOtherEncoding(t *testing.T) {
	f := newFixture(t)
	f.write(t, f.built, 10, 0o644)
	src := filepath.Join(f.dir, "bin.pdat")
	b, err := EncodeRaw(hdr("malware", 50, 0), []byte("abc"), f.priv)
	if err != nil {
		t.Fatal(err)
	}
	f.writeRaw(t, src, b, 0o644)
	_, err = install(f.places(), "malware", "dev", src, malSpec, f.pub)
	wantKind(t, err, ErrBadFormat)
	if _, err := os.Stat(f.slotPath()); err == nil {
		t.Fatal("slot file written")
	}
}

func TestSlotPathSafety(t *testing.T) {
	cases := map[string]func(t *testing.T, f *fixture) string{
		"symlinked slot": func(t *testing.T, f *fixture) string {
			real := filepath.Join(f.dir, "real")
			os.MkdirAll(real, 0o755)
			slot := filepath.Join(f.dir, "slot")
			if err := os.Symlink(real, slot); err != nil {
				t.Fatal(err)
			}
			return slot
		},
		"symlinked parent": func(t *testing.T, f *fixture) string {
			real := filepath.Join(f.dir, "real")
			os.MkdirAll(filepath.Join(real, "data"), 0o755)
			link := filepath.Join(f.dir, "link")
			if err := os.Symlink(real, link); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(link, "data")
		},
		"group-writable parent": func(t *testing.T, f *fixture) string {
			parent := filepath.Join(f.dir, "parent")
			os.MkdirAll(filepath.Join(parent, "data"), 0o755)
			os.Chmod(parent, 0o775)
			return filepath.Join(parent, "data")
		},
		"world-writable slot": func(t *testing.T, f *fixture) string {
			slot := filepath.Join(f.dir, "slot")
			os.MkdirAll(slot, 0o755)
			os.Chmod(slot, 0o777)
			return slot
		},
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			slot := mk(t, f)
			p := Places{BuiltIn: f.built, Slot: slot}
			f.write(t, f.built, 10, 0o644)
			src := f.src(t, 11)
			_, err := install(p, "malware", "dev", src, malSpec, f.pub)
			wantKind(t, err, ErrUnsafePlace)
			// Nothing was written anywhere below the slot or its target.
			if m, _ := filepath.Glob(filepath.Join(f.dir, "*", "*", "malware.pdat")); len(m) != 0 {
				t.Fatalf("written: %v", m)
			}
			if m, _ := filepath.Glob(filepath.Join(f.dir, "*", "malware.pdat")); len(m) != 0 {
				t.Fatalf("written: %v", m)
			}
			// A signed file planted behind the unsafe path is not used.
			real, _ := filepath.EvalSymlinks(slot)
			f.write(t, filepath.Join(real, "malware.pdat"), 99, 0o644)
			l, err := load(p, "malware", "dev", f.pub, malSpec)
			if err != nil || l.Source != SourceBuiltIn || l.Ignored != "The update file is in a place that is not safe." {
				t.Fatalf("%+v %v", l, err)
			}
		})
	}
}

func TestInstallMakesSlotPrivate(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root makes 0755 folders")
	}
	f := newFixture(t)
	p := Places{Slot: filepath.Join(f.dir, "a", "b", "data")}
	if _, err := install(p, "malware", "dev", f.src(t, 3), malSpec, f.pub); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"a", "a/b", "a/b/data"} {
		st, err := os.Stat(filepath.Join(f.dir, d))
		if err != nil || st.Mode().Perm() != 0o700 {
			t.Fatalf("%s: %v %v", d, st, err)
		}
	}
}

// N1: installs that run at once leave the highest version in the slot.
func TestInstallConcurrent(t *testing.T) {
	f := newFixture(t)
	var wg sync.WaitGroup
	for v := int64(1); v <= 12; v++ {
		src := filepath.Join(f.dir, "s"+itoa(int(v))+".pdat")
		f.write(t, src, v, 0o644)
		wg.Add(1)
		go func() {
			defer wg.Done()
			install(Places{Slot: f.slot}, "malware", "dev", src, malSpec, f.pub)
		}()
	}
	wg.Wait()
	l, err := load(Places{Slot: f.slot}, "malware", "dev", f.pub, malSpec)
	if err != nil || l.Header.Version != 12 {
		t.Fatalf("%+v %v", l.Header, err)
	}
}

// N2: a leftover temporary file older than an hour goes; a fresh one stays.
func TestInstallSweepsStaleTemp(t *testing.T) {
	f := newFixture(t)
	os.MkdirAll(f.slot, 0o755)
	stale := filepath.Join(f.slot, ".malware.pdat.tmp-aaaa")
	fresh := filepath.Join(f.slot, ".malware.pdat.tmp-bbbb")
	other := filepath.Join(f.slot, "keep.txt")
	for _, p := range []string{stale, fresh, other} {
		os.WriteFile(p, []byte("x"), 0o644)
	}
	old := time.Now().Add(-2 * time.Hour)
	os.Chtimes(stale, old, old)
	os.Chtimes(other, old, old)
	if _, err := install(Places{Slot: f.slot}, "malware", "dev", f.src(t, 3), malSpec, f.pub); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(stale); err == nil {
		t.Fatal("stale temp file kept")
	}
	for _, p := range []string{fresh, other} {
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
}

// N3: a signed file may not claim more than maxCount lines.
func TestCountCap(t *testing.T) {
	pub, priv := testKey(t)
	raw := rawFile(hjson(maxCount+1), gz(""), priv)
	_, _, err := Decode(raw, "malware", pub, "dev")
	wantKind(t, err, ErrBadFormat)
}

// SlotSafe and a real load reach the same outcome for each folder state.
func TestSlotSafeAndALoadAgreeForEveryFolderState(t *testing.T) {
	states := []struct {
		name  string
		apply func(t *testing.T, parent, slot string)
	}{
		{"safe", func(t *testing.T, parent, slot string) {}},
		{"parent writable by others", func(t *testing.T, parent, slot string) { _ = os.Chmod(parent, 0o777) }},
		{"parent writable by group", func(t *testing.T, parent, slot string) { _ = os.Chmod(parent, 0o775) }},
		{"slot writable by others", func(t *testing.T, parent, slot string) { _ = os.Chmod(slot, 0o777) }},
		{"slot replaced by a link", func(t *testing.T, parent, slot string) {
			if err := os.Rename(slot, slot+".real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(slot+".real", slot); err != nil {
				t.Fatal(err)
			}
		}},
		{"parent replaced by a link", func(t *testing.T, parent, slot string) {
			if err := os.Rename(parent, parent+".real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(parent+".real", parent); err != nil {
				t.Fatal(err)
			}
		}},
		{"slot missing", func(t *testing.T, parent, slot string) {
			if err := os.RemoveAll(slot); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, s := range states {
		t.Run(s.name, func(t *testing.T) {
			f := newFixture(t)
			f.write(t, f.built, 10, 0o644)
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			parent := filepath.Join(base, "parent")
			slot := filepath.Join(parent, "slot")
			if err := os.MkdirAll(slot, 0o755); err != nil {
				t.Fatal(err)
			}
			f.write(t, filepath.Join(slot, "malware.pdat"), 50, 0o644)
			s.apply(t, parent, slot)
			p := Places{BuiltIn: f.built, Slot: slot}
			l, err := load(p, "malware", "dev", f.pub, malSpec)
			if err != nil {
				t.Fatal(err)
			}
			usedUpdate := l.Header.Version == 50
			if safe := SlotSafe(slot) == nil; safe != usedUpdate {
				t.Fatalf("SlotSafe says %v, the load used the update file: %v", safe, usedUpdate)
			}
		})
	}
}
