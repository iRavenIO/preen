//go:build preentest

package owner

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
)

// fakeRoot makes a fake home and points the packages at it.
func fakeRoot(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(paths.SetRootForTest(dir))
	return dir
}

// put writes a file below the fake root at the listed absolute path.
func put(t *testing.T, root, abs string, mode os.FileMode, body string) string {
	t.Helper()
	p := filepath.Join(root, abs)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil { // the umask must not change it
		t.Fatal(err)
	}
	return p
}

func tool(bins ...string) catalogue.Tool {
	return catalogue.Tool{ID: "fake", Binaries: bins, Timeout: time.Minute}
}

func wantNoBinary(t *testing.T, err error, reason string) {
	t.Helper()
	if !errors.Is(err, ErrNoBinary) {
		t.Fatalf("error %v", err)
	}
	if !strings.Contains(err.Error(), reason) {
		t.Errorf("error %q lacks %q", err, reason)
	}
}

func TestResolveAccepts(t *testing.T) {
	root := fakeRoot(t)
	p := put(t, root, "/opt/x/bin/tool", 0o755, "#!/bin/sh\n")
	b, err := Resolve(tool("/opt/x/bin/tool"))
	if err != nil {
		t.Fatal(err)
	}
	if b.Candidate() != "/opt/x/bin/tool" || b.Resolved() != p || b.Tool() != "fake" {
		t.Errorf("%+v", b)
	}
	if err := os.Symlink("tool", filepath.Join(root, "/opt/x/bin/link")); err != nil {
		t.Fatal(err)
	}
	b, err = Resolve(tool("/opt/x/bin/link"))
	if err != nil || b.Resolved() != p || b.Candidate() != "/opt/x/bin/link" {
		t.Errorf("%+v %v", b, err)
	}
}

