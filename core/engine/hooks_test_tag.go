//go:build preentest

package engine

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/trash"
)

var (
	hookNow      func() time.Time   // the clock of every engine built from now on; nil means time.Now
	hookOpen     scanner.OpenLookup // who has a Files item open; nil means nobody has anything open
	hookMu       sync.Mutex
	hookRunning  = map[string]string{} // owner -> display name of the app that runs
	hookApps2    = map[string]string{} // bundle id -> bundle path of a running app that can be quit
	hookFree     func() (int64, error) // nil: free space is not measured
	hookExes     []string              // executables declared as running, absolute paths
	hookNotReady bool                  // a module that is not ready may be scanned
	hookAppKnown func(id string) (bool, error)
	hookExe      *string // the executable declared as running the engine
	// The system actions of an uninstall and the wait for a decision. With none
	// set, the real controls are used, and package memory, startup and perms are
	// closed in a test build: nothing can be quit, stopped or reset.
	hookApps         executor.AppControl
	hookJobs         executor.JobControl
	hookPerms        executor.PermControl
	hookDecisionWait time.Duration
)

// SetAppControlForTest replaces what the quit asks of the system, for every
// engine built from now on that has no control of its own. It exists only in
// test builds. The returned function puts the previous setting back.
func SetAppControlForTest(c executor.AppControl) (restore func()) {
	hookMu.Lock()
	prev := hookApps
	hookApps = c
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookApps = prev
		hookMu.Unlock()
	}
}

// SetJobControlForTest replaces what the stop of a job asks of launchd. It
// exists only in test builds. The returned function puts the previous setting
// back.
func SetJobControlForTest(c executor.JobControl) (restore func()) {
	hookMu.Lock()
	prev := hookJobs
	hookJobs = c
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookJobs = prev
		hookMu.Unlock()
	}
}

// SetPermControlForTest replaces what the permissions list and the reset ask of
// macOS. It exists only in test builds. The returned function puts the previous
// setting back.
func SetPermControlForTest(c executor.PermControl) (restore func()) {
	hookMu.Lock()
	prev := hookPerms
	hookPerms = c
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookPerms = prev
		hookMu.Unlock()
	}
}

// SetDecisionWaitForTest shortens how long a run waits for the person's
// decision about an app that stayed running. It exists only in test builds. The
// returned function puts the previous setting back.
func SetDecisionWaitForTest(d time.Duration) (restore func()) {
	hookMu.Lock()
	prev := hookDecisionWait
	hookDecisionWait = d
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookDecisionWait = prev
		hookMu.Unlock()
	}
}

// SetNowForTest sets the clock of every engine built from now on that has none of
// its own. The Files module reads the clock for its recent rule, and the date
// added of a file a test makes is the real now, so a test that wants old files
// sets a clock later than that. It exists only in test builds. The returned
// function puts the previous setting back.
func SetNowForTest(now func() time.Time) (restore func()) {
	hookMu.Lock()
	prev := hookNow
	hookNow = now
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookNow = prev
		hookMu.Unlock()
	}
}

// SetOpenForTest replaces the lookup of open files that the Files scan, plan and
// run ask, for every engine built from now on that has none of its own. The
// default in a test build is that nothing is open: a test never reads the real
// process list. It exists only in test builds. The returned function puts the
// previous setting back.
func SetOpenForTest(f scanner.OpenLookup) (restore func()) {
	hookMu.Lock()
	prev := hookOpen
	hookOpen = f
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookOpen = prev
		hookMu.Unlock()
	}
}

// SetAllowNotReadyForTest lets Engine.Scan accept a module that is described
// but not ready, so that a test can scan a module before it is released. The
// default is that it is refused, as in a release build. It exists only in test
// builds. The returned function puts the previous setting back.
func SetAllowNotReadyForTest(allow bool) (restore func()) {
	hookMu.Lock()
	prev := hookNotReady
	hookNotReady = allow
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookNotReady = prev
		hookMu.Unlock()
	}
}

// allowNotReady says whether a module that is not ready may be scanned.
func allowNotReady() bool {
	hookMu.Lock()
	defer hookMu.Unlock()
	return hookNotReady
}

// SetFreeForTest sets what the free space of the home volume reads, for every
// engine built from now on that has no free space seam of its own. The default
// in a test build is that it cannot be measured. It exists only in test
// builds. The returned function puts the previous setting back.
func SetFreeForTest(free func() (int64, error)) (restore func()) {
	hookMu.Lock()
	prev := hookFree
	hookFree = free
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookFree = prev
		hookMu.Unlock()
	}
}

