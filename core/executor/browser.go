package executor

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/scanner"
)

// An item that is a set of files: the history or the cookies of one browser
// profile, or lists of recent items. It is moved to
// the Trash one file at a time. What the person chose is a place, so the set is
// read again before it is moved. The sizes, times and inodes of the scan are
// not asked for: the owner of these files writes them again, some as new files.

// TextLogOutAndIn is the line of a run whose lists of recent items moved while
// the service that keeps them in memory could not be ended.
const TextLogOutAndIn = "Log out and in again to see the change."

// TextChangedOnTheWay follows the name of a file that was replaced between the
// last look and its move. The window knows a partly moved set by these words
// too: keep PrivacyText.changedOnTheWay the same.
const TextChangedOnTheWay = " changed on the way and is in the Trash"

// TextSafariHistoryHolds is the refusal when Safari's history service still
// has the files open. The person cannot quit it, so the words name a next step.
const TextSafariHistoryHolds = "Safari's history service still uses these files. Log out and in again, then clean."

const safariHistoryService = "com.apple.Safari.History"

// ReasonHotJournal ends a set whose database has a journal in use.
const ReasonHotJournal = scanner.BlockedHotJournal

// holdWait is how long a program may still hold a file of the set after the
// browser was quit, and holdPause the time between two looks. Variables for
// tests.
var (
	holdWait  = 5 * time.Second
	holdPause = 250 * time.Millisecond
)

// beforeMember is called by tests only, before each file of a set is looked at
// for the last time and moved. It is nil in normal use.
var beforeMember func(path string)

// ownersGone looks, now, whether an owner of the set runs. It returns the
// reason that ends the item, or "".
func (r *run) ownersGone(it scanner.Item) string {
	if len(it.Owners) == 0 {
		return ""
	}
	running, _, err := r.e.d.Owners(it.Owners)
	switch {
	case err != nil:
		return ReasonOwnerUnknown
	case running && !r.assumesOwners(it):
		return ReasonOwnerRunning
	}
	return ""
}

func (r *run) fileSet(ctx context.Context, a plan.Accepted) Result {
	it := a.Item
	refuse := func(res Result, detail string) Result {
		res.Detail = detail
		return res
	}
	isRoot := r.e.d.IsRoot
	if isRoot == nil {
		isRoot = plan.RunsAsRoot
	}
	if r.e.d.Trash == nil || isRoot() {
		return refuse(r.fail(it, ReasonPolicy), rootRefusal(it))
	}
	if a.Action != plan.ActionTrash {
		return refuse(r.fail(it, ReasonPolicy), plan.SetKindName(it)+": only the Trash takes these files")
	}
	place, why := plan.SetShape(it, r.plain)
	rel := place.Dir
	if why != "" {
		return refuse(r.fail(it, ReasonPolicy), why)
	}
	if _, _, hit := plan.IgnoredBy(it.Path, r.ignored); hit {
		return r.skip(it, ReasonIgnored)
	}
	if reason := r.ownersGone(it); reason != "" {
		return r.skip(it, reason)
	}

	// The folder that was scanned, held for the rest of the item.
	full := filepath.Join(r.home, rel)
	folder, err := fsx.OpenRoot(full)
	if err != nil {
		switch {
		case errors.Is(err, fsx.ErrLink):
			return r.skip(it, ReasonLink)
		case errors.Is(err, unix.ENOENT):
			return r.skip(it, ReasonGone)
		case errors.Is(err, unix.ENOTDIR):
			return r.skip(it, ReasonChanged)
		}
		return r.fail(it, ReasonOpenFailed)
	}
	defer folder.Close()
	if got, err := folder.Path(); err != nil || got != full {
		return r.skip(it, ReasonProtected)
	}
	id, err := folder.Identity()
	if err != nil {
		return r.fail(it, ReasonOpenFailed)
	}
	if id.Dev != it.SetFolder.Dev || id.Ino != it.SetFolder.Ino {
		return refuse(r.skip(it, ReasonChanged), "the folder is not the one that was scanned")
	}

	// The set, read now, and for a browser no program holding a file of it. A look that had to
	// wait reads the set again: a program that ends changes its files.
	var set scanner.FileSet
	deadline := time.Now().Add(holdWait)
	for {
		set = place.Read(folder, r.plain, currentUID())
		if res := r.setRefusal(it, place, rel, set); res != nil {
			return *res
		}
		// A dry run that would quit the browser can not ask what it holds now.
		// The service of the recent lists replaces a list as a whole, so a move
		// cannot damage one that it holds open.
		if place.Browser == "" || r.assumesOwners(it) {
			break
		}
		by, unknown, why := r.holder(ctx, rel, set)
		if by == "" && !unknown {
			break
		}
		if ctx.Err() != nil {
			return r.skip(it, ReasonCancelled)
		}
		if !time.Now().Before(deadline) {
			if by == safariHistoryService {
				return refuse(r.skip(it, ReasonFileOpen), TextSafariHistoryHolds)
			}
			if by != "" {
				return refuse(r.skip(it, ReasonFileOpen), by+" still uses these files.")
			}
			return refuse(r.skip(it, ReasonOpenUnknown), strings.TrimSuffix("could not check that no program uses these files: "+why, ": "))
		}
		select {
		case <-ctx.Done():
			return r.skip(it, ReasonCancelled)
		case <-time.After(holdPause):
		}
	}

	var names []string
	var bytes int64
	for _, f := range set.Files {
		names = append(names, f.Rel)
		bytes += f.Member.SizeOnDisk
	}
	if r.dryRun {
		res := r.result(it, Trashed, "")
		res.Bytes = bytes
		res.Detail = fmt.Sprintf("would move %s to the Trash: %s", filesCount(len(names)), strings.Join(names, ", "))
		return res
	}
	if beforeRemove != nil {
		beforeRemove(it.Path)
	}
	return r.moveSet(it, folder, rel, set, names)
}

