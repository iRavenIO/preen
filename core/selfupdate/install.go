package selfupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

// AppPath is where the package puts Preen, and the only place that is updated.
const AppPath = "/Applications/Preen.app"

const (
	ditto = "/usr/bin/ditto"

	// startWait is how long a new version has to start, and steady how long it
	// must then run. A version that ends before that did not start.
	startWait = 3 * time.Minute
	steady    = 20 * time.Second
	lookEvery = 2 * time.Second
)

// Root installs a checked package as root.
type Root struct {
	Tools Tools
	// App is the app that is replaced, AppPath outside tests.
	App string
	// Dir is a folder of root that nobody else can enter. The version in use is
	// kept in it, and the package is unpacked in it.
	Dir string
	// Team signed the running helper, Current is its version.
	Team, Current string
	// Running says whether the program of the app runs.
	Running func(app string) (bool, error)
	// Sleep waits; time.Sleep when nil.
	Sleep func(time.Duration)
}

// Check looks at the package and gives its version. It clears Dir first.
func (r Root) Check(ctx context.Context, pkg string) (string, error) {
	if err := r.Clear(ctx); err != nil {
		return "", err
	}
	id, version, err := Info(r.App)
	if err != nil || id != BundleID || version != r.Current {
		return "", refuse(ReasonPlace)
	}
	return Check(ctx, r.Tools, pkg, r.Dir, r.Team, r.Current)
}

// Clear removes what an earlier update left in Dir.
func (r Root) Clear(ctx context.Context) error {
	d, err := fsx.OpenRoot(r.Dir)
	if err != nil {
		return err
	}
	defer d.Close()
	names, err := d.Names()
	if err != nil {
		return err
	}
	for _, n := range names {
		if n != "unpacked" && n != "kept" {
			continue
		}
		id, _, err := d.Lstat(n)
		if err != nil {
			return err
		}
		if _, err := d.RemoveItem(ctx, n, id, nil); err != nil {
			return err
		}
	}
	return nil
}

// Install keeps the version in use, then lets Apple's installer put the
// package in its place. version is what Check gave. When the installer fails
// or leaves another app than the one that was checked, the kept version goes
// back.
func (r Root) Install(ctx context.Context, pkg, version string) error {
	kept := filepath.Join(r.Dir, "kept")
	if err := os.Mkdir(kept, 0o700); err != nil {
		return refuse(ReasonKeep)
	}
	if !sameVolume(kept, filepath.Dir(r.App)) {
		return refuse(ReasonKeep)
	}
	keep := filepath.Join(kept, "Preen.app")
	if _, err := r.Tools.run(ctx, unpackLimit, ditto, r.App, keep); err != nil {
		return cause(ctx, ReasonKeep)
	}
	if team, err := r.Tools.team(ctx, keep); err != nil || team != r.Team {
		return cause(ctx, ReasonKeep)
	}
	// From here the work goes on to its end.
	ctx = context.WithoutCancel(ctx)
	_, err := r.Tools.run(ctx, unpackLimit, installer, "-pkg", pkg, "-target", "/")
	if err == nil && r.holds(ctx, version) {
		return nil
	}
	if r.holds(ctx, r.Current) {
		return refuse(ReasonInstall)
	}
	return errors.Join(refuse(ReasonInstall), r.Restore())
}

// holds says whether the app is Preen of that version, whole and signed.
func (r Root) holds(ctx context.Context, version string) bool {
	id, v, err := Info(r.App)
	if err != nil || id != BundleID || v != version {
		return false
	}
	team, err := r.Tools.team(ctx, r.App)
	return err == nil && team == r.Team
}

// Restore puts the kept version back. The two change places in one step, so
// there is an app at every moment. The other one stays in Dir until Clear.
func (r Root) Restore() error {
	keep := filepath.Join(r.Dir, "kept", "Preen.app")
	err := unix.RenameatxNp(unix.AT_FDCWD, keep, unix.AT_FDCWD, r.App, unix.RENAME_SWAP|unix.RENAME_NOFOLLOW_ANY)
	if errors.Is(err, unix.ENOENT) {
		err = unix.RenameatxNp(unix.AT_FDCWD, keep, unix.AT_FDCWD, r.App, unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY)
	}
	return err
}

// Started waits until the new version runs and goes on running. False means
// that it did not start, or ended at once each time. An error of the look
// counts as running: an app that may be in use is not taken away.
func (r Root) Started() bool {
	sleep := r.Sleep
	if sleep == nil {
		sleep = time.Sleep
	}
	var ran time.Duration
	for waited := time.Duration(0); waited < startWait || ran > 0; waited += lookEvery {
		on, err := r.Running(r.App)
		switch {
		case err != nil:
			return true
		case on:
			if ran += lookEvery; ran > steady {
				return true
			}
		default:
			ran = 0
		}
		sleep(lookEvery)
	}
	return false
}

// Open opens the app in the session of the person with that user id, as the
// script of the package does.
func (r Root) Open(ctx context.Context, uid uint32) error {
	id := strconv.FormatUint(uint64(uid), 10)
	_, err := r.Tools.run(ctx, shortLimit, launchctl, "asuser", id, "/usr/bin/sudo", "-u", "#"+id, "/usr/bin/open", r.App)
	return err
}

func sameVolume(a, b string) bool {
	var x, y unix.Stat_t
	return unix.Lstat(a, &x) == nil && unix.Lstat(b, &y) == nil && x.Dev == y.Dev
}
