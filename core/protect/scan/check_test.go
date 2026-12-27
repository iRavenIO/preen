package scan

import (
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/protect/rules"
)

func (x *fx) checker(o topts) *Checker {
	x.t.Helper()
	c, err := newChecker("1.0.0", o.seams)
	if err != nil {
		x.t.Fatal(err)
	}
	return c
}

func idAt(t testing.TB, disk string) FileID {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Lstat(disk, &st); err != nil {
		t.Fatal(err)
	}
	return FileID{Dev: uint64(int64(st.Dev)), Ino: st.Ino, Size: st.Size, CtimeSec: int64(st.Ctim.Sec), CtimeNsec: int64(st.Ctim.Nsec)}
}

func (x *fx) check(c *Checker, p string, program bool) CheckResult {
	x.t.Helper()
	return c.Check(context.Background(), p, idAt(x.t, x.disk(p)), program)
}

func wantVerdict(t *testing.T, r CheckResult, v CheckVerdict) {
	t.Helper()
	if r.Verdict != v || (v == CheckUnknown) != (r.Why != "") {
		t.Fatalf("got %q (%q), want %q: %+v", r.Verdict, r.Why, v, r)
	}
}

// hookClock runs f the first time the reader asks for the time, which is after
// the file is open and compared, and before its bytes are read.
func hookClock(t *testing.T, f func() time.Time) *int {
	calls := new(int)
	prev := clock
	clock = func() time.Time {
		*calls++
		if *calls == 1 {
			return f()
		}
		return time.Now()
	}
	t.Cleanup(func() { clock = prev })
	return calls
}

func sevRule(id, sev, data string) rules.PreenEntry {
	e := hashRule(id, data)
	e.Severity = sev
	return e
}

func TestCheckVerdicts(t *testing.T) {
	x := newFx(t)
	bad, ads, toy, both := string(macho("bad")), string(macho("ads")), string(macho("toy")), string(macho("both"))
	c := x.checker(x.opts(hashRule("m", bad), sevRule("a", "adware", ads), sevRule("p", "pup", toy),
		sevRule("b1", "pup", both), sevRule("b2", "adware", both), sevRule("b3", "malware", both)))
	for name, w := range map[string]struct {
		data string
		v    CheckVerdict
		rule string
	}{
		"clean": {string(macho("fine")), CheckClean, ""},
		"bad":   {bad, CheckMalware, "m"},
		"ads":   {ads, CheckUnwanted, "a"},
		"toy":   {toy, CheckUnwanted, "p"},
		"both":  {both, CheckMalware, "b3"},
	} {
		p := testHome + "/Downloads/" + name
		x.put(p, []byte(w.data), 0o755)
		r := x.check(c, p, true)
		wantVerdict(t, r, w.v)
		if r.RuleID != w.rule || r.SHA256 != sum([]byte(w.data)) || r.Path != p {
			t.Fatalf("%s: %+v", name, r)
		}
	}
}

func TestCheckProgramIsReadWhateverItsHead(t *testing.T) {
	x := newFx(t)
	const text = "plain text, no magic"
	c := x.checker(x.opts(hashRule("m", text)))
	for _, name := range []string{"Downloads/a.txt", "Downloads/a.zip", "Documents/a"} {
		p := testHome + "/" + name
		x.put(p, []byte(text), 0o644)
		wantVerdict(t, x.check(c, p, true), CheckMalware)
		// The same file as a change follows the skip rules of the scan.
		wantVerdict(t, x.check(c, p, false), CheckClean)
	}
	p := testHome + "/Downloads/a.pkg"
	x.put(p, []byte(text), 0o644)
	wantVerdict(t, x.check(c, p, false), CheckMalware)
}

func TestCheckLinksAreRefused(t *testing.T) {
	x := newFx(t)
	data := macho("bad")
	c := x.checker(x.opts(hashRule("m", string(data))))
	x.put(testHome+"/real/f", data, 0o755)
	x.link(testHome+"/last", x.disk(testHome+"/real/f"))
	x.link(testHome+"/mid", x.disk(testHome+"/real"))
	id := idAt(t, x.disk(testHome+"/real/f"))
	for _, p := range []string{testHome + "/last", testHome + "/mid/f"} {
		wantVerdict(t, c.Check(context.Background(), p, id, true), CheckUnknown)
	}
}

