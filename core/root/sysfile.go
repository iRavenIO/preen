package root

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
)

// The four folders of /Library an app's files may be moved out of, and
// nothing else. The names are the logical ones; paths.SystemPath puts them
// below the system root, which is "/" in a release build.
const (
	agentFolder   = "/Library/LaunchAgents"
	helperFolder  = "/Library/PrivilegedHelperTools"
	supportFolder = "/Library/Application Support"
)

var systemFolders = []string{daemonFolder, agentFolder, helperFolder, supportFolder}

var (
	catOnce sync.Once
	catVal  *catalogue.Catalogue
	catErr  error
)

// loadCatalogue loads the built-in catalogue once.
func loadCatalogue() (*catalogue.Catalogue, error) {
	catOnce.Do(func() { catVal, catErr = catalogue.Default() })
	return catVal, catErr
}

// trashName is the person's Trash, below the person's home.
const trashName = ".Trash"

// target is an entry that passed every check of RemoveSystemFile, with what
// the move needs to find it again.
type target struct {
	id     string
	folder string // the logical folder, one of systemFolders
	name   string // the entry's name in the folder
	label  string // the Label of a launch daemon's plist, else ""
	person Person

	physFolder string // the folder below the resolved system root
	trashPath  string // the person's Trash, with the home resolved
	trashID    identity
	entry      identity
}

func (t *target) logicalPath() string { return t.folder + "/" + t.name }

// fits says whether name is an allowed form of an entry of the folder, named
// by exactly the id: the same bytes, never a case-folded or normalised
// spelling.
func fits(folder, id, name string) bool {
	extends := func(prefix, suffix string) bool {
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) ||
			len(name) <= len(prefix)+len(suffix) {
			return false
		}
		more := name[len(prefix) : len(name)-len(suffix)]
		return !strings.HasPrefix(more, ".") && !strings.HasSuffix(more, ".") &&
			!strings.Contains(more, "..") && allIDChars(more)
	}
	switch folder {
	case daemonFolder:
		return name == id+".plist" || extends(id+".", ".plist")
	case agentFolder:
		return name == id+".plist"
	case helperFolder:
		return name == id || extends(id+".", "")
	case supportFolder:
		return name == id
	}
	return false
}

// splitPath names the folder and the entry of an absolute path that is exactly
// one entry of one of the four folders.
func splitPath(path string) (folder, name string, p *problem) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.IndexByte(path, 0) >= 0 {
		return "", "", problemf(ReasonBadPath, "%q is not an absolute, clean path", path)
	}
	dir, base := filepath.Split(path)
	dir = strings.TrimSuffix(dir, "/")
	for _, f := range systemFolders {
		if dir == f {
			return f, base, nil
		}
	}
	for _, f := range systemFolders {
		if strings.HasPrefix(path, f+"/") {
			return "", "", problemf(ReasonNotDirect, "%s is not one entry of %s: it is deeper", path, f)
		}
	}
	return "", "", problemf(ReasonWrongFolder, "%s is not in %s", path, strings.Join(systemFolders, ", "))
}

// resolveBelow puts the logical path below the resolved system root. The
// resolved form is what is opened, with no link allowed in any component.
func resolveBelow(logical string) (string, *problem) {
	plain, err := paths.SystemPath(logical)
	if err != nil {
		return "", problemf(ReasonSystemRoot, "%v", err)
	}
	root, err := paths.SystemRoot()
	if err != nil {
		return "", problemf(ReasonSystemRoot, "%v", err)
	}
	res, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", problemf(ReasonSystemRoot, "the system root cannot be resolved: %v", err)
	}
	rel := strings.TrimPrefix(plain, root)
	return filepath.Join(res, rel), nil
}

// openEntryFolder opens the folder of an entry with no link in any component.
func openEntryFolder(phys string) (int, *problem) {
	fd, err := openFolder(phys)
	switch {
	case err == nil:
		return fd, nil
	case errors.Is(err, errLink):
		return -1, problemf(ReasonLink, "a link is in the way of %s", phys)
	case errors.Is(err, os.ErrNotExist):
		return -1, problemf(ReasonGone, "%s is not there", phys)
	}
	return -1, problemf(ReasonMoveFailed, "%s cannot be opened: %v", phys, err)
}

// readLabel reads the Label of the plist called name, through the folder's
// handle, and parses it in memory.
func readLabel(fd int, name string, st unix.Stat_t) (string, *problem) {
	data, err := readEntry(fd, name, st, maxPlist)
	if err != nil {
		return "", problemf(ReasonPlist, "%s cannot be read: %v", name, err)
	}
	label, err := apps.ParseStringKey(data, "Label", name)
	if err != nil {
		return "", problemf(ReasonPlist, "%v", err)
	}
	return label, nil
}

