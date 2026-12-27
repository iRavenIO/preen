package plan

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/scanner"
)

// The rules of the plans of the Files module.
// Everything the module offers is the person's own, so a plan of it is short,
// is confirmed twice when it is large, and refuses what may be in use or may
// have changed.

// Limits of a plan of Files items.
const (
	// MaxFilesItems is the most Files items one plan holds.
	MaxFilesItems = 500
	// CountAboveItems and CountAboveBytes are the size from which a plan needs
	// the person's typed count: 25 or more accepted items, or 10 GB or more on
	// disk. Sizes are decimal, as every size Preen prints is: 10 GB is
	// 10,000,000,000 bytes.
	CountAboveItems = 25
	CountAboveBytes = 10_000_000_000
)

// Reasons of Files items.
const (
	// ReasonFileOpen: a process of the person has the item open, or a file inside
	// it. Detail names the app. ReasonOpenUnknown: the open files of the person's
	// processes could not be read in full, so nobody can say.
	ReasonFileOpen    Reason = "file-open"
	ReasonOpenUnknown Reason = "open-unknown"
	// ReasonRecentlyChanged: the item, or something inside it, changed within the
	// window of the scan (1 to 90 days; 7 by default).
	ReasonRecentlyChanged Reason = "recently-changed"
	// ReasonOfferedElsewhere: another module offers this path, in the same scan or
	// by the catalogue's claim, or an item of another module lies inside this package.
	ReasonOfferedElsewhere Reason = "offered-elsewhere"
	// ReasonLocked: the item has the locked flag (uchg, schg) or belongs to another
	// user; moving it to the Trash would fail or need rights Preen does not use.
	ReasonLocked Reason = "locked"
	// ReasonDuplicatePath: two items of the request are one path. One path is one
	// item, and the second is left out.
	ReasonDuplicatePath Reason = "duplicate-path"
	// ReasonInsideSelected: the item lies inside another Files item that the plan
	// removes. The outer item takes it along, so it is not counted or moved twice.
	ReasonInsideSelected Reason = "inside-selected"
)

// Whole-request refusals of Files plans.
var (
	// ErrFilesTooMany: a plan of Files items holds at most MaxFilesItems.
	ErrFilesTooMany = errors.New("plan: a plan of Files items holds at most 500 items")
	// ErrCountMismatch: a plan that needs the person's count came without it, or
	// with another number than the accepted items. Nothing is run.
	ErrCountMismatch = errors.New("plan: the confirmed count is not the number of Files items the plan removes")
)

// FilesPlan says what the Files items of a plan are, for the confirmation: how
// many, their size on disk, what they free at once (see scanner.FilesTotals),
// and whether the plan needs the person's typed count before a real run.
type FilesPlan struct {
	Items, Files  int
	OnDisk, Frees int64
	FreesAtLeast  bool
	CountRequired bool
	CountNeeded   int // the number the count must equal; 0 when none is required
	// OpenNote is the sentence the confirmation says once: the look at open files
	// sees the person's own programs only.
	OpenNote string
	// SpaceNote is the sentence that says when the space comes back.
	SpaceNote string
}

// SpaceNote is the sentence of the confirmation about the space: the files go to the Trash, and the space comes back when it is
// emptied and, where Time Machine keeps local snapshots, when those end.
const SpaceNote = "These go to the Trash. The space comes back when the Trash is emptied and, where local snapshots exist, when those end."

// OpenNote is the sentence that the confirmation of a Files plan carries. The look at the open files cannot see the
// programs of other users or of the system.
const OpenNote = "Preen cannot see whether another user or macOS has one of these files open."

// IsFilesItem reports whether the item belongs to the Files module.
func IsFilesItem(it scanner.Item) bool { return scanner.IsFiles(it) }

// SimilarNotRemovable is why a plan refuses a picture that is named as an
// ordinary item: it goes only as part of a group that keeps a picture.
const SimilarNotRemovable = "Compare and choose similar photos in the window."

// filesState is what one Make shares between its Files items: the open files
// looked up once, and the paths already seen.
type filesState struct {
	open  map[string]scanner.OpenState
	paths map[string]bool
}