func TestResolveEachCheckFailsOnItsOwn(t *testing.T) {
	root := fakeRoot(t)
	put(t, root, "/ok/tool", 0o755, "x")
	if _, err := Resolve(tool("/ok/tool")); err != nil {
		t.Fatalf("the good case fails: %v", err)
	}

	put(t, root, "/noexec/tool", 0o644, "x")
	_, err := Resolve(tool("/noexec/tool"))
	wantNoBinary(t, err, "not executable")

	_, err = Resolve(tool("/missing/tool"))
	wantNoBinary(t, err, "not found")

	put(t, root, "/gw/tool", 0o775, "x")
	_, err = Resolve(tool("/gw/tool"))
	wantNoBinary(t, err, "writable by group or others")

	put(t, root, "/ow/tool", 0o757, "x")
	_, err = Resolve(tool("/ow/tool"))
	wantNoBinary(t, err, "writable by group or others")

	// A symbolic link to a file that fails.
	put(t, root, "/real/bad", 0o775, "x")
	put(t, root, "/links/dir/placeholder", 0o644, "x")
	if err := os.Symlink(filepath.Join(root, "real/bad"), filepath.Join(root, "links/dir/tool")); err != nil {
		t.Fatal(err)
	}
	_, err = Resolve(tool("/links/dir/tool"))
	wantNoBinary(t, err, "writable by group or others")

	// A symbolic link to a folder: the files below it are judged where they really are.
	put(t, root, "/ok2/tool", 0o755, "x")
	if err := os.Chmod(filepath.Join(root, "ok2"), 0o757); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "ok2"), filepath.Join(root, "via")); err != nil {
		t.Fatal(err)
	}
	_, err = Resolve(tool("/via/tool"))
	wantNoBinary(t, err, "writable by others")

	// A folder that is a link to a file, a dangling link, a folder as the binary.
	if err := os.Symlink("nowhere", filepath.Join(root, "dangling")); err != nil {
		t.Fatal(err)
	}
	_, err = Resolve(tool("/dangling"))
	wantNoBinary(t, err, "not found")
	if err := os.Mkdir(filepath.Join(root, "adir"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = Resolve(tool("/adir"))
	wantNoBinary(t, err, "not a regular file")
}

func TestResolveFolderChecks(t *testing.T) {
	root := fakeRoot(t)

	put(t, root, "/ow/bin/tool", 0o755, "x")
	if err := os.Chmod(filepath.Join(root, "ow/bin"), 0o757); err != nil {
		t.Fatal(err)
	}
	_, err := Resolve(tool("/ow/bin/tool"))
	wantNoBinary(t, err, "writable by others")

	// A higher folder counts too.
	put(t, root, "/up/a/b/tool", 0o755, "x")
	if err := os.Chmod(filepath.Join(root, "up"), 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	_, err = Resolve(tool("/up/a/b/tool"))
	wantNoBinary(t, err, "writable by others")

	// Group-writable with a group that is neither wheel nor admin: the folders
	// made here belong to the user's own group.
	u, uerr := user.Current()
	if uerr != nil {
		t.Skip(uerr)
	}
	if u.Gid == "0" || u.Gid == "80" {
		t.Skip("the user's group is wheel or admin")
	}
	put(t, root, "/gdir/tool", 0o755, "x")
	if err := os.Chmod(filepath.Join(root, "gdir"), 0o775); err != nil {
		t.Fatal(err)
	}
	_, err = Resolve(tool("/gdir/tool"))
	wantNoBinary(t, err, "writable by group")
}

func TestResolveWrongOwner(t *testing.T) {
	root := fakeRoot(t)
	put(t, root, "/o/tool", 0o755, "x")
	if _, err := Resolve(tool("/o/tool")); err != nil {
		t.Fatal(err)
	}
	// With another user as "me", the file and the test folders are not ours.
	defer SetUIDForTest(uint32(os.Getuid()) + 1000)()
	_, err := Resolve(tool("/o/tool"))
	wantNoBinary(t, err, "owned by user")
}

func TestResolveFirstPassingCandidateWins(t *testing.T) {
	root := fakeRoot(t)
	put(t, root, "/a/tool", 0o775, "x") // fails
	second := put(t, root, "/b/tool", 0o755, "x")
	put(t, root, "/c/tool", 0o755, "x")
	b, err := Resolve(tool("/missing/tool", "/a/tool", "/b/tool", "/c/tool"))
	if err != nil || b.Candidate() != "/b/tool" || b.Resolved() != second {
		t.Errorf("%+v %v", b, err)
	}
	_, err = Resolve(tool("/missing/tool", "/a/tool"))
	wantNoBinary(t, err, "/missing/tool: not found")
	if !strings.Contains(err.Error(), "/a/tool: writable") {
		t.Errorf("not every candidate is listed: %v", err)
	}
}

func TestResolveRefusesOddCandidates(t *testing.T) {
	root := fakeRoot(t)
	put(t, root, "/x/tool", 0o755, "x")
	for _, c := range []string{"tool", "x/tool", "/x/../x/tool", "/x//tool", "/x/tool/", "/", "", "./tool"} {
		_, err := Resolve(tool(c))
		wantNoBinary(t, err, "not a clean absolute path")
	}
	if _, err := Resolve(tool()); !errors.Is(err, ErrNoBinary) {
		t.Errorf("no candidates: %v", err)
	}
}

// With no test root set, a test build cannot find a real tool at all.
func TestResolveWithoutRootFailsClosed(t *testing.T) {
	_, err := Resolve(tool("/usr/bin/true", "/bin/ls"))
	wantNoBinary(t, err, "cannot be looked up")
}

func TestEnvIsExactlyTheListedKeys(t *testing.T) {
	root := fakeRoot(t)
	t.Setenv("PREEN_LEAK", "x")
	t.Setenv("PATH", "/evil")
	t.Setenv("TMPDIR", "/evil/tmp")
	t.Setenv("LANG", "xx")
	tl := tool("/x")
	tl.Env = map[string]string{"ZED": "1", "ALPHA": "a b", "EMPTY": ""}
	env, err := Env(tl)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	var keys []string
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			t.Fatalf("malformed %q", kv)
		}
		if _, dup := m[k]; dup {
			t.Errorf("%s twice", k)
		}
		m[k] = v
		keys = append(keys, k)
	}
	sort.Strings(keys)
	want := "ALPHA EMPTY HOME LANG LOGNAME PATH TMPDIR USER ZED"
	if strings.Join(keys, " ") != want {
		t.Errorf("keys %v", keys)
	}
	u, _ := user.Current()
	if m["HOME"] != root || m["PATH"] != "/usr/bin:/bin" || m["LANG"] != "C" || m["USER"] != u.Username ||
		m["LOGNAME"] != u.Username || m["TMPDIR"] == "/evil/tmp" || !filepath.IsAbs(m["TMPDIR"]) || strings.HasSuffix(m["TMPDIR"], "/") || m["ALPHA"] != "a b" || m["ZED"] != "1" {
		t.Errorf("values %v", m)
	}
}

func TestEnvWithoutRootFails(t *testing.T) {
	if _, err := Env(tool("/x")); err == nil {
		t.Error("an environment was built with no home")
	}
}

