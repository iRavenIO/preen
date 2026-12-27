//go:build preentest

package act

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// agentFinding is a harmful file that an agent of the world's LaunchAgents
// folder starts.
func agentFinding(t *testing.T) (r *rootEnv, target, plist string, fd scan.Finding) {
	t.Helper()
	r = newRootEnv(t)
	agents := filepath.Join(r.base, "LaunchAgents")
	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetStarterDirsForTest([]string{r.daemons, agents}))
	target = r.sysFile("evil", "payload")
	made := r.daemon("com.x.evil", target)
	plist = filepath.Join(agents, "com.x.evil.plist")
	if err := os.Rename(made, plist); err != nil {
		t.Fatal(err)
	}
	fd = finding("a1", target, scan.GroupMalware)
	fd.StartedBy = "launch agent com.x.evil (" + plist + ")"
	return r, target, plist, fd
}

func TestRootRunStopsAnAgentAndLeavesItsPlist(t *testing.T) {
	r, target, plist, fd := agentFinding(t)
	p := r.rootPlan(fd)
	if it := p.Items[0]; it.Refused != "" || it.Agent != plist {
		t.Fatalf("%+v", it)
	}
	ops := &fakeOps{}
	res := r.execRoot(p, ops, true)[0]
	if res.State != StateDone || res.Line != "Moved to Preen's quarantine. "+keptAgentLine {
		t.Fatalf("%+v", res)
	}
	if len(ops.calls) != 1 || ops.calls[0] != "turnoff com.x.evil dry=false" {
		t.Fatalf("%v", ops.calls)
	}
	if exists(target) || !exists(plist) || len(r.quarantined()) != 1 {
		t.Fatalf("target %v plist %v entries %v", exists(target), exists(plist), r.quarantined())
	}
	moved, err := os.Lstat(filepath.Join(r.quarantined()[0], slotItem))
	if err != nil || moved.Mode()&0o111 != 0 {
		t.Fatalf("the file can still be started: %v %v", moved, err)
	}
}

func TestRootDryRunOfAnAgentChangesNothing(t *testing.T) {
	r, target, plist, fd := agentFinding(t)
	ops := &fakeOps{}
	res := r.execRoot(r.rootPlan(fd), ops, false)[0]
	steps := strings.Join(res.Steps, " ")
	if res.State != StateDryRun || !strings.Contains(steps, keptAgentLine) || strings.Contains(steps, "job's file") {
		t.Fatalf("%+v", res)
	}
	if !exists(target) || !exists(plist) || len(ops.calls) != 1 || ops.calls[0] != "turnoff com.x.evil dry=true" {
		t.Fatalf("%v", ops.calls)
	}
}

func TestRootRunAnAgentThatCannotBeStoppedMovesNothing(t *testing.T) {
	r, target, plist, fd := agentFinding(t)
	ops := &fakeOps{turnErr: errors.New("Preen cannot stop it.")}
	res := r.execRoot(r.rootPlan(fd), ops, true)[0]
	if res.State != StateFailed || res.Reason != ReasonTurnOffFailed || strings.Contains(res.Line, keptAgentLine) {
		t.Fatalf("%+v", res)
	}
	if !exists(target) || !exists(plist) || len(r.quarantined()) != 0 {
		t.Fatalf("something moved: %v", r.quarantined())
	}
}

func TestRootRunAgentPlistChangedAfterThePlanIsRefused(t *testing.T) {
	r, target, plist, fd := agentFinding(t)
	p := r.rootPlan(fd)
	if err := os.WriteFile(plist, []byte("another job altogether"), 0o644); err != nil {
		t.Fatal(err)
	}
	ops := &fakeOps{}
	res := r.execRoot(p, ops, true)[0]
	if res.State != StateRefused || res.Reason != ReasonChanged || len(ops.calls) != 0 || !exists(target) {
		t.Fatalf("%+v %v", res, ops.calls)
	}
}

func TestRootRunAgentFileSwappedAfterThePlanIsRefused(t *testing.T) {
	r, target, _, fd := agentFinding(t)
	p := r.rootPlan(fd)
	if err := os.Rename(target, target+".old"); err != nil {
		t.Fatal(err)
	}
	r.sysFile("evil", "somebody's other file")
	ops := &fakeOps{}
	res := r.execRoot(p, ops, true)[0]
	if res.State != StateRefused || len(ops.calls) != 0 || !exists(target) || len(r.quarantined()) != 0 {
		t.Fatalf("%+v %v", res, ops.calls)
	}
}

// An agent in the person's own Library is not the helper's: the root plan takes
// no job from there, so nothing asks root to stop it.
func TestRootPlanTakesNoAgentOfThePerson(t *testing.T) {
	r, _, plist, fd := agentFinding(t)
	mine := filepath.Join(r.home, "Library", "LaunchAgents", "com.x.evil.plist")
	if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(plist, mine); err != nil {
		t.Fatal(err)
	}
	fd.StartedBy = "launch agent com.x.evil (" + mine + ")"
	p := r.rootPlan(fd)
	if it := p.Items[0]; it.Agent != "" {
		t.Fatalf("%+v", it)
	}
	ops := &fakeOps{}
	r.execRoot(p, ops, true)
	if len(ops.calls) != 0 || !exists(mine) {
		t.Fatalf("%v", ops.calls)
	}
}