// filesLookup asks, once and for every Files item of the request, which of the
// person's processes have it open. Without a lookup nobody can say, and every
// item answers unknown.
func (p *Planner) filesLookup(items []scanner.Item, h Homes) *filesState {
	st := &filesState{open: map[string]scanner.OpenState{}, paths: map[string]bool{}}
	var ids []string
	var targets []scanner.OpenTarget
	for _, it := range items {
		if IsFilesItem(it) {
			ids = append(ids, it.ID)
			targets = append(targets, FilesOpenTarget(it, h))
		}
	}
	if len(ids) == 0 {
		return st
	}
	var got []scanner.OpenState
	if p.d.OpenBy != nil {
		got = p.d.OpenBy(context.Background(), targets)
	}
	for i, id := range ids {
		if i < len(got) {
			st.open[id] = got[i]
		} else {
			st.open[id] = scanner.OpenState{Unknown: true}
		}
	}
	return st
}

// FilesOpenTarget is the question "who has this item open" for a Files item,
// with its path in every form a process may report it in (see
// scanner.OpenTargetOf).
func FilesOpenTarget(it scanner.Item, h Homes) scanner.OpenTarget {
	resolved := ""
	if h.Plain != "" && h.Resolved != "" && h.Plain != h.Resolved && strings.HasPrefix(it.Path, h.Plain+"/") {
		resolved = h.Resolved + it.Path[len(h.Plain):]
	}
	return scanner.OpenTargetOf(it, resolved)
}

// filesPolicy says why an item of the Files module may not be removed the way
// it was asked, or "". Nothing in the module is ever deleted or safe.
func filesPolicy(it scanner.Item, act Action) string {
	switch {
	case it.Remove != catalogue.RemoveTrash:
		return "an item of Files goes to the Trash, never anywhere else"
	case act != ActionTrash:
		return "an item of Files goes to the Trash, never anywhere else"
	case it.Risk != catalogue.RiskReview && it.Risk != catalogue.RiskNeverAuto:
		return "an item of Files is review or never-auto"
	case it.Preselected:
		return "nothing in Files is preselected"
	}
	return ""
}

// filesPathOK says whether a path may be a Files item: below the home, not in
// Library or Applications at its top, with no hidden part, and not inside a
// package, an app library or a virtual machine (the package itself may be the
// item). isPackage is asked with the name and the full path of each folder on
// the way; it may be nil, which skips the last test.
func filesPathOK(path string, h Homes, isPackage func(name, full string) bool) string {
	var rel []string
	var base string
	for _, home := range []string{h.Plain, h.Resolved} {
		if home != "" && len(path) > len(home)+1 && path[:len(home)+1] == home+"/" {
			rel = strings.Split(path[len(home)+1:], "/")
			base = home
			break
		}
	}
	if rel == nil {
		return "a Files item lies below the home folder"
	}
	for i, c := range rel {
		switch {
		case c == "" || c == "." || c == "..":
			return "the path is not clean"
		case strings.HasPrefix(c, "."):
			return "Files never offers a hidden folder or file"
		case i == 0 && (strings.EqualFold(c, "Library") || strings.EqualFold(c, "Applications")):
			return "Library and Applications are other modules' ground"
		case i < len(rel)-1 && (strings.EqualFold(c, "node_modules") || isPackage != nil && isPackage(c, base+"/"+strings.Join(rel[:i+1], "/"))):
			return "Files never offers a file inside a package or a build folder"
		}
	}
	return ""
}

// filesChecks are the checks only a Files item gets, after the checks every
// item gets. They return the reason and detail of a refusal.
func (p *Planner) filesChecks(it scanner.Item, st *makeState, fs *filesState) (Reason, string) {
	key := strings.ToLower(it.Path)
	if fs.paths[key] {
		return ReasonDuplicatePath, "another item of the request is this path"
	}
	fs.paths[key] = true
	if it.Elsewhere != "" {
		if it.ElsewhereInside {
			return ReasonOfferedElsewhere, "holds an item that " + it.Elsewhere + " offers"
		}
		return ReasonOfferedElsewhere, "offered in " + it.Elsewhere
	}
	h, err := st.homeForms()
	if err != nil {
		return ReasonProtected, fmt.Sprintf("home folder: %v", err)
	}
	if why := filesPathOK(it.Path, h, p.d.PackageName); why != "" {
		return ReasonProtected, why
	}
	if it.Locked != "" {
		if it.Locked == scanner.LockedOwner {
			return ReasonLocked, "another user owns it"
		}
		return ReasonLocked, "it has the locked flag"
	}
	// Recently changed: the newest change the scan saw, against today's clock.
	if !scanner.IsNodeFolder(it) && scanner.RecentWithin(it.Newest, p.d.Now(), it.RecentDays) {
		return ReasonRecentlyChanged, fmt.Sprintf("changed within the last %d days", windowDays(it.RecentDays))
	}
	o := fs.open[it.ID]
	switch {
	case o.By != "":
		return ReasonFileOpen, o.By + " has it open"
	case o.Unknown:
		d := "the open files of your apps could not be read in full, so Preen cannot tell that nothing has it open"
		if o.Why != "" {
			d += ": " + o.Why
		}
		return ReasonOpenUnknown, d
	}
	return "", ""
}

