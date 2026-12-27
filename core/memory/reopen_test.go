//go:build preentest

package memory

import (
	"context"
	"errors"
	"testing"
)

type openCall struct{ bundle, id string }

func fakeOpen(result int) (*[]openCall, func()) {
	var calls []openCall
	restore := SetOpenForTest(func(b, id string) int {
		calls = append(calls, openCall{b, id})
		return result
	})
	return &calls, restore
}

func TestReopenAppOpens(t *testing.T) {
	calls, restore := fakeOpen(1)
	defer restore()
	if err := ReopenApp(context.Background(), "/Applications/Foo.app", "com.foo"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || (*calls)[0] != (openCall{"/Applications/Foo.app", "com.foo"}) {
		t.Errorf("calls: %v", *calls)
	}
}

func TestReopenAppNotSame(t *testing.T) {
	_, restore := fakeOpen(2)
	defer restore()
	err := ReopenApp(context.Background(), "/Applications/Foo.app", "com.foo")
	if !errors.Is(err, ErrReopenNotSame) {
		t.Errorf("got %v", err)
	}
}

func TestReopenAppFailed(t *testing.T) {
	_, restore := fakeOpen(0)
	defer restore()
	err := ReopenApp(context.Background(), "/Applications/Foo.app", "com.foo")
	if !errors.Is(err, ErrReopenFailed) {
		t.Errorf("got %v", err)
	}
}

func TestReopenAppRefusesBadPath(t *testing.T) {
	calls, restore := fakeOpen(1)
	defer restore()
	for _, p := range []string{"Foo.app", "/Applications/../Foo.app", "/Applications/Foo", "/Applications/Foo.app/", ""} {
		if err := ReopenApp(context.Background(), p, "com.foo"); err == nil {
			t.Errorf("%q: no error", p)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("the fake was called: %v", *calls)
	}
}

func TestReopenAppRefusesEmptyID(t *testing.T) {
	calls, restore := fakeOpen(1)
	defer restore()
	if err := ReopenApp(context.Background(), "/Applications/Foo.app", ""); err == nil {
		t.Error("no error")
	}
	if len(*calls) != 0 {
		t.Errorf("the fake was called: %v", *calls)
	}
}

func TestReopenAppCancelled(t *testing.T) {
	calls, restore := fakeOpen(1)
	defer restore()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ReopenApp(ctx, "/Applications/Foo.app", "com.foo"); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if len(*calls) != 0 {
		t.Errorf("the fake was called: %v", *calls)
	}
}

func TestReopenAppNoAppKit(t *testing.T) {
	restore := SetOpenForTest(nil)
	defer restore()
	err := ReopenApp(context.Background(), "/Applications/Foo.app", "com.foo")
	if err == nil || err.Error() != "reopen: this engine cannot open apps" {
		t.Errorf("got %v", err)
	}
}
