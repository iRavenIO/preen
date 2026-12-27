//go:build !preentest

package updates

import (
	"context"
	"os"
	"testing"
	"time"
)

// The runner of the release build, on made files: ditto and hdiutil through
// package owner, with an empty environment. spctl stays a stand-in.
func TestPrepareWithTheReleaseRunner(t *testing.T) {
	for _, kind := range []string{"zip", "dmg"} {
		t.Run(kind, func(t *testing.T) {
			u := newUpdate(t)
			u.newApp()
			if kind == "dmg" {
				u.imaged()
			} else {
				u.zipped()
			}
			u.d.run = func(ctx context.Context, limit time.Duration, path string, args ...string) ([]byte, error) {
				if path == spctl {
					return nil, nil
				}
				return runTool(ctx, limit, path, args...)
			}
			p := u.good(t)
			if err := p.Close(); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestReleaseRunner(t *testing.T) {
	// A file that is no app is what Gatekeeper refuses.
	f := t.TempDir() + "/x"
	if err := os.WriteFile(f, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := runTool(t.Context(), time.Minute, spctl, "--assess", "--type", "execute", f); err == nil {
		t.Error("spctl accepted a text file")
	}
}
