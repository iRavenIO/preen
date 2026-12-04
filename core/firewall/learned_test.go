package firewall

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testClock is a clock a test moves.
type testClock struct{ t time.Time }

func (c *testClock) now() time.Time { return c.t }

func newLearned(t *testing.T) (*Learned, *testClock) {
	t.Helper()
	old := isRoot
	isRoot = func() bool { return false }
	t.Cleanup(func() { isRoot = old })
	c := &testClock{t: time.Unix(1765000000, 0)}
	return &Learned{Path: filepath.Join(t.TempDir(), "firewall", "learned.json"), Now: c.now}, c
}

func mustBegin(t *testing.T, l *Learned) {
	t.Helper()
	if err := l.Begin(); err != nil {
		t.Fatal(err)
	}
}

func mustFlush(t *testing.T, l *Learned) bool {
	t.Helper()
	changed, err := l.Flush()
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

func TestLearnedKeepsAcrossBeginFlush(t *testing.T) {
	l, c := newLearned(t)
	mustBegin(t, l)
	got := l.Resolve("example.com", true, addrs("93.184.216.35", "::ffff:93.184.216.34", "2606:2800:220:1::1"))
	if fmt.Sprint(got) != "[93.184.216.34 93.184.216.35 2606:2800:220:1::1]" {
		t.Fatalf("resolve %v", got)
	}
	if !mustFlush(t, l) {
		t.Fatal("not written")
	}
	fi, err := os.Lstat(l.Path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file %v %v", fi, err)
	}
	if di, err := os.Stat(filepath.Dir(l.Path)); err != nil || di.Mode().Perm() != 0o700 {
		t.Fatalf("folder %v %v", di, err)
	}
	b, _ := os.ReadFile(l.Path)
	if !strings.Contains(string(b), `{"name":"example.com","subdomains":true,"addrs":[{"a":"93.184.216.34","t":1765000000}`) {
		t.Errorf("file %s", b)
	}
	// A new process: the same file, no live addresses.
	c.t = c.t.Add(time.Hour)
	l2 := &Learned{Path: l.Path, Now: c.now}
	mustBegin(t, l2)
	if got := l2.Resolve("example.com", true, nil); fmt.Sprint(got) != "[93.184.216.34 93.184.216.35 2606:2800:220:1::1]" {
		t.Fatalf("after Begin %v", got)
	}
	// The same name without its subdomains is another entry.
	if got := l2.Resolve("example.com", false, nil); len(got) != 0 {
		t.Fatalf("exact entry %v", got)
	}
}

func TestLearnedDropsNamesNotAsked(t *testing.T) {
	l, _ := newLearned(t)
	mustBegin(t, l)
	l.Resolve("example.com", true, addrs("93.184.216.34"))
	l.Resolve("example.org", false, addrs("93.184.216.40"))
	mustFlush(t, l)
	mustBegin(t, l)
	l.Resolve("example.com", true, nil)
	if !mustFlush(t, l) {
		t.Fatal("dropping a name did not write the file")
	}
	b, _ := os.ReadFile(l.Path)
	if strings.Contains(string(b), "example.org") {
		t.Fatalf("a name not asked was kept: %s", b)
	}
	mustBegin(t, l)
	if got := l.Resolve("example.org", false, nil); len(got) != 0 {
		t.Fatalf("forgotten name gives %v", got)
	}
}

func TestLearnedDropsOldAddresses(t *testing.T) {
	l, c := newLearned(t)
	mustBegin(t, l)
	l.Resolve("example.com", true, addrs("93.184.216.34"))
	mustFlush(t, l)
	c.t = c.t.Add(29 * 24 * time.Hour)
	mustBegin(t, l)
	l.Resolve("example.com", true, addrs("93.184.216.35"))
	mustFlush(t, l)
	// 30 days after the first was seen, only the second is left.
	c.t = c.t.Add(24 * time.Hour)
	mustBegin(t, l)
	if got := l.Resolve("example.com", true, nil); fmt.Sprint(got) != "[93.184.216.35]" {
		t.Fatalf("got %v", got)
	}
	// A time in the future counts as now, so it does not live longer.
	future := fmt.Sprintf(`{"version":1,"names":[{"name":"example.net","subdomains":false,"addrs":[{"a":"93.184.216.50","t":%d}]}]}`,
		c.t.Add(365*24*time.Hour).Unix())
	if err := os.WriteFile(l.Path, []byte(future), 0o600); err != nil {
		t.Fatal(err)
	}
	mustBegin(t, l)
	l.Resolve("example.net", false, nil)
	mustFlush(t, l)
	c.t = c.t.Add(30 * 24 * time.Hour)
	mustBegin(t, l)
	if got := l.Resolve("example.net", false, nil); len(got) != 0 {
		t.Fatalf("future time kept %v", got)
	}
}

func TestLearnedCaps(t *testing.T) {
	l, c := newLearned(t)
	mustBegin(t, l)
	ip := func(i int) netip.Addr { return netip.AddrFrom4([4]byte{93, byte(i >> 16), byte(i >> 8), byte(i)}) }
	var first, second []netip.Addr
	for i := 0; i < 100; i++ {
		first = append(first, ip(i))
	}
	for i := 100; i < 300; i++ {
		second = append(second, ip(i))
	}
	l.Resolve("example.com", true, first)
	c.t = c.t.Add(2 * time.Hour)
	got := l.Resolve("example.com", true, second)
	if len(got) != learnedPerName {
		t.Fatalf("per name %d", len(got))
	}
	// The oldest go first: the 44 dropped are the first seen.
	if got[0] != ip(44) || got[len(got)-1] != ip(299) {
		t.Fatalf("kept %v .. %v", got[0], got[len(got)-1])
	}

	// The whole set: entries asked later get only the room left.
	mustBegin(t, l)
	n := 0
	var sizes []int
	for e := 0; e < 200; e++ {
		var live []netip.Addr
		for i := 0; i < learnedPerName; i++ {
			live = append(live, ip(1000+n))
			n++
		}
		sizes = append(sizes, len(l.Resolve(fmt.Sprintf("n%d.example.com", e), false, live)))
	}
	total := 0
	for _, s := range sizes {
		total += s
	}
	if total != learnedMaxAddrs || sizes[0] != learnedPerName || sizes[195] != learnedMaxAddrs-195*learnedPerName || sizes[199] != 0 {
		t.Fatalf("total %d, sizes %v", total, sizes[190:])
	}
	// Asking an early entry again does not take more than its room.
	if got := l.Resolve("n0.example.com", false, nil); len(got) != learnedPerName {
		t.Fatalf("again %d", len(got))
	}
	mustFlush(t, l)
	mustBegin(t, l)
	if got := l.Resolve("n195.example.com", false, nil); len(got) != learnedMaxAddrs-195*learnedPerName {
		t.Fatalf("after Begin %d", len(got))
	}
}

func TestLearnedRefusesLinkAndBadFile(t *testing.T) {
	good := `{"version":1,"names":[{"name":"example.com","subdomains":true,"addrs":[{"a":"93.184.216.34","t":1765000000}]}]}` + "\n"
	cases := []struct {
		name string
		make func(t *testing.T, path string)
	}{
		{"a link to a good file", func(t *testing.T, path string) {
			target := filepath.Join(t.TempDir(), "other.json")
			os.WriteFile(target, []byte(good), 0o600)
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		}},
		{"a folder", func(t *testing.T, path string) { os.Mkdir(path, 0o700) }},
		{"over 8 MiB", func(t *testing.T, path string) {
			os.WriteFile(path, []byte(good), 0o600)
			os.Truncate(path, learnedMaxFile+1)
		}},
		{"an unknown field", func(t *testing.T, path string) {
			os.WriteFile(path, []byte(strings.Replace(good, `"version":1`, `"version":1,"extra":1`, 1)), 0o600)
		}},
		{"another version", func(t *testing.T, path string) {
			os.WriteFile(path, []byte(strings.Replace(good, `"version":1`, `"version":2`, 1)), 0o600)
		}},
		{"a name in upper case", func(t *testing.T, path string) {
			os.WriteFile(path, []byte(strings.Replace(good, "example.com", "Example.com", 1)), 0o600)
		}},
		{"not an address", func(t *testing.T, path string) {
			os.WriteFile(path, []byte(strings.Replace(good, "93.184.216.34", "93.184.216.999", 1)), 0o600)
		}},
		{"a zone", func(t *testing.T, path string) {
			os.WriteFile(path, []byte(strings.Replace(good, "93.184.216.34", "fe80::1%en0", 1)), 0o600)
		}},
		{"a mapped address", func(t *testing.T, path string) {
			os.WriteFile(path, []byte(strings.Replace(good, "93.184.216.34", "::ffff:93.184.216.34", 1)), 0o600)
		}},
		{"no time", func(t *testing.T, path string) {
			os.WriteFile(path, []byte(strings.Replace(good, `"t":1765000000`, `"t":0`, 1)), 0o600)
		}},
		{"an address twice", func(t *testing.T, path string) {
			os.WriteFile(path, []byte(strings.Replace(good, `{"a":"93.184.216.34","t":1765000000}`,
				`{"a":"93.184.216.34","t":1765000000},{"a":"93.184.216.34","t":1765000001}`, 1)), 0o600)
		}},
		{"a name twice", func(t *testing.T, path string) {
			n := `{"name":"example.com","subdomains":true,"addrs":[]}`
			os.WriteFile(path, []byte(strings.Replace(good, `"names":[`, `"names":[`+n+",", 1)), 0o600)
		}},
		{"data after the end", func(t *testing.T, path string) { os.WriteFile(path, []byte(good+"{}"), 0o600) }},
		{"empty", func(t *testing.T, path string) { os.WriteFile(path, nil, 0o600) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l, _ := newLearned(t)
			os.Mkdir(filepath.Dir(l.Path), 0o700)
			tc.make(t, l.Path)
			if err := l.Begin(); err == nil {
				t.Fatal("Begin took the file")
			}
			// The set is empty: only what is live now.
			if got := l.Resolve("example.com", true, addrs("93.184.216.40")); fmt.Sprint(got) != "[93.184.216.40]" {
				t.Fatalf("resolve %v", got)
			}
			if tc.name == "a folder" {
				return // a folder cannot be renamed over
			}
			if !mustFlush(t, l) {
				t.Fatal("the bad file was not replaced")
			}
			fi, err := os.Lstat(l.Path)
			if err != nil || !fi.Mode().IsRegular() {
				t.Fatalf("after Flush %v %v", fi, err)
			}
			mustBegin(t, l)
		})
	}

	t.Run("as root, a file root does not own", func(t *testing.T) {
		l, _ := newLearned(t)
		os.Mkdir(filepath.Dir(l.Path), 0o700)
		os.WriteFile(l.Path, []byte(good), 0o600)
		isRoot = func() bool { return true }
		if os.Geteuid() == 0 {
			t.Skip("runs as root")
		}
		if err := l.Begin(); err == nil || !strings.Contains(err.Error(), "not owned by root") {
			t.Fatalf("Begin %v", err)
		}
	})
}

func TestLearnedWritesOnlyOnChange(t *testing.T) {
	l, c := newLearned(t)
	// No file and nothing learned: nothing is written, no folder made.
	mustBegin(t, l)
	l.Resolve("example.com", true, nil)
	if mustFlush(t, l) {
		t.Fatal("an empty set was written")
	}
	if _, err := os.Lstat(filepath.Dir(l.Path)); !os.IsNotExist(err) {
		t.Fatalf("folder made: %v", err)
	}
	mustBegin(t, l)
	l.Resolve("example.com", true, addrs("93.184.216.34"))
	if !mustFlush(t, l) {
		t.Fatal("first write")
	}
	// Seen again within the hour: same content, no write.
	c.t = c.t.Add(10 * time.Minute)
	mustBegin(t, l)
	l.Resolve("example.com", true, addrs("93.184.216.34"))
	if mustFlush(t, l) {
		t.Fatal("written without a change")
	}
	// Seen again past the hour: the time moves, the file is written.
	c.t = c.t.Add(time.Hour)
	mustBegin(t, l)
	l.Resolve("example.com", true, addrs("93.184.216.34"))
	if !mustFlush(t, l) {
		t.Fatal("a new time was not written")
	}
	// A new address is a change.
	mustBegin(t, l)
	l.Resolve("example.com", true, addrs("93.184.216.35"))
	if !mustFlush(t, l) {
		t.Fatal("a new address was not written")
	}
	// No name asked: the file is emptied.
	mustBegin(t, l)
	if !mustFlush(t, l) {
		t.Fatal("forgetting was not written")
	}
	b, _ := os.ReadFile(l.Path)
	if string(b) != "{\"version\":1,\"names\":[]}\n" {
		t.Fatalf("file %s", b)
	}
}
