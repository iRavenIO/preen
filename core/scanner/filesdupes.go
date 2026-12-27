package scanner

import (
	"fmt"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/dupes"
	"github.com/iRavenIO/preen/core/fsx"
)

// The duplicate scan of the Files module. The walk of
// files.go hands regular files to the hasher in core/dupes; this file turns the
// groups it finds into items, marks the copy to keep, and merges them with the
// Downloads and Large and old items, so that one path is one item.

// maxDupCandidates bounds the files handed to the hasher, so that the list of
// candidates of a very large folder stays in memory. A scan that reaches it says
// so in a note.
var maxDupCandidates = 500_000

// maxDupFolderLists bounds the folder listings kept while the items of the
// groups are made.
const maxDupFolderLists = 64

// dupRef is what a candidate carries for the item that may be made of it.
type dupRef struct {
	crel   []string // the file's path below the home
	synced string
}

// relFolder is a folder below the picked folder, opened again for each file by
// handle from the picked folder, one component at a time, with no link followed.
// It is the folder the hasher opens files in: the walk's own handles are closed
// when the walk leaves a folder.
type relFolder struct {
	root *fsx.Dir
	sub  []string
}

func (f *relFolder) OpenFile(name string) (dupes.File, error) {
	dir, done, err := openFolderBelow(f.root, f.sub)
	if err != nil {
		return nil, err
	}
	defer done()
	return dupes.NewFolder(dir).OpenFile(name)
}

// openFolderBelow opens the folder sub below root, by handle. The caller closes the
// result with the returned function, and never closes root through it.
func openFolderBelow(root *fsx.Dir, sub []string) (*fsx.Dir, func(), error) {
	cur, done := root, func() {}
	for _, c := range sub {
		next, err := cur.OpenDir(c)
		done()
		if err != nil {
			return nil, func() {}, err
		}
		cur = next
		done = func() { next.Close() }
	}
	return cur, done, nil
}

// dupGroup is one group of equal files, as items, the copy to keep first.
type dupGroup struct {
	items []Item
	// shared is set when removing the copies that are not kept frees nothing:
	// they share their space already. Such groups are sorted
	// after the groups that free space.
	shared bool
}

// dupCandidate hands one regular file of the walk to the duplicate scan when it
// meets the rules that the walk knows: local (the caller left out
// the cloud-only), at least 100 KB, allowed by the path rules. Hidden files and
// files inside a package never get here, and the hasher checks the device.
func (w *filesWalk) dupCandidate(d fsx.Detail, crel []string, synced string) {
	if !w.opts.Duplicates || d.Size < dupes.MinSize {
		return
	}
	// A file with the hidden flag is hidden like one with a dot name.
	// When the flags were not returned nobody can say, and the file is left out.
	if !d.HaveFlags || d.Flags&unix.UF_HIDDEN != 0 {
		return
	}
	if len(w.dupCands) >= maxDupCandidates {
		w.dupCapHit = true
		return
	}
	if !w.r.checker.Check(w.r.relPath(crel)).Allowed {
		return
	}
	if w.fold == nil {
		w.fold = &relFolder{root: w.rootDir, sub: crel[len(w.rel) : len(crel)-1]}
	}
	c := dupes.FromDetail(w.fold, d)
	c.Tag = &dupRef{crel: crel, synced: synced}
	w.dupCands = append(w.dupCands, c)
}

