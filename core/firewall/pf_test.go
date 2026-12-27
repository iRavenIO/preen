package firewall

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// answer is what the fake pfctl says to one call.
type answer struct {
	stdout, stderr string
	exit           int
	err            error
}

// fakeRunner records every argument list and answers by the first two
// arguments ("-E", "-X", "-a -t", "-a -f", "-a -F"). An unlisted call exits 0.
type fakeRunner struct {
	calls   [][]string
	answers map[string]answer
}

// The two reads of the rules pf has, and what a Mac in order answers to them.
const (
	mainRulesKey   = "-s rules"
	anchorRulesKey = "-a -s"
)

func goodRules(key string) (string, bool) {
	switch key {
	case mainRulesKey:
		return "scrub-anchor \"com.apple/*\" all fragment reassemble\nanchor \"com.apple/*\" all\n", true
	case anchorRulesKey:
		return "block drop out quick on ! lo0 from any to <preen_block_out>\n", true
	}
	return "", false
}

func callKey(args []string) string {
	if len(args) == 2 && args[0] == "-s" && args[1] == "rules" {
		return mainRulesKey
	}
	if len(args) >= 3 && args[0] == "-a" {
		return "-a " + args[2]
	}
	if len(args) > 0 {
		return args[0]
	}
	return ""
}

func (f *fakeRunner) Run(_ context.Context, args []string) (string, string, int, error) {
	f.calls = append(f.calls, append([]string(nil), args...))
	a, ok := f.answers[callKey(args)]
	if !ok && callKey(args) == "-s" {
		return "Status: Enabled for 0 days\n", "", 0, nil
	}
	if out, read := goodRules(callKey(args)); !ok && read {
		return out, "", 0, nil
	}
	if !ok && callKey(args) == "-E" {
		return "", "pf enabled\nToken : 12345678901234\n", 0, nil
	}
	return a.stdout, a.stderr, a.exit, a.err
}

func testOutput() Output {
	return Output{
		Anchor: anchorHead + "block drop out quick on ! lo0 proto tcp from any to any port 25\n",
		Tables: map[string][]string{
			TableOut: {"203.0.113.0/24", "!203.0.113.7"},
			TableIn:  {"198.51.100.9"},
		},
	}
}

// setBoot makes the tests see one fixed start of the Mac.
func setBoot(t *testing.T, id string) {
	t.Helper()
	old := bootID
	bootID = func() (string, error) { return id, nil }
	t.Cleanup(func() { bootID = old })
}

func newPF(t *testing.T) (PF, *fakeRunner) {
	t.Helper()
	setBoot(t, "1000")
	r := &fakeRunner{answers: map[string]answer{}}
	return PF{Runner: r, Dir: filepath.Join(t.TempDir(), "firewall")}, r
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestApplyRunsExactArguments(t *testing.T) {
	p, r := newPF(t)
	if err := p.Apply(context.Background(), testOutput()); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"-a", "com.apple/250.Preen", "-t", "preen_block_out", "-T", "replace", "-f", filepath.Join(p.Dir, "preen_block_out.table")},
		{"-a", "com.apple/250.Preen", "-t", "preen_block_in", "-T", "replace", "-f", filepath.Join(p.Dir, "preen_block_in.table")},
		{"-a", "com.apple/250.Preen", "-f", filepath.Join(p.Dir, "anchor.conf")},
		{"-E"},
		{"-s", "rules"},
		{"-a", "com.apple/250.Preen", "-s", "rules"},
	}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls\n got %q\nwant %q", r.calls, want)
	}
	st, err := p.State()
	if err != nil || !st.Loaded || st.Token != "12345678901234" {
		t.Fatalf("state %+v %v", st, err)
	}
}