// openTrash opens the person's Trash with no link in any component and checks
// it: a folder owned by the person, on the same volume as the folder the item
// leaves.
func openTrash(p Person, sourceVolume uint64) (fd int, trashPath string, trashID identity, pr *problem) {
	home, err := filepath.EvalSymlinks(p.phys)
	if err != nil {
		return -1, "", identity{}, problemf(ReasonNoTrash, "the home folder cannot be resolved: %v", err)
	}
	trashPath = filepath.Join(home, trashName)
	fd, err = openFolder(trashPath)
	if err != nil {
		return -1, "", identity{}, problemf(ReasonNoTrash, "the Trash %s cannot be used: %v", trashPath, err)
	}
	st, err := statFolder(fd)
	switch {
	case err != nil:
		unix.Close(fd)
		return -1, "", identity{}, problemf(ReasonNoTrash, "the Trash cannot be looked at: %v", err)
	case st.Uid != p.UID():
		unix.Close(fd)
		return -1, "", identity{}, problemf(ReasonNoTrash, "the Trash %s is not owned by the person", trashPath)
	case volumeID("trash", &st) != sourceVolume:
		unix.Close(fd)
		return -1, "", identity{}, problemf(ReasonOtherVolume, "the Trash is not on the volume of the item, so the item cannot be moved by a rename")
	}
	return fd, trashPath, identityOf(&st), nil
}

// inspect makes every check of the design for one entry and returns what the
// move needs. It reads and changes nothing. The order is from the cheapest to
// the dearest: the id and the path, the entry through a handle of its folder,
// then the list of installed apps and, when the entry is to be moved, the
// person's Trash.
func inspect(ctx context.Context, id, path string, person Person, needTrash bool) (*target, *problem) {
	return inspectWith(ctx, id, path, person, needTrash, inspectOpts{})
}

// inspectOpts loosen the evidence rule of part 5 for a file of an app that is
// being uninstalled in the same run (part 8, 6.3 step 6). The zero value is the
// rule as it is for a leftover: nothing is loosened.
type inspectOpts struct {
	// programOK says that a program a plist names counts as gone although it is
	// still there: it is a helper tool of the same app that goes in this run, after
	// the plist.
	programOK func(program string) bool
	// skipRecent leaves out the rule about recent changes of a support folder: the
	// folder of an app the person is uninstalling now was changed lately of course.
	skipRecent bool
	// skipGone leaves out the check that the app is gone: for a file of an app
	// that is being uninstalled it is proven by the run itself (MovePart).
	skipGone bool
	// helperSkips are the plists of the same app in the plan, which name a helper
	// tool and go before it. skipHelperRunning leaves out the check that the tool
	// does not run, which can hold only after the jobs were stopped.
	helperSkips       []plistSkip
	skipHelperRunning bool
}