func TestCheckOtherVersionIsNotRead(t *testing.T) {
	x := newFx(t)
	data := macho("bad")
	c := x.checker(x.opts(hashRule("m", string(data))))
	p := testHome + "/f"
	x.put(p, data, 0o755)
	good := idAt(t, x.disk(p))
	for name, change := range map[string]func(*FileID){
		"dev":   func(f *FileID) { f.Dev++ },
		"ino":   func(f *FileID) { f.Ino++ },
		"size":  func(f *FileID) { f.Size++ },
		"sec":   func(f *FileID) { f.CtimeSec++ },
		"nanos": func(f *FileID) { f.CtimeNsec++ },
	} {
		want := good
		change(&want)
		calls := hookClock(t, time.Now)
		r := c.Check(context.Background(), p, want, true)
		wantVerdict(t, r, CheckUnknown)
		if r.Why != "the file changed" || *calls != 0 || r.SHA256 != "" {
			t.Fatalf("%s: read %d, %+v", name, *calls, r)
		}
	}
	wantVerdict(t, c.Check(context.Background(), p, good, true), CheckMalware)
}

func TestCheckHighDeviceNumber(t *testing.T) {
	st := unix.Stat_t{Dev: -5}
	for _, dev := range []uint64{^uint64(4), 0xfffffffb} {
		if !sameFile(&st, FileID{Dev: dev}) {
			t.Errorf("dev %#x refused", dev)
		}
	}
	if sameFile(&st, FileID{Dev: 5}) {
		t.Error("another device taken")
	}
}

