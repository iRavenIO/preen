package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

type fakeWeb struct {
	body  string
	err   error
	asked int
}

func (w *fakeWeb) Feed(context.Context, string) ([]byte, error) { return nil, errors.New("not here") }
func (w *fakeWeb) Archive(_ context.Context, _ string, _ int64, to io.Writer, progress func(int64)) error {
	w.asked++
	n, _ := io.WriteString(to, w.body)
	progress(int64(n))
	return w.err
}

func TestFetch(t *testing.T) {
	sum := sha256.Sum256([]byte("package"))
	r := Release{Version: "0.19.0", URL: "https://x", Size: 7, SHA256: hex.EncodeToString(sum[:])}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir, err := Folder(home)
	if err != nil {
		t.Fatal(err)
	}
	s, _, _ := setUp(t)
	files := func() (out []string) {
		l, _ := os.ReadDir(dir)
		for _, e := range l {
			out = append(out, e.Name())
		}
		return out
	}
	fetch := func(w *fakeWeb) (string, error) {
		return Fetch(context.Background(), s.tools(), w, dir, r, team, "0.18.0", func(int64) {})
	}

	// What does not arrive whole, or with another sum, leaves nothing.
	if _, err := fetch(&fakeWeb{body: "pack", err: io.ErrUnexpectedEOF}); !errors.Is(err, io.ErrUnexpectedEOF) || len(files()) != 0 {
		t.Fatal(err, files())
	}
	if _, err := fetch(&fakeWeb{body: "pakcage"}); err == nil || len(files()) != 0 {
		t.Fatal(err, files())
	} else if got, _ := ReasonOf(err); got != ReasonContent {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Preen-0.18.5.pkg"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := &fakeWeb{body: "package"}
	for range 2 {
		path, err := fetch(w)
		if err != nil || path != filepath.Join(dir, "Preen-0.19.0.pkg") || len(files()) != 1 {
			t.Fatal(path, err, files())
		}
	}
	if w.asked != 1 {
		t.Fatal("a package that is there was downloaded again")
	}
	// One that was changed since is not taken.
	if err := os.WriteFile(filepath.Join(dir, "Preen-0.19.0.pkg"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := fetch(w); err != nil || w.asked != 2 {
		t.Fatal(err, w.asked)
	}
	// The package holds another version than the source said.
	s.inside = "0.20.0"
	if _, err := fetch(w); err == nil || len(files()) != 0 {
		t.Fatal(err, files())
	}
	r.Version = "0.18.0"
	if _, err := fetch(w); err == nil || w.asked != 2 {
		t.Fatal("an old version was downloaded")
	}
}

func TestFolderRefusesALink(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(home, "Library", "Application Support", "preen")
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(base, "self-update")); err != nil {
		t.Fatal(err)
	}
	if _, err := Folder(home); err == nil {
		t.Fatal("a link was taken")
	}
}
