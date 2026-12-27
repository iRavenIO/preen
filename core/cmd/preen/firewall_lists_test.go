//go:build preentest

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/firewall"
)

func listFileOf(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ads.txt")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFirewallListCommands(t *testing.T) {
	fwWorld(t)
	fwSave(t, fwOneRule())
	root := opts{root: true}
	file := listFileOf(t, "0.0.0.0 ads.example\nbücher.de\nü_x.example\n")

	dry := runCmd(t, root, "firewall", "list", "import", file)
	if dry.code != exitOK || !strings.Contains(dry.stdout, `Would add the block list "ads": 2 names, 1 lines skipped.`) ||
		!strings.Contains(dry.stdout, "ü_x.example") {
		t.Fatalf("dry import: %d %q %q", dry.code, dry.stdout, dry.err)
	}
	if _, err := os.Lstat(fwListsDir()); !os.IsNotExist(err) {
		t.Fatal("a dry run wrote a list")
	}
	if r := runCmd(t, root, "firewall", "list", "import", file, "--apply"); r.code != exitOK {
		t.Fatalf("import: %d %q", r.code, r.err)
	}
	own, _ := firewall.OwnLists(fwListsDir())
	if len(own) != 1 || own[0].Name != "ads" || len(own[0].Domains) != 2 {
		t.Fatalf("own lists %+v", own)
	}
	id := own[0].ID

	if r := runCmd(t, root, "firewall", "list", "off", id); r.code != exitOK || !fwLoaded(t).ListOn(id) {
		t.Fatalf("a dry off changed the file: %d %q", r.code, r.err)
	}
	if r := runCmd(t, root, "firewall", "list", "off", id, "--apply"); r.code != exitOK || fwLoaded(t).ListOn(id) {
		t.Fatalf("off: %d %q", r.code, r.err)
	}
	if r := runCmd(t, root, "firewall", "list", "show"); r.code != exitOK || !strings.Contains(r.stdout, `your block list "ads"): off`) {
		t.Fatalf("show: %d %q %q", r.code, r.stdout, r.err)
	}
	if r := runCmd(t, root, "firewall", "list", "remove", id); r.code != exitOK {
		t.Fatalf("dry remove: %d %q", r.code, r.err)
	}
	if own, _ := firewall.OwnLists(fwListsDir()); len(own) != 1 {
		t.Fatal("a dry remove removed")
	}
	if r := runCmd(t, root, "firewall", "list", "remove", id, "--apply"); r.code != exitOK {
		t.Fatalf("remove: %d %q", r.code, r.err)
	}
	if own, _ := firewall.OwnLists(fwListsDir()); len(own) != 0 {
		t.Fatal("still there")
	}
	if _, has := fwLoaded(t).Lists[id]; has {
		t.Fatal("the rule file still names it")
	}
}

func TestFirewallListRefusals(t *testing.T) {
	fwWorld(t)
	fwSave(t, fwOneRule())
	file := listFileOf(t, "ads.example\n")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		root bool
		want string
	}{
		{[]string{"import", file, "--apply"}, false, "needs root"},
		{[]string{"remove", "malware", "--apply"}, false, "needs root"},
		{[]string{"off", "malware", "--apply"}, false, "needs root"},
		{[]string{"show"}, false, "needs root"},
		{[]string{"import", link, "--apply"}, true, "is a link"},
		{[]string{"import", t.TempDir(), "--apply"}, true, "not a plain file"},
		{[]string{"import", listFileOf(t, "# nothing\n"), "--apply"}, true, "holds no name"},
		{[]string{"import", file, "--action", "drop", "--apply"}, true, "not block or allow"},
		{[]string{"remove", "malware", "--apply"}, true, "only your own lists"},
		{[]string{"remove", "u-000000000000", "--apply"}, true, "no list has the id"},
		{[]string{"off", "nothing", "--apply"}, true, "no list has the id"},
	} {
		r := runCmd(t, opts{root: c.root}, append([]string{"firewall", "list"}, c.args...)...)
		if r.code != exitUsage || !strings.Contains(r.err, c.want) {
			t.Errorf("%v: %d %q", c.args, r.code, r.err)
		}
	}
	if own, _ := firewall.OwnLists(fwListsDir()); len(own) != 0 || len(fwLoaded(t).Lists) != 1 {
		t.Error("a refused command changed something")
	}
}