// SetRunningForTest says which owners run, and under which name, for every
// engine built from now on that has no process seams of its own. The default
// in a test build is that nothing runs: a test never looks at the real
// process list. It exists only in test builds. The returned function puts
// the previous setting back.
func SetRunningForTest(running map[string]string) (restore func()) {
	hookMu.Lock()
	prev := hookRunning
	hookRunning = map[string]string{}
	for k, v := range running {
		hookRunning[k] = v
	}
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookRunning = prev
		hookMu.Unlock()
	}
}

// SetRunningExesForTest declares which executables run, by absolute path, for
// the question "does something run inside this folder". The default in a
// test build is that nothing runs. It exists only in test builds. The
// returned function puts the previous setting back.
func SetRunningExesForTest(exes []string) (restore func()) {
	hookMu.Lock()
	prev := hookExes
	hookExes = append([]string(nil), exes...)
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookExes = prev
		hookMu.Unlock()
	}
}

// SetAppKnownForTest replaces the answer to "is an app with this bundle id
// installed", which the plan and the executor ask for a leftover. The default in
// a test build is apps.KnownToLaunchServices over the stand-in of package apps
// (see apps.SetLaunchServicesForTest); Launch Services is never asked. It
// exists only in test builds. The returned function puts the previous setting
// back.
func SetAppKnownForTest(f func(id string) (bool, error)) (restore func()) {
	hookMu.Lock()
	prev := hookAppKnown
	hookAppKnown = f
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookAppKnown = prev
		hookMu.Unlock()
	}
}

// SetEngineExeForTest declares which executable runs the engine, for the rule
// that a bundle holding it is never moved. The default in a test build is the
// test binary itself, which no fake bundle holds. It exists only in test
// builds. The returned function puts the previous setting back.
func SetEngineExeForTest(exe string) (restore func()) {
	hookMu.Lock()
	prev := hookExe
	hookExe = &exe
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookExe = prev
		hookMu.Unlock()
	}
}

var hookRoot *bool // declared answer to "does the engine run as root"

// SetRunningAsRootForTest declares whether the engine runs as root, for the
// rule that an app is never moved by root. The default in a test build is the
// real answer, which is no. It exists only in test builds. The returned
// function puts the previous setting back.
func SetRunningAsRootForTest(root bool) (restore func()) {
	hookMu.Lock()
	prev := hookRoot
	hookRoot = &root
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookRoot = prev
		hookMu.Unlock()
	}
}

// isRoot says whether the engine runs as root: the declared answer, or the
// real one.
func isRoot() bool {
	hookMu.Lock()
	r := hookRoot
	hookMu.Unlock()
	if r != nil {
		return *r
	}
	return plan.RunsAsRoot()
}

// engineExe says which executable runs the engine: the declared one, or the
// test binary.
func engineExe() (string, error) {
	hookMu.Lock()
	e := hookExe
	hookMu.Unlock()
	if e != nil {
		return *e, nil
	}
	return realExe()
}

// appKnown answers from the test setting. With none set it asks
// apps.KnownToLaunchServices, which in a test build uses the stand-in of package
// apps and never the real Launch Services, so that the scan, the plan and the
// run give one answer to a test that sets only that stand-in.
func appKnown(id string) (bool, error) {
	hookMu.Lock()
	f := hookAppKnown
	hookMu.Unlock()
	if f == nil {
		return apps.KnownToLaunchServices(id)
	}
	return f(id)
}

// runningInside answers whether a process runs from an executable inside dir
// and under which name. In a test build it uses the declared executables and
// never reads the real process list.
func runningInside(dir string) (who string, running bool, err error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return "", false, fmt.Errorf("engine: %q is not an absolute clean path", dir)
	}
	hookMu.Lock()
	exes := append([]string(nil), hookExes...)
	hookMu.Unlock()
	base := strings.ToLower(dir)
	for _, e := range exes {
		l := strings.ToLower(filepath.Clean(e))
		if l == base || strings.HasPrefix(l, strings.TrimSuffix(base, "/")+"/") {
			return filepath.Base(e), true, nil
		}
	}
	return "", false, nil
}

// SetOwnerAppsForTest says which running owners are apps that can be quit:
// bundle id to bundle path. An id also has to be in SetRunningForTest. It
// exists only in test builds. The returned function puts the previous setting
// back.
func SetOwnerAppsForTest(apps map[string]string) (restore func()) {
	hookMu.Lock()
	prev := hookApps2
	hookApps2 = map[string]string{}
	for k, v := range apps {
		hookApps2[k] = v
	}
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookApps2 = prev
		hookMu.Unlock()
	}
}

func hookCheck() scanner.OwnerCheck {
	hookMu.Lock()
	run := map[string]string{}
	for k, v := range hookRunning {
		run[k] = v
	}
	appPaths := map[string]string{}
	for k, v := range hookApps2 {
		appPaths[k] = v
	}
	hookMu.Unlock()
	return scanner.OwnerCheck{
		Running: func(owners []string) (bool, string, error) {
			for _, o := range owners {
				if _, ok := run[o]; ok {
					return true, o, nil
				}
			}
			return false, "", nil
		},
		Name: func(o string) string { return run[o] },
		App: func(o string) (string, string, bool) {
			path, ok := appPaths[o]
			name, running := run[o]
			if !ok || !running {
				return "", "", false
			}
			return name, path, true
		},
	}
}

