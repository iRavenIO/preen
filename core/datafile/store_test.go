package datafile

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

var (
	malSpec = MalwareSpec
	binSpec = Spec{Encoding: EncodingBinary}
)

type fixture struct {
	pub   ed25519.PublicKey
	priv  ed25519.PrivateKey
	dir   string
	slot  string
	built string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pub, priv := testKey(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{pub: pub, priv: priv, dir: dir, slot: filepath.Join(dir, "slot"), built: filepath.Join(dir, "builtin.pdat")}
}

func (f *fixture) places() Places { return Places{BuiltIn: f.built, Slot: f.slot} }

func (f *fixture) write(t *testing.T, path string, version int64, mode os.FileMode) {
	t.Helper()
	f.writeRaw(t, path, mustEncode(t, hdr("malware", version, 1), ents(1), f.priv), mode)
}

func (f *fixture) writeRaw(t *testing.T, path string, raw []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) slotPath() string { return filepath.Join(f.slot, "malware.pdat") }

func TestLoadBuiltInOnly(t *testing.T) {
	f := newFixture(t)
	f.write(t, f.built, 10, 0o644)
	l, err := load(f.places(), "malware", "dev", f.pub, malSpec)
	if err != nil || l.Source != SourceBuiltIn || l.Header.Version != 10 || l.Ignored != "" {
		t.Fatalf("%+v %v", l, err)
	}
}

func TestLoadNoData(t *testing.T) {
	f := newFixture(t)
	_, err := load(f.places(), "malware", "dev", f.pub, malSpec)
	wantKind(t, err, ErrNoData)
	// A damaged built-in file counts as none.
	f.writeRaw(t, f.built, []byte("junk"), 0o644)
	_, err = load(f.places(), "malware", "dev", f.pub, malSpec)
	wantKind(t, err, ErrNoData)
}

func TestLoadSlotNewerWins(t *testing.T) {
	f := newFixture(t)
	f.write(t, f.built, 10, 0o644)
	f.write(t, f.slotPath(), 11, 0o644)
	l, err := load(f.places(), "malware", "dev", f.pub, malSpec)
	if err != nil || l.Source != SourceUpdate || l.Header.Version != 11 {
		t.Fatalf("%+v %v", l, err)
	}
	// With no built-in file a valid slot file is used.
	os.Remove(f.built)
	l, err = load(f.places(), "malware", "dev", f.pub, malSpec)
	if err != nil || l.Source != SourceUpdate {
		t.Fatalf("%+v %v", l, err)
	}
}

func TestLoadSlotIgnored(t *testing.T) {
	older := "The update file is older than the built-in one."
	notSafe := "The update file is in a place that is not safe."
	for name, tc := range map[string]struct {
		setup func(t *testing.T, f *fixture)
		want  string
	}{
		"lower version": {func(t *testing.T, f *fixture) { f.write(t, f.slotPath(), 9, 0o644) }, older},
		"equal version": {func(t *testing.T, f *fixture) { f.write(t, f.slotPath(), 10, 0o644) }, older},
		"other key": {func(t *testing.T, f *fixture) {
			_, other := testKey(t)
			f.writeRaw(t, f.slotPath(), mustEncode(t, hdr("malware", 99, 1), ents(1), other), 0o644)
		}, "The update file is not signed by Preen."},
		"too new": {func(t *testing.T, f *fixture) {
			h := hdr("malware", 99, 1)
			h.MinPreen = "9.0.0"
			f.writeRaw(t, f.slotPath(), mustEncode(t, h, ents(1), f.priv), 0o644)
		}, "The update file needs a newer Preen."},
		"damaged": {func(t *testing.T, f *fixture) { f.writeRaw(t, f.slotPath(), []byte("junk"), 0o644) }, "The update file is damaged."},
		"wrong kind": {func(t *testing.T, f *fixture) {
			f.writeRaw(t, f.slotPath(), mustEncode(t, hdr("geoip", 99, 1), ents(1), f.priv), 0o644)
		}, "The update file is damaged."},
		"group writable": {func(t *testing.T, f *fixture) { f.write(t, f.slotPath(), 99, 0o664) }, notSafe},
		"world writable": {func(t *testing.T, f *fixture) { f.write(t, f.slotPath(), 99, 0o666) }, notSafe},
		"symlink": {func(t *testing.T, f *fixture) {
			target := filepath.Join(f.dir, "elsewhere.pdat")
			f.write(t, target, 99, 0o644)
			os.MkdirAll(f.slot, 0o755)
			if err := os.Symlink(target, f.slotPath()); err != nil {
				t.Fatal(err)
			}
		}, notSafe},
		"signed but unusable content": {func(t *testing.T, f *fixture) {
			f.writeRaw(t, f.slotPath(), mustEncode(t, hdr("malware", 99, 1), []json.RawMessage{json.RawMessage(`{"id":"a","xattr":"x"}`)}, f.priv), 0o644)
		}, "The update file is damaged."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.write(t, f.built, 10, 0o644)
			tc.setup(t, f)
			l, err := load(f.places(), "malware", "v0.3.0", f.pub, malSpec)
			if err != nil {
				t.Fatal(err)
			}
			if l.Source != SourceBuiltIn || l.Header.Version != 10 {
				t.Fatalf("used %s version %d", l.Source, l.Header.Version)
			}
			if l.Ignored != tc.want {
				t.Fatalf("ignored %q, want %q", l.Ignored, tc.want)
			}
		})
	}
}