func filesCount(n int) string {
	if n == 1 {
		return "1 file"
	}
	return fmt.Sprintf("%d files", n)
}

// setRefusal says why the set, as read now, is not moved at all, or nil.
func (r *run) setRefusal(it scanner.Item, place plan.SetPlace, rel string, set scanner.FileSet) *Result {
	end := func(res Result, detail string) *Result {
		res.Detail = detail
		return &res
	}
	if len(set.Faults) > 0 {
		f := set.Faults[0]
		return end(r.skip(it, ReasonChanged), fmt.Sprintf("%s may not be moved (%s), so nothing was moved", f.Rel, f.Reason))
	}
	// A list the scan did not take stays out. One it did take, and that may not
	// be moved now, changed since: nothing moves.
	for _, f := range set.Left {
		if slices.ContainsFunc(it.Members, func(m scanner.Member) bool { return m.Path == f.Rel }) {
			return end(r.skip(it, ReasonChanged), fmt.Sprintf("%s may not be moved (%s), so nothing was moved", f.Rel, f.Reason))
		}
	}
	for _, f := range set.Files {
		if f.Refused != "" {
			return end(r.skip(it, ReasonProtected), fmt.Sprintf("%s is refused (%s), so nothing was moved", f.Rel, f.Refused))
		}
		if _, _, hit := plan.IgnoredBy(filepath.Join(r.plain, rel, f.Rel), r.ignored); hit {
			return end(r.skip(it, ReasonIgnored), f.Rel+" is on the ignore list, so nothing was moved")
		}
	}
	// A browser that a dry run would quit has a journal of its own.
	if set.Hot && !r.assumesOwners(it) {
		return end(r.skip(it, ReasonHotJournal), scanner.TextHotJournal(place.Browser))
	}
	if len(set.Files) == 0 {
		return end(r.skip(it, ReasonGone), "")
	}
	return nil
}

// holder asks which program has a file of the set open.
func (r *run) holder(ctx context.Context, rel string, set scanner.FileSet) (by string, unknown bool, why string) {
	if r.e.d.OpenBy == nil {
		return "", true, ""
	}
	targets := make([]scanner.OpenTarget, len(set.Files))
	for i, f := range set.Files {
		targets[i] = scanner.OpenTarget{
			Paths: []string{filepath.Join(r.home, rel, f.Rel), filepath.Join(r.plain, rel, f.Rel)},
			Dev:   f.ID.Dev, Ino: f.ID.Ino,
		}
	}
	got := r.e.d.OpenBy(ctx, targets)
	if len(got) != len(targets) {
		return "", true, ""
	}
	for _, s := range got {
		if s.By != "" {
			return s.By, false, ""
		}
		if s.Unknown {
			unknown, why = true, s.Why
		}
	}
	return "", unknown, why
}

