package firewall

import (
	"context"
	"os"
	"strings"
	"testing"
)

// The strict switch is kept with the others, and a file that never had it
// reads as off.
func TestStrictIsKeptAcrossARestart(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	if v, err := s.Enable(ctx, true); err != nil || v.State.Strict {
		t.Fatalf("a file without the field: %v %v", v.State.Strict, err)
	}
	if b, err := os.ReadFile(s.Path); err != nil || strings.Contains(string(b), "strict") {
		t.Fatalf("off is written: %v %s", err, b)
	}
	var told []bool
	s.OnRules = func(st State) { told = append(told, st.Strict) }
	if v, err := s.SetStrict(ctx, true); err != nil || !v.State.Strict {
		t.Fatalf("on: %v %v", v.State.Strict, err)
	}
	if st, err := Load(s.Path); err != nil || !st.Strict || !st.Enabled {
		t.Fatalf("a new helper reads %+v %v", st, err)
	}
	// Another change keeps it.
	if v, err := s.Enable(ctx, false); err != nil || !v.State.Strict {
		t.Fatalf("the firewall off dropped it: %v %v", v.State.Strict, err)
	}
	if v, err := s.SetStrict(ctx, false); err != nil || v.State.Strict {
		t.Fatalf("off: %v %v", v.State.Strict, err)
	}
	if len(told) != 3 || !told[0] || !told[1] || told[2] {
		t.Errorf("the filter's hub was told %v", told)
	}
}
