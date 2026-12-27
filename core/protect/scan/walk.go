package scan

import (
	"errors"
	"io"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/fsx"
)

// RootQuarantineDir is the helper's quarantine, which only root can use.
const RootQuarantineDir = "/Library/Application Support/Preen/Quarantine"

// QuarantineDir is the quarantine of the person with this home.
func QuarantineDir(home string) string {
	return filepath.Join(home, "Library", "Application Support", "Preen", "Quarantine")
}

// quarantined says whether a path is one of the two quarantine folders or in
// one. What is there was found already, so it is not a new finding.
func quarantined(home, p string) bool {
	return hasPrefixDir(p, RootQuarantineDir) || home != "" && hasPrefixDir(p, QuarantineDir(home))
}

type place struct {
	path    string
	docOnly bool // only executable files and installers
}

// places are the folders of the design, section 3. A launch folder is read by
// the persistence part, and every program it names is scanned there.
func (s *scanner) places() []place { return placesFor(s.home) }

// placesFor is the one list of places, for the walk and for InPlace. An empty
// home leaves out the places inside a home.
func placesFor(h string) []place {
	all := []place{
		{path: "/Applications"},
		{path: "Applications"},
		{path: "Downloads"},
		{path: "Desktop"},
		{path: "Documents", docOnly: true},
		{path: "Library/Application Support"},
		{path: "/Library/Application Support"},
		{path: "/Users/Shared"},
		{path: "/private/tmp"},
		{path: "/private/var/tmp"},
	}
	out := all[:0]
	for _, p := range all {
		if !filepath.IsAbs(p.path) {
			if h == "" {
				continue
			}
			p.path = filepath.Join(h, p.path)
		}
		out = append(out, p)
	}
	return out
}

// maxFileEntries is MaxFileEntries. A variable so that a test can lower it.
var maxFileEntries = MaxFileEntries

// sameDevice says whether a folder is on the device of its place. A variable
// so that a test can pretend a folder is on another one.
var sameDevice = func(a, b uint64) bool { return a == b }

func (s *scanner) walkPlace(p place) {
	s.progress(p.path)
	d, err := fsx.OpenRoot(s.disk(p.path))
	if err != nil {
		if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ENOTDIR) {
			s.addNotRead(p.path, why(err))
		}
		return
	}
	defer d.Close()
	id, err := d.Identity()
	if err != nil {
		s.addNotRead(p.path, why(err))
		return
	}
	s.walk(d, p.path, 0, id.Dev, p.docOnly)
}

func (s *scanner) walk(d *fsx.Dir, path string, depth int, dev uint64, docOnly bool) {
	entries, err := d.List()
	if err != nil {
		s.addNotRead(path, why(err))
		return
	}
	for _, e := range entries {
		if s.ctx.Err() != nil || s.capped {
			return
		}
		child := filepath.Join(path, e.Name)
		if quarantined(s.home, child) {
			continue
		}
		switch e.Type {
		case unix.S_IFREG:
			s.files++
			s.counts.Files++
			if s.files > maxFileEntries {
				s.capped = true
				s.notes = append(s.notes, "The scan met more files than it reads in one run, and stopped looking at more.")
				return
			}
			if s.counts.Files%ProgressEvery == 0 {
				s.progress(path)
			}
			start := time.Now()
			s.visitFile(d, path, e.Name, docOnly)
			s.rest(time.Since(start))
		case unix.S_IFDIR:
			if depth >= MaxDepth {
				s.addNotRead(child, "too deep")
				continue
			}
			id, _, err := d.Lstat(e.Name)
			if err != nil {
				s.addNotRead(child, why(err))
				continue
			}
			if !sameDevice(id.Dev, dev) {
				continue
			}
			sub, err := d.OpenDir(e.Name)
			if err != nil {
				if !errors.Is(err, unix.ENOENT) {
					s.addNotRead(child, why(err))
				}
				continue
			}
			if sid, err := sub.Identity(); err != nil || !sameDevice(sid.Dev, dev) {
				sub.Close()
				continue
			}
			if strings.HasSuffix(strings.ToLower(e.Name), ".app") {
				s.visitApp(sub, child, depth, dev, docOnly)
			} else {
				s.walk(sub, child, depth+1, dev, docOnly)
			}
			sub.Close()
		}
	}
}

