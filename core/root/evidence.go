package root

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/apps"
)

// More evidence that an app is gone, beyond its bundle: a program that a plist
// names is not there any more, no daemon uses a helper, and nothing in the
// app's support folder changed lately. Each is read through handles, never by
// following a link.

const (
	recentWindow = 30 * 24 * time.Hour
	maxWalkDepth = 40
)

// maxWalkEntries is how many entries the measure of recent changes walks at
// most. A variable so that a test can lower it.
var maxWalkEntries = 200000

// plistPrograms reads the plist called name through the folder's handle and
// returns the programs it names. A plist that cannot be read or parsed is a
// problem.
func plistPrograms(fd int, name string, st unix.Stat_t) ([]string, *problem) {
	data, err := readEntry(fd, name, st, maxPlist)
	if err != nil {
		return nil, problemf(ReasonPlist, "%s cannot be read: %v", name, err)
	}
	progs, err := apps.ParsePrograms(data, name)
	if err != nil {
		return nil, problemf(ReasonPlist, "%v", err)
	}
	return progs, nil
}

// programPresent says whether the file a plist names is still there. Only an
// absolute path that leads to nothing on the system's own volumes is gone.
// Everything else counts as present, so the removal is refused: a name that
// is not an absolute path (launchd looks it up in a search path, or in a
// bundle), a link in the way, a folder that cannot be opened, a ".." in the
// path, and a path on a network share, another volume or an automount, which
// is never looked into.
func programPresent(program string) bool {
	if !filepath.IsAbs(program) {
		return true
	}
	_, f := lookUp(program, false)
	return f != foundNot
}

// found is what a look-up of a path that a plist names came to.
type found int

const (
	foundNot       found = iota // nothing is there
	foundYes                    // something is there
	foundUnsure                 // it cannot be told
	foundElsewhere              // the path leads off the system's own volumes
)

// mountFolders are the folders below which a network share or another volume
// is mounted, or below which a look-up can make the system mount one. A path
// there is never looked up.
var mountFolders = []string{"/net", "/Network", "/Volumes", "/home", "/automount"}

// dataPrefix is the place where the system's data volume is reached by a
// second name: /System/Volumes/Data/Library is /Library.
const dataPrefix = "/System/Volumes/Data"

// logicalForm drops the data volume's second name from the front of a clean
// absolute path.
func logicalForm(clean string) string {
	if len(clean) > len(dataPrefix) && strings.EqualFold(clean[:len(dataPrefix)], dataPrefix) && clean[len(dataPrefix)] == '/' {
		return clean[len(dataPrefix):]
	}
	if strings.EqualFold(clean, dataPrefix) {
		return "/"
	}
	return clean
}

// underMount says whether the clean absolute path is one of mountFolders or
// below one, ignoring case as the volume does.
func underMount(clean string) bool {
	for _, m := range mountFolders {
		if strings.EqualFold(clean, m) || (len(clean) > len(m) && strings.EqualFold(clean[:len(m)], m) && clean[len(m)] == '/') {
			return true
		}
	}
	return false
}

// maxLinks bounds how many links one look-up follows.
const maxLinks = 32

// systemVolumes are the volumes a look-up may walk on: the one of the system
// root and the one of its /Library, which is the data volume on a Mac.
func systemVolumes(rootFd int) (map[uint64]bool, bool) {
	st, err := statFolder(rootFd)
	if err != nil {
		return nil, false
	}
	devs := map[uint64]bool{volumeID("system", &st): true}
	lib, p := resolveBelow("/Library")
	if p != nil {
		return nil, false
	}
	lfd, err := openFolder(lib)
	if err != nil {
		return nil, false
	}
	defer unix.Close(lfd)
	lst, err := statFolder(lfd)
	if err != nil {
		return nil, false
	}
	devs[volumeID("system", &lst)] = true
	return devs, true
}

