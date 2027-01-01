package speedtest

import (
	"crypto/sha256"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Over says that took is over the limit, on this Mac and as busy as it is now.
// A limit is meant for the Mac it was written on, left alone. So when took is
// over it, a fixed piece of work is timed at once: if that takes three times as
// long as it did on that Mac, the limit is three times as long too. It is
// never shorter.
func Over(took, limit time.Duration) bool { return over(took, limit, slowness) }

func over(took, limit time.Duration, slowness func() float64) bool {
	return took > limit && float64(took) > float64(limit)*max(1, slowness())
}

// slowness is how many times longer than idle the fixed piece of work takes:
// the middle one of seven, so that one pause decides nothing.
func slowness() float64 {
	var took [7]time.Duration
	for i := range took {
		start := time.Now()
		work()
		took[i] = time.Since(start)
	}
	slices.Sort(took[:])
	return float64(took[len(took)/2]) / float64(idle)
}

// work is what the code under test mostly does: text, maps, sorting, memory and
// a checksum. It must not change without a new idle.
func work() int {
	seen := map[string]int{}
	var b strings.Builder
	for i := range 20_000 {
		s := "name " + strconv.Itoa(i*7919%20_011)
		seen[s] += i
		b.WriteString(s)
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	slices.Sort(names)
	sum := sha256.Sum256([]byte(b.String()))
	return len(names) + strings.Count(b.String(), "99") + int(sum[0])
}
