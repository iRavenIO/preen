package scan

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

// This file lists a folder that moved into a watched place, so that real-time
// protection can check what came with it.

const (
	// MaxFolderEntries is the most entries looked at in one such folder.
	MaxFolderEntries = 1000
	// MaxBundleEntries is the most in an app bundle. An ordinary app is larger
	// than a folder's limit, and only its programs are wanted.
	MaxBundleEntries = 20000
	// maxFolderTotal bounds a folder that holds many bundles.
	maxFolderTotal = 100000
)

// FileAt is one plain file and its version.
type FileAt struct {
	Path string
	ID   FileID
}

// FolderFiles gives the plain files under the folder at path, with no link
// followed. Of an app bundle, or a folder inside one, it gives only the files
// with an execute bit after the first MaxFolderEntries; each bundle has its own
// limit. short says that a part was
// not looked at: there was too much, it was too deep, or it could not be read. A
// folder that is gone gives nothing.
func FolderFiles(ctx context.Context, path string) (files []FileAt, short bool) {
	d, err := fsx.OpenRoot(path)
	if err != nil {
		return nil, !vanished(err)
	}
	defer d.Close()
	id, err := d.Identity()
	if err != nil {
		return nil, true
	}
	total := 0
	var walk func(d *fsx.Dir, path string, depth int, b *budget)
	walk = func(d *fsx.Dir, path string, depth int, b *budget) {
		entries, err := d.List()
		if err != nil {
			short = short || !vanished(err)
			return
		}
		for _, e := range entries {
			if b.seen >= b.max || total >= maxFolderTotal || ctx.Err() != nil {
				short = true
				return
			}
			b.seen++
			total++
			child := filepath.Join(path, e.Name)
			switch e.Type {
			case unix.S_IFREG:
				_, st, err := d.Lstat(e.Name)
				switch {
				case err != nil:
					short = short || !vanished(err)
				case st.Mode&unix.S_IFMT == unix.S_IFREG && (!b.bundle || b.seen <= MaxFolderEntries || st.Mode&0o111 != 0):
					files = append(files, FileAt{child, idOf(&st)})
				}
			case unix.S_IFDIR:
				if depth >= MaxDepth {
					short = true
					continue
				}
				sub, err := d.OpenDir(e.Name)
				if err != nil {
					short = short || !vanished(err)
					continue
				}
				if sid, err := sub.Identity(); err == nil && sameDevice(sid.Dev, id.Dev) {
					if !b.bundle && isAppName(e.Name) {
						walk(sub, child, depth+1, &budget{max: MaxBundleEntries, bundle: true})
					} else {
						walk(sub, child, depth+1, b)
					}
				}
				sub.Close()
			}
		}
	}
	top := &budget{max: MaxFolderEntries}
	if inApp(path) {
		top = &budget{max: MaxBundleEntries, bundle: true}
	}
	walk(d, path, 0, top)
	return files, short
}

// budget is what may still be looked at, of a folder or of one bundle.
type budget struct {
	seen, max int
	bundle    bool
}

// inApp says whether path is an app bundle or lies in one.
func inApp(path string) bool {
	for _, name := range strings.Split(path, "/") {
		if isAppName(name) {
			return true
		}
	}
	return false
}

func isAppName(name string) bool { return strings.EqualFold(filepath.Ext(name), ".app") }

// vanished says that what was asked for is gone, or is a link now.
func vanished(err error) bool {
	return errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, fsx.ErrLink)
}
