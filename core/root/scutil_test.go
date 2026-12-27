//go:build preentest

package root

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func okVet(string) error { return nil }

func TestScutilRunsWithFixedArgumentsAndALimit(t *testing.T) {
	if scutilBinary != "/usr/sbin/scutil" || scutilTimeout != 2*time.Second {
		t.Fatalf("%s %v", scutilBinary, scutilTimeout)
	}
	var vetted string
	var got [][]string
	defer SetScutilForTest(func(ctx context.Context, args []string) ([]byte, bool, error) {
		got = append(got, args)
		return []byte("ok"), false, nil
	})()
	out, err := scutilRun(context.Background(), func(p string) error { vetted = p; return nil }, scutilStart)
	if err != nil || string(out) != "ok" {
		t.Fatalf("%q %v", out, err)
	}
	if vetted != "/usr/sbin/scutil" || !reflect.DeepEqual(got, [][]string{{"--dns"}}) {
		t.Fatalf("vetted %q, args %q", vetted, got)
	}
}

// ScutilDNS has no parameter, and the list the starter gets is a copy: a
// starter that changes it cannot change the next run.
func TestScutilTakesNoCallerArguments(t *testing.T) {
	var _ func() ([]byte, error) = ScutilDNS
	defer SetScutilForTest(func(ctx context.Context, args []string) ([]byte, bool, error) {
		if !reflect.DeepEqual(args, []string{"--dns"}) {
			t.Errorf("args %q", args)
		}
		args[0] = "--proxy"
		return nil, false, nil
	})()
	for i := 0; i < 2; i++ {
		if _, err := scutilRun(context.Background(), okVet, scutilStart); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(scutilArgs, []string{"--dns"}) {
		t.Fatalf("the fixed list changed: %q", scutilArgs)
	}
}

func TestScutilOutputIsBounded(t *testing.T) {
	for name, tc := range map[string]struct {
		n   int
		cut bool
		ok  bool
	}{
		"at the limit": {scutilMaxOutput, false, true},
		"one over":     {scutilMaxOutput + 1, false, false},
		"cut":          {10, true, false},
	} {
		defer SetScutilForTest(func(context.Context, []string) ([]byte, bool, error) {
			return make([]byte, tc.n), tc.cut, nil
		})()
		out, err := scutilRun(context.Background(), okVet, scutilStart)
		if (err == nil) != tc.ok || (err != nil && out != nil) {
			t.Errorf("%s: %d bytes, err %v", name, len(out), err)
		}
	}
}

// A starter error is an error, with no output.
func TestScutilStarterErrorGivesNoOutput(t *testing.T) {
	defer SetScutilForTest(func(context.Context, []string) ([]byte, bool, error) {
		return []byte("partial"), false, errors.New("boom")
	})()
	if out, err := scutilRun(context.Background(), okVet, scutilStart); err == nil || out != nil {
		t.Fatalf("%q %v", out, err)
	}
}

// The program is checked first: a file that is not root's, or that the group
// or others can write, is never started.
func TestScutilPathMustBeRootOwnedAndNotWritable(t *testing.T) {
	started := false
	defer SetScutilForTest(func(context.Context, []string) ([]byte, bool, error) {
		started = true
		return []byte("x"), false, nil
	})()
	for name, vet := range map[string]func(string) error{
		"refused by the check": func(string) error { return errors.New("not owned by root") },
	} {
		if _, err := scutilRun(context.Background(), vet, scutilStart); err == nil || started {
			t.Errorf("%s: err %v, started %v", name, err, started)
		}
	}
	// The real check, on a file of the person's: not root's, so refused.
	f := filepath.Join(t.TempDir(), "scutil")
	if err := os.WriteFile(f, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := vetSealedBinary(f); err == nil {
		t.Error("a file of the person's passed the check")
	}
	if err := os.Chmod(f, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := vetSealedBinary(f); err == nil {
		t.Error("a file others can write passed the check")
	}
	// The public function uses the real check on the constant path.
	src, err := os.ReadFile("scutil.go")
	if err != nil || !strings.Contains(string(src), "scutilRun(context.Background(), vetSealedBinary, scutilStart)") {
		t.Error("ScutilDNS does not use vetSealedBinary")
	}
}