func TestApplyWritesFilesPrivately(t *testing.T) {
	p, _ := newPF(t)
	if err := p.Apply(context.Background(), testOutput()); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(p.Dir)
	if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("folder %v %v", fi.Mode(), err)
	}
	files := map[string]string{
		"preen_block_out.table": "203.0.113.0/24\n!203.0.113.7\n",
		"preen_block_in.table":  "198.51.100.9\n",
		"anchor.conf":           testOutput().Anchor,
		"token":                 "12345678901234 1000\n",
	}
	for name, want := range files {
		path := filepath.Join(p.Dir, name)
		fi, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v", name, fi.Mode())
		}
		if got := readFile(t, path); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	ents, _ := os.ReadDir(p.Dir)
	if len(ents) != len(files) {
		t.Errorf("the folder holds %d files, want %d (no temporary file left)", len(ents), len(files))
	}
}

func TestApplyKeepsTokenAndDoesNotEnableTwice(t *testing.T) {
	p, r := newPF(t)
	ctx := context.Background()
	if err := p.Apply(ctx, testOutput()); err != nil {
		t.Fatal(err)
	}
	r.calls = nil
	if err := p.Apply(ctx, testOutput()); err != nil {
		t.Fatal(err)
	}
	// The question whether pf is on, two tables, the rules and the two reads of
	// what pf has.
	if len(r.calls) != 6 {
		t.Fatalf("second apply ran %q", r.calls)
	}
	for _, c := range r.calls {
		if c[0] == "-E" {
			t.Fatal("pf was enabled twice")
		}
	}
	if got := readFile(t, filepath.Join(p.Dir, "token")); got != "12345678901234 1000\n" {
		t.Fatalf("token %q", got)
	}
}

func TestApplyReadsTokenFromStderr(t *testing.T) {
	p, r := newPF(t)
	r.answers["-E"] = answer{stdout: "", stderr: "No ALTQ support in kernel\npf enabled\nToken : 42\n"}
	if err := p.Apply(context.Background(), testOutput()); err != nil {
		t.Fatal(err)
	}
	if st, _ := p.State(); st.Token != "42" {
		t.Fatalf("token %q", st.Token)
	}
}

func TestApplyWithoutTokenIsAnError(t *testing.T) {
	p, r := newPF(t)
	r.answers["-E"] = answer{stderr: "pf enabled\n"}
	err := p.Apply(context.Background(), testOutput())
	if err == nil || err.Error() != "pf was turned on but gave no token" {
		t.Fatalf("err %v", err)
	}
	st, serr := p.State()
	if serr != nil || !st.Loaded || st.Token != "" {
		t.Fatalf("state %+v %v: the anchor stays loaded, no token", st, serr)
	}
	// A token that is too long is no token.
	p2, r2 := newPF(t)
	r2.answers["-E"] = answer{stderr: "Token : 123456789012345678901\n"}
	if err := p2.Apply(context.Background(), testOutput()); err == nil {
		t.Fatal("a 21 digit token was taken")
	}
}

