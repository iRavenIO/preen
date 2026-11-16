package scanner

import "sort"

// FilesTotal is what a selection of Files items takes and gives back (design
// part 7 section 9).
type FilesTotal struct {
	// Items counts the names selected; Files counts the different files (two
	// names of one file are one).
	Items, Files int
	// OnDisk is the size on disk of the files, each counted once.
	OnDisk int64
	// Frees is what removing every selected name frees at once. AtLeast is set
	// when the figure may be larger than shown, because a figure was not known
	// or the system could not say whether the files that share blocks with the
	// selected ones are all selected too.
	Frees   int64
	AtLeast bool
}

type fileIdent struct{ dev, ino uint64 }

// fileEnt is one file seen under one or more of its names.
type fileEnt struct {
	it    Item
	names int
}

// FilesTotals works out the totals of the Files items among the given items.
// The sum of each item's own Frees would be wrong in both directions:
//
//   - A file with other hard links frees nothing when one name goes. When every
//     name of it is selected, the file goes, and its figure is counted once.
//   - A full clone and the file it was made from each free nothing alone, yet
//     together they free the blocks. Files are grouped by clone id; when the
//     system says how many files share the id and every one of them is selected
//     (each with every name), the size on disk of one is counted once. When it
//     cannot be said, each file counts its own figure and the total is marked
//     "at least".
//   - A figure that is not known counts 0 and marks the total "at least".
//
// An item that another module offers (Elsewhere) is not counted.
func FilesTotals(items []Item) FilesTotal {
	var t FilesTotal
	ents := map[fileIdent]*fileEnt{}
	var order []fileIdent
	for _, it := range items {
		if !IsFiles(it) || it.Elsewhere != "" {
			continue
		}
		t.Items++
		k := fileIdent{it.Identity.Dev, it.Identity.Ino}
		e, ok := ents[k]
		if !ok {
			ents[k] = &fileEnt{it: it, names: 1}
			order = append(order, k)
			continue
		}
		e.names++
	}
	t.Files = len(ents)

	// What each file frees: its own figure when every name of it is selected,
	// and nothing when a name stays (the file stays).
	own := map[fileIdent]int64{}
	whole := map[fileIdent]bool{}
	for _, k := range order {
		e := ents[k]
		t.OnDisk += e.it.SizeOnDisk
		whole[k] = e.names >= e.it.HardLinks+1
		switch {
		case !whole[k]:
			own[k] = 0
		case !e.it.FreesSoloKnown:
			t.AtLeast = true
			own[k] = 0
		default:
			own[k] = e.it.FreesSolo
		}
	}

	// Clone families.
	fam := map[uint64][]fileIdent{}
	var famIDs []uint64
	for _, k := range order {
		e := ents[k]
		if e.it.CloneID == 0 {
			continue
		}
		if _, ok := fam[e.it.CloneID]; !ok {
			famIDs = append(famIDs, e.it.CloneID)
		}
		fam[e.it.CloneID] = append(fam[e.it.CloneID], k)
	}
	sort.Slice(famIDs, func(i, j int) bool { return famIDs[i] < famIDs[j] })
	inFamily := map[fileIdent]bool{}
	for _, id := range famIDs {
		keys := fam[id]
		refs := ents[keys[0]].it.CloneRefs
		complete := refs > 0 && len(keys) == int(refs)
		for _, k := range keys {
			inFamily[k] = true
			if !whole[k] {
				complete = false
			}
		}
		if complete {
			// Every file that shares the blocks goes, so the blocks are freed
			// once: the size on disk of one of them.
			var size int64
			for _, k := range keys {
				if s := ents[k].it.SizeOnDisk; s > size {
					size = s
				}
				if ents[k].it.SharesBlocks != SharesAll {
					// Files that changed part of their blocks hold private blocks
					// besides the shared ones: the whole is more than one file.
					t.AtLeast = true
				}
			}
			t.Frees += size
			continue
		}
		for _, k := range keys {
			t.Frees += own[k]
			// A file whose blocks are all shared frees its own figure exactly
			// when another file still holds them; the total is not larger. A file
			// that shares only part of its blocks, or a family whose size is not
			// known, may free more once the others go.
			if refs == 0 || ents[k].it.SharesBlocks != SharesAll {
				t.AtLeast = true
			}
		}
	}
	for _, k := range order {
		if !inFamily[k] {
			t.Frees += own[k]
		}
	}
	return t
}
