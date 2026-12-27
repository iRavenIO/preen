//go:build preentest

package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A note that an earlier clean left is opened once, through the check of the
// bundle id, and not when the app runs.
func TestOpenOwedOpensOnceAndNotARunningApp(t *testing.T) {
	fakeHome(t)
	var opened []string
	old := reopenApp
	reopenApp = func(_ context.Context, _, id string) error { opened = append(opened, id); return nil }
	t.Cleanup(func() { reopenApp = old })
	f := newFakes()
	e := newEngine(t, f)
	e.execOwners = func(ids []string) (bool, string, error) { return ids[0] == "com.example.on", "", nil }
	for _, id := range []string{"com.example.off", "com.example.on"} {
		p := filepath.Join(t.TempDir(), "A.app")
		if err := os.Mkdir(p, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := e.owed.Add(id, p, id, e.now()); err != nil {
			t.Fatal(err)
		}
	}
	first, second := e.OpenOwed(context.Background()), e.OpenOwed(context.Background())
	if len(first) != 1 || len(second) != 0 || len(opened) != 1 || opened[0] != "com.example.off" {
		t.Fatalf("%v %v %v", first, second, opened)
	}
}
