package scanner

import (
	"testing"

	"gitlab.com/koushamad/preen/core/fsx"
)

const mb = 1 << 20

// fileItem is a Files item of size mb megabytes that frees all of it alone.
func fileItem(ino uint64, size int64) Item {
	return Item{
		ID: "i", Module: FilesModule, SizeOnDisk: size,
		Identity: fsx.Identity{Dev: 1, Ino: ino},
		FilesFields: FilesFields{
			Frees: size, FreesKnown: true, FreesSolo: size, FreesSoloKnown: true, SharesBlocks: SharesNone,
		},
	}
}

func linked(it Item, others int) Item {
	it.HardLinks = others
	it.Frees = 0
	return it
}

func clone(it Item, id uint64, refs uint32) Item {
	it.CloneID, it.CloneRefs, it.SharesBlocks = id, refs, SharesAll
	it.Frees, it.FreesSolo = 0, 0
	return it
}

func TestFilesTotalsPlainFiles(t *testing.T) {
	got := FilesTotals([]Item{fileItem(1, 5*mb), fileItem(2, 7*mb)})
	if got.Items != 2 || got.Files != 2 || got.OnDisk != 12*mb || got.Frees != 12*mb || got.AtLeast {
		t.Errorf("%+v", got)
	}
	if got := FilesTotals(nil); got != (FilesTotal{}) {
		t.Errorf("nothing selected: %+v", got)
	}
}

// Two selected names of one file free the file once; one name of two frees
// nothing, because the file stays.
func TestFilesTotalsHardLinkedNamesFreeTheFileOnce(t *testing.T) {
	a, b := linked(fileItem(5, 4*mb), 1), linked(fileItem(5, 4*mb), 1)
	both := FilesTotals([]Item{a, b})
	if both.Items != 2 || both.Files != 1 || both.OnDisk != 4*mb || both.Frees != 4*mb || both.AtLeast {
		t.Errorf("both names: %+v", both)
	}
	one := FilesTotals([]Item{a})
	if one.Items != 1 || one.Frees != 0 || one.AtLeast || one.OnDisk != 4*mb {
		t.Errorf("one name: %+v", one)
	}
	// Three names, two selected: the file stays.
	three := linked(fileItem(6, 2*mb), 2)
	if got := FilesTotals([]Item{three, three}); got.Frees != 0 {
		t.Errorf("two of three names: %+v", got)
	}
	if got := FilesTotals([]Item{three, three, three}); got.Frees != 2*mb {
		t.Errorf("three of three names: %+v", got)
	}
}

// A full clone and the file it was made from each show 0, and together they
// free the blocks, once, when the system says there are just the two.
func TestFilesTotalsCloneFamiliesGroupByCloneID(t *testing.T) {
	a, b := clone(fileItem(1, 8*mb), 77, 2), clone(fileItem(2, 8*mb), 77, 2)
	both := FilesTotals([]Item{a, b})
	if both.Frees != 8*mb || both.AtLeast || both.OnDisk != 16*mb {
		t.Errorf("both clones: %+v", both)
	}
	// One of the two: nothing is freed, and that is exact.
	if one := FilesTotals([]Item{a}); one.Frees != 0 || one.AtLeast {
		t.Errorf("one clone of two: %+v", one)
	}
	// Three share the id; two selected free nothing, all three free the blocks.
	c := [3]Item{clone(fileItem(1, 8*mb), 9, 3), clone(fileItem(2, 8*mb), 9, 3), clone(fileItem(3, 8*mb), 9, 3)}
	if got := FilesTotals(c[:2]); got.Frees != 0 || got.AtLeast {
		t.Errorf("two of three: %+v", got)
	}
	if got := FilesTotals(c[:]); got.Frees != 8*mb || got.AtLeast {
		t.Errorf("three of three: %+v", got)
	}
	// Different families do not mix.
	d := clone(fileItem(4, 3*mb), 10, 1)
	if got := FilesTotals([]Item{a, b, d}); got.Frees != 11*mb {
		t.Errorf("two families: %+v", got)
	}
	// A clone with a name that stays does not free its blocks.
	h := linked(clone(fileItem(1, 8*mb), 77, 2), 1)
	if got := FilesTotals([]Item{h, b}); got.Frees != 0 || got.AtLeast {
		t.Errorf("a clone that keeps a name: %+v", got)
	}
}

// When the system could not say how many files share the blocks, the total is the
// smaller figure and says "at least".
func TestFilesTotalsUnknownCloneCountIsAtLeast(t *testing.T) {
	a, b := clone(fileItem(1, 8*mb), 77, 0), clone(fileItem(2, 8*mb), 77, 0)
	got := FilesTotals([]Item{a, b})
	if got.Frees != 0 || !got.AtLeast {
		t.Errorf("%+v", got)
	}
	// A file that changed part of its blocks has a private part, which is counted,
	// and may share the rest with a file that is selected too.
	p := fileItem(3, 8*mb)
	p.CloneID, p.SharesBlocks, p.Frees, p.FreesSolo, p.CloneRefs = 5, SharesSome, 1*mb, 1*mb, 2
	q := p
	q.Identity.Ino = 4
	if got := FilesTotals([]Item{p, q}); got.Frees < 2*mb || !got.AtLeast {
		t.Errorf("partly changed clones: %+v", got)
	}
}

func TestFilesTotalsUnknownFiguresAreAtLeast(t *testing.T) {
	u := fileItem(1, 4*mb)
	u.FreesSoloKnown, u.FreesKnown = false, false
	got := FilesTotals([]Item{u, fileItem(2, 6*mb)})
	if got.Frees != 6*mb || !got.AtLeast || got.Items != 2 {
		t.Errorf("%+v", got)
	}
}

func TestFilesTotalsLeavesOutOtherModulesAndElsewhere(t *testing.T) {
	other := fileItem(1, 3*mb)
	other.Module = "cleanup"
	shown := fileItem(2, 4*mb)
	shown.Elsewhere = "cleanup"
	got := FilesTotals([]Item{other, shown, fileItem(3, 5*mb)})
	if got.Items != 1 || got.Frees != 5*mb || got.OnDisk != 5*mb {
		t.Errorf("%+v", got)
	}
}
