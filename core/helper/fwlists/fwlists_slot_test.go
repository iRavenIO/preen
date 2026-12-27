//go:build preentest

package fwlists

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/iRavenIO/preen/core/datafile"
)

// slotRig has a built-in list of one domain and a newer update list of two
// domains in <base>/parent/slot. The folders are real temp folders: the walk
// of the slot runs unchanged, with the real owner and mode checks. The base is
// resolved so that no part of the path is a link.
type slotRig struct {
	t                  *testing.T
	base, parent, slot string
	loads              int
}

func newSlotRig(t *testing.T) *slotRig {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	t.Cleanup(datafile.SetForTest(pub, ""))
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &slotRig{t: t, base: base, parent: filepath.Join(base, "parent"), slot: filepath.Join(base, "parent", "slot")}
	for _, d := range []string{filepath.Join(base, "builtin"), r.parent, r.slot} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put := func(path string, domains string, v int64) {
		b := signedList(t, priv, cacheKind, `{"name":"M","source":"S","licence":"MIT","domains":[`+domains+`]}`, v)
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(base, "builtin", cacheKind+".pdat"), `"a.example"`, 1)
	put(filepath.Join(r.slot, cacheKind+".pdat"), `"a.example","b.example"`, 2)
	orig := loadBlocklist
	loadBlocklist = func(p datafile.Places, kind, v string) (datafile.Blocklist, int64, error) {
		if kind == cacheKind {
			r.loads++
		}
		return orig(p, kind, v)
	}
	t.Cleanup(func() { loadBlocklist = orig })
	return r
}

// loader is a new Lists func: its cache starts empty.
func (r *slotRig) loader() func() map[string]int {
	load := Lists(func(kind string) datafile.Places {
		return datafile.Places{BuiltIn: filepath.Join(r.base, "builtin", kind+".pdat"), Slot: r.slot}
	}, "0.3.0")
	return func() map[string]int {
		out := map[string]int{}
		for id, d := range load() {
			out[id] = len(d.Domains)*100 + int(d.Version)
		}
		return out
	}
}

func (r *slotRig) chmod(path string, mode os.FileMode) {
	r.t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		r.t.Fatal(err)
	}
}

func TestAKeptListIsNotReusedWhenAParentFolderBecomesWritableByOthers(t *testing.T) {
	r := newSlotRig(t)
	kept := r.loader()
	if got := kept(); got["malware"] != 202 {
		t.Fatalf("the update list was not used at the start: %v", got)
	}
	r.chmod(r.parent, 0o777)
	want := r.loader()()
	if want["malware"] != 101 {
		t.Fatalf("a fresh loader should use the built-in list: %v", want)
	}
	if got := kept(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the kept list was reused: got %v, a fresh loader gives %v", got, want)
	}
}

func TestAKeptListIsReusedWhenEveryFolderIsStillSafe(t *testing.T) {
	r := newSlotRig(t)
	kept := r.loader()
	kept()
	n := r.loads
	for i := 0; i < 3; i++ {
		if got := kept(); got["malware"] != 202 {
			t.Fatalf("round %d: %v", i, got)
		}
	}
	if r.loads != n {
		t.Fatalf("the list was loaded %d more times", r.loads-n)
	}
}

func TestTheReuseAndAFreshLoadAgreeForEveryFolderState(t *testing.T) {
	states := []struct {
		name  string
		apply func(r *slotRig)
	}{
		{"safe", func(r *slotRig) {}},
		{"parent writable by others", func(r *slotRig) { r.chmod(r.parent, 0o777) }},
		{"parent writable by group", func(r *slotRig) { r.chmod(r.parent, 0o775) }},
		{"slot writable by others", func(r *slotRig) { r.chmod(r.slot, 0o777) }},
		{"slot replaced by a link", func(r *slotRig) {
			real := filepath.Join(r.parent, "slot.real")
			if err := os.Rename(r.slot, real); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, r.slot); err != nil {
				t.Fatal(err)
			}
		}},
		{"parent replaced by a link", func(r *slotRig) {
			real := filepath.Join(r.base, "parent.real")
			if err := os.Rename(r.parent, real); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, r.parent); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, s := range states {
		t.Run(s.name, func(t *testing.T) {
			r := newSlotRig(t)
			kept := r.loader()
			kept()
			s.apply(r)
			want := r.loader()()
			if got := kept(); !reflect.DeepEqual(got, want) {
				t.Fatalf("kept loader gives %v, a fresh loader gives %v", got, want)
			}
		})
	}
}

func TestAKeptListIsNotReusedWhenAParentFolderChangesOwner(t *testing.T) {
	r := newSlotRig(t)
	kept := r.loader()
	if got := kept(); got["malware"] != 202 {
		t.Fatalf("the update list was not used at the start: %v", got)
	}
	// The folders of the test are ours. Compare owners with another user and
	// every folder of ours, the parent included, is of a stranger.
	defer datafile.SetEuidForTest(uint32(os.Geteuid()) + 1)()
	want := r.loader()()
	if want["malware"] != 101 {
		t.Fatalf("a fresh loader should use the built-in list: %v", want)
	}
	if got := kept(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the kept list was reused: got %v, a fresh loader gives %v", got, want)
	}
}