// hookSeams fills the process seams that a test left empty. Free space is
// not measured by default in a test build, so no test reads the real disk.
func hookSeams(s *seams) {
	// A test build has no system recycler to pass in: the stand-in of package
	// trash, which cannot reach anything outside the fake home.
	if s.recycler == nil {
		s.recycler = trash.DefaultRecycler()
	}
	hookMu.Lock()
	if s.apps == nil {
		s.apps = hookApps
	}
	if s.jobs == nil {
		s.jobs = hookJobs
	}
	if s.perms == nil {
		s.perms = hookPerms
	}
	if s.decisionWait == 0 {
		s.decisionWait = hookDecisionWait
	}
	hookMu.Unlock()
	hookMu.Lock()
	if s.now == nil && hookNow != nil {
		s.now = hookNow
	}
	hookMu.Unlock()
	if s.openBy == nil {
		s.openBy = func(ctx context.Context, targets []scanner.OpenTarget) []scanner.OpenState {
			hookMu.Lock()
			f := hookOpen
			hookMu.Unlock()
			if f == nil {
				return make([]scanner.OpenState, len(targets))
			}
			return f(ctx, targets)
		}
	}
	if s.free == nil {
		s.free = func() (int64, error) {
			hookMu.Lock()
			f := hookFree
			hookMu.Unlock()
			if f == nil {
				return 0, errors.New("free space not measured in a test build")
			}
			return f()
		}
	}
	if s.scanOwners == nil {
		s.scanOwners = func() (scanner.OwnerCheck, error) { return hookCheck(), nil }
	}
	if s.planOwners == nil {
		s.planOwners = func() (scanner.OwnerCheck, error) { return hookCheck(), nil }
	}
	if s.execOwners == nil {
		s.execOwners = func(o []string) (bool, string, error) { return hookCheck().Running(o) }
	}
}

var hookRootCat *catalogue.Catalogue // the catalogue of every root engine built from now on

// SetRootCatalogueForTest sets the catalogue the root engine loads, for every
// root engine built from now on: a test catalogue with entries of scope root,
// since the built-in catalogue has none yet. It exists only in test builds. The
// returned function puts the previous setting back.
func SetRootCatalogueForTest(c *catalogue.Catalogue) (restore func()) {
	hookMu.Lock()
	prev := hookRootCat
	hookRootCat = c
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookRootCat = prev
		hookMu.Unlock()
	}
}

// rootHookSeams fills the seams of a root engine that a test left empty: the
// declared catalogue, the declared clock, and the declared running programs, so
// that no test reads the real process list.
func rootHookSeams(s *rootSeams) {
	hookMu.Lock()
	if s.cat == nil {
		s.cat = hookRootCat
	}
	if s.now == nil && hookNow != nil {
		s.now = hookNow
	}
	hookMu.Unlock()
	if s.scanOwners == nil {
		s.scanOwners = func() (scanner.OwnerCheck, error) { return hookCheck(), nil }
	}
	if s.planOwners == nil {
		s.planOwners = func() (scanner.OwnerCheck, error) { return hookCheck(), nil }
	}
	if s.execOwners == nil {
		s.execOwners = func(o []string) (bool, string, error) { return hookCheck().Running(o) }
	}
}

var hookLimits *[3]time.Duration // declared limits of the Overview's steps

// SetOverviewLimitsForTest shortens the time limits of the Overview's steps
// (each storage step, memory, startup) for every Overview run from now on. It
// exists only in test builds; a release build has the constants. The returned
// function puts the previous setting back.
func SetOverviewLimitsForTest(storage, mem, start time.Duration) (restore func()) {
	hookMu.Lock()
	prev := hookLimits
	hookLimits = &[3]time.Duration{storage, mem, start}
	hookMu.Unlock()
	return func() {
		hookMu.Lock()
		hookLimits = prev
		hookMu.Unlock()
	}
}

// overviewLimits are the declared limits, or the constants.
func overviewLimits() (storage, mem, start time.Duration) {
	hookMu.Lock()
	l := hookLimits
	hookMu.Unlock()
	if l != nil {
		return l[0], l[1], l[2]
	}
	return OverviewStorageLimit, OverviewMemoryLimit, OverviewStartupLimit
}

// SetReopenForTest stands in for the opening of an owed app. It returns the
// function that puts the real one back.
func SetReopenForTest(open func(ctx context.Context, bundlePath, bundleID string) error) (restore func()) {
	old := reopenApp
	reopenApp = open
	return func() { reopenApp = old }
}