func windowDays(d int) int {
	if d < scanner.MinRecentDays {
		return scanner.DefaultRecentDays
	}
	return min(d, scanner.MaxRecentDays)
}

// filesPlan fills the Files part of a plan: the totals of its accepted items
// and whether it needs the person's count. It also keeps the count the request
// carried.
func (pl *Plan) filesPlan(req Request) {
	var items []scanner.Item
	for _, a := range pl.Accepted {
		if IsFilesItem(a.Item) {
			items = append(items, a.Item)
		}
	}
	if len(items) == 0 {
		return
	}
	t := scanner.FilesTotals(items)
	fp := &FilesPlan{Items: t.Items, Files: t.Files, OnDisk: t.OnDisk, Frees: t.Frees, FreesAtLeast: t.AtLeast, OpenNote: OpenNote, SpaceNote: SpaceNote}
	if t.Items >= CountAboveItems || t.OnDisk >= CountAboveBytes {
		fp.CountRequired, fp.CountNeeded = true, t.Items
	}
	pl.Files = fp
	if req.ConfirmedCount != nil {
		n := *req.ConfirmedCount
		pl.ConfirmedCount = &n
	}
}

// CheckCount says whether a plan may be run for real as far as the person's
// count goes: a plan that needs the count must carry exactly the number of
// Files items it removes. A plan that needs none passes whatever count it
// carries. The engine asks before it runs, and the executor asks again.
func CheckCount(p *Plan) error {
	if p == nil || p.Files == nil || !p.Files.CountRequired {
		return nil
	}
	if p.ConfirmedCount == nil || *p.ConfirmedCount != p.Files.CountNeeded {
		return fmt.Errorf("%w (the plan removes %d)", ErrCountMismatch, p.Files.CountNeeded)
	}
	return nil
}

// filesCount counts the Files items of a list, for the cap.
func filesCount(items []scanner.Item) int {
	n := 0
	for _, it := range items {
		if IsFilesItem(it) {
			n++
		}
	}
	return n
}

// dropInsideSelected refuses every accepted Files item whose path lies under the
// path of another accepted Files item: the outer one moves it along, and the
// totals would count its bytes twice. Paths are compared without case.
func dropInsideSelected(pl *Plan) {
	var outer []string
	for _, a := range pl.Accepted {
		if IsFilesItem(a.Item) {
			outer = append(outer, strings.ToLower(a.Item.Path)+"/")
		}
	}
	if len(outer) < 2 {
		return
	}
	kept := pl.Accepted[:0:0]
	for _, a := range pl.Accepted {
		if IsFilesItem(a.Item) {
			p := strings.ToLower(a.Item.Path) + "/"
			inside := ""
			for _, o := range outer {
				if o != p && strings.HasPrefix(p, o) {
					inside = o
					break
				}
			}
			if inside != "" {
				pl.Rejected = append(pl.Rejected, Rejected{ItemID: a.Item.ID, Path: a.Item.Path, Reason: ReasonInsideSelected,
					Detail: "it lies inside another item of the request, which takes it along"})
				continue
			}
		}
		kept = append(kept, a)
	}
	pl.Accepted = kept
}

// ReasonLastCopy refuses an item that is a copy in a group of equal files when
// the plan would leave no copy of that group in place. Every accepted copy of the group is refused, not only one.
const ReasonLastCopy Reason = "last-copy"

// MaxStays is the most copies of a group that one accepted item carries as the
// copies that stay. The kept copy comes first. A group with more copies than
// this is still checked whole when the plan is made; the executor looks at these.
// The cap can only make the executor refuse more (fewer copies to find), never
// allow more.
const MaxStays = 32