func TestReadSource(t *testing.T) {
	f := newFixture(t)
	p := filepath.Join(f.dir, "x.pdat")
	// The owner and mode of a source file do not matter: the signature does.
	f.write(t, p, 1, 0o666)
	if _, err := ReadSource(p); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.dir, "link.pdat")
	os.Symlink(p, link)
	if _, err := ReadSource(link); err == nil {
		t.Fatal("symlink read")
	}
	if _, err := ReadSource(f.dir); err == nil {
		t.Fatal("directory read")
	}
}

// A built-in file in a drag-installed app may be writable by the group: it is
// still read, and the signature is the check.
func TestBuiltInModeNotChecked(t *testing.T) {
	f := newFixture(t)
	f.write(t, f.built, 10, 0o664)
	l, err := load(f.places(), "malware", "dev", f.pub, malSpec)
	if err != nil || l.Source != SourceBuiltIn {
		t.Fatalf("%+v %v", l, err)
	}
}

func TestInstall(t *testing.T) {
	f := newFixture(t)
	f.write(t, f.built, 10, 0o644)
	src := filepath.Join(f.dir, "new.pdat")

	// Equal and lower versions are refused, and nothing is written.
	for _, v := range []int64{10, 9} {
		f.write(t, src, v, 0o644)
		_, err := install(f.places(), "malware", "dev", src, malSpec, f.pub)
		wantKind(t, err, ErrNotNewer)
	}
	if _, err := os.Stat(f.slot); err == nil {
		t.Fatal("slot folder made by a refused install")
	}

	// A file from another key is refused.
	_, other := testKey(t)
	f.writeRaw(t, src, mustEncode(t, hdr("malware", 50, 1), ents(1), other), 0o644)
	_, err := install(f.places(), "malware", "dev", src, malSpec, f.pub)
	wantKind(t, err, ErrBadSignature)

	// A good file goes in; the missing folder is made; Load now picks it.
	f.write(t, src, 11, 0o644)
	h, err := install(f.places(), "malware", "dev", src, malSpec, f.pub)
	if err != nil || h.Version != 11 {
		t.Fatalf("%+v %v", h, err)
	}
	st, err := os.Stat(f.slotPath())
	if err != nil || st.Mode().Perm() != 0o644 {
		t.Fatalf("%v %v", st, err)
	}
	l, err := load(f.places(), "malware", "dev", f.pub, malSpec)
	if err != nil || l.Source != SourceUpdate || l.Header.Version != 11 {
		t.Fatalf("%+v %v", l, err)
	}
	// The same version again is refused now, and a higher one replaces it.
	_, err = install(f.places(), "malware", "dev", src, malSpec, f.pub)
	wantKind(t, err, ErrNotNewer)
	f.write(t, src, 12, 0o644)
	if _, err = install(f.places(), "malware", "dev", src, malSpec, f.pub); err != nil {
		t.Fatal(err)
	}
	l, _ = load(f.places(), "malware", "dev", f.pub, malSpec)
	if l.Header.Version != 12 {
		t.Fatalf("version %d", l.Header.Version)
	}
	// No temp file is left behind.
	ents, _ := os.ReadDir(f.slot)
	if len(ents) != 1 {
		t.Fatalf("slot holds %d files", len(ents))
	}
}

