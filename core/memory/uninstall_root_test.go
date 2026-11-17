//go:build preentest

package memory

import (
	"context"
	"errors"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/procs"
)

// Part 8, 6.5: a process of the app's running set that is the program of a job
// of the system domain that the root engine stops does not refuse the app, and
// the re-check leaves exactly those processes out.

const rootDaemonExe = notesApp + "/Contents/Library/LaunchServices/org.example.notes.daemon"

// rootDaemonWorld has only the daemon of the app running, as root runs it.
func rootDaemonWorld(t *testing.T) *uworld {
	t.Helper()
	w := newUWorld(t)
	w.remove(200, 201, 202, 210)
	t.Cleanup(SetProcsForTest(func() (procs.Snap, error) {
		return procs.Snap{Procs: []procs.Process{{PID: 55, Exe: rootDaemonExe}}}, nil
	}))
	return w
}

func notesWithRoot(stops []string, jobs ...RootJob) UninstallApp {
	a := notesAppDef()
	a.RootStops, a.RootJobs = stops, jobs
	return a
}

func TestADaemonThatRootStopsDoesNotRefuseTheApp(t *testing.T) {
	w := rootDaemonWorld(t)
	job := RootJob{Label: "org.example.notes.daemon", PID: 55, Exe: rootDaemonExe}
	app := notesWithRoot([]string{"org.example.notes.daemon"}, job)
	set, err := RunningSet(context.Background(), app)
	if err != nil || set.Refusal != nil {
		t.Fatalf("set %+v err %v", set, err)
	}
	if len(set.Members) != 0 || len(set.RootStopped) != 1 || set.RootStopped[0].PID != 55 {
		t.Errorf("members %v, left out %v", pidsOf(set.Members), pidsOf(set.RootStopped))
	}
	left, err := StillRunning(context.Background(), app)
	if err != nil || len(left) != 0 {
		t.Errorf("the re-check lists %v (%v)", pidsOf(left), err)
	}
	res, err := QuitForUninstall(context.Background(), &seqLog{}, app, UninstallOptions{})
	if err != nil || res.State != StateGone || len(w.askList()) != 0 {
		t.Errorf("quit %+v %v", res, err)
	}
	// Without the stop the same daemon refuses, as before.
	set, _ = RunningSet(context.Background(), notesAppDef())
	if set.Refusal == nil || !strings.Contains(set.Refusal.Detail, "another user") {
		t.Errorf("no refusal without the stop: %+v", set.Refusal)
	}
}

// Exactly those processes are left out: the app's own program that runs beside
// the daemon is still in the set and still asked.
func TestOnlyTheRootJobIsLeftOutOfTheSet(t *testing.T) {
	w := newUWorld(t)
	w.remove(201, 202, 210)
	t.Cleanup(SetProcsForTest(func() (procs.Snap, error) {
		return procs.Snap{Procs: []procs.Process{{PID: 200, Exe: notesApp + mac + "Notes"}, {PID: 55, Exe: rootDaemonExe}}}, nil
	}))
	app := notesWithRoot([]string{"org.example.notes.daemon"}, RootJob{Label: "org.example.notes.daemon", PID: 55, Exe: rootDaemonExe})
	set, err := RunningSet(context.Background(), app)
	if err != nil || set.Refusal != nil || !equalInts(pidsOf(set.Members), []int{200}) {
		t.Fatalf("set %v %+v %v", pidsOf(set.Members), set.Refusal, err)
	}
	left, _ := StillRunning(context.Background(), app)
	if !equalInts(pidsOf(left), []int{200}) {
		t.Errorf("the re-check lists %v", pidsOf(left))
	}
}

