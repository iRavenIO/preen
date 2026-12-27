package updates

// Unpacking (step e) and the choice of the app in the archive (step f), the
// walk over the new app (step g) and its processors (step j). Everything here
// reads what a stranger made.

import (
	"archive/zip"
	"context"
	"debug/macho"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

const unpackedName = "unpacked"

// Step e and f: the archive into the folder "unpacked", and the one app in it.
func (p *preparation) unpack(ctx context.Context) error {
	if !p.sameFile(p.checked) {
		return refuse(ReasonChanged)
	}
	if err := unix.Mkdirat(p.work.fd, unpackedName, 0o700); err != nil {
		return refuse(ReasonFailed)
	}
	into := filepath.Join(p.work.path, unpackedName)
	archive := filepath.Join(p.work.path, p.archive)
	var err error
	if strings.HasSuffix(p.archive, ".zip") {
		err = p.unzip(ctx, archive, into)
	} else {
		err = p.image(ctx, archive, into)
	}
	if err != nil {
		return err
	}
	// ditto and hdiutil read the archive by its name, so the signature is
	// checked once more: what was unpacked is what was signed. The times of the
	// file say nothing, since hdiutil marks an image it opened.
	good, err := p.verifyArchive(p.checked, "again")
	if err == nil && !good {
		err = refuse(ReasonChanged)
	}
	if err != nil {
		return err
	}
	return p.rename()
}

// rename gives the new app the name of the installed one, so that the old app
// has its own name when it goes to the Trash.
func (p *preparation) rename() error {
	dir, old := filepath.Split(p.newPath)
	name := filepath.Base(p.app.Path)
	if old == name {
		return nil
	}
	fd, err := unix.Open(filepath.Clean(dir), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC, 0)
	if err != nil {
		return refuse(ReasonChanged)
	}
	defer unix.Close(fd)
	flags := uint32(unix.RENAME_EXCL | unix.RENAME_NOFOLLOW_ANY)
	// Two spellings that differ in case or in the form of an accent are one
	// entry on most Macs.
	var is, was unix.Stat_t
	if unix.Fstatat(fd, name, &is, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		unix.Fstatat(fd, old, &was, unix.AT_SYMLINK_NOFOLLOW) == nil && is.Ino == was.Ino && is.Dev == was.Dev {
		flags = unix.RENAME_NOFOLLOW_ANY
	}
	if err := unix.RenameatxNp(fd, old, fd, name, flags); err != nil {
		return refuse(ReasonUnsafeContent)
	}
	p.newPath = filepath.Join(dir, name)
	return nil
}

func (p *preparation) unzip(ctx context.Context, archive, into string) error {
	named, err := p.lookIntoZip()
	if err != nil {
		return err
	}
	p.at("ditto", archive)
	// The names' sizes are the archive's own claim: unpacking stops when more
	// comes out, and what came out is measured once more when it has ended.
	most := named + unpackSlack
	watched, stop := context.WithCancel(ctx)
	ended := make(chan struct{})
	var over atomic.Bool
	go func() {
		defer close(ended)
		tick := time.NewTicker(unpackLook)
		defer tick.Stop()
		for {
			select {
			case <-watched.Done():
				return
			case <-tick.C:
				if holdsMore(into, most) {
					over.Store(true)
					stop()
					return
				}
			}
		}
	}()
	_, err = p.d.run(watched, unpackLimit, ditto, "-x", "-k", "--noacl", archive, into)
	stop()
	<-ended
	if over.Load() || holdsMore(into, most) {
		// Prepare removes the whole work folder, by its handle, for every refusal.
		return refuse(ReasonUnsafeContent)
	}
	if err != nil {
		return refuse(ReasonUnpack)
	}
	app, err := p.choose([]string{into}, true)
	p.newPath = app
	return err
}

// unpackSlack is what may come out beyond the sizes a zip names, and
// unpackLook how often the folder is measured while ditto runs.
const unpackSlack = 1 << 20

var unpackLook = 250 * time.Millisecond

// holdsMore says whether the files and links below dir hold more than most
// bytes. No link is followed; what cannot be read yet is left out.
func holdsMore(dir string, most uint64) bool {
	var sum uint64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if st, err := d.Info(); err == nil {
			sum += uint64(max(st.Size(), 0))
		}
		if sum > most {
			return filepath.SkipAll
		}
		return nil
	})
	return sum > most
}