func inspectWith(ctx context.Context, id, path string, person Person, needTrash bool, o inspectOpts) (*target, *problem) {
	cat, err := loadCatalogue()
	if err != nil {
		return nil, problemf(ReasonBadID, "the catalogue cannot be loaded: %v", err)
	}
	if p := checkID(cat, id); p != nil {
		return nil, p
	}
	folder, name, p := splitPath(path)
	if p != nil {
		return nil, p
	}
	if !fits(folder, id, name) {
		return nil, problemf(ReasonWrongName, "%s is not named by %s in a form %s accepts", name, id, folder)
	}
	phys, p := resolveBelow(folder)
	if p != nil {
		return nil, p
	}
	fd, p := openEntryFolder(phys)
	if p != nil {
		return nil, p
	}
	defer unix.Close(fd)
	fst, err := statFolder(fd)
	if err != nil {
		return nil, problemf(ReasonMoveFailed, "%s cannot be looked at: %v", folder, err)
	}
	names, err := folderNames(fd)
	if err != nil {
		return nil, problemf(ReasonMoveFailed, "%s cannot be listed: %v", folder, err)
	}
	present, folded := false, false
	for _, n := range names {
		if n == name {
			present = true
		} else if strings.EqualFold(n, name) {
			folded = true
		}
	}
	if !present {
		if folded {
			return nil, problemf(ReasonWrongName, "%s exists only under a different spelling of its name", name)
		}
		return nil, problemf(ReasonGone, "%s is not in %s", name, folder)
	}
	st, err := statEntry(fd, name)
	if err != nil {
		return nil, problemf(ReasonGone, "%s cannot be looked at: %v", name, err)
	}
	switch kindOf(&st) {
	case unix.S_IFLNK:
		return nil, problemf(ReasonLink, "%s is a symbolic link", name)
	case unix.S_IFREG, unix.S_IFDIR:
	default:
		return nil, problemf(ReasonKind, "%s is neither a file nor a folder", name)
	}
	if volumeID("source", &st) != volumeID("source", &fst) {
		return nil, problemf(ReasonOtherVolume, "%s is on another volume than %s", name, folder)
	}
	t := &target{id: id, folder: folder, name: name, person: person, physFolder: phys, entry: identityOf(&st)}
	switch folder {
	case daemonFolder, agentFolder:
		if kindOf(&st) != unix.S_IFREG {
			return nil, problemf(ReasonKind, "%s is not a plist file", name)
		}
		progs, p := plistPrograms(fd, name, st)
		if p != nil {
			return nil, p
		}
		if p := checkProgramGoneExcept(progs, name, o.programOK); p != nil {
			return nil, p
		}
		if folder == daemonFolder {
			label, p := readLabel(fd, name, st)
			if p != nil {
				return nil, p
			}
			if stem := strings.TrimSuffix(name, ".plist"); label != stem {
				return nil, problemf(ReasonLabel, "the Label %q of %s is not its file name %q", label, name, stem)
			}
			t.label = label
		}
	case helperFolder:
		h := helperTarget{logical: helperFolder + "/" + name, phys: phys + "/" + name, name: name,
			dev: uint64(uint32(st.Dev)), ino: st.Ino, more: o.helperSkips}
		if p := checkHelperNotNamedIn(h, daemonFolder, agentFolder); p != nil {
			return nil, p
		}
		if !o.skipHelperRunning {
			if p := checkHelperNotRunning(h); p != nil {
				return nil, p
			}
		}
	case supportFolder:
		if !o.skipRecent {
			if p := checkNotRecent(fd, name, time.Now()); p != nil {
				return nil, p
			}
		}
	}
	if !o.skipGone {
		if p := checkGone(ctx, id, person); p != nil {
			return nil, p
		}
	}
	if !needTrash {
		return t, nil
	}
	tfd, trashPath, trashID, p := openTrash(person, uint64(volumeID("source", &fst)))
	if p != nil {
		return nil, p
	}
	unix.Close(tfd)
	t.trashPath, t.trashID = trashPath, trashID
	return t, nil
}

// handed is how giving a moved item to the person went: how many entries were
// left not owned by the person, and whether the walk stopped at its bound.
type handed struct {
	left    int
	stopped bool
}

// renameAndGive is the last step of a removal. The entry is opened through its
// folder's handle without following a link and must be the object that was
// checked. It is then renamed into the Trash. The rename goes by name (the
// system has no rename by handle), so the name could lead to another object at
// that moment: right after the rename, what the name in the Trash leads to
// (read with no link followed) must be the object that is held open, by device,
// inode and creation time. If it is not, nothing is given, and the removal fails
// as changed. Only then is the item given to the person through the handle
// that was opened before: the name it has in the Trash is never used again,
// because the person can swap that name for any other object at any moment.
// moved, when set, is called once the check passed and before the hand-over (to
// write the moved line); an error from it stops before the hand-over. give gets
// the handle and says how many entries it left alone; errGiveStopped from it
// means that it stopped at its bound, which is not a failure.
func renameAndGive(srcfd int, name string, want identity, tfd int, moved func(final string) error, give func(efd int) (int, error)) (final string, h handed, pr *problem) {
	efd, est, err := openEntry(srcfd, name)
	if err != nil {
		return "", h, problemf(ReasonChanged, "%s cannot be opened again: %v", name, err)
	}
	defer unix.Close(efd)
	if identityOf(&est) != want {
		return "", h, problemf(ReasonChanged, "%s is not the object that was checked", name)
	}
	beforeRename()
	final, err = moveInto(srcfd, name, tfd)
	switch {
	case errors.Is(err, errOtherVolume):
		return "", h, problemf(ReasonOtherVolume, "%s cannot be moved by a rename: the Trash is on another volume", name)
	case errors.Is(err, unix.EPERM):
		return "", h, problemf(ReasonMoveDenied, "%s could not be moved: the system answered \"Operation not permitted\" (%v)", name, err)
	case err != nil:
		return "", h, problemf(ReasonMoveFailed, "%s could not be moved: %v", name, err)
	}
	afterItemMoved(final)
	var held unix.Stat_t
	herr := eintr(func() error { return unix.Fstat(efd, &held) })
	at, aerr := statEntry(tfd, final)
	if herr != nil || aerr != nil || identityOf(&at) != identityOf(&held) || identityOf(&held) != want {
		back, pr := putBack(srcfd, name, tfd, final, at, aerr)
		pr.tried = true
		if back {
			final = ""
		}
		return final, h, pr
	}
	if moved != nil {
		if err := moved(final); err != nil {
			return final, h, problemf(ReasonNotGiven, "%s was moved to the Trash but not given to you, because the step before the hand-over failed: %v", name, err)
		}
	}
	h.left, err = give(efd)
	switch {
	case errors.Is(err, errGiveStopped):
		h.stopped = true
	case err != nil:
		return final, h, problemf(ReasonNotGiven, "%s was moved to the Trash but could not be given to you: %v", name, err)
	}
	return final, h, nil
}

