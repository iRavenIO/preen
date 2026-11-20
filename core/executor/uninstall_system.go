package executor

import (
	"context"
	"errors"
	"strings"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/perms"
	"gitlab.com/koushamad/preen/core/startup"
)

// The system implementations of the seams of uninstall.go. They are plain
// calls to the packages that do the work, with every rule of those packages.
// The engine puts them in Deps; nothing in a request can choose another.

type systemApps struct{}

// SystemApps returns the AppControl that asks macOS.
func SystemApps() AppControl { return systemApps{} }

func (systemApps) RunningSet(ctx context.Context, app memory.UninstallApp) (memory.QuitSet, error) {
	return memory.RunningSet(ctx, app)
}

func (systemApps) Programs(app memory.UninstallApp) ([]string, error) { return memory.ProgramsOf(app) }

func (systemApps) Quit(ctx context.Context, l memory.Logger, app memory.UninstallApp, opt memory.UninstallOptions) (memory.UninstallResult, error) {
	return memory.QuitForUninstall(ctx, l, app, opt)
}

func (systemApps) WaitClear(ctx context.Context, app memory.UninstallApp) ([]memory.SetMember, error) {
	return memory.WaitClear(ctx, app)
}

// Force takes a fresh snapshot of the Memory module, which keeps it, finds the
// row of the app by its bundle path, and force-quits it with memory.Quit, whose
// own rule allows a force only within two minutes after a "still running"
// result for the same main process.
func (systemApps) StillRunning(ctx context.Context, app memory.UninstallApp) ([]memory.SetMember, error) {
	return memory.StillRunning(ctx, app)
}

func (systemApps) Force(ctx context.Context, l memory.Logger, app memory.UninstallApp) (memory.Result, error) {
	snap, err := memory.Take(ctx)
	if err != nil {
		return memory.Result{}, err
	}
	for _, row := range snap.Rows {
		if row.BundlePath != "" && strings.EqualFold(row.BundlePath, app.BundlePath) {
			return memory.Quit(ctx, l, snap.ID, row.Key, true)
		}
	}
	return memory.Result{}, errors.New("executor: the app is not among the running apps")
}

type systemJobs struct{}

// SystemJobs returns the JobControl that asks launchd.
func SystemJobs() JobControl { return systemJobs{} }

func (systemJobs) Take(ctx context.Context) (*startup.Snapshot, error) { return startup.Take(ctx) }

func (systemJobs) Stop(ctx context.Context, snapshotID, rowID string, o startup.StopOptions) (startup.StopResult, error) {
	return startup.StopJob(ctx, snapshotID, rowID, o)
}

type systemPerms struct{}

// SystemPerms returns the PermControl that asks macOS.
func SystemPerms() PermControl { return systemPerms{} }

func (systemPerms) Take(ctx context.Context) (*perms.Snapshot, error) { return perms.Take(ctx) }

func (systemPerms) Reset(ctx context.Context, l perms.Logger, snapshotID, appKey string, services []string, o perms.ResetOptions) (perms.ResetResult, error) {
	return perms.ResetApp(ctx, l, snapshotID, appKey, services, o)
}

func (systemPerms) ResetAll(ctx context.Context, l perms.Logger, bundlePath string, o perms.ResetOptions) (perms.ResetResult, error) {
	return perms.ResetAllApp(ctx, l, bundlePath, o)
}

// ReadApp reads the list of installed apps and returns the app at bundlePath.
func (systemPerms) ReadApp(ctx context.Context, bundlePath string) (apps.App, error) {
	ix, err := apps.Build(ctx)
	if err != nil {
		return apps.App{}, err
	}
	for _, a := range ix.Apps() {
		if a.Path == bundlePath {
			return a, nil
		}
	}
	return apps.App{}, errors.New("executor: the app is not in the list of installed apps")
}

// IndexWith reads the list of installed apps again and adds app to it.
func (systemPerms) IndexWith(ctx context.Context, app apps.App) (perms.AppIndex, error) {
	ix, err := apps.Build(ctx)
	if err != nil {
		return nil, err
	}
	return ix.WithApp(app), nil
}