// findDuplicates runs the hasher on what the walk handed over and makes the
// items of the groups. It returns an error only for a cancelled scan; any other
// failure is a note, and the rest of the scan goes on.
func (w *filesWalk) findDuplicates() error {
	if !w.opts.Duplicates {
		return nil
	}
	r := w.r
	note := func(reason, detail string, bytes int64) {
		r.addNote(RuleNote{RuleID: RuleDuplicates, Path: w.root, Reason: reason, Detail: detail, Bytes: bytes})
	}
	cands := w.dupCands
	w.dupCands = nil
	if w.dupCapHit {
		note(ReasonWalkCap, fmt.Sprintf("only the first %d files were compared", maxDupCandidates), 0)
	}
	if len(cands) == 0 {
		return r.ctx.Err()
	}
	o := dupes.Options{RootDev: w.dev, Progress: w.opts.DupProgress}
	if r.sc.Policy != nil {
		o.Policies = r.sc.Policy
	}
	res, err := dupes.Run(r.ctx, cands, o)
	if err != nil {
		if cerr := r.ctx.Err(); cerr != nil {
			return cerr
		}
		note(ReasonDupNotRun, shorten("the duplicate scan did not run: "+err.Error()), 0)
		return nil
	}
	n := res.Notes
	if n.HardLinks > 0 {
		note(ReasonDupHardLinks, plural(n.HardLinks, "name of a file already compared was", "names of files already compared were")+" counted once (hard links)", 0)
	}
	if n.ReadErrors > 0 {
		note(ReasonDupReadErrors, plural(n.ReadErrors, "file", "files")+" could not be read and left out", 0)
	}
	if n.ResourceFork > 0 {
		note(ReasonDupResourceFork, plural(n.ResourceFork, "file with a resource fork was", "files with a resource fork were")+" left out: the fork is not compared", 0)
	}
	if n.Changed > 0 {
		note(ReasonDupChanged, plural(n.Changed, "file", "files")+" changed during the scan and left out", 0)
	}
	if n.CapReached {
		note(ReasonDupReadCap, "the scan stopped after reading 1 TB; the groups found so far are listed", n.BytesRead)
	}
	if n.ClonesNotRead > 0 {
		note(ReasonDupClones, plural(n.ClonesNotRead, "file shares", "files share")+" its space with another file, so its content was not read again", 0)
	}
	w.makeDupItems(res)
	return r.ctx.Err()
}

// makeDupItems makes one item per member of each group and marks the copy to
// keep. A member that cannot be an item (a protected path, a file that changed
// since the walk) is left out; a group of fewer than two items is dropped, so
// that no list shows a lone copy as a duplicate.
func (w *filesWalk) makeDupItems(res dupes.Result) {
	r := w.r
	lists := map[string][]fsx.Detail{}
	dropped := 0
	for _, g := range res.Groups {
		if r.ctx.Err() != nil {
			return
		}
		var items []Item
		for _, m := range g.Files {
			if it, ok := w.dupItem(m, lists); ok {
				items = append(items, it)
			}
		}
		if len(items) < 2 {
			dropped++
			continue
		}
		for i := range items {
			items[i].DupGroup = g.ID
		}
		keep := pickKeep(items, w.r.homeRel)
		items[0], items[keep] = items[keep], items[0]
		items[0].DupKeep = true
		rest := items[1:]
		sort.SliceStable(rest, func(i, j int) bool { return rest[i].Path < rest[j].Path })
		w.dups = append(w.dups, dupGroup{items: items, shared: SharesSpace(items)})
	}
	if dropped > 0 {
		r.addNote(RuleNote{RuleID: RuleDuplicates, Path: w.root, Reason: ReasonDupGroupDropped,
			Detail: plural(dropped, "group", "groups") + " had fewer than two copies left after files changed or were left out, and are not listed"})
	}
	// Groups that free space first; those whose copies share their space already
	// after them. The order of the hasher (largest first) stays within each.
	sort.SliceStable(w.dups, func(i, j int) bool { return !w.dups[i].shared && w.dups[j].shared })
}

// dupItem makes the item of one member from a fresh look at its folder: the
// file must still be the scanned one.
func (w *filesWalk) dupItem(m dupes.Member, lists map[string][]fsx.Detail) (Item, bool) {
	r := w.r
	ref, ok := m.Tag.(*dupRef)
	if !ok || len(ref.crel) <= len(w.rel) {
		return Item{}, false
	}
	sub := ref.crel[len(w.rel) : len(ref.crel)-1]
	dir, done, err := openFolderBelow(w.rootDir, sub)
	if err != nil {
		return Item{}, false
	}
	defer done()
	key := strings.Join(sub, "/")
	list, have := lists[key]
	if !have {
		if list, err = listFilesDir(dir); err != nil {
			return Item{}, false
		}
		if len(lists) >= maxDupFolderLists {
			clear(lists)
		}
		lists[key] = list
	}
	for _, d := range list {
		if d.Name != m.Name {
			continue
		}
		if d.Ino != m.Ino || d.Dev != m.Dev || d.Type != m.Type || !d.HaveFile || d.Dataless() ||
			d.Size != m.Size || !d.Mtime.Equal(m.Mtime) {
			return Item{}, false
		}
		it, ok := r.fileItem(w, dir, d, ref.crel, ref.synced)
		if !ok {
			return Item{}, false
		}
		it.Group, it.RuleID = GroupDuplicates, RuleDuplicates
		return it, true
	}
	return Item{}, false
}

