package scan

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/speedtest"
)

// budget20k is the most processor time 20 000 small files may take.
const budget20k = 15 * time.Second

// fillTree makes n small files below dir, half of them programs, so the rules
// run on them.
func fillTree(t *testing.T, x *fx, dir string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		d := x.disk(fmt.Sprintf("%s/%s/d%03d", testHome, dir, i%200))
		if i < 200 {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		body := []byte(fmt.Sprintf("plain file %d", i))
		if i%2 == 0 {
			body = macho(fmt.Sprintf("program %d", i))
		}
		if err := os.WriteFile(filepath.Join(d, fmt.Sprintf("f%d", i)), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// processorTime is what this process used so far: unlike the clock it does not
// run while other programs have the processor.
func processorTime(t *testing.T) time.Duration {
	t.Helper()
	var u unix.Rusage
	if err := unix.Getrusage(unix.RUSAGE_SELF, &u); err != nil {
		t.Fatal(err)
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

// bestOf2 scans twice and keeps the smaller processor time.
func bestOf2(t *testing.T, x *fx, files int) time.Duration {
	t.Helper()
	best := time.Duration(1 << 62)
	for i := 0; i < 2; i++ {
		start := processorTime(t)
		r := x.scan(x.opts(hashRule("test.perf", "no such program")))
		if d := processorTime(t) - start; d < best {
			best = d
		}
		if r.Counts.Files != files || r.Counts.Read != files/2 {
			t.Fatalf("files %d read %d, want %d and %d", r.Counts.Files, r.Counts.Read, files, files/2)
		}
	}
	return best
}

func TestPerformanceScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	x := newFx(t)
	fillTree(t, x, "Downloads", 20000)
	t1 := bestOf2(t, x, 20000)
	t.Logf("20 000 files: %v", t1)
	if speedtest.Over(t1, budget20k) {
		speedtest.Slow(t, "20 000 files took %v, budget %v", t1, budget20k)
	}
	fillTree(t, x, "Desktop", 20000)
	t2 := bestOf2(t, x, 40000)
	t.Logf("40 000 files: %v", t2)
	if t2 > 3*t1+time.Second {
		speedtest.Slow(t, "twice the files took %v, more than about twice %v", t2, t1)
	}
}
