//go:build preentest

package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func agentHome(t *testing.T) (home, agents string) {
	t.Helper()
	home = t.TempDir()
	t.Cleanup(SetRootForTest(home))
	agents = home + "/Library/LaunchAgents"
	mk(t, agents)
	return home, agents
}

// The one shape: a regular file directly in the folder, named *.plist, not a
// link, one hard link. Mutation caught: the name rule or the walk dropped.
func TestCheckLaunchAgentAllowedShapes(t *testing.T) {
	_, agents := agentHome(t)
	for _, n := range []string{"com.kousha.backup.plist", "backup.plist", "my agent.plist", "a.b.c.d.e.plist", "COM.Example.plist", "x_y-z.plist", "com.applesauce.x.plist", "com.example.apple.plist", "ümlaut.plist"} {
		writeFile(t, agents+"/"+n)
		if v := CheckLaunchAgent(agents + "/" + n); !v.Allowed || v.Reason != ReasonNone {
			t.Errorf("CheckLaunchAgent(%q) = %+v, want allowed", n, v)
		}
	}
}

// The home behind a link: the written and the resolved spelling both pass.
func TestCheckLaunchAgentResolvedHome(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "realhome")
	mk(t, real+"/Library/LaunchAgents")
	writeFile(t, real+"/Library/LaunchAgents/com.x.y.plist")
	linked := filepath.Join(base, "linkedhome")
	if err := os.Symlink(real, linked); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetRootForTest(linked))
	res, _ := filepath.EvalSymlinks(real)
	for _, p := range []string{linked + "/Library/LaunchAgents/com.x.y.plist", res + "/Library/LaunchAgents/com.x.y.plist"} {
		if v := CheckLaunchAgent(p); !v.Allowed {
			t.Errorf("CheckLaunchAgent(%q) = %+v, want allowed", p, v)
		}
	}
	if res != real {
		if v := CheckLaunchAgent(real + "/Library/LaunchAgents/com.x.y.plist"); v.Allowed {
			t.Errorf("unrelated spelling allowed: %+v", v)
		}
	}
}

