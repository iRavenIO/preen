package startup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/launchd"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/trash"
)

// This is the one file of the package that moves a file, and the one that
// imports the Trash mover. It moves exactly one thing: the plist of a launch
// agent of the person, directly in ~/Library/LaunchAgents, to the person's
// Trash, where Finder can put it back. A move that fails is never tried again
// another way, and nothing here deletes.

// ActionRemove is the name of the action.
const ActionRemove = "remove"

// Reasons of a removal.
const (
	// ReasonTrashFailed: the mover could not move the plist, which stays where
	// it was.
	ReasonTrashFailed = "trash-failed"
	// ReasonChangedInTrash: what is in the Trash is not the plist the list saw,
	// or the plist is still in its place.
	ReasonChangedInTrash = "changed-during-trash"
	// ReasonShape: the plist is not the one shape the narrow check allows.
	ReasonShape = "shape"
)

// Remove moves the plist of one launch agent of the person to the person's
// Trash, as design 5.4 says. Where launchd has the job loaded from that plist
// it is stopped first, and when that fails nothing is moved. No override is
// written. It takes the id of a snapshot the engine took and the id of one row
// of it. The plist must be owned by the person, and must pass the narrow check
// of package paths for exactly one shape again right before the move. With
// dryRun it makes every check and every read, runs and moves nothing and
// writes no line. Errors and results are those of Disable.
func Remove(ctx context.Context, l Logger, snapshotID, rowID string, dryRun bool) (Result, error) {
	return runAction(ctx, l, snapshotID, rowID, removeSpec, dryRun)
}

// placeInLine writes the place in the Trash into a line of the log.
func placeInLine(line *records.StartupRecord, res Result) { line.TrashedTo = res.MovedTo }

var removeSpec = &actionSpec{
	name: ActionRemove,
	offered: func(r Row) string {
		if r.Kind == KindAgent && r.Scope == ScopeUser && r.Change == ChangeYou {
			return ""
		}
		if r.Kind == KindAgent && r.Scope == ScopeAllUsers {
			return "a file in /Library is removed by an administrator, and only when its app is gone"
		}
		return notOffered(r, "only the plist of your own launch agent is moved to the Trash")
	},
	check: checkRemove,
	steps: func(h *held) []string {
		var out []string
		if h.row.Loaded == Yes {
			out = append(out, stepLine(changeBootout, h, "")+" (stops "+programOf(h.row)+")")
		}
		return append(out, "move "+h.row.Plist+" to your Trash", "write no override")
	},
	do: doRemove,
}

// checkRemove is what only a removal checks on the fresh facts: the plist is
// owned by the person, lies exactly where the narrow check allows, and its
// folder is the resolved home's own LaunchAgents folder.
func checkRemove(h *held) *refusal {
	if h.item.Owner != h.uid {
		return &refusal{ReasonNotYours, "the plist is not owned by you"}
	}
	if v := paths.CheckLaunchAgent(h.row.Plist); !v.Allowed {
		return &refusal{ReasonShape, "this plist is not one that may be moved: " + string(v.Reason)}
	}
	home, err := paths.Expand("~")
	if err != nil {
		return &refusal{ReasonStateUnknown, "your home folder is not known"}
	}
	res, err := filepath.EvalSymlinks(home)
	if err != nil {
		return &refusal{ReasonStateUnknown, "your home folder cannot be resolved"}
	}
	got, err := h.dir.Path()
	if err != nil || got != filepath.Join(res, "Library", "LaunchAgents") {
		return &refusal{ReasonChanged, "the folder of the plist is not the one in your home"}
	}
	h.parent = got
	return nil
}

// moveToTrash moves one item by path to the Trash: the system's mover, or in
// a test build the one a test set.
func moveToTrash(abs string) (string, error) {
	if f := moveOverride(); f != nil {
		return f(abs)
	}
	return trash.Default().Move(abs)
}

