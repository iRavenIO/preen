//go:build preentest

package helper

import (
	"testing"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// A program too large to check in full starts as unknown, is not read again at
// its next start, is never remembered as clean and is not counted as missed.
func TestMonitorPartOnlyProgram(t *testing.T) {
	f := newFake(1)
	path := changedDir + "big"
	f.answers[path] = scan.CheckResult{Verdict: scan.CheckUnknown, PartOnly: true, Why: "large"}
	m, c := checkHub(t, MonitorConfig{Load: loads(f)})
	for range 2 {
		if r := monCall(t, c, checkReq(path, 7)); r["verdict"] != string(scan.CheckUnknown) {
			t.Fatalf("answer: %v", r)
		}
		monCall(t, c, changedReq(path, 7))
	}
	drain(t, c, f)
	until(t, "the queue is empty", func() bool {
		m.checks.mu.Lock()
		defer m.checks.mu.Unlock()
		return len(m.checks.changed) == 0
	})
	n := 0
	for _, call := range f.seen() {
		if call.Path == path {
			n++
		}
	}
	if n != 1 || m.checks.missedCount() != 0 {
		t.Errorf("read %d times, missed %d", n, m.checks.missedCount())
	}
	if _, ok := m.checks.remembered(scan.FileID{Dev: 1, Ino: 7, Size: 10, CtimeSec: 5, CtimeNsec: 6}); ok {
		t.Error("remembered as harmful")
	}
}
