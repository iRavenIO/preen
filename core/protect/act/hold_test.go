//go:build preentest

package act

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// The content is compared right before the rename: a file whose identity is
// that of the list but whose hash is not stays.
func TestHoldHashIsCheckedAtTheMove(t *testing.T) {
	e := newEnv(t)
	p := e.write("work/a.sh", 0o755, "#!/bin/sh\n")
	in, err := NewInspector(e.home)
	if err != nil {
		t.Fatal(err)
	}
	f, reason, line := in.Inspect(p)
	if reason != "" {
		t.Fatal(reason, line)
	}
	f.ID = "one"
	plan, dropped, err := BuildHoldPlan(context.Background(), e.home, Origin{Agent: "A", Session: "s"}, []HoldFile{f})
	if err != nil || len(dropped) != 0 || plan.Files[0].SHA256 == "" {
		t.Fatal(plan, dropped, err)
	}
	plan.Files[0].SHA256 = strings.Repeat("0", 64)
	if _, err := ExecuteHold(context.Background(), plan, []string{"one"}, RunOptions{Apply: true, Log: e.log}); !errors.Is(err, ErrDigest) {
		t.Fatalf("a changed plan: %v", err)
	}
	plan.Digest = holdDigest(plan)
	rs, err := ExecuteHold(context.Background(), plan, []string{"one"}, RunOptions{Apply: true, Log: e.log})
	if err != nil || len(rs) != 1 || rs[0].State != StateFailed || rs[0].Reason != ReasonChanged {
		t.Fatalf("%+v %v", rs, err)
	}
	if !exists(p) || len(e.entries()) != 0 {
		t.Error("the file was moved")
	}
}

// A stop between the change of the modes and the second record.
func TestStopHalfWayStillGivesTheModesBack(t *testing.T) {
	e := newEnv(t)
	p := e.write("work/a.sh", 0o755, "#!/bin/sh\n")
	in, err := NewInspector(e.home)
	if err != nil {
		t.Fatal(err)
	}
	f, reason, line := in.Inspect(p)
	if reason != "" {
		t.Fatal(reason, line)
	}
	f.ID = "one"
	plan, _, err := BuildHoldPlan(context.Background(), e.home, Origin{Agent: "A", Session: "s"}, []HoldFile{f})
	if err != nil {
		t.Fatal(err)
	}
	defer SetAfterStripForTest(func(string) { panic("stopped") })()
	func() {
		defer func() { _ = recover() }()
		_, _ = ExecuteHold(context.Background(), plan, []string{"one"}, RunOptions{Apply: true, Log: e.log})
	}()
	ids := e.entries()
	if len(ids) != 1 || exists(p) {
		t.Fatal("not half way", ids)
	}
	res, err := Restore(e.home, ids[0].ID, true)
	if err != nil || !res.Done {
		t.Fatalf("%+v %v", res, err)
	}
	if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o755 {
		t.Fatalf("%v %v", st.Mode(), err)
	}
	if hasMark(unix.AT_FDCWD, p) {
		t.Error("the mark stayed")
	}
}