func TestApplyStopsAtFirstFailure(t *testing.T) {
	p, r := newPF(t)
	r.answers["-a -t"] = answer{stderr: "pfctl: Table does not exist.\nmore\n", exit: 1}
	err := p.Apply(context.Background(), testOutput())
	if err == nil || err.Error() != "the block table could not be loaded: pfctl: Table does not exist." {
		t.Fatalf("err %v", err)
	}
	if len(r.calls) != 1 {
		t.Fatalf("ran %q after the failure", r.calls)
	}
	// A runner error stops it too.
	p2, r2 := newPF(t)
	r2.answers["-a -t"] = answer{err: errors.New("not started")}
	if err := p2.Apply(context.Background(), testOutput()); err == nil || !strings.HasPrefix(err.Error(), "the block table could not be loaded: not started") {
		t.Fatalf("err %v", err)
	}
	if len(r2.calls) != 1 {
		t.Fatalf("ran %q", r2.calls)
	}
	// A failure of pfctl -E is reported and no token is written.
	p3, r3 := newPF(t)
	r3.answers["-E"] = answer{exit: 1, stderr: "pfctl: denied\n"}
	if err := p3.Apply(context.Background(), testOutput()); err == nil || err.Error() != "pf could not be turned on: pfctl: denied" {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Lstat(filepath.Join(p3.Dir, "token")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("token written: %v", err)
	}
}

func TestApplyAnchorFailureSaysEarlierRulesStay(t *testing.T) {
	p, r := newPF(t)
	r.answers["-a -f"] = answer{stderr: "anchor.conf:3: syntax error\n", exit: 1}
	err := p.Apply(context.Background(), testOutput())
	want := "the rules could not be loaded; the earlier rules still apply: anchor.conf:3: syntax error"
	if err == nil || err.Error() != want {
		t.Fatalf("err %v", err)
	}
	if len(r.calls) != 3 {
		t.Fatalf("ran %q", r.calls)
	}
}

func TestApplyRefusesBadTableEntry(t *testing.T) {
	for _, bad := range []string{"1.2.3.4\npass all", "<x>", "", "!", "!!1.2.3.4", "1.2.3.4 ", "example.com"} {
		p, r := newPF(t)
		out := testOutput()
		out.Tables[TableIn] = []string{"198.51.100.9", bad}
		if err := p.Apply(context.Background(), out); err == nil {
			t.Errorf("%q: accepted", bad)
		}
		if len(r.calls) != 0 {
			t.Errorf("%q: ran %q", bad, r.calls)
		}
		if _, err := os.Lstat(filepath.Join(p.Dir, "preen_block_in.table")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%q: a table was written", bad)
		}
	}
	// An unknown table name is refused too.
	p, r := newPF(t)
	out := testOutput()
	out.Tables["../x"] = []string{"1.2.3.4"}
	if err := p.Apply(context.Background(), out); err == nil || len(r.calls) != 0 {
		t.Errorf("unknown table: %v %q", err, r.calls)
	}
}

func TestApplyRefusesPassLine(t *testing.T) {
	for _, bad := range []string{
		anchorHead + "pass out quick all\n",
		anchorHead + "  pass in all\n",
		anchorHead + "block drop out all\x00\n",
		anchorHead + "block\tdrop out all\n",
		anchorHead + "block drop out all\r\n",
		anchorHead + "block drop out é\n",
		strings.Repeat("block drop out all\n", maxAnchorLines+1),
	} {
		p, r := newPF(t)
		out := testOutput()
		out.Anchor = bad
		if err := p.Apply(context.Background(), out); err == nil {
			t.Errorf("%q: accepted", bad[len(bad)-20:])
		}
		if len(r.calls) != 0 {
			t.Errorf("ran %q", r.calls)
		}
	}
	p, _ := newPF(t)
	out := testOutput()
	out.Anchor = strings.Repeat("block drop out all\n", maxAnchorLines)
	if err := p.Apply(context.Background(), out); err != nil {
		t.Errorf("%d lines refused: %v", maxAnchorLines, err)
	}
}

func TestApplyRefusesSymlinkDir(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "firewall")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{answers: map[string]answer{}}
	p := PF{Runner: r, Dir: link}
	if err := p.Apply(context.Background(), testOutput()); err == nil {
		t.Fatal("a linked folder was taken")
	}
	if len(r.calls) != 0 {
		t.Fatalf("ran %q", r.calls)
	}
	if ents, _ := os.ReadDir(real); len(ents) != 0 {
		t.Fatal("a file was written through the link")
	}
	// A relative or unclean folder is refused, and so is a missing parent.
	for _, d := range []string{"rel/firewall", base + "/x/../firewall", filepath.Join(base, "none", "firewall")} {
		if err := (PF{Runner: r, Dir: d}).Apply(context.Background(), testOutput()); err == nil {
			t.Errorf("%s: taken", d)
		}
	}
	// As root, a folder not owned by root or open to writes is refused.
	old := isRoot
	isRoot = func() bool { return true }
	defer func() { isRoot = old }()
	if os.Geteuid() != 0 {
		if err := (PF{Runner: r, Dir: real}).Apply(context.Background(), testOutput()); err == nil {
			t.Error("a folder not owned by root was taken as root")
		}
	}
	if len(r.calls) != 0 {
		t.Fatalf("ran %q", r.calls)
	}
}