func TestCheckFileChangedWhileRead(t *testing.T) {
	x := newFx(t)
	data := macho("bad")
	c := x.checker(x.opts(hashRule("m", string(data))))
	p, other := testHome+"/f", testHome+"/g"
	for name, change := range map[string]func() error{
		"replaced": func() error {
			x.put(other, data, 0o755)
			return os.Rename(x.disk(other), x.disk(p))
		},
		"appended": func() error {
			f, err := os.OpenFile(x.disk(p), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = f.WriteString("more")
			return err
		},
		"same size": func() error {
			time.Sleep(10 * time.Millisecond)
			return os.Chmod(x.disk(p), 0o700)
		},
	} {
		x.put(p, data, 0o755)
		calls := hookClock(t, func() time.Time {
			if err := change(); err != nil {
				t.Error(err)
			}
			return time.Now()
		})
		r := x.check(c, p, true)
		if *calls == 0 || r.Verdict != CheckUnknown || r.Why != "the file changed" {
			t.Fatalf("%s: %+v", name, r)
		}
	}
}

func TestCheckNotAPlainFileDoesNotBlock(t *testing.T) {
	x := newFx(t)
	c := x.checker(x.opts())
	x.dir(testHome + "/d")
	if err := unix.Mkfifo(x.disk(testHome+"/fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{testHome + "/fifo", testHome + "/d", testHome + "/absent"} {
		wantVerdict(t, c.Check(context.Background(), p, FileID{}, true), CheckUnknown)
	}
	sm := x.opts().seams
	sm.Root = ""
	dev, err := newChecker("1.0.0", sm)
	if err != nil {
		t.Fatal(err)
	}
	wantVerdict(t, dev.Check(context.Background(), "/dev/null", idAt(t, "/dev/null"), true), CheckUnknown)
}

func TestCheckRefusedPaths(t *testing.T) {
	x := newFx(t)
	c := x.checker(x.opts())
	x.put(testHome+"/f", macho("x"), 0o755)
	id := idAt(t, x.disk(testHome+"/f"))
	for _, p := range []string{"", "f", "Users/tester/f", testHome + "/./f", testHome + "//f", testHome + "/a/../f",
		testHome + "/f/", testHome + "/f\x00", "/" + strings.Repeat("a/", 600) + "f"} {
		r := c.Check(context.Background(), p, id, true)
		wantVerdict(t, r, CheckUnknown)
		if r.Why != "the path is not one Preen takes" {
			t.Fatalf("%q: %q", p, r.Why)
		}
	}
}

func TestCheckStoppedSlowOrTooLargeIsUnknown(t *testing.T) {
	x := newFx(t)
	data := macho("bad")
	c := x.checker(x.opts(hashRule("m", string(data))))
	p := testHome + "/f"
	x.put(p, data, 0o755)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	wantVerdict(t, c.Check(ctx, p, idAt(t, x.disk(p)), true), CheckUnknown)

	// Longer than the first read, so the reader looks at the time again.
	slow := testHome + "/slow"
	x.put(slow, macho(strings.Repeat("s", 2*sniffBytes)), 0o755)
	hookClock(t, func() time.Time { return time.Now().Add(-2 * PerFileTimeout) })
	wantVerdict(t, x.check(c, slow, true), CheckUnknown)

	// Stopped while the file is read.
	ctx, cancel = context.WithCancel(context.Background())
	x.put(slow, macho(strings.Repeat("c", 2*sniffBytes)), 0o755)
	hookClock(t, func() time.Time { cancel(); return time.Now() })
	wantVerdict(t, c.Check(ctx, slow, idAt(t, x.disk(slow)), true), CheckUnknown)

	big := testHome + "/big"
	x.put(big, data, 0o755)
	if err := os.Truncate(x.disk(big), MaxHashBytes+1); err != nil {
		t.Fatal(err)
	}
	for _, program := range []bool{true, false} {
		wantVerdict(t, x.check(c, big, program), CheckUnknown)
	}
}

func TestCheckLargeFileWithNoHashRuleIsUnknown(t *testing.T) {
	x := newFx(t)
	prev := bigFile
	bigFile = 2
	t.Cleanup(func() { bigFile = prev })
	c := x.checker(x.opts())
	x.put(testHome+"/f", macho("x"), 0o755)
	wantVerdict(t, x.check(c, testHome+"/f", true), CheckUnknown)
}

// A rule that runs out of time hides no malware already found, and leaves
// everything else unknown.
func TestCheckRulesOutOfTime(t *testing.T) {
	if !tagged {
		t.Skip("needs a test XProtect folder")
	}
	x := newFx(t)
	bad, ads := string(macho("bad")), string(macho("ads"))
	c := x.checker(x.opts(hashRule("m", bad), sevRule("a", "adware", ads)))
	c.set.SetBudget(time.Nanosecond)
	for name, w := range map[string]struct {
		data string
		v    CheckVerdict
	}{"bad": {bad, CheckMalware}, "ads": {ads, CheckUnknown}, "fine": {string(macho("fine")), CheckUnknown}} {
		x.put(testHome+"/"+name, []byte(w.data), 0o755)
		wantVerdict(t, x.check(c, testHome+"/"+name, true), w.v)
	}
}

func TestCheckSignatureRulesLeaveAFileClean(t *testing.T) {
	x := newFx(t)
	o := x.opts(rules.PreenEntry{ID: "t", Family: "F", Severity: "malware", Team: "ABCDE12345"})
	o.Signer = func(string, bool) (Sig, error) {
		t.Error("a signature was read")
		return Sig{}, nil
	}
	c := x.checker(o)
	x.put("/Applications/A.app/Contents/MacOS/A", macho("x"), 0o755)
	wantVerdict(t, x.check(c, "/Applications/A.app/Contents/MacOS/A", true), CheckClean)
}

func TestCheckerNeedsSomeRules(t *testing.T) {
	x := newFx(t)
	sm := x.opts().seams
	sm.PreenEntries, sm.XProtectDir = nil, t.TempDir()
	sm.DataPlaces.BuiltIn = filepath.Join(t.TempDir(), "none")
	if _, err := newChecker("1.0.0", sm); err == nil {
		t.Fatal("a checker with no rules")
	}
}

func TestRulesVersionAndStale(t *testing.T) {
	x := newFx(t)
	o := x.opts()
	o.XProtectDir = t.TempDir()
	dir, err := filepath.EvalSymlinks(o.XProtectDir)
	if err != nil {
		t.Fatal(err)
	}
	o.XProtectDir, o.DataVersion = dir, 7
	file := filepath.Join(dir, "XProtect.yara")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("// one")
	a, b := x.checker(o), x.checker(o)
	if a.RulesVersion() == 0 || a.RulesVersion() != b.RulesVersion() {
		t.Fatalf("versions %d %d", a.RulesVersion(), b.RulesVersion())
	}
	if a.Stale() {
		t.Fatal("stale at once")
	}
	newer := o
	newer.DataVersion = 8
	if x.checker(newer).RulesVersion() == a.RulesVersion() {
		t.Fatal("the data version did not change the number")
	}
	write("// two, longer")
	if !a.Stale() {
		t.Fatal("not stale after a change")
	}
	if x.checker(o).RulesVersion() == a.RulesVersion() {
		t.Fatal("a rule file did not change the number")
	}
	c := x.checker(o)
	if err := os.WriteFile(filepath.Join(dir, "XPScripts.yr"), []byte("// new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !c.Stale() {
		t.Fatal("not stale after a new file")
	}
}

func TestCheckerTeamsAndCDHashesHoldOnlyMalware(t *testing.T) {
	x := newFx(t)
	cd := func(c string) string { return strings.Repeat(c, 40) }
	c := x.checker(x.opts(
		rules.PreenEntry{ID: "1", Family: "Bad", Severity: "malware", Team: "ABCDE12345"},
		rules.PreenEntry{ID: "2", Family: "Ads", Severity: "adware", Team: "ZZZZZ99999"},
		rules.PreenEntry{ID: "3", Family: "Worse", Severity: "malware", CDHash: cd("a")},
		rules.PreenEntry{ID: "4", Family: "Toy", Severity: "pup", CDHash: cd("b")}))
	teams, cds := c.Teams(), c.CDHashes()
	if len(teams) != 1 || teams["ABCDE12345"] != "Bad" || len(cds) != 1 || cds[cd("a")] != "Worse" {
		t.Fatalf("teams %v cdhashes %v", teams, cds)
	}
}

func TestInPlace(t *testing.T) {
	for p, want := range map[string]bool{
		"/Users/a/Downloads/x":                   true,
		"/Users/b/Desktop/x":                     true,
		"/Users/a/Documents/x":                   true,
		"/Users/a/Library/Application Support/x": true,
		"/Users/a/Applications/x":                true,
		"/Library/Application Support/x":         true,
		"/Users/Shared/x":                        true,
		"/tmp/x":                                 true,
		"/private/tmp/x":                         true,
		"/var/tmp/x":                             true,
		"/Applications/X.app/Contents/MacOS/X":   true,
		"/Users/a/Downloads2/x":                  false,
		"/Users/a/Downloads2":                    false,
		"/Users/a/Downloads/..":                  false,
		"/Users/a/Downloads":                     false,
		"/Users/a/x":                             false,
		"/Users/Downloads/x":                     false,
		"/tmpx/y":                                false,
		"/usr/bin/x":                             false,
		"Users/a/Downloads/x":                    false,
		"":                                       false,
	} {
		if got := InPlace(p); got != want {
			t.Errorf("InPlace(%q) = %v", p, got)
		}
	}
	// The walk and InPlace read one list.
	for _, p := range placesFor(testHome) {
		if !InPlace(p.path + "/f") {
			t.Errorf("%s is walked and not in place", p.path)
		}
	}
}

func TestCheckAtOnce(t *testing.T) {
	x := newFx(t)
	bad := macho("bad")
	c := x.checker(x.opts(hashRule("m", string(bad))))
	x.put(testHome+"/bad", bad, 0o755)
	x.put(testHome+"/fine", macho("fine"), 0o755)
	ids := map[string]FileID{"bad": idAt(t, x.disk(testHome+"/bad")), "fine": idAt(t, x.disk(testHome+"/fine"))}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		name, want := "bad", CheckMalware
		if i%2 == 1 {
			name, want = "fine", CheckClean
		}
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if r := c.Check(context.Background(), testHome+"/"+name, ids[name], true); r.Verdict != want {
					t.Errorf("%s: %+v", name, r)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func BenchmarkCheckProgram(b *testing.B) {
	if _, err := os.Stat(rules.XProtectDir); err != nil {
		b.Skip("no XProtect rules on this Mac")
	}
	dir, err := filepath.EvalSymlinks(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	data := make([]byte, 5<<20)
	rand.New(rand.NewSource(1)).Read(data)
	copy(data, "\xcf\xfa\xed\xfe")
	p := filepath.Join(dir, "prog")
	if err := os.WriteFile(p, data, 0o700); err != nil {
		b.Fatal(err)
	}
	c, err := newChecker("1.0.0", seams{PreenEntries: nil2(), XProtectDir: rules.XProtectDir})
	if err != nil {
		b.Fatal(err)
	}
	id := idAt(b, p)
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if r := c.Check(context.Background(), p, id, true); r.Verdict != CheckClean {
			b.Fatalf("%+v", r)
		}
	}
}

func TestIdentityOf(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "f")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := IdentityOf(p); err != nil || got != idAt(t, p) {
		t.Fatalf("%+v %v", got, err)
	}
	if err := os.Symlink(p, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(dir, "folder")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{filepath.Join(dir, "link"), filepath.Join(dir, "folder", "f"), dir, filepath.Join(dir, "none"), "f", dir + "/./f", p + "\x00"} {
		if id, err := IdentityOf(bad); err == nil {
			t.Errorf("%q gave %+v", bad, id)
		}
	}
}
