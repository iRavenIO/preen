package root

import (
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/progpath"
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

// found and its values, and the look-up itself, live in package progpath. The
// volume figure is root's own, so that a test can tell the volumes apart.
type found = progpath.Found

const (
	foundNot       = progpath.FoundNot
	foundYes       = progpath.FoundYes
	foundUnsure    = progpath.FoundUnsure
	foundElsewhere = progpath.FoundElsewhere
)

func lookUp(logical string, follow bool) (unix.Stat_t, found) {
	return progpath.LookUp(logical, follow, volumeID)
}

func logicalForm(clean string) string { return progpath.LogicalForm(clean) }

// checkProgramGone refuses a plist whose program is still there.
func checkProgramGone(progs []string, name string) *problem {
	return checkProgramGoneExcept(progs, name, nil)
}

// checkProgramGoneExcept is checkProgramGone with programs that count as gone
// although they are there, the ones ok says yes to.
func checkProgramGoneExcept(progs []string, name string, ok func(string) bool) *problem {
	for _, pr := range progs {
		if ok != nil && ok(pr) {
			continue
		}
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
	// skipFolder, skipName and skip leave out one plist when the folders are
	// looked through: the plist of the row that is being removed with the
	// helper, which names it of course. It is left out only when it is that
	// file (same name in that folder, same identity).
	skipFolder, skipName string
	skip                 identity
	// more are further plists left out the same way: the other plists of the
	// same app in the plan, which go before the helper does.
	more []plistSkip
}

// plistSkip names one plist that a look through the folders leaves out.
type plistSkip struct {
	folder, name string
	id           identity
}

func (h helperTarget) skips(folder, name string, st *unix.Stat_t) bool {
	if h.skipName != "" && folder == h.skipFolder && name == h.skipName && identityOf(st) == h.skip {
		return true
	}
	for _, k := range h.more {
		if folder == k.folder && name == k.name && identityOf(st) == k.id {
			return true
		}
	}
	return false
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
// A path on another volume is not followed and does not refuse, so a link there
// to the helper is not seen.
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
	return checkHelperNotNamedIn(h, daemonFolder)
}

// checkHelperNotNamedIn looks through the plists of the given folders. A folder
// that is not there has nothing to look through.
func checkHelperNotNamedIn(h helperTarget, folders ...string) *problem {
	looked := 0
	for _, folder := range folders {
		if p := checkHelperNotNamedInFolder(h, folder, &looked); p != nil {
			return p
		}
	}
	return nil
}

func checkHelperNotNamedInFolder(h helperTarget, folder string, looked *int) *problem {
	dphys, p := resolveBelow(folder)
	if p != nil {
		return p
	}
	fd, p := openEntryFolder(dphys)
	if p != nil {
		if p.reason == ReasonGone && folder != daemonFolder {
			return nil
		}
		return problemf(ReasonHelperInUse, "the launch daemons cannot be looked through: %s", p.detail)
	}
	defer unix.Close(fd)
	names, err := folderNames(fd)
	if err != nil {
		return problemf(ReasonHelperInUse, "the launch daemons cannot be listed: %v", err)
	}
	for _, n := range names {
		if !strings.HasSuffix(strings.ToLower(n), ".plist") {
			continue
		}
		st, err := statEntry(fd, n)
		if err != nil {
			return problemf(ReasonHelperInUse, "%s cannot be looked at: %v", n, err)
		}
		if h.skips(folder, n, &st) {
			continue // a plist that goes with the helper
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
				if *looked++; *looked > maxPathWords {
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
	_, pr := runningProgram(h)
	return pr
}

// runningProgram is checkHelperNotRunning that also says which program runs,
// when one does: the empty string for a problem that is not a program.
func runningProgram(h helperTarget) (string, *problem) {
	exes, unreadable, err := runningExes()
	switch {
	case err != nil:
		return "", problemf(ReasonHelperRunning, "the running programs could not be listed: %v", err)
	case unreadable > 0:
		return "", problemf(ReasonHelperRunning, "%d running programs could not be inspected, so one of them may be %s", unreadable, h.logical)
	}
	for _, exe := range exes {
		if h.isHelperPath(exe) {
			return exe, problemf(ReasonHelperRunning, "%s is running", exe)
		}
		if !filepath.IsAbs(exe) {
			return "", problemf(ReasonHelperRunning, "a running program is named %q, which is not a full path", exe)
		}
		st, f := lookUp(exe, true)
		switch {
		case f == foundYes && h.sameObject(&st):
			return exe, problemf(ReasonHelperRunning, "%s is running, and it is %s", exe, h.logical)
		case f == foundUnsure:
			return "", problemf(ReasonHelperRunning, "whether the running program %s is %s cannot be told", exe, h.logical)
		}
	}
	return "", nil
}

// checkNotRecent refuses an entry whose modification time, or that of anything
// inside, is in the last 30 days, or of which that cannot be measured in full: a walk through handles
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
