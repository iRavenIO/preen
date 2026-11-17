//go:build preentest

package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"gitlab.com/koushamad/preen/core/root"
	"gitlab.com/koushamad/preen/core/startup"
)

// When the person's groups cannot be read, the root scan leaves the applications
// module out: no app is offered to the root route. With the groups known the
// module is asked for (here the catalogue has none, so the scan says so).
func TestRootScanWithoutGroupsLeavesTheApplicationsOut(t *testing.T) {
	w := newRWorld(t, rootYAML)
	defer root.SetGroupsForTest(func(uint32) ([]uint32, error) { return nil, errors.New("no user database") })()
	if _, err := w.e.Scan(context.Background(), w.person, []string{"cleanup", "applications"}, nil); err != nil {
		t.Fatalf("a scan whose groups are unknown: %v", err)
	}
	if _, err := w.e.Scan(context.Background(), w.person, []string{"applications"}, nil); err == nil {
		t.Error("a scan of the applications alone, with no groups, was taken")
	}
	root.SetGroupsForTest(func(uint32) ([]uint32, error) { return []uint32{20, 80}, nil })
	if _, err := w.e.Scan(context.Background(), w.person, []string{"cleanup", "applications"}, nil); err == nil {
		t.Error("with the groups known the applications module was left out")
	}
}

// The running program of a system job comes from launchd, and a program that
// launchd does not print stays empty (unknown).
func TestSystemRootJobsMapsPidAndProgram(t *testing.T) {
	text := func(label string, extra ...string) string {
		return "system/" + label + " = {\n\tactive count = 1\n\tpath = /Library/LaunchDaemons/" + label + ".plist\n\ttype = LaunchDaemon\n\tstate = running\n\t" +
			strings.Join(extra, "\n\t") + "\n}\n"
	}
	defer startup.SetLaunchctlForTest(func(args []string) (int, string, error) {
		switch strings.Join(args, " ") {
		case "print system/com.a.run":
			return 0, text("com.a.run", "pid = 321", "program = /Library/PrivilegedHelperTools/com.a.run"), nil
		case "print system/com.a.noprog":
			return 0, text("com.a.noprog", "pid = 77"), nil
		}
		return 1, "", nil
	})()
	jobs, err := systemRootJobs(context.Background(), []string{"com.a.run", "com.a.noprog", "com.a.gone"})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 || jobs[0].PID != 321 || jobs[0].Exe != "/Library/PrivilegedHelperTools/com.a.run" ||
		jobs[1].PID != 77 || jobs[1].Exe != "" || jobs[2].PID != 0 || jobs[2].Exe != "" {
		t.Errorf("%+v", jobs)
	}
	if _, err := systemRootJobs(context.Background(), []string{"not a label"}); err == nil {
		t.Error("a bad label was taken")
	}
}