func TestApplyRefusesSymlinkAtFileName(t *testing.T) {
	p, _ := newPF(t)
	if err := os.Mkdir(p.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(p.Dir, "anchor.conf")); err != nil {
		t.Fatal(err)
	}
	if err := p.Apply(context.Background(), testOutput()); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, target); got != "keep" {
		t.Fatalf("the link's target was changed: %q", got)
	}
	fi, err := os.Lstat(filepath.Join(p.Dir, "anchor.conf"))
	if err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("anchor.conf is not a regular file: %v %v", fi.Mode(), err)
	}
}

func TestApplyOffClears(t *testing.T) {
	p, r := newPF(t)
	ctx := context.Background()
	if err := p.Apply(ctx, testOutput()); err != nil {
		t.Fatal(err)
	}
	r.calls = nil
	if err := p.Apply(ctx, Output{Tables: map[string][]string{}}); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"-a", "com.apple/250.Preen", "-F", "all"}, {"-X", "12345678901234"}}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls %q", r.calls)
	}
	if ents, _ := os.ReadDir(p.Dir); len(ents) != 0 {
		t.Fatalf("files left: %v", ents)
	}
}

func TestClearFlushesAndReleasesToken(t *testing.T) {
	p, r := newPF(t)
	ctx := context.Background()
	if err := p.Apply(ctx, testOutput()); err != nil {
		t.Fatal(err)
	}
	r.calls = nil
	if err := p.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"-a", "com.apple/250.Preen", "-F", "all"}, {"-X", "12345678901234"}}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls %q", r.calls)
	}
	st, err := p.State()
	if err != nil || st.Loaded || st.Token != "" {
		t.Fatalf("state %+v %v", st, err)
	}
	if ents, _ := os.ReadDir(p.Dir); len(ents) != 0 {
		t.Fatalf("files left: %v", ents)
	}
}

func TestClearKeepsTokenWhenReleaseFails(t *testing.T) {
	p, r := newPF(t)
	ctx := context.Background()
	if err := p.Apply(ctx, testOutput()); err != nil {
		t.Fatal(err)
	}
	r.answers["-X"] = answer{exit: 1, stderr: "pfctl: bad token\n"}
	err := p.Clear(ctx)
	if err == nil || err.Error() != "pf could not be given back: pfctl: bad token" {
		t.Fatalf("err %v", err)
	}
	if st, _ := p.State(); st.Token != "12345678901234" {
		t.Fatalf("token %q", st.Token)
	}
}

func TestClearWithoutTokenIsFine(t *testing.T) {
	p, r := newPF(t)
	if err := p.Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"-a", "com.apple/250.Preen", "-F", "all"}}; !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls %q", r.calls)
	}
}