func TestCheckLaunchAgentRefusals(t *testing.T) {
	home, agents := agentHome(t)
	elsewhere := t.TempDir()
	mk(t, agents+"/dir.plist", agents+"/Sub/Deep", home+"/Documents", elsewhere, home+"/Library/Preferences")
	writeFile(t, agents+"/target.plist")
	writeFile(t, agents+"/.hidden.plist")
	writeFile(t, agents+"/X.PLIST")
	writeFile(t, agents+"/x.Plist")
	writeFile(t, agents+"/noext")
	writeFile(t, agents+"/x.plist.bak")
	writeFile(t, agents+"/.plist")
	writeFile(t, agents+"/com.apple.thing.plist")
	writeFile(t, agents+"/COM.APPLE.thing.plist")
	writeFile(t, agents+"/x.com.apple.y.plist")
	writeFile(t, agents+"/Sub/in.plist")
	writeFile(t, home+"/Documents/x.plist")
	writeFile(t, home+"/Library/x.plist")
	writeFile(t, home+"/Library/Preferences/x.plist")
	writeFile(t, elsewhere+"/x.plist")
	if err := os.Symlink(agents+"/target.plist", agents+"/link.plist"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(agents+"/nowhere.plist", agents+"/dangling.plist"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere+"/x.plist", agents+"/out.plist"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(agents+"/dir.plist", agents+"/linkdir.plist"); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(agents+"/target.plist", agents+"/hard.plist"); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		path   string
		reason Reason
	}{
		{"folder named x.plist", agents + "/dir.plist", ReasonNotRegular},
		{"link named so", agents + "/link.plist", ReasonLaunchAgentLink},
		{"link to a folder", agents + "/linkdir.plist", ReasonLaunchAgentLink},
		{"dangling link", agents + "/dangling.plist", ReasonLaunchAgentLink},
		{"link out of the home", agents + "/out.plist", ReasonLaunchAgentLink},
		{"hard linked file", agents + "/hard.plist", ReasonLaunchAgentLink},
		{"the other name of the hard link", agents + "/target.plist", ReasonLaunchAgentLink},
		{"hidden", agents + "/.hidden.plist", ReasonLaunchAgentShape},
		{"upper case suffix", agents + "/X.PLIST", ReasonLaunchAgentShape},
		{"mixed case suffix", agents + "/x.Plist", ReasonLaunchAgentShape},
		{"no suffix", agents + "/noext", ReasonLaunchAgentShape},
		{"suffix not last", agents + "/x.plist.bak", ReasonLaunchAgentShape},
		{"only the suffix", agents + "/.plist", ReasonLaunchAgentShape},
		{"apple", agents + "/com.apple.thing.plist", ReasonLaunchAgentShape},
		{"apple, upper case", agents + "/COM.APPLE.thing.plist", ReasonLaunchAgentShape},
		{"apple, deeper in the name", agents + "/x.com.apple.y.plist", ReasonLaunchAgentShape},
		{"deeper", agents + "/Sub/in.plist", ReasonLaunchAgentShape},
		{"newline", agents + "/a\nb.plist", ReasonLaunchAgentShape},
		{"tab", agents + "/a\tb.plist", ReasonLaunchAgentShape},
		{"escape", agents + "/a\x1b[31mb.plist", ReasonLaunchAgentShape},
		{"del", agents + "/a\x7fb.plist", ReasonLaunchAgentShape},
		{"invalid UTF-8", agents + "/a\xffb.plist", ReasonLaunchAgentShape},
		{"NUL", agents + "/x.plist\x00", ReasonUnresolvable},
		{"another folder of the home", home + "/Documents/x.plist", ReasonLaunchAgentShape},
		{"Library itself", home + "/Library/x.plist", ReasonLaunchAgentShape},
		{"the preferences folder", home + "/Library/Preferences/x.plist", ReasonLaunchAgentShape},
		{"outside the home", elsewhere + "/x.plist", ReasonLaunchAgentShape},
		{"the folder itself", agents, ReasonLaunchAgentShape},
		{"the folder with a slash", agents + "/", ReasonUnresolvable},
		{"the home", home, ReasonLaunchAgentShape},
		{"missing file", agents + "/com.missing.plist", ReasonGone},
		{"folder case differs", home + "/library/launchagents/x.plist", ReasonLaunchAgentShape},
		{"relative", "Library/LaunchAgents/x.plist", ReasonNotAbsolute},
		{"tilde", "~/Library/LaunchAgents/x.plist", ReasonNotAbsolute},
		{"empty", "", ReasonNotAbsolute},
		{"dot dot", agents + "/../LaunchAgents/target.plist", ReasonUnresolvable},
	}
	for _, c := range cases {
		if v := CheckLaunchAgent(c.path); v.Allowed || v.Reason != c.reason {
			t.Errorf("%s: CheckLaunchAgent(%q) = %+v, want reason %q", c.name, c.path, v, c.reason)
		}
	}
}

// The folder of the agents as a link, and the Library folder as a link.
func TestCheckLaunchAgentRefusesLinkedFolders(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(SetRootForTest(home))
	other := t.TempDir()
	mk(t, other+"/real", home+"/Library")
	writeFile(t, other+"/real/x.plist")
	if err := os.Symlink(other+"/real", home+"/Library/LaunchAgents"); err != nil {
		t.Fatal(err)
	}
	if v := CheckLaunchAgent(home + "/Library/LaunchAgents/x.plist"); v.Allowed || v.Reason != ReasonLaunchAgentLink {
		t.Errorf("linked agents folder: %+v", v)
	}
}

// A path that the ordinary check refuses for another reason stays refused:
// the narrow check adds one allowance and lifts nothing. Here the home lies
// inside a photo library bundle, which the ordinary check refuses by name.
// Mutation caught: the final call of the ordinary check dropped.
func TestCheckLaunchAgentKeepsTheOtherProtections(t *testing.T) {
	home := filepath.Join(t.TempDir(), "x.photoslibrary", "home")
	mk(t, home+"/Library/LaunchAgents")
	t.Cleanup(SetRootForTest(home))
	writeFile(t, home+"/Library/LaunchAgents/com.x.y.plist")
	if v := Check(home + "/Library/LaunchAgents/com.x.y.plist"); v.Allowed {
		t.Fatalf("setup: the ordinary check allows it: %+v", v)
	}
	if v := CheckLaunchAgent(home + "/Library/LaunchAgents/com.x.y.plist"); v.Allowed {
		t.Errorf("allowed although the ordinary check refuses: %+v", v)
	}
}

// The general checks are not changed by the narrow one: the folder itself is
// still root protected, whatever CheckLaunchAgent was asked before, and the
// verdict for any path in the folder is the same before and after.
// Mutation caught: a lifted or edited entry of the protected lists.
func TestGeneralChecksUnchangedByCheckLaunchAgent(t *testing.T) {
	home, agents := agentHome(t)
	writeFile(t, agents+"/com.x.y.plist")
	paths := []string{agents, home + "/Library", agents + "/com.x.y.plist", agents + "/missing.plist"}
	type pair struct{ check, resolved Verdict }
	read := func() map[string]pair {
		out := map[string]pair{}
		c := newCheckerMust(t)
		for _, p := range paths {
			if v, w := Check(p), c.CheckResolved(p); true {
				out[p] = pair{v, w}
			}
		}
		return out
	}
	before := read()
	for i := 0; i < 3; i++ {
		CheckLaunchAgent(agents + "/com.x.y.plist")
		CheckLaunchAgent(agents)
	}
	after := read()
	for p, b := range before {
		if after[p] != b {
			t.Errorf("%s: verdict changed from %+v to %+v", p, b, after[p])
		}
	}
	if v := Check(agents); v.Allowed || v.Reason != ReasonRootEqual || v.Protected != "~/Library/LaunchAgents" {
		t.Errorf("the folder itself: %+v", v)
	}
	if v := Check(home + "/Library"); v.Allowed {
		t.Errorf("the Library folder: %+v", v)
	}
	// The checker's own lists still hold the entry.
	found := false
	for _, e := range newCheckerMust(t).root {
		if e.name == launchAgentsFolder {
			found = true
		}
	}
	if !found {
		t.Error("the folder is no longer on the root-protected list")
	}
}

// The name rule alone.
func TestLaunchAgentName(t *testing.T) {
	for n, want := range map[string]bool{
		"a.plist": true, "com.x.y.plist": true, "my agent.plist": true,
		".plist": false, "": false, "a.PLIST": false, ".a.plist": false, "a/b.plist": false,
		"a\x00.plist": false, "com.apple.x.plist": false, "Com.Apple.x.plist": false, "x.com.apple.plist": false,
	} {
		if got := launchAgentName(n); got != want {
			t.Errorf("launchAgentName(%q) = %v, want %v", n, got, want)
		}
	}
	long := make([]byte, 300)
	for i := range long {
		long[i] = 'a'
	}
	if launchAgentName(string(long) + ".plist") {
		t.Error("a name of more than 255 bytes")
	}
}

// A Library folder that is a link is refused, even when everything below it
// looks right.
// Mutation caught: the walk dropped for the first folder.
func TestCheckLaunchAgentRefusesALinkedLibrary(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(SetRootForTest(home))
	other := t.TempDir()
	mk(t, other+"/Library/LaunchAgents")
	writeFile(t, other+"/Library/LaunchAgents/x.plist")
	if err := os.Symlink(other+"/Library", home+"/Library"); err != nil {
		t.Fatal(err)
	}
	if v := CheckLaunchAgent(home + "/Library/LaunchAgents/x.plist"); v.Allowed || v.Reason != ReasonLaunchAgentLink {
		t.Errorf("linked Library: %+v", v)
	}
}
