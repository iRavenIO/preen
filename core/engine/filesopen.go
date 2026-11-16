package engine

import (
	"context"

	"gitlab.com/koushamad/preen/core/procs"
	"gitlab.com/koushamad/preen/core/scanner"
)

// procsOpen is the real lookup of open files: one pass over the open files of
// the person's own processes (package procs) for all the targets. A test build
// never reaches it: hookSeams gives every test engine a lookup of its own.
func procsOpen(_ context.Context, targets []scanner.OpenTarget) []scanner.OpenState {
	asked := make([]procs.OpenTarget, len(targets))
	for i, t := range targets {
		asked[i] = procs.OpenTarget{Paths: t.Paths, Dev: t.Dev, Ino: t.Ino, Tree: t.Tree}
	}
	got := procs.OpenBy(asked)
	out := make([]scanner.OpenState, len(targets))
	for i := range out {
		if i < len(got) {
			out[i] = scanner.OpenState{By: got[i].By, Unknown: got[i].Unknown, Why: got[i].Why}
		} else {
			out[i].Unknown = true
		}
	}
	return out
}
