//go:build preentest

package serve

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/iRavenIO/preen/core/datafile"
)

func TestDataClearOnlyEmptiesItsOwnFolder(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prev := dataPlaces
	dataPlaces = func(string) datafile.Places {
		return datafile.Places{Slot: filepath.Join(root, "Preen", "data")}
	}
	t.Cleanup(func() { dataPlaces = prev })
	incoming := filepath.Join(root, "Preen", "incoming")
	outside := filepath.Join(root, "outside")
	for _, dir := range []string{incoming, outside, filepath.Join(incoming, "folder")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	kept := filepath.Join(outside, "kept")
	for _, f := range []string{kept, filepath.Join(incoming, "a.pdat"), filepath.Join(incoming, ".beside")} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(kept, filepath.Join(incoming, "link")); err != nil {
		t.Fatal(err)
	}

	c := start(t, netServer(t, &fakeNet{}))
	c.hello()
	c.send(`{"type":"data_clear","request_id":"x","file":"../outside/kept"}`)
	if e := c.next(); e.str("code") != codeBadRequest {
		t.Fatalf("a name was taken: %v", e)
	}
	c.send(`{"type":"data_clear","request_id":"c"}`)
	if e := c.next(); e.str("type") != "data_clear" {
		t.Fatalf("clear: %v", e)
	}
	left, _ := os.ReadDir(incoming)
	if len(left) != 1 || left[0].Name() != "folder" {
		t.Fatalf("left: %v", left)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("the target of a link went: %v", err)
	}

	// What was opened is judged: a folder others can read is refused.
	if err := os.Chmod(incoming, 0o755); err != nil {
		t.Fatal(err)
	}
	if f, err := openIncoming(incoming); err == nil {
		f.Close()
		t.Fatal("an open folder was taken")
	}
	// A file that cannot be removed is said.
	if err := os.WriteFile(filepath.Join(incoming, "stuck"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(incoming, 0o500); err != nil {
		t.Fatal(err)
	}
	c.send(`{"type":"data_clear","request_id":"s"}`)
	if e := c.next(); e.str("code") != codeDataFailed {
		t.Fatalf("a file that stayed was not said: %v", e)
	}
	if err := os.Chmod(incoming, 0o700); err != nil {
		t.Fatal(err)
	}

	// An incoming folder that is a link is not followed.
	if err := os.RemoveAll(incoming); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, incoming); err != nil {
		t.Fatal(err)
	}
	c.send(`{"type":"data_clear","request_id":"l"}`)
	if e := c.next(); e.str("code") != string(datafile.KindUnsafePlace) {
		t.Fatalf("a link was followed: %v", e)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("a file outside went: %v", err)
	}
}