// fake writes a tool that prints a recorded output and logs its argv.
func fake(t *testing.T, root, abs, recordedName string, exit int) {
	t.Helper()
	data := recorded(t, recordedName)
	dir := t.TempDir()
	rec := filepath.Join(dir, recordedName)
	if err := os.WriteFile(rec, data, 0o644); err != nil {
		t.Fatal(err)
	}
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$FAKE_LOG\"\n/bin/cat '" + rec + "'\nexit " + strconv.Itoa(exit) + "\n"
	put(t, root, abs, 0o755, body)
}

func logged(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("the fake tool did not run: %v", err)
	}
	return string(b)
}

func TestListSimctlDevicesThroughAFakeTool(t *testing.T) {
	root := fakeRoot(t)
	fake(t, root, "/usr/bin/xcrun", "simctl-devices.json", 0)
	logp := filepath.Join(t.TempDir(), "argv")
	x := builtinTool(t, "xcrun")
	x.Env = map[string]string{"FAKE_LOG": logp}
	recs, err := List(context.Background(), x, "devices")
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Fields["name"] != "Test iPhone" {
		t.Errorf("%+v", recs)
	}
	if got := logged(t, logp); got != "--no-cache\nsimctl\nlist\n-j\ndevices\n" {
		t.Errorf("argv %q", got)
	}
}

func TestListRuntimesAndOllamaThroughFakeTools(t *testing.T) {
	root := fakeRoot(t)
	fake(t, root, "/usr/bin/xcrun", "simctl-runtime-list.json", 0)
	fake(t, root, "/Applications/Ollama.app/Contents/Resources/ollama", "ollama-list.txt", 0)
	logp := filepath.Join(t.TempDir(), "argv")
	x := builtinTool(t, "xcrun")
	x.Env = map[string]string{"FAKE_LOG": logp}
	recs, err := List(context.Background(), x, "runtimes")
	if err != nil || len(recs) == 0 || recs[0].Path == "" {
		t.Fatalf("%v %+v", err, recs)
	}
	if got := logged(t, logp); got != "--no-cache\nsimctl\nruntime\nlist\n-j\n" {
		t.Errorf("argv %q", got)
	}
	o := builtinTool(t, "ollama")
	o.Env = map[string]string{"FAKE_LOG": logp}
	recs, err = List(context.Background(), o, "models")
	if err != nil || len(recs) != 2 || recs[1].Fields["name"] != "nomic-embed-text:latest" {
		t.Fatalf("%v %+v", err, recs)
	}
	if got := logged(t, logp); got != "list\n" {
		t.Errorf("argv %q", got)
	}
	if _, err := List(context.Background(), o, "nope"); err == nil {
		t.Error("an unknown list was run")
	}
}

func TestListFailuresAreErrors(t *testing.T) {
	root := fakeRoot(t)
	logp := filepath.Join(t.TempDir(), "argv")
	x := builtinTool(t, "xcrun")
	x.Env = map[string]string{"FAKE_LOG": logp}

	fake(t, root, "/usr/bin/xcrun", "simctl-devices.json", 2) // non-zero exit
	if _, err := List(context.Background(), x, "devices"); err == nil || !strings.Contains(err.Error(), "exit status 2") {
		t.Errorf("non-zero exit: %v", err)
	}
	fake(t, root, "/usr/bin/xcrun", "ollama-list.txt", 0) // not JSON
	if _, err := List(context.Background(), x, "devices"); err == nil {
		t.Error("malformed output accepted")
	}
	put(t, root, "/usr/bin/xcrun", 0o755, "#!/bin/sh\nsleep 300\n") // timeout
	x.Timeout = 300 * time.Millisecond
	if _, err := List(context.Background(), x, "devices"); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("timeout: %v", err)
	}
	put(t, root, "/usr/bin/xcrun", 0o755, "#!/bin/sh\nhead -c 9000000 /dev/zero | tr '\\0' ' '\n") // too long
	x.Timeout = time.Minute
	if _, err := List(context.Background(), x, "devices"); err == nil || !strings.Contains(err.Error(), "longer than") {
		t.Errorf("long output: %v", err)
	}
	if err := os.Remove(filepath.Join(root, "usr/bin/xcrun")); err != nil { // no binary
		t.Fatal(err)
	}
	if _, err := List(context.Background(), x, "devices"); !errors.Is(err, ErrNoBinary) {
		t.Errorf("missing tool: %v", err)
	}
}