// lookIntoZip refuses a zip by its table of contents, before ditto reads it: a
// name that leads out, and more than the volume or the walk would take.
func (p *preparation) lookIntoZip() (uint64, error) {
	z, err := zip.NewReader(p.downloaded, p.rel.Length)
	// The reader may come with ErrInsecurePath; the names are looked at below.
	if z == nil || err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return 0, refuse(ReasonUnpack)
	}
	if len(z.File) > p.d.sys.maxEntries {
		return 0, refuse(ReasonUnsafeContent)
	}
	free, err := p.d.sys.free(p.work.fd)
	if err != nil {
		return 0, refuse(ReasonFailed)
	}
	var total uint64
	for _, f := range z.File {
		if path.IsAbs(f.Name) || f.Name == ".." || strings.HasPrefix(f.Name, "../") ||
			strings.Contains(f.Name, "/../") || strings.HasSuffix(f.Name, "/..") {
			return 0, refuse(ReasonUnsafeContent)
		}
		// ditto drops these bits, but an app that asks for them is refused.
		if f.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
			return 0, refuse(ReasonUnsafeContent)
		}
		if f.UncompressedSize64 > free || total > free-f.UncompressedSize64 {
			return 0, refuse(ReasonNoSpace)
		}
		total += f.UncompressedSize64
	}
	return total, nil
}

// image opens the disk image, copies the one app out and lets the image go.
func (p *preparation) image(ctx context.Context, archive, into string) (err error) {
	licence, err := hasLicence(ctx, p.d.run, archive)
	switch {
	case err != nil:
		return refuse(ReasonUnpack)
	case licence:
		return refuse(ReasonLicence)
	}
	if err := unix.Mkdirat(p.work.fd, mountName, 0o700); err != nil {
		return refuse(ReasonFailed)
	}
	defer func() {
		if lerr := letGo(ctx, p.d.run, p.work.path); lerr != nil && err == nil {
			err = refuse(ReasonFailed)
		}
	}()
	p.at("attach", archive)
	mounts, err := attach(ctx, p.d.run, archive, filepath.Join(p.work.path, mountName))
	if err != nil {
		return refuse(ReasonUnpack)
	}
	app, err := p.choose(mounts, false)
	if err != nil {
		return err
	}
	// A packed image can hold far more than its own size.
	free, err := p.d.sys.free(p.work.fd)
	if err != nil {
		return refuse(ReasonFailed)
	}
	size, err := treeSize(ctx, app, p.d.sys.maxEntries)
	if err != nil {
		return err
	}
	if size > free {
		return refuse(ReasonNoSpace)
	}
	// The copy drops what runs as another user, so the image is asked too.
	if err := safeTree(ctx, app, p.d.sys.maxEntries); err != nil {
		return err
	}
	p.at("copy", app)
	p.newPath = filepath.Join(into, filepath.Base(app))
	if _, err := p.d.run(ctx, unpackLimit, ditto, "--noacl", "--noqtn", app, p.newPath); err != nil {
		return refuse(ReasonUnpack)
	}
	return nil
}

// looked is what the top of an archive holds.
type looked struct {
	apps      []string // real folders *.app with the bundle id
	anyApp    bool
	installer bool
	folders   []string // other real folders
}

func (p *preparation) look(top string, l *looked) error {
	d, err := fsx.OpenRoot(top)
	if err != nil {
		return refuse(ReasonUnpack)
	}
	defer d.Close()
	list, err := d.Names()
	if err != nil {
		return refuse(ReasonUnpack)
	}
	for _, n := range list {
		if strings.HasPrefix(n, ".") || n == "__MACOSX" {
			continue
		}
		if ext := strings.ToLower(filepath.Ext(n)); ext == ".pkg" || ext == ".mpkg" {
			l.installer = true
		}
		id, _, err := d.Lstat(n)
		if err != nil || id.Type != unix.S_IFDIR {
			continue
		}
		if !isAppName(n) {
			if ext := strings.ToLower(filepath.Ext(n)); ext != ".pkg" && ext != ".mpkg" {
				l.folders = append(l.folders, filepath.Join(top, n))
			}
			continue
		}
		l.anyApp = true
		app, err := d.OpenDir(n)
		if err != nil {
			continue
		}
		if infoOf(app).id == p.app.BundleID {
			l.apps = append(l.apps, filepath.Join(top, n))
		}
		app.Close()
	}
	return nil
}

// choose gives the one app with the bundle id of the installed one at the top.
// In a zip the top may be the one folder at the top.
func (p *preparation) choose(tops []string, oneFolder bool) (string, error) {
	var l looked
	for _, t := range tops {
		if err := p.look(t, &l); err != nil {
			return "", err
		}
	}
	if oneFolder && !l.anyApp && len(l.folders) == 1 {
		var inner looked
		if err := p.look(l.folders[0], &inner); err != nil {
			return "", err
		}
		inner.installer = inner.installer || l.installer
		l = inner
	}
	switch {
	case len(l.apps) == 1:
		return l.apps[0], nil
	case len(l.apps) > 1:
		return "", refuse(ReasonUnsafeContent)
	case l.installer && !l.anyApp:
		return "", refuse(ReasonInstaller)
	}
	return "", refuse(ReasonNotFound)
}

