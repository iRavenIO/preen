package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/helper"
	"github.com/iRavenIO/preen/core/procs"
	"github.com/iRavenIO/preen/core/selfupdate"
)

// selfUpdateDir holds the version in use while a newer one is installed, in
// root's home, which is closed to others.
const selfUpdateDir = "Library/Application Support/preen/self-update"

// selfUpdater makes the installer of newer versions of Preen. There is none for
// a helper outside /Applications/Preen.app or one without a version: a build of
// a developer is never replaced.
func selfUpdater(d deps, home string) helper.PreenInstaller {
	if d.bundle != selfupdate.AppPath || !selfupdate.Newer(d.version, "0.0.0") {
		return nil
	}
	team, err := d.team()
	if err != nil {
		return nil
	}
	dir := filepath.Join(home, selfUpdateDir)
	if err := rootFolder(dir); err != nil {
		fmt.Fprintln(os.Stderr, "preen-helper: Preen cannot update itself:", err)
		return nil
	}
	r := selfupdate.Root{App: d.bundle, Dir: dir, Team: team, Current: d.version, Running: appRuns}
	// A new version replaces the helper that installed it, so the one before is
	// often still there.
	if err := r.Clear(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "preen-helper: an earlier version of Preen was not removed:", err)
	}
	return r
}

// rootFolder makes the folder below a folder of root, and refuses one that is
// not this user's or that others can enter.
func rootFolder(dir string) error {
	if err := unix.Mkdir(dir, 0o700); err != nil && err != unix.EEXIST {
		return err
	}
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if int(st.Uid) != os.Geteuid() || st.Mode&0o077 != 0 {
		return fmt.Errorf("%s is not closed to others", dir)
	}
	return nil
}

// appRuns says whether the program of the app runs, for anybody.
func appRuns(app string) (bool, error) {
	s, err := procs.SnapshotAll()
	if err != nil {
		return false, err
	}
	exe := filepath.Join(app, "Contents", "MacOS", "Preen")
	for _, p := range s.Procs {
		if p.Exe == exe {
			return true, nil
		}
	}
	return false, nil
}