func TestInstallSource(t *testing.T) {
	f := newFixture(t)
	src := filepath.Join(f.dir, "new.pdat")
	// A file from a USB stick shows as 0777: the signature is the check.
	f.write(t, src, 11, 0o666)
	if _, err := install(Places{Slot: filepath.Join(f.dir, "s0")}, "malware", "dev", src, malSpec, f.pub); err != nil {
		t.Fatalf("world-writable source refused: %v", err)
	}
	f.write(t, src, 11, 0o644)
	link := filepath.Join(f.dir, "link.pdat")
	os.Symlink(src, link)
	if _, err := install(f.places(), "malware", "dev", link, malSpec, f.pub); err == nil {
		t.Fatal("symlink source installed")
	}
	if _, err := install(Places{}, "malware", "dev", src, malSpec, f.pub); err == nil {
		t.Fatal("install with no slot")
	}
}

func TestInstallRefusesUnsafeSlot(t *testing.T) {
	f := newFixture(t)
	src := filepath.Join(f.dir, "new.pdat")
	f.write(t, src, 11, 0o644)
	os.MkdirAll(f.slot, 0o777)
	os.Chmod(f.slot, 0o777)
	if _, err := install(f.places(), "malware", "dev", src, malSpec, f.pub); err == nil {
		t.Fatal("installed into a world-writable folder")
	}
	if _, err := os.Stat(f.slotPath()); err == nil {
		t.Fatal("file written")
	}
}

func TestInstallRefusesNewKind(t *testing.T) {
	f := newFixture(t)
	src := filepath.Join(f.dir, "g.pdat")
	f.writeRaw(t, src, mustEncode(t, hdr("geoip", 5, 1), ents(1), f.priv), 0o644)
	_, err := install(f.places(), "malware", "dev", src, malSpec, f.pub)
	if !errors.Is(err, ErrWrongKind) {
		t.Fatal(err)
	}
}

func TestDefaultPlacesOutsideBundle(t *testing.T) {
	// The test binary is not inside an app bundle, so there is no built-in file.
	if p := DefaultPlaces("malware", false); p.BuiltIn != "" {
		t.Fatalf("built-in %q", p.BuiltIn)
	}
	if p := DefaultPlaces("malware", true); p.Slot != "/Library/Application Support/Preen/data" {
		t.Fatalf("slot %q", p.Slot)
	}
}

func TestLoadRawAndInstallBinary(t *testing.T) {
	f := newFixture(t)
	mk := func(v int64, body string) []byte {
		b, err := EncodeRaw(hdr("geoip", v, 0), []byte(body), f.priv)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	f.writeRaw(t, f.built, mk(10, "old"), 0o644)
	src := filepath.Join(f.dir, "new.pdat")
	f.writeRaw(t, src, mk(11, "new"), 0o644)
	// A jsonl loader does not take a binary file.
	if _, err := load(f.places(), "geoip", "dev", f.pub, malSpec); !errors.Is(err, ErrNoData) {
		t.Fatalf("jsonl load of a binary file: %v", err)
	}
	l, err := load(f.places(), "geoip", "dev", f.pub, binSpec)
	if err != nil || string(l.Raw) != "old" || l.Source != SourceBuiltIn {
		t.Fatalf("%+v %v", l, err)
	}
	if _, err := install(f.places(), "geoip", "dev", src, binSpec, f.pub); err != nil {
		t.Fatal(err)
	}
	l, err = load(f.places(), "geoip", "dev", f.pub, binSpec)
	if err != nil || string(l.Raw) != "new" || l.Source != SourceUpdate {
		t.Fatalf("%+v %v", l, err)
	}
}