// riskyPlace says whether a path is in a hidden folder or in a temporary one.
func riskyPlace(p string) bool {
	for _, t := range []string{"/private/tmp", "/tmp", "/private/var/tmp", "/var/tmp"} {
		if hasPrefixDir(p, t) {
			return true
		}
	}
	for _, c := range strings.Split(p, "/") {
		if strings.HasPrefix(c, ".") && c != "." && c != ".." {
			return true
		}
	}
	return false
}

func (s *scanner) visitFile(d *fsx.Dir, dir, name string, docOnly bool) {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".zip") {
		return
	}
	installer := strings.HasSuffix(lower, ".pkg") || strings.HasSuffix(lower, ".dmg")
	f, err := d.OpenFile(name)
	if err != nil {
		if !errors.Is(err, fsx.ErrLink) && !errors.Is(err, unix.ENOENT) {
			s.counts.Unreadable++
		}
		return
	}
	defer f.Close()
	path := filepath.Join(dir, name)
	info := s.readFile(f, path, readOpts{installer: installer, docOnly: docOnly})
	s.note(path, info, "", "")
}

// visitApp looks at the main program of an app bundle. b is the bundle's
// folder, already opened with no link followed. A folder that only has the
// name of an app (no Contents/MacOS) is walked as a normal folder. A bundle
// whose Contents or MacOS cannot be opened is listed as not read.
func (s *scanner) visitApp(b *fsx.Dir, bundle string, depth int, dev uint64, docOnly bool) {
	contents, err := b.OpenDir("Contents")
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			s.walk(b, bundle, depth+1, dev, docOnly)
		} else {
			s.addNotRead(bundle, why(err))
		}
		return
	}
	defer contents.Close()
	macos, err := contents.OpenDir("MacOS")
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			s.walk(b, bundle, depth+1, dev, docOnly)
		} else {
			s.addNotRead(bundle, why(err))
		}
		return
	}
	defer macos.Close()
	var bundleID string
	if info, err := apps.ReadInfo(b); err == nil {
		bundleID = info.ID
	}
	var named string
	if pf, err := contents.OpenFile("Info.plist"); err == nil {
		data, _ := io.ReadAll(io.LimitReader(pf, MaxPlistBytes))
		pf.Close()
		if len(data) > 0 {
			if n, err := apps.ParseStringKey(data, "CFBundleExecutable", "Info.plist"); err == nil {
				named = n
			}
		}
	}
	base := filepath.Base(bundle)
	for _, exe := range s.appPrograms(macos, bundle, named, strings.TrimSuffix(base, base[len(base)-4:])) {
		s.visitAppProgram(macos, bundle, bundleID, exe)
	}
}

func (s *scanner) visitAppProgram(macos *fsx.Dir, bundle, bundleID, exe string) {
	f, err := macos.OpenFile(exe)
	if err != nil {
		switch {
		case errors.Is(err, fsx.ErrLink):
			s.addNotRead(filepath.Join(bundle, "Contents/MacOS", exe), "a link, not followed")
		case !errors.Is(err, unix.ENOENT):
			s.counts.Unreadable++
		}
		return
	}
	defer f.Close()
	s.counts.Files++
	path := filepath.Join(bundle, "Contents/MacOS", exe)
	info := s.readFile(f, path, readOpts{force: true, bundleID: bundleID, sigPath: bundle, sigBundle: true})
	s.note(path, info, "", bundleID)
}

// maxAppPrograms is the most programs read from one bundle's MacOS folder when
// the main one cannot be named.
const maxAppPrograms = 32

// appPrograms picks the programs of a bundle: the one CFBundleExecutable
// names, else the file named like the app, else the only plain file. If none
// of these gives one, every plain file in the folder is read (up to a bound).
func (s *scanner) appPrograms(macos *fsx.Dir, bundle, named, appName string) []string {
	es, err := macos.List()
	if err != nil {
		s.addNotRead(bundle, why(err))
		return nil
	}
	var files []string
	for _, e := range es {
		switch {
		case e.Type == unix.S_IFREG:
			files = append(files, e.Name)
		case e.Type == unix.S_IFLNK && e.Name == named:
			// The main program is a link: it is not followed, and it is listed.
			s.addNotRead(filepath.Join(bundle, "Contents/MacOS", e.Name), "a link, not followed")
			return nil
		}
	}
	for _, want := range []string{named, appName} {
		for _, n := range files {
			if want != "" && n == want {
				return []string{n}
			}
		}
	}
	if len(files) == 1 {
		return files
	}
	if len(files) > maxAppPrograms {
		s.addNotRead(bundle, "only the first 32 programs were read")
		files = files[:maxAppPrograms]
	}
	return files
}