// Every other root process keeps the refusal: another pid, another program, a
// label that is not among the stops, a label of another app, no stops at all.
func TestAnyOtherRootProcessKeepsTheRefusal(t *testing.T) {
	rootDaemonWorld(t)
	cases := map[string]UninstallApp{
		"another pid": notesWithRoot([]string{"org.example.notes.daemon"},
			RootJob{Label: "org.example.notes.daemon", PID: 56, Exe: rootDaemonExe}),
		"another program": notesWithRoot([]string{"org.example.notes.daemon"},
			RootJob{Label: "org.example.notes.daemon", PID: 55, Exe: "/usr/libexec/other"}),
		"a label that is not among the stops": notesWithRoot([]string{"org.example.notes.other"},
			RootJob{Label: "org.example.notes.daemon", PID: 55, Exe: rootDaemonExe}),
		"a job of another app": notesWithRoot([]string{"org.example.notes.daemon"},
			RootJob{Label: "com.other.app.daemon", PID: 55, Exe: rootDaemonExe}),
		"jobs but no stops": notesWithRoot(nil,
			RootJob{Label: "org.example.notes.daemon", PID: 55, Exe: rootDaemonExe}),
		"stops but no jobs": notesWithRoot([]string{"org.example.notes.daemon"}),
	}
	for name, app := range cases {
		t.Run(name, func(t *testing.T) {
			set, err := RunningSet(context.Background(), app)
			if err != nil || set.Refusal == nil {
				t.Fatalf("no refusal: %+v %v", set, err)
			}
			left, _ := StillRunning(context.Background(), app)
			if !equalInts(pidsOf(left), []int{55}) {
				t.Errorf("the re-check lists %v", pidsOf(left))
			}
			if res, _ := QuitForUninstall(context.Background(), &seqLog{}, app, UninstallOptions{}); res.State != StateRefused {
				t.Errorf("quit %+v", res)
			}
		})
	}
}

// A second root process of the app that is not a job's program refuses even
// while the job's program passes.
func TestARootProcessBesideTheJobStillRefuses(t *testing.T) {
	w := newUWorld(t)
	w.remove(200, 201, 202, 210)
	t.Cleanup(SetProcsForTest(func() (procs.Snap, error) {
		return procs.Snap{Procs: []procs.Process{{PID: 55, Exe: rootDaemonExe},
			{PID: 77, Exe: notesApp + "/Contents/Library/LaunchServices/org.example.notes.second"}}}, nil
	}))
	app := notesWithRoot([]string{"org.example.notes.daemon"}, RootJob{Label: "org.example.notes.daemon", PID: 55, Exe: rootDaemonExe})
	set, _ := RunningSet(context.Background(), app)
	if set.Refusal == nil || set.Refusal.PID != 77 {
		t.Errorf("refusal %+v", set.Refusal)
	}
	left, _ := StillRunning(context.Background(), app)
	if !equalInts(pidsOf(left), []int{77}) {
		t.Errorf("the re-check lists %v", pidsOf(left))
	}
}

// A job's program whose path the person cannot read is taken by the pid that
// launchd names, when the process table knows its owner and that owner is root or
// a service user, never another person and never the person. A process that
// cannot be read and is not the job's still makes the answer incomplete. Both the
// re-check and the running set are asked.
func TestAJobWhosePathCannotBeReadPassesByItsPid(t *testing.T) {
	rootDaemonWorld(t)
	unseen := func(pid int, owner bool, uid uint32) func() (procs.Snap, error) {
		return func() (procs.Snap, error) {
			return procs.Snap{Unreadable: 1, Unseen: []procs.Unseen{{PID: pid, OwnerKnown: owner, UID: uid, PPID: 1, Name: "org.example.note"}}}, nil
		}
	}
	app := notesWithRoot([]string{"org.example.notes.daemon"}, RootJob{Label: "org.example.notes.daemon", PID: 55, Exe: rootDaemonExe})
	app.Programs = []string{"org.example.notes.daemon"}
	ask := func(name string, snap func() (procs.Snap, error), passes bool) {
		t.Helper()
		defer SetProcsForTest(snap)()
		_, err1 := StillRunning(context.Background(), app)
		set, err2 := RunningSet(context.Background(), app)
		if passes {
			if err1 != nil || err2 != nil || set.Refusal != nil {
				t.Errorf("%s: should pass: %v %v %+v", name, err1, err2, set.Refusal)
			}
			return
		}
		if err1 == nil || err2 == nil {
			t.Errorf("%s: should not pass: %v %v", name, err1, err2)
		}
	}
	ask("the job's pid, owned by root", unseen(55, true, 0), true)
	ask("the job's pid, owned by a service user", unseen(55, true, 241), true)
	ask("another pid", unseen(56, true, 0), false)
	ask("an unknown owner", unseen(55, false, 0), false)
	ask("another person's process with the job's pid", unseen(55, true, 503), false)
	ask("the person's own process with the job's pid", unseen(55, true, 501), false)
}

