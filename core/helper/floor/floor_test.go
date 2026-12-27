package floor

import (
	"golang.org/x/sys/unix"

	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func floorDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestFloorIsRaisedAndNeverLowered(t *testing.T) {
	d := floorDir(t)
	st, err := Apply(d, 100)
	if err != nil || st.Floor != 100 || st.Older {
		t.Fatalf("first run: %+v %v", st, err)
	}
	if got, _ := Of(d); got != 100 {
		t.Errorf("floor %d", got)
	}
	// A newer build raises it.
	if st, err = Apply(d, 250); err != nil || st.Floor != 250 || st.Older {
		t.Fatalf("newer: %+v %v", st, err)
	}
	// The same build again: nothing changes.
	if st, err = Apply(d, 250); err != nil || st.Floor != 250 || st.Older {
		t.Fatalf("same: %+v %v", st, err)
	}
	// An older build is Older and does not lower the floor.
	if st, err = Apply(d, 99); err != nil || st.Floor != 250 || !st.Older {
		t.Fatalf("older: %+v %v", st, err)
	}
	if got, _ := Of(d); got != 250 {
		t.Errorf("floor lowered to %d", got)
	}
	fi, err := os.Stat(filepath.Join(d, File))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the file: %v %v", fi, err)
	}
}

func TestForgetFloorLetsAnOlderBuildRun(t *testing.T) {
	d := floorDir(t)
	if _, err := Apply(d, 500); err != nil {
		t.Fatal(err)
	}
	if removed, err := Forget(d); err != nil || !removed {
		t.Fatalf("forget: %v %v", removed, err)
	}
	if _, err := os.Lstat(filepath.Join(d, File)); !os.IsNotExist(err) {
		t.Errorf("the file is still there: %v", err)
	}
	if removed, err := Forget(d); err != nil || removed {
		t.Errorf("forgetting what is not there: %v %v", removed, err)
	}
	if st, err := Apply(d, 10); err != nil || st.Older || st.Floor != 10 {
		t.Errorf("after forgetting: %+v %v", st, err)
	}
}

func TestFileThatCannotBeTrusted(t *testing.T) {
	cases := map[string]func(t *testing.T, d string){
		"open to others": func(t *testing.T, d string) {
			os.WriteFile(filepath.Join(d, File), []byte("00000001\n"), 0o644)
			os.Chmod(filepath.Join(d, File), 0o644)
		},
		"a link": func(t *testing.T, d string) {
			other := filepath.Join(floorDir(t), "x")
			os.WriteFile(other, []byte("00000001\n"), 0o600)
			os.Symlink(other, filepath.Join(d, File))
		},
		"a second name": func(t *testing.T, d string) {
			p := filepath.Join(d, File)
			os.WriteFile(p, []byte("00000001\n"), 0o600)
			os.Link(p, filepath.Join(d, "other"))
		},
		"a folder": func(t *testing.T, d string) { os.Mkdir(filepath.Join(d, File), 0o700) },
		"not a number": func(t *testing.T, d string) {
			os.WriteFile(filepath.Join(d, File), []byte("abc\n"), 0o600)
		},
		"too long": func(t *testing.T, d string) {
			os.WriteFile(filepath.Join(d, File), make([]byte, 200), 0o600)
		},
	}
	for name, setup := range cases {
		d := floorDir(t)
		setup(t, d)
		if _, err := Apply(d, 5); !errors.Is(err, ErrFile) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The folder itself may not be a link.
	d := floorDir(t)
	l := filepath.Join(floorDir(t), "link")
	os.Symlink(d, l)
	if _, err := Apply(l, 5); !errors.Is(err, ErrFile) {
		t.Errorf("a linked folder: %v", err)
	}
}

func TestParseBuild(t *testing.T) {
	for s, want := range map[string]uint64{"0": 0, "00001234": 1234, "7": 7} {
		if got, err := ParseBuild(s); err != nil || got != want {
			t.Errorf("%q: %d %v", s, got, err)
		}
	}
	for _, s := range []string{"", "-1", "1.2", "12a", " 1", "1234567890123456789"} {
		if _, err := ParseBuild(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

// Forget does not follow a link, and does not remove what it cannot trust.
func TestForgetKeepsWhatItCannotTrust(t *testing.T) {
	d := floorDir(t)
	other := filepath.Join(floorDir(t), "x")
	os.WriteFile(other, []byte("00000001\n"), 0o600)
	os.Symlink(other, filepath.Join(d, File))
	if removed, err := Forget(d); removed || !errors.Is(err, ErrFile) {
		t.Errorf("a link: %v %v", removed, err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("the target of the link is gone: %v", err)
	}
	// A folder that is a link is refused.
	l := filepath.Join(floorDir(t), "link")
	os.Symlink(floorDir(t), l)
	if _, err := Forget(l); !errors.Is(err, ErrFile) {
		t.Errorf("a linked folder: %v", err)
	}
}

// The floor is written over the old content and then cut, never emptied first:
// an empty file reads as 0.
func TestTheFloorIsNeverEmptiedBeforeItIsWritten(t *testing.T) {
	d := floorDir(t)
	p := filepath.Join(d, File)
	// A floor file with a stale, longer tail ends up as exactly the new text.
	if err := os.WriteFile(p, []byte("0000000000000100\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var steps []string
	note := func(step string, fd int) {
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil || st.Size == 0 {
			t.Errorf("after %s the file is empty (%v)", step, err)
		}
		steps = append(steps, step)
	}
	oldW, oldT := pwrite, ftruncate
	t.Cleanup(func() { pwrite, ftruncate = oldW, oldT })
	pwrite = func(fd int, b []byte, off int64) (int, error) {
		n, err := oldW(fd, b, off)
		note("write", fd)
		return n, err
	}
	ftruncate = func(fd int, size int64) error {
		err := oldT(fd, size)
		note("cut", fd)
		return err
	}
	if _, err := Apply(d, 250); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(steps, []string{"write", "cut"}) {
		t.Errorf("steps %v", steps)
	}
	if b, _ := os.ReadFile(p); string(b) != "00000250\n" {
		t.Errorf("file %q", b)
	}
}
