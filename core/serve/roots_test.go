//go:build preentest

package serve

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rootsTree(home string) {
	for _, d := range []string{"Sites", "Sites/api", "Code", "Documents", ".ssh", "Library/Caches", "Sites/Ed.app/Contents"} {
		os.MkdirAll(filepath.Join(home, d), 0o755)
	}
	os.WriteFile(filepath.Join(home, "file"), []byte("x"), 0o644)
	os.Symlink(filepath.Join(home, "Sites"), filepath.Join(home, "link"))
}

func TestGoldenRoots(t *testing.T) { runGolden(t, "roots", rootsTree) }

func TestRootsAddListRemove(t *testing.T) {
	home := fakeHome(t)
	rootsTree(home)
	c := start(t, testServer(&fakeEngine{store: openStore(t)}))
	c.hello()
	ask := func(id, op, module, path string) event {
		c.sendJSON(map[string]string{"type": "roots", "request_id": id, "op": op, "module": module, "path": path})
		return c.next()
	}
	paths := func(e event) string {
		var out []string
		for _, p := range e["paths"].([]any) {
			out = append(out, strings.TrimPrefix(p.(string), home))
		}
		return strings.Join(out, ",")
	}
	if e := ask("1", "list", "developer", ""); e.str("type") != "roots" || e.str("module") != "developer" || paths(e) != "" {
		t.Errorf("empty list = %v", e)
	}
	if e := ask("2", "add", "developer", filepath.Join(home, "Sites")); paths(e) != "/Sites" {
		t.Errorf("add = %v", e)
	}
	if e := ask("3", "add", "developer", filepath.Join(home, "Sites")); paths(e) != "/Sites" {
		t.Errorf("add twice = %v", e)
	}
	if e := ask("4", "add", "developer", filepath.Join(home, "Code")); paths(e) != "/Code,/Sites" {
		t.Errorf("second add = %v", e)
	}
	if e := ask("5", "list", "other", ""); paths(e) != "" {
		t.Errorf("another module = %v", e)
	}
	if e := ask("6", "remove", "developer", filepath.Join(home, "Sites")); paths(e) != "/Code" {
		t.Errorf("remove = %v", e)
	}
	if e := ask("7", "remove", "developer", filepath.Join(home, "Never")); paths(e) != "/Code" {
		t.Errorf("remove of absent = %v", e)
	}
	// The ignore list is a different list.
	c.sendJSON(map[string]string{"type": "ignore", "request_id": "8", "op": "list", "module": "developer"})
	if e := c.next(); e.str("type") != "ignore" || len(e["paths"].([]any)) != 0 {
		t.Errorf("ignore list = %v", e)
	}
	for id, p := range map[string]string{"9": "relative", "10": filepath.Join(home, "Missing"), "11": "/tmp",
		"12": filepath.Join(home, "file"), "13": filepath.Join(home, "link"), "14": filepath.Join(home, ".ssh"), "18": filepath.Join(home, "Library", "Caches"), "19": filepath.Join(home, "Sites", "Ed.app", "Contents")} {
		if e := ask(id, "add", "developer", p); e.str("type") != "error" || e.str("code") != "bad-request" || e.str("request_id") != id {
			t.Errorf("add %q = %v", p, e)
		}
	}
	if e := ask("15", "frob", "developer", home); e.str("code") != "bad-request" {
		t.Errorf("unknown op = %v", e)
	}
	c.send(`{"type":"roots","request_id":"16","op":"list"}`)
	c.expectError("16", "bad-request")
	if e := ask("17", "list", "developer", ""); paths(e) != "/Code" {
		t.Errorf("refused folders changed the list: %v", e)
	}
	c.finish()
}

func TestRootsDamagedFileIsAFailureNotABadRequest(t *testing.T) {
	home := fakeHome(t)
	rootsTree(home)
	st := openStore(t)
	dir := filepath.Dir(st.LogPath())
	if err := os.WriteFile(filepath.Join(dir, "roots.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := start(t, testServer(&fakeEngine{store: st}))
	c.hello()
	c.send(`{"type":"roots","request_id":"1","op":"list","module":"developer"}`)
	c.expectError("1", "roots-failed")
	c.finish()
}
