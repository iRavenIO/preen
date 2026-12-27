//go:build preentest

package memory

import (
	"context"
	"errors"
	"testing"
)

func setupStubs(t *testing.T, procs []Process, unread int) {
	t.Helper()
	t.Cleanup(SetKernelForTest(func() (Raw, error) { return recorded(), nil }))
	t.Cleanup(SetProcessesForTest(func() ([]Process, int, error) { return procs, unread, nil }))
	t.Cleanup(SetBundleIDForTest(func(path string) string {
		switch path {
		case "/Applications/A.app":
			return "org.example.a"
		case "/Applications/B.app":
			return "org.example.b"
		}
		return ""
	}))
	t.Cleanup(SetAppKindForTest(func(pid int) (bool, bool) { return true, true }))
	t.Cleanup(SetSelfForTest(900, 800, "/usr/local/bin/preen-engine"))
}

func TestTakeFailsClosedWithNoStubs(t *testing.T) {
	if _, err := Take(context.Background()); err == nil {
		t.Fatal("Take succeeded with no stubs")
	}
	// Each stub alone is not enough.
	t.Cleanup(SetKernelForTest(func() (Raw, error) { return recorded(), nil }))
	if _, err := Take(context.Background()); err == nil {
		t.Fatal("Take succeeded with only the kernel stub")
	}
	t.Cleanup(SetProcessesForTest(func() ([]Process, int, error) { return nil, 0, nil }))
	if _, err := Take(context.Background()); err == nil {
		t.Fatal("Take succeeded without an own identity")
	}
}

func TestTakeSnapshot(t *testing.T) {
	setupStubs(t, []Process{
		p(1, "/Applications/A.app/Contents/MacOS/A", 700),
		p(2, "/Applications/B.app/Contents/MacOS/B", 900),
		p(3, "/usr/bin/x", 5),
	}, 211)
	s, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.ID) != 16 || s.Taken.IsZero() {
		t.Errorf("id %q taken %v", s.ID, s.Taken)
	}
	if s.Unread != 211 {
		t.Errorf("unread = %d", s.Unread)
	}
	if s.Stats.Pressure != PressureNormal || s.Stats.Installed != 16*gib {
		t.Errorf("stats = %v", s.Stats)
	}
	if len(s.Rows) != 3 || s.Rows[0].Name != "B" || s.Rows[1].BundleID != "org.example.a" || s.Rows[2].Key != "pid:3" {
		t.Errorf("rows = %+v", s.Rows)
	}
	if !s.Rows[0].Quittable || s.Rows[2].WhyNot != WhyNotApp {
		t.Errorf("quit flags = %+v", s.Rows)
	}
	s2, err := Take(context.Background())
	if err != nil || s2.ID == s.ID {
		t.Errorf("second snapshot id %v err %v", s2, err)
	}
}

func TestTakeEmptyProcessList(t *testing.T) {
	setupStubs(t, nil, 0)
	s, err := Take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.Rows == nil || len(s.Rows) != 0 || s.Unread != 0 {
		t.Errorf("snapshot = %+v", s)
	}
}

func TestTakeErrorsPass(t *testing.T) {
	setupStubs(t, nil, 0)
	boom := errors.New("boom")
	t.Cleanup(SetKernelForTest(func() (Raw, error) { return Raw{}, boom }))
	if _, err := Take(context.Background()); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
	t.Cleanup(SetKernelForTest(func() (Raw, error) { r := recorded(); r.PageSize = 0; return r, nil }))
	if _, err := Take(context.Background()); err == nil {
		t.Error("zero page size passed")
	}
}

func TestTakeCancelled(t *testing.T) {
	setupStubs(t, nil, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Take(ctx); err == nil {
		t.Error("cancelled context passed")
	}
}

func TestSetterRestores(t *testing.T) {
	restore := SetKernelForTest(func() (Raw, error) { return recorded(), nil })
	restore()
	if _, err := readKernel(); err == nil {
		t.Error("stub still set after restore")
	}
}