// A member with no path never passes, whatever its pid.
func TestAMemberWithNoPathNeverPasses(t *testing.T) {
	app := notesWithRoot([]string{"l"}, RootJob{Label: "l", PID: 55, Exe: rootDaemonExe})
	if app.rootPass(55, "") {
		t.Error("a process with no path passed")
	}
	if rest, passed := app.splitRoot([]SetMember{{PID: 55}}, 501); len(rest) != 1 || len(passed) != 0 {
		t.Errorf("rest %v passed %v", rest, passed)
	}
	app.RootJobs[0].Exe = ""
	if app.rootPass(55, rootDaemonExe) {
		t.Error("a job with no path passed a process")
	}
}

// A job whose program launchd did not print (Exe empty) is "program unknown": the
// process passes by its pid alone, and only when its user is root or a service
// user that is not the person. It is neither a mismatch nor a free pass.
func TestAJobWithNoProgramPassesByPidAndRootUserOnly(t *testing.T) {
	rootDaemonWorld(t)
	app := notesWithRoot([]string{"org.example.notes.daemon"}, RootJob{Label: "org.example.notes.daemon", PID: 55})
	ask := func(name string, user func(pid int) (Process, bool, error), job RootJob, passes bool) {
		t.Helper()
		defer SetInspectForTest(user)()
		a := notesWithRoot([]string{"org.example.notes.daemon"}, job)
		left, err1 := StillRunning(context.Background(), a)
		set, err2 := RunningSet(context.Background(), a)
		if passes {
			if err1 != nil || err2 != nil || len(left) != 0 || set.Refusal != nil || len(set.RootStopped) != 1 {
				t.Errorf("%s: should pass: %v %v %v %+v", name, left, err1, err2, set.Refusal)
			}
			return
		}
		if len(left) != 1 || set.Refusal == nil {
			t.Errorf("%s: should refuse: %v %+v", name, left, set.Refusal)
		}
	}
	as := func(uid uint32) func(int) (Process, bool, error) {
		return func(pid int) (Process, bool, error) {
			return Process{PID: pid, UID: uid, Exe: rootDaemonExe}, true, nil
		}
	}
	job := app.RootJobs[0]
	ask("root", as(0), job, true)
	ask("a service user", as(241), job, true)
	ask("another person", as(503), job, false)
	ask("the person's own user", as(501), job, false)
	ask("the user cannot be told", func(int) (Process, bool, error) { return Process{}, false, errors.New("no") }, job, false)
	ask("the process is gone", func(int) (Process, bool, error) { return Process{}, false, nil }, job, false)
	other := job
	other.PID = 56
	ask("another pid", as(0), other, false)
	// A job that names its program is still compared with it (not a free pass).
	named := job
	named.Exe = "/usr/libexec/other"
	ask("a named program that is another", as(0), named, false)
	// A label that is not among the stops never passes, program or not.
	if a := notesWithRoot([]string{"org.example.notes.other"}, job); a.rootProgramUnknown(55) {
		t.Error("a label that is not among the stops passed")
	}
}

// A member that the person's own list saw carries its user, so no question is
// asked of the system.
func TestAMemberOfThePersonsListIsJudgedByItsOwnUser(t *testing.T) {
	app := notesWithRoot([]string{"l"}, RootJob{Label: "l", PID: 55})
	rest, passed := app.splitRoot([]SetMember{{PID: 55, Exe: rootDaemonExe, UID: 0, Matched: MatchBundle}, {PID: 55, Exe: rootDaemonExe, UID: 503, Matched: MatchBundle}}, 501)
	if len(passed) != 1 || passed[0].UID != 0 || len(rest) != 1 || rest[0].UID != 503 {
		t.Errorf("rest %v passed %v", rest, passed)
	}
}