// putBack undoes a rename that moved something other than the checked object:
// the name was swapped between the check and the rename. The object now in the
// Trash under final is put back at its old name with an exclusive rename, so
// that nothing is ever overwritten, and only when the Trash name still leads to
// the object that was just seen there. The result is always a changed problem.
func putBack(srcfd int, name string, tfd int, final string, seen unix.Stat_t, seenErr error) (back bool, pr *problem) {
	const head = "the name was swapped around the moment of the move, so something other than the checked item was moved. "
	if seenErr != nil {
		return false, problemf(ReasonChanged, "%sWhat is in your Trash as %s could not be looked at again (%v), so it was left there. "+
			"Preen did not mean to move it. Nothing was given to you", head, final, seenErr)
	}
	now, err := statEntry(tfd, final)
	if err != nil || identityOf(&now) != identityOf(&seen) {
		return false, problemf(ReasonChanged, "%sThe name %s in your Trash was changed again, so nothing was put back. "+
			"Preen did not mean to move what is there. Nothing was given to you", head, final)
	}
	err = eintr(func() error {
		return renameat(tfd, final, srcfd, name, unix.RENAME_EXCL|unix.RENAME_NOFOLLOW_ANY)
	})
	if err != nil {
		return false, problemf(ReasonChanged, "%sIt is in your Trash as %s and could not be put back (%v). "+
			"Preen did not mean to move it. Nothing was given to you", head, final, err)
	}
	return true, problemf(ReasonChanged, "%sIt was put back at its old name and nothing was removed. Nothing was given to you", head)
}

// leftDetail says what giving a moved item to the person left undone, and
// what that means for the person. It is empty when nothing was left. bound is
// the most entries the walk of that hand-over takes.
func leftDetail(h handed, bound int) string {
	const after = "You can still move the item out of the Trash, but emptying the Trash may need an administrator"
	switch {
	case h.stopped:
		return fmt.Sprintf("Giving the item to you stopped after %d entries or %d folders deep, the most that is walked: "+
			"%d entries it reached and everything it did not reach stayed owned by someone other than you. %s",
			bound, maxGiveDepth, h.left, after)
	case h.left == 1:
		return "1 entry of the item stayed owned by someone other than you: a link, a fifo, a socket, a device, a file " +
			"with more than one link, an entry of another user or an entry on another volume is not handed over. " + after
	case h.left > 1:
		return fmt.Sprintf("%d entries of the item stayed owned by someone other than you: a link, a fifo, a socket, a "+
			"device, a file with more than one link, an entry of another user or an entry on another volume is not "+
			"handed over. %s", h.left, after)
	}
	return ""
}

