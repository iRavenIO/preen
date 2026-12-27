package codesig

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestVerifyStrictBounds(t *testing.T) {
	dir := tmp(t) + "/A.app"
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	c := newWith(fixed(Info{}, nil), time.Second, 0, 1)
	c.strictRead = func(string, bool) (Info, error) { <-release; return Info{DeveloperI: true}, nil }
	c.strictTimeout = 20 * time.Millisecond
	if _, err := c.VerifyStrict(t.Context(), dir); !errors.Is(err, ErrTimeout) {
		t.Error(err)
	}
	// The slot is still taken: the next check waits for it, as long as its
	// limit and its context allow.
	if _, err := c.VerifyStrict(t.Context(), dir); !errors.Is(err, ErrTimeout) {
		t.Error(err)
	}
	stopped, stop := context.WithCancel(t.Context())
	c.strictTimeout = time.Minute
	time.AfterFunc(10*time.Millisecond, stop)
	if _, err := c.VerifyStrict(stopped, dir); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	// Its slot is its own: a snapshot read is not held up, and has its budget.
	if _, err := c.Bundle(dir); !errors.Is(err, ErrBudget) {
		t.Error(err)
	}
	// It gets the slot once the earlier call returns.
	time.AfterFunc(20*time.Millisecond, func() { close(release) })
	c.strictTimeout = time.Second
	// The budget of a snapshot is spent, and does not count here.
	if f, err := c.VerifyStrict(t.Context(), dir); err != nil || f.Kind != DeveloperID {
		t.Error(f, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	c.strictRead = func(string, bool) (Info, error) { cancel(); time.Sleep(50 * time.Millisecond); return Info{}, nil }
	if _, err := c.VerifyStrict(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestVerifyStrictPath(t *testing.T) {
	root := tmp(t)
	dir := root + "/A.app"
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, root+"/L.app"); err != nil {
		t.Fatal(err)
	}
	c := newWith(fixed(Info{}, nil), time.Second, 1, 1)
	c.strictRead = func(string, bool) (Info, error) {
		os.Rename(dir, root+"/B.app")
		os.Mkdir(dir, 0o755)
		return Info{}, nil
	}
	if _, err := c.VerifyStrict(t.Context(), dir); !errors.Is(err, ErrChanged) {
		t.Error(err)
	}
	if _, err := c.VerifyStrict(t.Context(), root+"/L.app"); !errors.Is(err, ErrLink) {
		t.Error(err)
	}
	if _, err := c.VerifyStrict(t.Context(), "A.app"); !errors.Is(err, ErrBadRequest) {
		t.Error(err)
	}
}