func TestABadTokenFileIsRemovedAndNeverPassedOn(t *testing.T) {
	for _, bad := range []string{"12a 1000\n", "123456789012345678901 1000\n", "\n", "7\n", "-1 1000\n", "1 -d\n", "1  1000\n", "1 1000 2\n", "1 1000\n2\n"} {
		for name, run := range map[string]func(PF) error{
			"clear": func(p PF) error { return p.Clear(context.Background()) },
			"apply": func(p PF) error { return p.Apply(context.Background(), testOutput()) },
		} {
			p, r := newPF(t)
			if err := os.Mkdir(p.Dir, 0o700); err != nil {
				t.Fatal(err)
			}
			token := filepath.Join(p.Dir, "token")
			if err := os.WriteFile(token, []byte(bad), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := p.State(); err == nil {
				t.Errorf("%q: State took it", bad)
			}
			if err := run(p); err != nil {
				t.Errorf("%q %s: %v", bad, name, err)
			}
			for _, c := range r.calls {
				if c[0] == "-X" {
					t.Errorf("%q: passed to pfctl as %q", bad, c)
				}
			}
			if b, _ := os.ReadFile(token); string(b) == bad {
				t.Errorf("%q %s: the file stayed", bad, name)
			}
		}
	}
	// A link at the token name is refused.
	p, r := newPF(t)
	os.Mkdir(p.Dir, 0o700)
	tgt := filepath.Join(t.TempDir(), "t")
	os.WriteFile(tgt, []byte("7\n"), 0o600)
	os.Symlink(tgt, filepath.Join(p.Dir, "token"))
	if err := p.Clear(context.Background()); err == nil {
		t.Error("a linked token file was used")
	}
	for _, c := range r.calls {
		if c[0] == "-X" {
			t.Errorf("passed to pfctl as %q", c)
		}
	}
}

func TestErrorTextIsCleaned(t *testing.T) {
	p, r := newPF(t)
	long := strings.Repeat("é", 150) // 300 bytes
	r.answers["-a -t"] = answer{stderr: "\n\x1b[31mbad\x07 ‮table\r\nsecond line " + long, exit: 2}
	err := p.Apply(context.Background(), testOutput())
	if err == nil || err.Error() != "the block table could not be loaded: [31mbad table" {
		t.Fatalf("err %q", err)
	}
	r.answers["-a -t"] = answer{stderr: long, exit: 2}
	err = p.Apply(context.Background(), testOutput())
	d := strings.TrimPrefix(err.Error(), "the block table could not be loaded: ")
	if len(d) > 200 || len(d) < 198 || !strings.HasPrefix(long, d) {
		t.Fatalf("detail is %d bytes: %q", len(d), d)
	}
	r.answers["-a -t"] = answer{exit: 3}
	if err := p.Apply(context.Background(), testOutput()); err == nil || err.Error() != "the block table could not be loaded: pfctl ended with status 3" {
		t.Fatalf("err %v", err)
	}
}

func TestTokenOfEarlierBootIsNotHeld(t *testing.T) {
	p, r := newPF(t)
	ctx := context.Background()
	if err := p.Apply(ctx, testOutput()); err != nil {
		t.Fatal(err)
	}
	setBoot(t, "2000") // the Mac restarted
	if st, err := p.State(); err != nil || st.Token != "" {
		t.Fatalf("state %+v %v", st, err)
	}
	r.calls = nil
	r.answers["-E"] = answer{stderr: "Token : 77\n"}
	if err := p.Apply(ctx, testOutput()); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(r.calls, func(c []string) bool { return c[0] == "-E" }) {
		t.Fatalf("pf was not turned on again after a restart: %q", r.calls)
	}
	if got := readFile(t, filepath.Join(p.Dir, "token")); got != "77 2000\n" {
		t.Fatalf("token %q", got)
	}
	setBoot(t, "3000") // and again
	r.calls = nil
	if err := p.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	for _, c := range r.calls {
		if c[0] == "-X" {
			t.Fatalf("a token of an earlier boot was given to pfctl: %q", c)
		}
	}
	if ents, _ := os.ReadDir(p.Dir); len(ents) != 0 {
		t.Fatalf("files left: %v", ents)
	}
}

func TestApplyKeepsTokenWhenEnableRunEndsInError(t *testing.T) {
	p, r := newPF(t)
	r.answers["-E"] = answer{stderr: "pf enabled\nToken : 55\n", err: errors.New("pfctl ran out of time and was stopped")}
	if err := p.Apply(context.Background(), testOutput()); err == nil {
		t.Fatal("no error")
	}
	if st, _ := p.State(); st.Token != "55" {
		t.Fatalf("the reference was lost: %q", st.Token)
	}
}

// A token that cannot be written keeps pf on: it is held in memory, written
// later and given back by Clear.
func TestApplyKeepsATokenItCannotWrite(t *testing.T) {
	p, r := newPF(t)
	// While pfctl -E runs, a folder with a file in it appears at the token
	// name: the rename over it fails.
	p.Runner = hookRunner{r, func(args []string) {
		if args[0] == "-E" {
			if err := os.MkdirAll(filepath.Join(p.Dir, "token", "x"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}}
	if err := p.Apply(context.Background(), testOutput()); err != nil {
		t.Fatal(err)
	}
	if st, err := p.State(); err != nil || st.Token != "12345678901234" {
		t.Fatalf("the reference was lost: %+v %v", st, err)
	}
	if err := os.RemoveAll(filepath.Join(p.Dir, "token")); err != nil {
		t.Fatal(err)
	}
	p.Persist()
	if st, err := p.fileState(); err != nil || st.Token != "12345678901234" {
		t.Fatalf("not written later: %+v %v", st, err)
	}
	if err := p.Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
	if last := r.calls[len(r.calls)-1]; !reflect.DeepEqual(last, []string{"-X", "12345678901234"}) {
		t.Fatalf("the reference was not given back: %q", r.calls)
	}
}

func TestApplyRefusesEntryWithZoneOrSpace(t *testing.T) {
	for _, bad := range []string{"fe80::1%en0", "fe80::1%a b", "1.2.3.4 5.6.7.8"} {
		p, r := newPF(t)
		out := testOutput()
		out.Tables[TableOut] = []string{bad}
		if err := p.Apply(context.Background(), out); err == nil || len(r.calls) != 0 {
			t.Errorf("%q: err %v, calls %q", bad, err, r.calls)
		}
	}
}

// hookRunner calls before ahead of every run of the runner it wraps.
type hookRunner struct {
	*fakeRunner
	before func(args []string)
}

func (h hookRunner) Run(ctx context.Context, args []string) (string, string, int, error) {
	h.before(args)
	return h.fakeRunner.Run(ctx, args)
}

// The token file stayed after pf gave the token back, or pf was turned off by
// hand: what pf says counts, and it is turned on again.
func TestApplyAsksPfAndNotOnlyTheFile(t *testing.T) {
	setBoot(t, "1000")
	for name, a := range map[string]answer{"off": {stdout: "Status: Disabled\n"}} {
		p, f := newPF(t)
		ctx := context.Background()
		out := testOutput()
		if err := p.Apply(ctx, out); err != nil {
			t.Fatal(err)
		}
		// As a helper that starts again: it has loaded nothing yet.
		p.hold(func(h *pfHeld) { h.loaded = false })
		f.answers = map[string]answer{"-s": a, "-E": {stderr: "Token : 77\n"}}
		f.calls = nil
		if err := p.Apply(ctx, out); err != nil {
			t.Fatal(err)
		}
		if st, err := p.State(); err != nil || st.Token != "77" {
			t.Errorf("%s: %+v %v, calls %v", name, st, err, f.calls)
		}
		p.hold(func(h *pfHeld) { h.loaded = false })
		f.answers = map[string]answer{"-s": a, "-E": {exit: 1}}
		if err := p.Apply(ctx, out); err == nil {
			t.Errorf("%s: a pf that cannot be turned on is no error", name)
		}
		if st, err := p.State(); err != nil || st.Token != "" {
			t.Errorf("%s: the page would say on: %+v %v", name, st, err)
		}
	}
}

// An old boot mark in seconds is another boot; so is an id of another start.
func TestAnOldBootMarkCountsAsAnotherBoot(t *testing.T) {
	setBoot(t, "8A1C3E5D-0000-4000-8000-000000000001")
	p, _ := newPF(t)
	if err := p.checkDir(true); err != nil {
		t.Fatal(err)
	}
	if err := writePF(p, tokenFile, []byte("5 1700000000\n")); err != nil {
		t.Fatal(err)
	}
	if st, err := p.State(); err != nil || st.Token != "" {
		t.Errorf("%+v %v", st, err)
	}
}

// The question alone failed: the token stays, the failure is said, pf is not
// asked for a second reference, and Turn Off gives the first one back.
func TestNoAnswerOfPfKeepsTheToken(t *testing.T) {
	setBoot(t, "1000")
	p, f := newPF(t)
	ctx := context.Background()
	if err := p.Apply(ctx, testOutput()); err != nil {
		t.Fatal(err)
	}
	p.hold(func(h *pfHeld) { h.loaded = false })
	f.answers = map[string]answer{"-s": {exit: 1}}
	f.calls = nil
	if err := p.Apply(ctx, testOutput()); err == nil {
		t.Error("a pf that gives no answer is no error")
	}
	if st, err := p.State(); err != nil || st.Token != "12345678901234" {
		t.Errorf("%+v %v", st, err)
	}
	if err := p.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	var released bool
	for _, c := range f.calls {
		if c[0] == "-E" {
			t.Errorf("a second reference was taken: %v", f.calls)
		}
		released = released || c[0] == "-X" && c[1] == "12345678901234"
	}
	if !released {
		t.Errorf("not given back: %v", f.calls)
	}
}
