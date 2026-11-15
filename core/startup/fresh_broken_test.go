//go:build preentest

package startup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A row that was broken when the list was taken is refused when its program is
// there again (a disk that was unplugged), and a row that was working is
// refused when its program is gone. Nothing is run or moved, and only the
// outcome line is written.
func TestRecheckRefusesWhenBrokenChanges(t *testing.T) {
	const prog = "/usr/local/bin/ondisk"
	cases := []struct {
		name  string
		start func(t *testing.T, s *simMac) // makes the program present or missing before the list
		alter func(t *testing.T, s *simMac) // changes it after
		want  bool                          // the row is broken in the list
	}{
		{"program comes back", func(t *testing.T, s *simMac) {},
			func(t *testing.T, s *simMac) { put(t, filepath.Join(s.sys, prog), "x") }, true},
		{"program goes away", func(t *testing.T, s *simMac) { put(t, filepath.Join(s.sys, prog), "x") },
			func(t *testing.T, s *simMac) {
				if err := os.Remove(filepath.Join(s.sys, prog)); err != nil {
					t.Fatal(err)
				}
			}, false},
	}
	for _, c := range cases {
		for name, act := range actions {
			t.Run(c.name+"/"+name, func(t *testing.T) {
				s := newSim(t)
				c.start(t, s)
				plist := filepath.Join(s.agentDir(), "com.kousha.disk.plist")
				put(t, plist, agentPlist("com.kousha.disk", prog, `<key>RunAtLoad</key><true/>`))
				s.sync()
				snap := s.take()
				r := rowNamed(t, snap, "com.kousha.disk")
				if r.Broken != c.want || r.WhyNot != "" {
					t.Fatalf("setup: broken %v (want %v), locked %q: %+v", r.Broken, c.want, r.WhyNot, r)
				}
				c.alter(t, s)
				l := &memLog{}
				res, err := act(context.Background(), l, snap.ID, r.ID, false)
				if err != nil {
					t.Fatal(err)
				}
				if res.State != ResultRefused || res.Reason != ReasonChanged {
					t.Fatalf("result %+v, want refused %s", res, ReasonChanged)
				}
				if got := s.forms(); len(got) != 0 || len(s.moves) != 0 {
					t.Errorf("forms %v, moves %v", got, s.moves)
				}
				if l.states() != "refused" {
					t.Errorf("log %s, want only the outcome line", l.states())
				}
				if _, err := os.Lstat(plist); err != nil {
					t.Errorf("the plist is gone: %v", err)
				}
			})
		}
	}
}