// slicesHas says whether list holds s.
func slicesHas(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// pathParts splits a path into its names, without empty ones and ".".
func pathParts(p string) []string {
	var out []string
	for _, c := range strings.Split(p, "/") {
		if c != "" && c != "." {
			out = append(out, c)
		}
	}
	return out
}

// lookUp finds what the absolute logical path leads to, below the system
// root, one name at a time through folder handles. Before each name it checks
// that the path so far is not a mount folder, and each name is described
// without following a link and must be on one of the system's volumes; a
// folder is only opened once that holds, so nothing on a share or another
// volume is ever opened. With follow false a link anywhere cannot be told.
// With follow true a link is read and followed, at most maxLinks times; a
// ".." in a link's target goes one folder up, a ".." in the path itself
// cannot be told. It returns the description of what is there.
func lookUp(logical string, follow bool) (unix.Stat_t, found) {
	var none unix.Stat_t
	if !filepath.IsAbs(logical) || strings.IndexByte(logical, 0) >= 0 {
		return none, foundUnsure
	}
	for _, c := range strings.Split(logical, "/") {
		if c == ".." {
			return none, foundUnsure
		}
	}
	rootPhys, p := resolveBelow("/")
	if p != nil {
		return none, foundUnsure
	}
	rootFd, err := openFolder(rootPhys)
	if err != nil {
		return none, foundUnsure
	}
	// fds holds the handle of each folder walked so far, the root first; names
	// holds the name of each but the root.
	fds, names := []int{rootFd}, []string(nil)
	defer func() {
		for _, fd := range fds {
			unix.Close(fd)
		}
	}()
	devs, ok := systemVolumes(rootFd)
	if !ok {
		return none, foundUnsure
	}
	pending := pathParts(logicalForm(filepath.Clean(logical)))
	links := 0
	for len(pending) > 0 {
		c := pending[0]
		pending = pending[1:]
		if c == ".." {
			if len(names) > 0 {
				unix.Close(fds[len(fds)-1])
				fds, names = fds[:len(fds)-1], names[:len(names)-1]
			}
			continue
		}
		cur := logicalForm("/" + strings.Join(append(append([]string(nil), names...), c), "/"))
		if underMount(cur) {
			return none, foundElsewhere
		}
		fd := fds[len(fds)-1]
		st, err := statEntry(fd, c)
		switch {
		case errors.Is(err, os.ErrNotExist), errors.Is(err, unix.ENOTDIR):
			return none, foundNot
		case err != nil:
			return none, foundUnsure
		}
		if !devs[volumeID("program", &st)] {
			return none, foundElsewhere
		}
		switch kindOf(&st) {
		case unix.S_IFLNK:
			if !follow {
				return st, foundUnsure
			}
			if links++; links > maxLinks {
				return none, foundUnsure
			}
			target, err := readLink(fd, c)
			if err != nil || strings.IndexByte(target, 0) >= 0 {
				return none, foundUnsure
			}
			if strings.HasPrefix(target, "/") {
				for _, f := range fds[1:] {
					unix.Close(f)
				}
				fds, names = fds[:1], nil
				// Only empty names and "." are dropped: a ".." goes up one
				// folder of the walk, as the system does after a link. The
				// data volume's second name is dropped only from a target
				// without "..", where that changes nothing.
				parts := pathParts(target)
				target = "/" + strings.Join(parts, "/")
				if !slicesHas(parts, "..") {
					target = logicalForm(target)
				}
			}
			pending = append(pathParts(target), pending...)
			continue
		case unix.S_IFDIR:
		default:
			if len(pending) == 0 {
				return st, foundYes
			}
			return none, foundNot
		}
		if len(pending) == 0 {
			return st, foundYes
		}
		nfd, err := openChildFolder(fd, c, st)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return none, foundNot
		case err != nil:
			return none, foundUnsure
		}
		fds, names = append(fds, nfd), append(names, c)
	}
	st, err := statFolder(fds[len(fds)-1])
	if err != nil {
		return none, foundUnsure
	}
	return st, foundYes
}

// checkProgramGone refuses a plist whose program is still there.
func checkProgramGone(progs []string, name string) *problem {
	for _, pr := range progs {
		if programPresent(pr) {
			return problemf(ReasonProgramPresent, "%s names %s, which is still there, so the app is not gone", name, pr)
		}
	}
	return nil
}