// move renames the checked entry into the person's Trash and gives it to the
// person. Everything is looked at again first: the folder is opened again with
// no link allowed, a plist must still have its label, and Launch Services is
// asked again. It returns the name the entry has in the Trash and how many
// entries of it were left alone when it was given.
func move(ctx context.Context, t *target) (trashed string, h handed, pr *problem) {
	beforeMove()
	if err := ctx.Err(); err != nil {
		return "", h, problemf(ReasonCancelled, "%v", err)
	}
	fd, p := openEntryFolder(t.physFolder)
	if p != nil {
		return "", h, p
	}
	defer unix.Close(fd)
	fst, err := statFolder(fd)
	if err != nil {
		return "", h, problemf(ReasonMoveFailed, "%s cannot be looked at: %v", t.folder, err)
	}
	st, err := statEntry(fd, t.name)
	if err != nil {
		return "", h, problemf(ReasonChanged, "%s cannot be looked at again: %v", t.name, err)
	}
	if identityOf(&st) != t.entry {
		return "", h, problemf(ReasonChanged, "%s is not the object that was checked", t.name)
	}
	if t.label != "" {
		label, p := readLabel(fd, t.name, st)
		if p != nil {
			return "", h, p
		}
		if label != t.label {
			return "", h, problemf(ReasonChanged, "the Label of %s changed", t.name)
		}
	}
	known, err := apps.KnownToLaunchServices(t.id)
	switch {
	case err != nil:
		return "", h, problemf(ReasonIndexUnsure, "Launch Services could not be asked again about %s: %v", t.id, err)
	case known:
		return "", h, problemf(ReasonInstalled, "Launch Services now knows an app with the id %s", t.id)
	}
	tfd, trashPath, trashID, p := openTrash(t.person, uint64(volumeID("source", &fst)))
	if p != nil {
		return "", h, p
	}
	defer unix.Close(tfd)
	if trashPath != t.trashPath || trashID != t.trashID {
		return "", h, problemf(ReasonChanged, "the Trash is not the one that was checked")
	}
	return renameAndGive(fd, t.name, t.entry, tfd, nil, func(efd int) (int, error) {
		return giveToPerson(efd, t.person.UID(), t.person.GID())
	})
}

// RemoveSystemFile moves one file or folder that an app left under /Library to
// the person's Trash. The path must be exactly one entry of one of the four
// folders, named by the exact bundle id, and the app must be gone. Nothing is
// deleted: the entry is renamed into the Trash on the same volume and given to
// the person, so it can be looked at and emptied by them. There is no Put
// Back for it; the log line has the place it came from.
func RemoveSystemFile(ctx context.Context, log Logger, id, path string, o Options) (Result, error) {
	if log == nil && !o.DryRun {
		return Result{}, errors.New("root: no log to write to")
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	r := newRun(log, ActionRemoveSystemFile, id, path, "")
	if o.DryRun {
		return r.dryRemove(ctx, id, path)
	}
	person, ok, err := r.gate()
	if !ok {
		return r.res, err
	}
	if ok, err := r.asked(); !ok {
		return r.res, err
	}
	t, pr := inspect(ctx, id, path, person, true)
	if pr != nil {
		return r.refuseOrCancel(pr)
	}
	r.res.Label = t.label
	if t.label != "" {
		loaded, pr := loadedFromPlist(ctx, t)
		if pr != nil {
			return r.refuseOrCancel(pr)
		}
		if loaded {
			failed, lerr := stopForRemoval(ctx, log, t)
			if failed != "" {
				return r.fail(ReasonStopFailed, fmt.Sprintf("the daemon %s was not stopped, so nothing was moved: %s", t.label, failed))
			}
			if lerr != nil {
				return r.fail(ReasonLogFailed, "the daemon was stopped but its line could not be written, so nothing was moved: "+lerr.Error())
			}
			r.res.Stopped = true
		}
	}
	trashed, h, pr := move(ctx, t)
	if trashed != "" {
		r.res.TrashedTo = filepath.Join(person.Home(), trashName, trashed)
	}
	r.res.Left, r.res.GiveStopped = h.left, h.stopped
	if pr != nil {
		if trashed != "" {
			// Something went into the Trash: whatever the reason, that is a failure.
			return r.fail(pr.reason, pr.detail)
		}
		if pr.tried {
			return r.fail(pr.reason, pr.detail)
		}
		return r.refuseOrCancel(pr)
	}
	return r.end(StateDone, "", leftDetail(h, maxGiveEntries))
}

func (r *run) dryRemove(ctx context.Context, id, path string) (Result, error) {
	person, why := resolvePerson()
	if why != "" {
		r.res.State, r.res.Reason, r.res.Detail = StateRefused, ReasonNoPerson, why
		return r.res, nil
	}
	t, pr := inspect(ctx, id, path, person, true)
	if pr != nil {
		r.res.State, r.res.Reason, r.res.Detail = StateRefused, pr.reason, pr.detail
		return r.res, nil
	}
	r.res.Label = t.label
	if t.label != "" {
		r.res.Steps = append(r.res.Steps, fmt.Sprintf("stop the launch daemon %s with launchctl bootout %s%s, if it is loaded", t.label, systemDomain, t.label))
	}
	r.res.Steps = append(r.res.Steps, fmt.Sprintf("move %s into %s by a rename on one volume and give it to you; nothing is deleted", path, t.trashPath))
	r.res.State = StateWould
	return r.res, nil
}
