package speedtest

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

type fake struct {
	testing.TB
	errors, logs []string
}

func (f *fake) Helper()                   {}
func (f *fake) Errorf(s string, a ...any) { f.errors = append(f.errors, fmt.Sprintf(s, a...)) }
func (f *fake) Logf(s string, a ...any)   { f.logs = append(f.logs, fmt.Sprintf(s, a...)) }

func TestSlow(t *testing.T) {
	for value, fails := range map[string]bool{"": true, "report": false, "other": true} {
		t.Setenv(Env, value)
		f := &fake{}
		Slow(f, "took %d s", 7)
		if fails != (len(f.errors) == 1) || fails == (len(f.logs) == 1) {
			t.Errorf("%q: errors %q, logs %q", value, f.errors, f.logs)
		}
		if got := strings.Join(append(f.errors, f.logs...), ""); !strings.HasSuffix(got, "took 7 s") {
			t.Errorf("%q: %q", value, got)
		}
	}
}

func TestOver(t *testing.T) {
	const limit = 100 * time.Millisecond
	for _, c := range []struct {
		took time.Duration
		slow float64
		want bool
	}{
		{limit, 1, false},
		{limit + 1, 1, true},
		{3 * limit, 3.5, false},
		{4 * limit, 3.5, true},
		// A faster Mac makes no limit shorter and none longer.
		{limit, 0.5, false},
		{limit + 1, 0.5, true},
	} {
		if got := over(c.took, limit, func() float64 { return c.slow }); got != c.want {
			t.Errorf("%v on a Mac %v times as slow: %v, want %v", c.took, c.slow, got, c.want)
		}
	}
	over(limit, limit, func() float64 { t.Error("measured without a reason"); return 1 })
}

// The fixed piece of work has to be worth measuring, and always the same.
func TestTheFixedWorkIsFixed(t *testing.T) {
	if first := work(); first < 20_000 || work() != first {
		t.Errorf("the work gave %d, then another number", first)
	}
	if s := slowness(); s <= 0 {
		t.Errorf("slowness %v", s)
	}
}