// walk calls see for every entry below the folder behind fd, with no link
// followed. It ends after limit entries.
func walk(ctx context.Context, fd int, rel string, depth int, left *int, see func(rel string, st *unix.Stat_t) error) error {
	if depth > maxDepth {
		return refuse(ReasonUnsafeContent)
	}
	list, err := names(fd)
	if err != nil {
		return refuse(ReasonUnsafeContent)
	}
	for _, n := range list {
		if ctx.Err() != nil {
			return refuse(ReasonCancelled)
		}
		if *left--; *left < 0 {
			return refuse(ReasonUnsafeContent)
		}
		var st unix.Stat_t
		if err := unix.Fstatat(fd, n, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return refuse(ReasonUnsafeContent)
		}
		at := path.Join(rel, n)
		if err := see(at, &st); err != nil {
			return err
		}
		if uint32(st.Mode)&unix.S_IFMT != unix.S_IFDIR {
			continue
		}
		child, err := unix.Openat(fd, n, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return refuse(ReasonUnsafeContent)
		}
		err = walk(ctx, child, at, depth+1, left, see)
		unix.Close(child)
		if err != nil {
			return err
		}
	}
	return nil
}

func walkApp(ctx context.Context, app string, limit int, see func(root int, rel string, st *unix.Stat_t) error) error {
	fd, err := unix.Open(app, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC, 0)
	if err != nil {
		return refuse(ReasonChanged)
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return refuse(ReasonFailed)
	}
	if err := see(fd, ".", &st); err != nil {
		return err
	}
	left := limit
	return walk(ctx, fd, "", 0, &left, func(rel string, st *unix.Stat_t) error { return see(fd, rel, st) })
}

func treeSize(ctx context.Context, app string, limit int) (uint64, error) {
	var sum uint64
	err := walkApp(ctx, app, limit, func(_ int, _ string, st *unix.Stat_t) error {
		sum += uint64(max(st.Size, 0))
		return nil
	})
	return sum, err
}

// safeTree is step g: nothing in the app runs as another user, is a device,
// socket or pipe, or leads out of the app.
func safeTree(ctx context.Context, app string, limit int) error {
	return walkApp(ctx, app, limit, func(root int, rel string, st *unix.Stat_t) error {
		kind := uint32(st.Mode) & unix.S_IFMT
		switch {
		case kind == unix.S_IFLNK:
			if !staysInside(root, rel) {
				return refuse(ReasonUnsafeContent)
			}
		case kind != unix.S_IFDIR && kind != unix.S_IFREG, st.Mode&(unix.S_ISUID|unix.S_ISGID) != 0:
			return refuse(ReasonUnsafeContent)
		}
		return nil
	})
}

// staysInside follows the link at rel, below the folder root, as the system
// would, one name at a time. A link to a link inside is followed too: "a/.."
// is not the folder of a when a is a link.
func staysInside(root int, rel string) bool {
	var done []string // real folders walked into, no link among them
	rest := strings.Split(rel, "/")
	for links := 0; len(rest) > 0; {
		n := rest[0]
		rest = rest[1:]
		switch n {
		case "", ".":
			continue
		case "..":
			if len(done) == 0 {
				return false
			}
			done = done[:len(done)-1]
			continue
		}
		at := path.Join(path.Join(done...), n)
		var st unix.Stat_t
		if err := unix.Fstatat(root, at, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			// What is not there leads nowhere, but a ".." after it still counts.
			if err != unix.ENOENT && err != unix.ENOTDIR {
				return false
			}
		} else if uint32(st.Mode)&unix.S_IFMT == unix.S_IFLNK {
			if links++; links > 40 {
				return false
			}
			buf := make([]byte, 4096)
			l, err := unix.Readlinkat(root, at, buf)
			if err != nil || l <= 0 || l == len(buf) || buf[0] == '/' {
				return false
			}
			rest = append(strings.Split(string(buf[:l]), "/"), rest...)
			continue
		}
		done = append(done, n)
	}
	return true
}

type cpus struct{ arm, intel bool }

// programCPUs gives the processors the main program of the app has a part for.
// Anything that cannot be read as a program has none.
func programCPUs(app *fsx.Dir, name string) (out cpus) {
	contents, err := app.OpenDir("Contents")
	if err != nil {
		return out
	}
	defer contents.Close()
	folder, err := contents.OpenDir("MacOS")
	if err != nil {
		return out
	}
	defer folder.Close()
	f, err := folder.OpenFile(name)
	if err != nil {
		return out
	}
	defer f.Close()
	// The reader of Go can fail hard on a file made to be wrong.
	defer func() {
		if recover() != nil {
			out = cpus{}
		}
	}()
	note := func(c macho.Cpu) {
		out.arm = out.arm || c == macho.CpuArm64
		out.intel = out.intel || c == macho.CpuAmd64
	}
	if fat, err := macho.NewFatFile(f); err == nil {
		for _, a := range fat.Arches {
			note(a.Cpu)
		}
	} else if one, err := macho.NewFile(f); err == nil {
		note(one.Cpu)
	}
	return out
}
