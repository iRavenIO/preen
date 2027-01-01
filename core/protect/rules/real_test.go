package rules

import (
	"encoding/binary"
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/speedtest"
)

// TestRealXProtectFiles reads Apple's files from the real directory, read
// only. It skips on a Mac that does not have them.
func TestRealXProtectFiles(t *testing.T) {
	if _, err := os.Stat(filepath.Join(XProtectDir, "XProtect.yara")); err != nil {
		t.Skip("no XProtect files on this Mac")
	}
	files := map[string]func([]byte) (*Set, Stats, error){
		"XProtect.plist":      FromXProtectPlist,
		"XProtect.meta.plist": FromXProtectMeta,
		"XProtect.yara":       func(b []byte) (*Set, Stats, error) { return FromYARA(b, "XProtect.yara") },
		"XPScripts.yr":        func(b []byte) (*Set, Stats, error) { return FromYARA(b, "XPScripts.yr") },
	}
	for name, fn := range files {
		b, err := readRuleFile(filepath.Join(XProtectDir, name))
		if name == "XPScripts.yr" && errors.Is(err, os.ErrNotExist) {
			t.Logf("%s: this Mac does not have it; LoadXProtect leaves it out too", name)
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_, st, err := fn(b)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		t.Logf("%s: rules %d, loaded %d, skipped %d", name, st.Rules, st.Loaded, st.Skipped)
		type kv struct {
			k string
			n int
		}
		var rs []kv
		for k, n := range st.Reasons {
			rs = append(rs, kv{k, n})
		}
		sort.Slice(rs, func(i, j int) bool { return rs[i].n > rs[j].n })
		for i, r := range rs {
			if i >= 12 {
				break
			}
			t.Logf("  skip %4d  %s", r.n, r.k)
		}
		if st.Loaded+st.Skipped != st.Rules {
			t.Errorf("%s: loaded+skipped != rules", name)
		}
		if st.Rules == 0 {
			t.Errorf("%s: no rules", name)
		}
		if name == "XProtect.yara" || name == "XPScripts.yr" {
			if st.Loaded*100 < st.Rules*90 {
				t.Errorf("%s: only %d of %d loaded (need 90%%)", name, st.Loaded, st.Rules)
			}
		}
	}
	set, st, err := LoadXProtect(XProtectDir)
	if err != nil {
		t.Fatalf("LoadXProtect: %v", err)
	}
	t.Logf("LoadXProtect: rules %d, loaded %d, skipped %d", st.Rules, st.Loaded, st.Skipped)
	// a harmless file must match nothing
	if m := set.MatchFile(Facts{Size: 11, Head: []byte("hello world"), Path: "/tmp/x.txt"}); len(m) != 0 {
		t.Errorf("harmless file matched: %+v", m)
	}
}

// TestRealRulesOnSystemFiles runs Apple's whole rule set over a few files of
// this Mac (read only). Apple's own tools must not match, and the run must
// finish well inside the budget.
func TestRealRulesOnSystemFiles(t *testing.T) {
	if _, err := os.Stat(filepath.Join(XProtectDir, "XProtect.yara")); err != nil {
		t.Skip("no XProtect files on this Mac")
	}
	set, _, err := LoadXProtect(XProtectDir)
	if err != nil {
		t.Fatal(err)
	}
	set.SetBudget(2 * time.Minute) // a race build is several times slower
	for _, p := range []string{"/bin/ls", "/bin/sh", "/usr/bin/curl", "/usr/bin/python3", "/usr/bin/osascript", "/usr/bin/ssh", "/usr/bin/git"} {
		b, err := os.ReadFile(p)
		if err != nil || len(b) > YaraMax {
			continue
		}
		start := time.Now()
		res := set.MatchFileResult(Facts{Size: int64(len(b)), Head: b, Path: p})
		t.Logf("%s: %d bytes, %v, %d matches", p, len(b), time.Since(start).Round(time.Millisecond), len(res.Matches))
		if len(res.Matches) != 0 || res.Incomplete {
			t.Errorf("%s: %+v", p, res)
		}
	}
}

// TestRealLargeBinaries measures Apple's rules over files of 25 to 55 MB found
// on this Mac (read only). It logs the time and the memory of each scan.
func TestRealLargeBinaries(t *testing.T) {
	if raceOn {
		t.Skip("a race build is several times slower")
	}
	if _, err := os.Stat(filepath.Join(XProtectDir, "XProtect.yara")); err != nil {
		t.Skip("no XProtect files on this Mac")
	}
	set, _, err := LoadXProtect(XProtectDir)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, root := range []string{"/usr/bin", "/Library/Developer/CommandLineTools/usr/bin", "/System/Library/CoreServices", "/Applications/Xcode.app/Contents/Developer/usr/bin"} {
		ents, _ := os.ReadDir(root)
		for _, e := range ents {
			if info, err := e.Info(); err == nil && info.Mode().IsRegular() && info.Size() >= 25<<20 && info.Size() <= 55<<20 {
				files = append(files, filepath.Join(root, e.Name()))
			}
		}
	}
	if len(files) == 0 {
		t.Skip("no file of 25 to 55 MB")
	}
	if len(files) > 4 {
		files = files[:4]
	}
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		set.SetBudget(2 * time.Minute) // a busy Mac must not make this fail
		start := time.Now()
		res := set.MatchFileResult(Facts{Size: int64(len(b)), Head: b, Path: p})
		took := time.Since(start)
		t.Logf("%s: %d MB, %v, incomplete=%v, matches=%d", p, len(b)>>20, took.Round(time.Millisecond), res.Incomplete, len(res.Matches))
		if res.Incomplete {
			t.Errorf("%s: the scan did not finish", p)
		}
		// about 1 s on an idle Mac; 6 s means it became several times slower
		if speedtest.Over(took, 6*time.Second) && !loaded() {
			speedtest.Slow(t, "%s took %v on an idle Mac", p, took)
		}
	}
}

// loaded reports a load average above the number of CPUs, when it can be read.
func loaded() bool {
	b, err := unix.SysctlRaw("vm.loadavg")
	if err != nil || len(b) < 12 {
		return false
	}
	one := float64(binary.LittleEndian.Uint32(b[0:4]))
	scale := 2048.0
	if len(b) >= 24 {
		scale = float64(binary.LittleEndian.Uint64(b[16:24]))
	}
	return scale > 0 && one/scale > float64(runtime.NumCPU())
}