// StayCopy is a copy of a group of equal files that the plan leaves in place, as
// the scan saw it when the group was made: its item id and path, its identity
// (device, inode, type, creation time), its logical size and its modification
// time. The executor asks again, through a handle, and counts the copy only when
// all of it still holds.
type StayCopy struct {
	ItemID string
	Path   string
	Ident  fsx.Identity
	Size   int64
	Mtime  time.Time
	// CtimeNs is the change time of a kept picture. It is zero for a copy of
	// equal files.
	CtimeNs int64
}

// stayOf is the StayCopy of a Files item.
func stayOf(it scanner.Item) StayCopy {
	return StayCopy{ItemID: it.ID, Path: it.Path, Ident: it.Identity, Size: it.NominalSize, Mtime: it.Modified}
}

// PathTakenBy says whether path equals, or lies inside, one of the taken paths:
// something that another item of the plan removes. Paths are compared by whole
// components without case, in both forms of the home folder.
func PathTakenBy(path string, taken []string, h Homes) bool {
	forms := func(p string) []string {
		out := []string{p}
		if h.Plain != "" && h.Resolved != "" && h.Plain != h.Resolved {
			switch {
			case strings.HasPrefix(p, h.Plain+"/"):
				out = append(out, h.Resolved+p[len(h.Plain):])
			case strings.HasPrefix(p, h.Resolved+"/"):
				out = append(out, h.Plain+p[len(h.Resolved):])
			}
		}
		return out
	}
	for _, t := range taken {
		for _, a := range forms(path) {
			for _, b := range forms(t) {
				if r := paths.Relate(a, b); r == paths.Equal || r == paths.Inside {
					return true
				}
			}
		}
	}
	return false
}

// dropLastCopies looks at every group of equal files that has an accepted copy.
// A member counts as a copy that stays only when nothing in the plan removes it:
// it is not accepted, and its path is not the path of an accepted item of any
// module or inside one (a Downloads folder that goes takes its files along; a
// cleanup item may be the same path), and no item of the module that also
// offers it is accepted. When no member stays, all the accepted copies of the
// group are refused as last-copy. Otherwise each accepted copy carries the
// members that stay, kept copy first. The members come from the session, never
// from the request.
func dropLastCopies(pl *Plan, members func() []scanner.Item, h Homes) {
	accepted := map[string]bool{}
	groups := map[string]bool{}
	var taken []string
	mods := map[string]bool{}
	for _, a := range pl.Accepted {
		taken = append(taken, a.Item.Path)
		mods[a.Item.Module] = true
		if IsFilesItem(a.Item) && a.Item.DupGroup != "" {
			accepted[a.Item.ID] = true
			groups[a.Item.DupGroup] = true
		}
	}
	if len(groups) == 0 {
		return
	}
	stays := map[string][]StayCopy{}
	keep := map[string]bool{}
	for _, it := range members() {
		if !IsFilesItem(it) || !groups[it.DupGroup] || accepted[it.ID] {
			continue
		}
		if it.Elsewhere != "" && mods[it.Elsewhere] || PathTakenBy(it.Path, taken, h) {
			continue
		}
		stays[it.DupGroup] = append(stays[it.DupGroup], stayOf(it))
		keep[it.ID] = it.DupKeep
	}
	for g, list := range stays {
		sort.SliceStable(list, func(i, j int) bool {
			ki, kj := keep[list[i].ItemID], keep[list[j].ItemID]
			if ki != kj {
				return ki
			}
			return list[i].Path < list[j].Path
		})
		if len(list) > MaxStays {
			list = list[:MaxStays]
		}
		stays[g] = list
	}
	kept := pl.Accepted[:0:0]
	for _, a := range pl.Accepted {
		if IsFilesItem(a.Item) && a.Item.DupGroup != "" {
			list := stays[a.Item.DupGroup]
			if len(list) == 0 {
				pl.Rejected = append(pl.Rejected, Rejected{ItemID: a.Item.ID, Path: a.Item.Path, Reason: ReasonLastCopy,
					Detail: "the plan would leave no copy of this file in place"})
				continue
			}
			a.Stays = list
		}
		kept = append(kept, a)
	}
	pl.Accepted = kept
}
