package helper

import (
	"errors"
	"os"
	"path/filepath"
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
	st, err := ApplyFloor(d, 100)
	if err != nil || st.Floor != 100 || st.Older {
		t.Fatalf("first run: %+v %v", st, err)
	}
	if got, _ := FloorOf(d); got != 100 {
		t.Errorf("floor %d", got)
	}
	// A newer build raises it.
	if st, err = ApplyFloor(d, 250); err != nil || st.Floor != 250 || st.Older {
		t.Fatalf("newer: %+v %v", st, err)
	}
	// The same build again: nothing changes.
	if st, err = ApplyFloor(d, 250); err != nil || st.Floor != 250 || st.Older {
		t.Fatalf("same: %+v %v", st, err)
	}
	// An older build is Older and does not lower the floor.
	if st, err = ApplyFloor(d, 99); err != nil || st.Floor != 250 || !st.Older {
		t.Fatalf("older: %+v %v", st, err)
	}
	if got, _ := FloorOf(d); got != 250 {
		t.Errorf("floor lowered to %d", got)
	}
	fi, err := os.Stat(filepath.Join(d, FloorFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the file: %v %v", fi, err)
	}
}

func TestForgetFloorLetsAnOlderBuildRun(t *testing.T) {
	d := floorDir(t)
	if _, err := ApplyFloor(d, 500); err != nil {
		t.Fatal(err)
	}
	if err := ForgetFloor(d); err != nil {
		t.Fatal(err)
	}
	if err := ForgetFloor(d); err != nil {
		t.Errorf("forgetting what is not there: %v", err)
	}
	if st, err := ApplyFloor(d, 10); err != nil || st.Older || st.Floor != 10 {
		t.Errorf("after forgetting: %+v %v", st, err)
	}
}

func TestFloorFileThatCannotBeTrusted(t *testing.T) {
	cases := map[string]func(t *testing.T, d string){
		"open to others": func(t *testing.T, d string) {
			os.WriteFile(filepath.Join(d, FloorFile), []byte("00000001\n"), 0o644)
			os.Chmod(filepath.Join(d, FloorFile), 0o644)
		},
		"a link": func(t *testing.T, d string) {
			other := filepath.Join(floorDir(t), "x")
			os.WriteFile(other, []byte("00000001\n"), 0o600)
			os.Symlink(other, filepath.Join(d, FloorFile))
		},
		"a second name": func(t *testing.T, d string) {
			p := filepath.Join(d, FloorFile)
			os.WriteFile(p, []byte("00000001\n"), 0o600)
			os.Link(p, filepath.Join(d, "other"))
		},
		"a folder": func(t *testing.T, d string) { os.Mkdir(filepath.Join(d, FloorFile), 0o700) },
		"not a number": func(t *testing.T, d string) {
			os.WriteFile(filepath.Join(d, FloorFile), []byte("abc\n"), 0o600)
		},
		"too long": func(t *testing.T, d string) {
			os.WriteFile(filepath.Join(d, FloorFile), make([]byte, 200), 0o600)
		},
	}
	for name, setup := range cases {
		d := floorDir(t)
		setup(t, d)
		if _, err := ApplyFloor(d, 5); !errors.Is(err, ErrFloorFile) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The folder itself may not be a link.
	d := floorDir(t)
	l := filepath.Join(floorDir(t), "link")
	os.Symlink(d, l)
	if _, err := ApplyFloor(l, 5); !errors.Is(err, ErrFloorFile) {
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