func TestLocateLineAndJSON(t *testing.T) {
	root := fakeRoot(t)
	put(t, root, "/opt/homebrew/bin/go", 0o755, "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$FAKE_LOG\"\necho '  "+root+"/go/pkg/mod  '\n")
	logp := filepath.Join(t.TempDir(), "argv")
	g := builtinTool(t, "go")
	g.Env = map[string]string{"FAKE_LOG": logp}
	got, err := Locate(context.Background(), g)
	if err != nil || len(got) != 1 || got[0] != root+"/go/pkg/mod" {
		t.Fatalf("%v %v", got, err)
	}
	if a := logged(t, logp); a != "env\nGOMODCACHE\n" {
		t.Errorf("argv %q", a)
	}

	put(t, root, "/opt/homebrew/bin/go", 0o755, "#!/bin/sh\necho '{\"dirs\":{\"mod\":\""+root+"/a/b\"}}'\n")
	g.Locate = &catalogue.Locate{Args: []string{"x"}, Parse: catalogue.ParseJSON, Field: "dirs.mod"}
	got, err = Locate(context.Background(), g)
	if err != nil || len(got) != 1 || got[0] != root+"/a/b" {
		t.Fatalf("json %v %v", got, err)
	}

	for name, body := range map[string]string{
		"relative":  "echo rel/path",
		"empty":     "true",
		"non-zero":  "echo /a/b; exit 1",
		"two lines": "echo /a/b; echo c",
	} {
		put(t, root, "/opt/homebrew/bin/go", 0o755, "#!/bin/sh\n"+body+"\n")
		g.Locate = &catalogue.Locate{Args: []string{"x"}, Parse: catalogue.ParseLine}
		if got, err := Locate(context.Background(), g); err == nil {
			t.Errorf("%s: accepted %v", name, got)
		}
	}
	g.Locate = nil
	if _, err := Locate(context.Background(), g); err == nil {
		t.Error("a tool without locate was run")
	}
}

func TestLocateTimeout(t *testing.T) {
	root := fakeRoot(t)
	put(t, root, "/opt/homebrew/bin/go", 0o755, "#!/bin/sh\nsleep 300\n")
	g := builtinTool(t, "go")
	g.Timeout = 300 * time.Millisecond
	if _, err := Locate(context.Background(), g); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("%v", err)
	}
}

func TestEnvRefusesReservedAndLoaderKeys(t *testing.T) {
	fakeRoot(t)
	for _, k := range []string{"HOME", "USER", "LOGNAME", "TMPDIR", "PATH", "LANG", "DYLD_INSERT_LIBRARIES", "DYLD_X", "LD_PRELOAD", "LD_X"} {
		tl := tool("/x")
		tl.Env = map[string]string{k: "v"}
		if env, err := Env(tl); err == nil {
			t.Errorf("%s accepted: %v", k, env)
		}
	}
	tl := tool("/x")
	tl.Env = map[string]string{"GOENV": "off", "LDX": "1"}
	if _, err := Env(tl); err != nil {
		t.Errorf("ordinary keys refused: %v", err)
	}
}

// The temporary folder is the system's own, vetted: owned by the user, 0700.
func TestUserTempDirIsVetted(t *testing.T) {
	p, err := userTempDir()
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(p)
	if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("%s: %v %v", p, fi, err)
	}
	defer SetUIDForTest(uint32(os.Getuid()) + 1000)()
	if _, err := userTempDir(); err == nil {
		t.Error("a temporary folder of another user was accepted")
	}
}

func locateWith(t *testing.T, root, answer string) ([]string, error) {
	t.Helper()
	put(t, root, "/opt/homebrew/bin/go", 0o755, "#!/bin/sh\necho '"+answer+"'\n")
	return Locate(context.Background(), builtinTool(t, "go"))
}

func TestLocateRefusesUnsafeFolders(t *testing.T) {
	root := fakeRoot(t)
	parent := filepath.Dir(root)
	if got, err := locateWith(t, root, root+"/go/pkg/mod"); err != nil || len(got) != 1 {
		t.Fatalf("a folder in the home is refused: %v %v", got, err)
	}
	for name, ans := range map[string]string{
		"root":               "/",
		"home":               root,
		"parent of the home": parent,
		"top folder":         "/" + strings.Split(strings.TrimPrefix(root, "/"), "/")[0],
		"Library":            root + "/Library",
		"protected ssh":      root + "/.ssh",
		"inside protected":   root + "/.ssh/keys",
		"outside the home":   "/opt/elsewhere/mod",
	} {
		if got, err := locateWith(t, root, ans); err == nil {
			t.Errorf("%s: accepted %v", name, got)
		}
	}
}