// moveSet moves the files in their order. The first failure stops the set, and
// the result says what moved and what stayed: a set that is partly moved is
// never reported as done. A file that changed on its way is in neither list: it
// is named on its own, and its place in the Trash is kept, so that it can be
// found.
func (r *run) moveSet(it scanner.Item, folder *fsx.Dir, rel string, set scanner.FileSet, names []string) Result {
	var bytes int64
	var place string            // where the item's own database went
	var astray, astrayAt string // the file that changed on its way, and its place
	var unlogged string         // the place of a moved file whose line could not be written
	var cause string            // why the file that stopped the set failed
	reason := ""
	moved := 0
	logged := false // a line holds the place of every file that is in the Trash
	unverified := false
	for i, f := range set.Files {
		if beforeMember != nil {
			beforeMember(filepath.Join(r.plain, rel, f.Rel))
		}
		// A browser that starts between two files must not lose the rest, so
		// the owners are looked at again before every file.
		if reason = r.ownersGone(it); reason != "" {
			break
		}
		to, res := r.moveMember(it, folder, rel, f)
		line := records.Record{
			Time: r.e.d.Now(), Session: it.Session, Plan: r.planID, Item: it.ID, Rule: it.RuleID,
			Path: filepath.Join(r.plain, rel, f.Rel), State: records.State(res.State), Reason: res.Reason,
			TrashedTo: to, Detail: fmt.Sprintf("file %d of %d of %s", i+1, len(set.Files), it.Title),
		}
		if res.State != Trashed {
			reason, cause = res.Reason, res.Detail
			if cause != "" {
				line.Detail += "; " + cause
			}
			if res.TrashedTo != "" || reason == ReasonChangedDuringTrash {
				r.noteList(it)
				astray, astrayAt = names[i], res.TrashedTo
				line.TrashedTo = astrayAt
				if err := r.e.d.Log(line); err != nil {
					r.logErr = fmt.Errorf("executor: log: %w", err)
				} else {
					logged = true
				}
			}
			break
		}
		r.noteList(it)
		moved++
		bytes += f.Member.SizeOnDisk
		unverified = unverified || res.Reason == ReasonUnverified
		if f.Rel == set.Main {
			place = to
		}
		line.Bytes = f.Member.SizeOnDisk
		if err := r.e.d.Log(line); err != nil {
			r.logErr = fmt.Errorf("executor: log: %w", err)
			logged = true
			// No line holds the place of this file, so the result does.
			unlogged = to
			if i+1 < len(set.Files) {
				reason = ReasonLogFailed
			}
			break
		}
		logged = true
	}
	stayed := names[moved:]
	if astray != "" {
		stayed = stayed[1:]
	}
	var res Result
	switch {
	case reason == "":
		res = r.result(it, Trashed, "")
		if unverified {
			res.Reason = ReasonUnverified
		}
		res.Bytes, res.TrashedTo = bytes, place
		res.Detail = filesCount(moved) + " moved to the Trash"
		if unlogged != "" {
			res.Detail += "; the log could not be written, " + names[moved-1] + " is at " + unlogged
		}
	case moved == 0 && astray == "":
		res = r.skip(it, reason)
		if reason == ReasonTrashFailed || reason == ReasonChangedDuringTrash {
			res = r.fail(it, reason)
		}
		res.Detail = "nothing was moved; still in place: " + strings.Join(stayed, ", ")
		if cause != "" {
			res.Detail += "; " + cause
		}
	default:
		res = r.fail(it, reason)
		res.TrashedTo = astrayAt
		if astray == "" {
			res.TrashedTo = unlogged
		}
		var said []string
		if moved > 0 {
			said = append(said, fmt.Sprintf("only %d of %d files moved to the Trash: %s", moved, len(names),
				strings.Join(names[:moved], ", ")))
		}
		if astray != "" {
			said = append(said, astray+TextChangedOnTheWay)
		}
		if len(stayed) > 0 {
			word := "not moved: "
			if moved == 0 {
				word = "still in place: "
			}
			said = append(said, word+strings.Join(stayed, ", "))
		}
		if cause != "" {
			said = append(said, cause)
		}
		res.Detail = strings.Join(said, "; ")
	}
	res.filesLogged = logged
	return res
}

// moveMember moves one file of a set. Its folder is reached through the held
// profile folder and by its path, which must be the same folder, and the file
// must be the one that was just read.
func (r *run) moveMember(it scanner.Item, folder *fsx.Dir, rel string, f scanner.SetFile) (string, Result) {
	sub, name := filepath.Split(f.Rel)
	held := folder
	if sub != "" {
		d, err := folder.OpenDir(filepath.Clean(sub))
		if err != nil {
			return "", r.skip(it, ReasonChanged)
		}
		defer d.Close()
		held = d
	}
	parent := filepath.Join(r.home, rel, sub)
	again, err := fsx.OpenRoot(parent)
	if err != nil {
		return "", r.skip(it, ReasonChanged)
	}
	defer again.Close()
	h, err1 := held.Identity()
	n, err2 := again.Identity()
	if got, err := again.Path(); err != nil || got != parent || err1 != nil || err2 != nil || h.Dev != n.Dev || h.Ino != n.Ino {
		return "", r.skip(it, ReasonChanged)
	}
	id, _, err := again.Lstat(name)
	if err != nil || !sameIdentity(id, f.ID) {
		return "", r.skip(it, ReasonChanged)
	}
	to, err := r.e.d.Trash.Move(filepath.Join(parent, name))
	if err != nil {
		return "", r.moveFailed(again, name, it, err)
	}
	res := r.result(it, Trashed, "")
	res.TrashedTo = to
	verifyTrashed(&res, to, scanner.Item{Identity: f.ID})
	return to, res
}

func rootRefusal(it scanner.Item) string {
	if it.Group == catalogue.SourceRecentItems {
		return "the lists of recent items are never removed as root"
	}
	return "browser data is never removed as root"
}

// noteList remembers that a list of recent items really moved.
func (r *run) noteList(it scanner.Item) {
	if it.Group == catalogue.SourceRecentItems {
		r.listsMoved = true
	}
}

// endListService ends, once and after all items, the service that keeps the
// lists in memory. A cancelled run does it too: what moved has moved. The
// items stay done whatever becomes of it.
func (r *run) endListService(ctx context.Context, sum *Summary) {
	if !r.listsMoved || r.dryRun {
		return
	}
	if r.e.d.EndListService == nil || !r.e.d.EndListService(context.WithoutCancel(ctx)) {
		sum.Note = TextLogOutAndIn
	}
}
