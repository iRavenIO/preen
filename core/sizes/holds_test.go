package sizes

import (
	"context"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

type oneFolder struct{ list []fsx.Detail }

func (o oneFolder) Name() string                      { return "top" }
func (o oneFolder) Root() (Folder, error)             { return o, nil }
func (o oneFolder) Identity() (uint64, uint64, error) { return 1, 1, nil }
func (o oneFolder) List() ([]fsx.Detail, error)       { return o.list, nil }
func (o oneFolder) IsPackage(string) bool             { return false }
func (o oneFolder) OpenDir(string) (Folder, error)    { return oneFolder{}, nil }
func (o oneFolder) OwnAlloc(string) (int64, bool)     { return 0, false }
func (o oneFolder) Close() error                      { return nil }

// A sync folder, a folder nobody can rule out as one, a file kept in the cloud
// only and another volume are each carried up to the folder that holds them.
// None can be made on a real disk in a test.
func TestHoldsIsCarriedUp(t *testing.T) {
	for name, c := range map[string]struct {
		d    fsx.Detail
		want Holds
	}{
		"sync root":  {fsx.Detail{Type: unix.S_IFDIR, Dev: 1, HaveExt: true, ExtFlags: 4}, HoldsSynced},
		"not told":   {fsx.Detail{Type: unix.S_IFDIR, Dev: 1}, HoldsSynced},
		"cloud only": {fsx.Detail{Type: unix.S_IFREG, Dev: 1, HaveFlags: true, Flags: unix.SF_DATALESS}, HoldsCloud},
		"volume":     {fsx.Detail{Type: unix.S_IFDIR, Dev: 2, HaveExt: true}, HoldsMount},
	} {
		c.d.Name = "x"
		res, err := Walk(context.Background(), oneFolder{list: []fsx.Detail{c.d}}, Options{MaxNodes: 1}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Nodes[0].Holds; got&c.want == 0 {
			t.Errorf("%s: %b, want %b", name, got, c.want)
		}
	}
}

// The "smaller" node stands for its children also in the marks and the date,
// both when a folder has too many children and when the whole tree is too large.
func TestTheSmallerNodeCarriesTheMarksAndTheDate(t *testing.T) {
	old, late := time.Unix(1000, 0), time.Unix(2000, 0)
	list := []fsx.Detail{
		{Name: "big", Type: unix.S_IFREG, Dev: 1, Nlink: 1, HaveFile: true, Alloc: 1 << 20, Size: 1 << 20, Mtime: old},
		{Name: "volume", Type: unix.S_IFDIR, Dev: 2, HaveExt: true, Mtime: late},
		{Name: "small", Type: unix.S_IFREG, Dev: 1, Nlink: 1, HaveFile: true, Alloc: 1, Size: 1, Mtime: old},
	}
	for name, o := range map[string]Options{
		"too many children": {MaxChildren: 1, MinShare: 0.5},
		"too large a tree":  {MaxNodes: 3},
	} {
		res, err := Walk(context.Background(), oneFolder{list: list}, o, nil)
		if err != nil {
			t.Fatal(err)
		}
		if res.Capped != (o.MaxNodes > 0) || len(res.Nodes) != 3 {
			t.Fatalf("%s: capped %v, %+v", name, res.Capped, res.Nodes)
		}
		n := res.Nodes[2]
		if n.Kind != KindSmaller || n.Entries != 2 || n.Holds != HoldsMount || !n.Newest.Equal(late) {
			t.Errorf("%s: %+v", name, n)
		}
	}
}