func doRemove(x *exec, h *held) {
	stopped := false
	if h.row.Loaded == Yes {
		took := x.run(changeBootout, "")
		// After any answer of launchctl the job is read until it is gone: launchd
		// may say it is busy stopping it.
		_, w := x.stopWaited(h, took)
		switch {
		case w == launchd.WaitCancelled:
			x.fail(ReasonUnverified, "launchd was asked to stop the job, and it is not known whether it stopped, so nothing was moved")
			return
		case w == launchd.WaitUnknown:
			x.fail(ReasonUnverified, "the state of the job could not be read after it was stopped, so nothing was moved. It may be stopped, and Enable loads it again")
			return
		case w == launchd.WaitListed && took:
			x.fail(ReasonStopFailed, "launchd was asked to stop it and still lists it; nothing was moved")
			return
		case w == launchd.WaitListed:
			x.fail(ReasonStopFailed, "the job could not be stopped, so nothing was moved")
			return
		}
		stopped = true
	}
	note := ""
	if stopped {
		note = ". The job is stopped, and Enable loads it again"
	}
	name := h.name
	beforeMoving(x.row.Plist)
	if why := h.plistUnchanged(x.row); why != "" {
		x.fail(ReasonChanged, why+", so nothing was moved"+note)
		return
	}
	if v := paths.CheckLaunchAgent(x.row.Plist); !v.Allowed {
		x.fail(ReasonShape, "this plist is not one that may be moved now: "+string(v.Reason)+", so nothing was moved"+note)
		return
	}
	// The parent is opened again with no link in any component, and must be
	// the folder already held, with the plist in it as the list saw it.
	again, err := fsx.OpenRoot(h.parent)
	if err != nil {
		x.fail(ReasonChanged, "the folder of the plist cannot be opened again, so nothing was moved"+note)
		return
	}
	defer again.Close()
	before, err1 := h.dir.Identity()
	fresh, err2 := again.Identity()
	if err1 != nil || err2 != nil || before.Dev != fresh.Dev || before.Ino != fresh.Ino {
		x.fail(ReasonChanged, "the folder of the plist is not the one that was checked, so nothing was moved"+note)
		return
	}
	id, _, err := again.Lstat(name)
	if err != nil || !apps.SameIdentity(id, x.row.Identity) {
		x.fail(ReasonChanged, "the plist is not the file the list saw, so nothing was moved"+note)
		return
	}
	to, err := moveToTrash(h.parent + "/" + name)
	if err != nil {
		// Whatever the mover said, the folder is looked at.
		switch _, _, lerr := again.Lstat(name); {
		case lerr == nil:
			x.fail(ReasonTrashFailed, "the plist was not moved and is where it was"+note)
		case errors.Is(lerr, os.ErrNotExist):
			x.fail(ReasonChangedInTrash, "the plist left its place; look in your Trash"+note)
		default:
			x.fail(ReasonChangedInTrash, "it could not be checked whether the plist left its place; look in your Trash"+note)
		}
		return
	}
	// What is in the Trash must be what the list saw, and the plist must be
	// gone from its place.
	var st unix.Stat_t
	lerr := unix.Lstat(to, &st)
	switch {
	case to == "":
		x.fail(ReasonChangedInTrash, "the system gave no place in the Trash, so the plist may be there; look in your Trash"+note)
		return
	case lerr == unix.EPERM || lerr == unix.EACCES:
		x.res.Detail = "The Trash cannot be looked at, so it was not checked that the right file is there"
	case lerr != nil,
		uint64(uint32(st.Dev)) != x.row.Identity.Dev, st.Ino != x.row.Identity.Ino,
		uint32(st.Mode)&unix.S_IFMT != x.row.Identity.Type,
		!time.Unix(int64(st.Btim.Sec), int64(st.Btim.Nsec)).Equal(x.row.Identity.Birth):
		x.res.MovedTo = to
		x.fail(ReasonChangedInTrash, "what is in the Trash is not the plist the list saw; look in your Trash"+note)
		return
	}
	if _, _, gerr := again.Lstat(name); gerr == nil || !errors.Is(gerr, os.ErrNotExist) {
		x.res.MovedTo = to
		x.fail(ReasonChangedInTrash, "the plist is still in its place; look in your Trash"+note)
		return
	}
	x.res.State, x.res.MovedTo = ResultDone, to
	parts := []string{"The plist is in your Trash", "Put Back in Finder restores it, and Enable then loads it", x.res.Detail}
	if stopped {
		parts = append(parts, "The job was stopped")
	}
	if h.row.App != "" {
		who := h.row.AppName
		if who == "" {
			who = h.row.App
		}
		parts = append(parts, strings.TrimSpace(who)+" may write it again on its next launch")
	}
	x.res.Detail = Sentences(parts...)
}