// namesHelper says whether the text holds the helper's name as a whole name:
// not inside a longer name made of the characters of an id. It ignores case,
// as the volume does. A path to the helper, in any spelling, holds its name;
// so does a command that runs it from its folder.
func namesHelper(text, helperName string) bool {
	t, h := strings.ToLower(text), strings.ToLower(helperName)
	for from := 0; ; {
		i := strings.Index(t[from:], h)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(h)
		if (i == 0 || !idChar(t[i-1])) && (end == len(t) || !idChar(t[end])) {
			return true
		}
		from = i + 1
	}
}

// pathWords are the parts of a launch argument that start with a slash, when
// the argument is cut at spaces, quotes and the characters a shell or an
// option puts around a path.
func pathWords(arg string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(arg, func(r rune) bool {
		return strings.ContainsRune(" \t\n\r\"'=;:&|()<>,`", r)
	}) {
		if strings.HasPrefix(w, "/") {
			out = append(out, w)
		}
	}
	return out
}

// maxPathWords bounds how many paths of the launch daemons' arguments are
// looked up for one helper.
const maxPathWords = 4096

// helperTarget is the helper a removal is about: its logical path, the same
// path below the resolved system root, its name and its device and inode.
type helperTarget struct {
	logical, phys, name string
	dev, ino            uint64
}

func (h helperTarget) sameObject(st *unix.Stat_t) bool {
	return uint64(uint32(st.Dev)) == h.dev && st.Ino == h.ino
}

// isHelperPath says whether the absolute path is the helper or inside it, by
// its text in either form, ignoring case and the data volume's second name.
func (h helperTarget) isHelperPath(p string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	c := strings.ToLower(logicalForm(filepath.Clean(p)))
	for _, base := range []string{h.logical, h.phys} {
		b := strings.ToLower(base)
		if c == b || strings.HasPrefix(c, b+"/") {
			return true
		}
	}
	return false
}

// checkHelperUnused refuses a helper tool that a launch daemon may use, or
// that runs. A daemon uses it when any string of its Program, BundleProgram
// or ProgramArguments holds the helper's name, or holds a path that leads,
// through links, to the helper itself. It runs when the executable of any
// process of any user is the helper or inside it, by path or by device and
// inode. What cannot be told refuses too: a plist that cannot be read, a path
// that cannot be followed to its end, a process that cannot be inspected.
func checkHelperUnused(helperName string, phys string, st unix.Stat_t) *problem {
	h := helperTarget{
		logical: helperFolder + "/" + helperName, phys: phys, name: helperName,
		dev: uint64(uint32(st.Dev)), ino: st.Ino,
	}
	if p := checkHelperNotNamed(h); p != nil {
		return p
	}
	return checkHelperNotRunning(h)
}

func checkHelperNotNamed(h helperTarget) *problem {
	dphys, p := resolveBelow(daemonFolder)
	if p != nil {
		return p
	}
	fd, p := openEntryFolder(dphys)
	if p != nil {
		return problemf(ReasonHelperInUse, "the launch daemons cannot be looked through: %s", p.detail)
	}
	defer unix.Close(fd)
	names, err := folderNames(fd)
	if err != nil {
		return problemf(ReasonHelperInUse, "the launch daemons cannot be listed: %v", err)
	}
	looked := 0
	for _, n := range names {
		if !strings.HasSuffix(strings.ToLower(n), ".plist") {
			continue
		}
		st, err := statEntry(fd, n)
		if err != nil {
			return problemf(ReasonHelperInUse, "%s cannot be looked at: %v", n, err)
		}
		switch kindOf(&st) {
		case unix.S_IFDIR:
			continue
		case unix.S_IFREG:
		default:
			return problemf(ReasonHelperInUse, "%s is not a plain file, so what it names cannot be read", n)
		}
		data, err := readEntry(fd, n, st, maxPlist)
		if err != nil {
			return problemf(ReasonHelperInUse, "%s cannot be read: %v", n, err)
		}
		progs, err := apps.ParsePrograms(data, n)
		if err != nil {
			return problemf(ReasonHelperInUse, "%v", err)
		}
		args, err := apps.ParseProgramArguments(data, n)
		if err != nil {
			return problemf(ReasonHelperInUse, "%v", err)
		}
		for _, s := range append(progs, args...) {
			if namesHelper(s, h.name) {
				return problemf(ReasonHelperInUse, "the launch daemon %s names %s", n, h.logical)
			}
			for _, w := range pathWords(s) {
				if looked++; looked > maxPathWords {
					return problemf(ReasonHelperInUse, "the launch daemons name too many paths to look them all up")
				}
				lst, f := lookUp(w, true)
				switch {
				case f == foundYes && h.sameObject(&lst):
					return problemf(ReasonHelperInUse, "the launch daemon %s names %s, which leads to %s", n, w, h.logical)
				case f == foundUnsure:
					return problemf(ReasonHelperInUse, "the launch daemon %s names %s, and where it leads cannot be told", n, w)
				}
			}
		}
	}
	return nil
}

