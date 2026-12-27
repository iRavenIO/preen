package firewall

import (
	"context"
	"os"
	"strings"
	"syscall"
	"testing"
)

// inputRunner is svcRunner that also takes a text on standard input.
type inputRunner struct {
	*svcRunner
	texts []string
}

func (r *inputRunner) RunInput(ctx context.Context, args []string, input []byte) (string, string, int, error) {
	r.texts = append(r.texts, string(input))
	return r.Run(ctx, args)
}

// The firewall loads with its folder read-only or full: pfctl gets the text on
// standard input, pf stays on and its token is written once it can be.
func TestApplyOnADiskThatCannotBeWritten(t *testing.T) {
	for name, fail := range map[string]func(t *testing.T, dir string){
		"read-only": func(t *testing.T, dir string) {
			if os.Geteuid() == 0 {
				t.Skip("root writes anywhere")
			}
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		},
		"full": func(t *testing.T, _ string) {
			old := writePF
			writePF = func(PF, string, []byte) error { return syscall.ENOSPC }
			t.Cleanup(func() { writePF = old })
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, r := newService(t)
			in := &inputRunner{svcRunner: r}
			s.PF.Runner = in
			if err := os.MkdirAll(s.PF.Dir, 0o700); err != nil {
				t.Fatal(err)
			}
			writable := writePF
			fail(t, s.PF.Dir)
			out := Output{Anchor: "block drop out from any to 203.0.113.7\n", Tables: map[string][]string{TableOut: {"203.0.113.9"}}}
			if err := s.PF.Apply(context.Background(), out); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(in.texts, "|"); got != "203.0.113.9\n||"+out.Anchor {
				t.Errorf("on standard input: %q", got)
			}
			st, err := s.PF.State()
			if err != nil || !st.Loaded || st.Token == "" {
				t.Fatalf("state %+v %v", st, err)
			}
			for _, k := range r.keys() {
				if strings.HasPrefix(k, "-X") {
					t.Errorf("pf was given back: %v", r.keys())
				}
			}
			writePF = writable
			_ = os.Chmod(s.PF.Dir, 0o700)
			s.PF.Persist()
			if st, err := s.PF.fileState(); err != nil || st.Token == "" {
				t.Errorf("the token is not written later: %+v %v", st, err)
			}
		})
	}
}

// A file that already says what would be written is not written.
func TestApplyWritesNothingThatDidNotChange(t *testing.T) {
	s, _ := newService(t)
	out := Output{Anchor: "block drop out from any to 203.0.113.7\n"}
	ctx := context.Background()
	if err := s.PF.Apply(ctx, out); err != nil {
		t.Fatal(err)
	}
	old := writePF
	writePF = func(_ PF, name string, _ []byte) error {
		t.Errorf("%s written again", name)
		return nil
	}
	defer func() { writePF = old }()
	if err := s.PF.Apply(ctx, out); err != nil {
		t.Fatal(err)
	}
}
