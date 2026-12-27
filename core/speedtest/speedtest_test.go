package speedtest

import (
	"fmt"
	"strings"
	"testing"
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