func checkHelperNotRunning(h helperTarget) *problem {
	exes, unreadable, err := runningExes()
	switch {
	case err != nil:
		return problemf(ReasonHelperRunning, "the running programs could not be listed: %v", err)
	case unreadable > 0:
		return problemf(ReasonHelperRunning, "%d running programs could not be inspected, so one of them may be %s", unreadable, h.logical)
	}
	for _, exe := range exes {
		if h.isHelperPath(exe) {
			return problemf(ReasonHelperRunning, "%s is running", exe)
		}
		if !filepath.IsAbs(exe) {
			return problemf(ReasonHelperRunning, "a running program is named %q, which is not a full path", exe)
		}
		st, f := lookUp(exe, true)
		switch {
		case f == foundYes && h.sameObject(&st):
			return problemf(ReasonHelperRunning, "%s is running, and it is %s", exe, h.logical)
		case f == foundUnsure:
			return problemf(ReasonHelperRunning, "whether the running program %s is %s cannot be told", exe, h.logical)
		}
	}
	return nil
}

// checkNotRecent refuses an entry of which anything changed in the last 30
// days, or of which that cannot be measured in full: a walk through handles
// that stays within a number of entries and a depth, and meets nothing it
// cannot open.
func checkNotRecent(fd int, name string, now time.Time) *problem {
	efd, st, err := openEntry(fd, name)
	if err != nil {
		return problemf(ReasonTooRecent, "%s cannot be measured: %v", name, err)
	}
	defer unix.Close(efd)
	cutoff := now.Add(-recentWindow)
	count := 0
	return recentWalk(efd, st, name, cutoff, 0, &count)
}

func recentWalk(h int, st unix.Stat_t, where string, cutoff time.Time, depth int, count *int) *problem {
	if m := time.Unix(int64(st.Mtim.Sec), int64(st.Mtim.Nsec)); m.After(cutoff) {
		return problemf(ReasonTooRecent, "%s changed on %s", where, m.Format("2006-01-02"))
	}
	if kindOf(&st) != unix.S_IFDIR {
		return nil
	}
	if depth >= maxWalkDepth {
		return problemf(ReasonTooRecent, "%s is nested too deeply to be measured", where)
	}
	names, more, err := folderNamesUpTo(h, maxWalkEntries-*count)
	if err != nil {
		return problemf(ReasonTooRecent, "%s cannot be listed: %v", where, err)
	}
	if more {
		return problemf(ReasonTooRecent, "%s holds too many entries to be measured", where)
	}
	for _, n := range names {
		*count++
		cst, err := statEntry(h, n)
		if err != nil {
			return problemf(ReasonTooRecent, "%s/%s cannot be measured: %v", where, n, err)
		}
		if kindOf(&cst) != unix.S_IFDIR {
			if m := time.Unix(int64(cst.Mtim.Sec), int64(cst.Mtim.Nsec)); m.After(cutoff) {
				return problemf(ReasonTooRecent, "%s/%s changed on %s", where, n, m.Format("2006-01-02"))
			}
			continue
		}
		cfd, ost, err := openEntry(h, n)
		if err != nil {
			return problemf(ReasonTooRecent, "%s/%s cannot be measured: %v", where, n, err)
		}
		p := recentWalk(cfd, ost, where+"/"+n, cutoff, depth+1, count)
		unix.Close(cfd)
		if p != nil {
			return p
		}
	}
	return nil
}
