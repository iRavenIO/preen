package updates

// The journal of one replacement, journal.json in the work folder. As long as
// it is there the folder is not removed: it can hold the only copy of the old
// app. Sweep settles it.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/trash"
)

const (
	journalName = "journal.json"
	maxJournal  = 64 << 10
)

type journal struct {
	Version    int      `json:"version"`
	Installed  string   `json:"installed"`
	Old        Identity `json:"old"`
	New        Identity `json:"new"`
	BundleID   string   `json:"bundle_id"`
	OldVersion string   `json:"old_version"`
	NewVersion string   `json:"new_version"`
	// Folder is the new app's folder below the work folder.
	Folder string `json:"new_app"`
}

// writeJournal puts the journal on the disk, the file and then the folder.
func writeJournal(p *Prepared) error {
	folder, err := filepath.Rel(p.work.path, p.Path)
	if err != nil {
		return errWork
	}
	data, err := json.Marshal(journal{Version: 1, Installed: p.InstalledPath, Old: p.Installed, New: p.New,
		BundleID: p.BundleID, OldVersion: p.InstalledVersion, NewVersion: p.NewVersion, Folder: folder})
	if err != nil {
		return errWork
	}
	fd, err := unix.Openat(p.work.fd, journalName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return errWork
	}
	f := os.NewFile(uintptr(fd), journalName)
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = unix.Fsync(p.work.fd)
	}
	if err != nil {
		_ = removeJournal(p.work)
		return errWork
	}
	return nil
}

func removeJournal(w *workDir) error {
	if err := unix.Unlinkat(w.fd, journalName, 0); err != nil {
		return errWork
	}
	return nil
}

// hasJournal says whether there is anything at the name of the journal. What
// cannot be told counts as there.
func hasJournal(fd int, name string) bool {
	var st unix.Stat_t
	return unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) != unix.ENOENT
}

// readJournal reads the journal of w and refuses one that does not name an app
// that is listed and a folder below the work folder.
func readJournal(w *workDir, roots []apps.Root) (journal, error) {
	var j journal
	fd, err := unix.Openat(w.fd, journalName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return j, errWork
	}
	f := os.NewFile(uintptr(fd), journalName)
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || uint32(st.Mode)&unix.S_IFMT != unix.S_IFREG {
		return j, errWork
	}
	data, err := io.ReadAll(io.LimitReader(f, maxJournal+1))
	if err != nil || len(data) > maxJournal || json.Unmarshal(data, &j) != nil {
		return journal{}, errWork
	}
	clean := filepath.Clean(j.Folder) == j.Folder && !filepath.IsAbs(j.Folder) &&
		j.Folder != ".." && !strings.HasPrefix(j.Folder, "../") && isAppName(filepath.Base(j.Folder))
	if j.Version != 1 || j.Old == j.New || !listed(roots, j.Installed) || !clean {
		return journal{}, errWork
	}
	return j, nil
}

// settle ends what a replacement left, when the two places say what happened.
// It says false when they do not, or when the Trash fails: then all stays.
func settle(ctx context.Context, w *workDir, j journal, mover trash.Mover, verify func(ctx context.Context, path string) (signed, error)) bool {
	at, err := identityAt(j.Installed)
	if err != nil {
		return false
	}
	path := filepath.Join(w.path, j.Folder)
	if !w.still() {
		return false
	}
	var there unix.Stat_t
	if at == j.New && unix.Lstat(path, &there) == unix.ENOENT && noAppLeft(filepath.Dir(path)) {
		// The new app is in place and the old one is no longer here: it went
		// to the Trash, and only the journal was left behind.
		return removeJournal(w) == nil
	}
	held, err := identityAt(path)
	if err != nil {
		return false
	}
	switch {
	case at == j.New && held == j.Old:
		if mover == nil || verify == nil {
			return false
		}
		// The engine may have ended before the last check of the new app. The
		// old one leaves only when the new one is whole and of the same team.
		now, err := verify(ctx, j.Installed)
		if err != nil || now.facts.Kind != codesig.DeveloperID || !now.facts.Valid || now.team == "" {
			return false
		}
		if old, err := verify(ctx, path); err != nil || old.team != now.team {
			return false
		}
		if again, err := identityAt(j.Installed); err != nil || again != j.New {
			return false
		}
		if _, err := mover.Move(path); err != nil {
			return false
		}
		var st unix.Stat_t
		if err := unix.Lstat(path, &st); err == nil && st.Ino == j.Old.Ino || err != nil && !errors.Is(err, unix.ENOENT) {
			return false
		}
	case at == j.Old && held == j.New:
	default:
		return false
	}
	return removeJournal(w) == nil
}

// noAppLeft says that the folder dir can be read and holds no app: the old one
// was not given another name there.
func noAppLeft(dir string) bool {
	d, err := fsx.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer d.Close()
	list, err := d.Names()
	return err == nil && !slices.ContainsFunc(list, isAppName)
}

// journalApp gives the name of the app of a journal that stays, "" when it
// cannot be read.
func journalApp(j journal) string {
	if j.Installed == "" {
		return ""
	}
	return appName(j.Installed)
}
