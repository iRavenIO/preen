package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

// Web reads the source and downloads from it; updates.Client does both.
type Web interface {
	Feed
	Archive(ctx context.Context, address string, size int64, w io.Writer, progress func(done int64)) error
}

var errFolder = errors.New("selfupdate: the folder of the download cannot be used")

// Folder gives the folder of the download in the home of the person, and makes
// it. It refuses a link on the way and a folder of somebody else.
func Folder(home string) (string, error) {
	dir := filepath.Join(home, "Library", "Application Support", "preen", "self-update")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", errFolder
	}
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", errFolder
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || int(st.Uid) != os.Geteuid() || unix.Fchmod(fd, 0o700) != nil {
		return "", errFolder
	}
	return dir, nil
}

// Fetch downloads the package of the release into dir, checks it and gives its
// path. A package that is there already is checked again, not downloaded again.
// Everything else in dir is removed first.
func Fetch(ctx context.Context, t Tools, web Web, dir string, r Release, team, current string, progress func(done int64)) (string, error) {
	if !Newer(r.Version, current) {
		return "", refuse(ReasonVersion)
	}
	name := "Preen-" + r.Version + ".pkg"
	if err := empty(ctx, dir, name); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if got, err := sumOf(path); err != nil || got != r.SHA256 {
		if err := empty(ctx, dir, ""); err != nil {
			return "", err
		}
		if err := download(ctx, web, path, r, progress); err != nil {
			_ = empty(context.WithoutCancel(ctx), dir, "")
			return "", err
		}
	}
	version, err := Check(ctx, t, path, dir, team, current)
	if err == nil && version != r.Version {
		err = refuse(ReasonVersion)
	}
	keep := name
	if err != nil {
		keep = ""
	}
	if cerr := empty(context.WithoutCancel(ctx), dir, keep); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	return path, nil
}

func download(ctx context.Context, web Web, path string, r Release, progress func(done int64)) error {
	part := path + ".part"
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return errFolder
	}
	defer f.Close()
	h := sha256.New()
	if err := web.Archive(ctx, r.URL, r.Size, io.MultiWriter(f, h), progress); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != r.SHA256 {
		return refuse(ReasonContent)
	}
	if err := f.Close(); err != nil {
		return errFolder
	}
	if err := unix.RenamexNp(part, path, unix.RENAME_EXCL); err != nil {
		return errFolder
	}
	return nil
}

func sumOf(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, MaxPackage+1)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// empty clears dir but for the entry called keep.
func empty(ctx context.Context, dir, keep string) error {
	d, err := fsx.OpenRoot(dir)
	if err != nil {
		return errFolder
	}
	defer d.Close()
	names, err := d.Names()
	if err != nil {
		return errFolder
	}
	for _, n := range names {
		if n == keep {
			continue
		}
		id, _, err := d.Lstat(n)
		if err != nil {
			return errFolder
		}
		if _, err := d.RemoveItem(ctx, n, id, nil); err != nil {
			return errFolder
		}
	}
	return nil
}
