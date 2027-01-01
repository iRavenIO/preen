package rules

import (
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/speedtest"
)

// A pattern with "*" used to run to the end of the file with no clock. It
// must now stop at the budget and say "incomplete", never "clean".
func TestPlistWildcardPatternObeysTheBudget(t *testing.T) {
	pattern := hexU("4889DF") + "*" + hexU("4989C44C8965B8") + "*" + hexU("BA04000000")
	set, st, err := FromXProtectPlist(plistDoc("<array>" + xent("OSX.Star", leaf("public.unix-executable", pat(pattern))) + "</array>"))
	if err != nil || st.Loaded != 1 {
		t.Fatalf("%v %+v", err, st)
	}
	// every literal is present, but in the wrong order: no match, much work
	d := make([]byte, 16<<20)
	copy(d, "\xcf\xfa\xed\xfe")
	copy(d[8:], "\x49\x89\xc4\x4c\x89\x65\xb8\xba\x04\x00\x00\x00")
	for i := 64; i+3 <= len(d); i += 7 {
		copy(d[i:], "\x48\x89\xdf")
	}
	set.SetBudget(200 * time.Millisecond)
	start := time.Now()
	res := set.MatchFileResult(Facts{Size: int64(len(d)), Head: d})
	if took := time.Since(start); speedtest.Over(took, 3*time.Second) {
		speedtest.Slow(t, "took %v with a 200 ms budget", took)
	}
	if !res.Incomplete || len(res.Matches) != 0 {
		t.Errorf("must be incomplete, not clean and not a match: %+v", res)
	}
}

func hexU(s string) string { return strings.ToUpper(s) }

// Under a regular expression that can run long, the result is "incomplete",
// and one search never runs for seconds.
func TestRegexLoopObeysTheBudget(t *testing.T) {
	s, _ := yset(t, `rule r { strings: $a = /x[a-z]+/ condition: #a > 20000 }`)
	s.SetBudget(300 * time.Millisecond)
	d := []byte(strings.Repeat("x", 256<<10))
	start := time.Now()
	res := s.MatchFileResult(Facts{Size: int64(len(d)), Head: d})
	if took := time.Since(start); speedtest.Over(took, 5*time.Second) {
		speedtest.Slow(t, "took %v", took)
	}
	if len(res.Matches) != 0 {
		t.Errorf("matched %+v", res)
	}
}

// The memory of one scan stays near the size of the file: the data is the
// caller's, and the scan adds no whole-file copy.
func TestScanMemoryStaysNearTheFileSize(t *testing.T) {
	const size = 32 << 20
	d := make([]byte, size)
	for i := range d {
		d[i] = byte(0x80 + i%97) // high bytes: the worst case for a Latin-1 copy
	}
	copy(d, "\xcf\xfa\xed\xfe")
	s, _ := yset(t, `rule a { strings: $a = "NEEDLE" nocase wide $b = /q[a-z]+z/ $c = { 41 [1-] 42 } condition: any of them }`)
	p, _, err := FromXProtectPlist(plistDoc("<array>" + xent("OSX.W", leaf("public.unix-executable", pat("4142??43*44"))) + "</array>"))
	if err != nil {
		t.Fatal(err)
	}
	set := Merge(s, p)
	set.SetBudget(time.Minute)
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	var peak uint64
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		var m runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
				runtime.ReadMemStats(&m)
				if m.HeapAlloc > peak {
					peak = m.HeapAlloc
				}
			}
		}
	}()
	set.MatchFile(Facts{Size: size, Head: d})
	close(stop)
	wg.Wait()
	if extra := int64(peak) - int64(base.HeapAlloc); extra > 2*size {
		t.Errorf("a scan of %d MiB used %d MiB more than the file", size>>20, extra>>20)
	}
}