// SharesSpace says whether removing the copies of a group other than the kept
// one frees nothing: every one of them is known to free 0 bytes, which is what
// a clone shows.
func SharesSpace(items []Item) bool {
	for _, it := range items {
		if it.DupKeep {
			continue
		}
		if !it.FreesKnown || it.Frees > 0 {
			return false
		}
	}
	return true
}

// pickKeep says which copy of a group is suggested to stay, as an index. In this order: a copy outside ~/Downloads and
// ~/Desktop before one inside them; the earliest creation time (a time that is not
// known comes last); the shortest path; then the name and the path in sort order,
// so that the choice is stable. It is only a mark: nothing is selected by it.
func pickKeep(items []Item, homeRel func(string) ([]string, bool)) int {
	stray := func(it Item) bool {
		rel, ok := homeRel(it.Path)
		return ok && len(rel) > 0 && (strings.EqualFold(rel[0], "Downloads") || strings.EqualFold(rel[0], "Desktop"))
	}
	birth := func(it Item) (int64, bool) {
		b := it.Identity.Birth
		if b.IsZero() || b.Unix() <= 0 {
			return 0, false
		}
		return b.UnixNano(), true
	}
	less := func(a, b Item) bool {
		if sa, sb := stray(a), stray(b); sa != sb {
			return !sa
		}
		ba, oka := birth(a)
		bb, okb := birth(b)
		if oka != okb {
			return oka
		}
		if oka && ba != bb {
			return ba < bb
		}
		if len(a.Path) != len(b.Path) {
			return len(a.Path) < len(b.Path)
		}
		if a.Title != b.Title {
			return a.Title < b.Title
		}
		return a.Path < b.Path
	}
	best := 0
	for i := 1; i < len(items); i++ {
		if less(items[i], items[best]) {
			best = i
		}
	}
	return best
}

// settleDuplicates merges the items of the duplicate groups into the list that
// is offered. One path is one item: a copy that is
// already a Downloads or Large and old item keeps that item and its id, gets the
// group fields, and lists the other groups it is in. The first group of the order
// downloads, duplicates, large-old is the item's own, so a Large and old item
// that is a copy moves to duplicates and keeps large-old in AlsoIn. The items
// that no list has yet follow, group after group, the kept copy first.
func (w *filesWalk) settleDuplicates(all []Item) []Item {
	if len(w.dups) == 0 {
		return all
	}
	at := make(map[string]int, len(all))
	for i := range all {
		at[strings.ToLower(all[i].Path)] = i
	}
	// A path that another list already shows is merged only when it is the same
	// file: device, inode, size and modification time. Otherwise the file was
	// replaced between the two looks, and the whole group is left out.
	same := func(a, b Item) bool {
		return a.Identity.Dev == b.Identity.Dev && a.Identity.Ino == b.Identity.Ino &&
			a.NominalSize == b.NominalSize && a.Modified.Equal(b.Modified)
	}
	var extra []Item
	dropped := 0
	for _, g := range w.dups {
		ok := true
		for _, m := range g.items {
			if i, found := at[strings.ToLower(m.Path)]; found && !same(all[i], m) {
				ok = false
				break
			}
		}
		if !ok {
			dropped++
			continue
		}
		for _, m := range g.items {
			i, found := at[strings.ToLower(m.Path)]
			if !found {
				extra = append(extra, m)
				continue
			}
			e := &all[i]
			e.DupGroup, e.DupKeep = m.DupGroup, m.DupKeep
			switch e.Group {
			case GroupDownloads:
				also := []string{GroupDuplicates}
				for _, a := range e.AlsoIn {
					if a != GroupDuplicates {
						also = append(also, a)
					}
				}
				e.AlsoIn = also
			case GroupLargeOld:
				e.Group, e.RuleID = GroupDuplicates, RuleDuplicates
				e.AlsoIn = []string{GroupLargeOld}
			}
		}
	}
	if dropped > 0 {
		w.r.addNote(RuleNote{RuleID: RuleDuplicates, Path: w.root, Reason: ReasonDupGroupDropped,
			Detail: plural(dropped, "group", "groups") + " not listed: a file was replaced while the lists were made"})
	}
	return append(all, extra...)
}
