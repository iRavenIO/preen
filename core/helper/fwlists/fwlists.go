// Package fwlists loads the built-in firewall lists. It is pure Go, so the
// command line can use it without linking the helper's listener.
package fwlists

import (
	"errors"
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/firewall"
)

// Kinds maps each built-in list id of the catalogue to the data kind it reads.
var Kinds = kinds()

func kinds() map[string]string {
	out := map[string]string{}
	for _, id := range firewall.DataListIDs() {
		out[id] = datafile.BlocklistKind(id)
	}
	return out
}

// loadBlocklist is the full load: signature and body checks included. Tests
// replace it to count loads.
var loadBlocklist = datafile.LoadBlocklist

// fileSig is what a no-follow stat says of one path. A path that does not
// exist is a state of its own (present is false).
type fileSig struct {
	present           bool
	dev               int64
	ino               uint64
	size              int64
	mode, uid         uint32
	mtimeSec, mtimeNs int64
	ctimeSec, ctimeNs int64
}

// sigOf stats path without following a link. ok is false when the stat fails
// for any reason but a missing path, or when the path is a link or not a plain
// file: such a path is never reused.
func sigOf(path string, wantDir bool) (fileSig, bool) {
	if path == "" {
		return fileSig{}, true
	}
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return fileSig{}, true
		}
		return fileSig{}, false
	}
	want := uint32(unix.S_IFREG)
	if wantDir {
		want = unix.S_IFDIR
	}
	if uint32(st.Mode)&unix.S_IFMT != want {
		return fileSig{}, false
	}
	ms, mn := st.Mtim.Unix()
	cs, cn := st.Ctim.Unix()
	return fileSig{present: true, dev: int64(st.Dev), ino: uint64(st.Ino), size: st.Size,
		mode: uint32(st.Mode), uid: uint32(st.Uid), mtimeSec: ms, mtimeNs: mn, ctimeSec: cs, ctimeNs: cn}, true
}

// listKey is everything a load depends on that a stat can see: the two files
// of a kind, the folder of the update file (its owner and mode are checked on
// load), the kind and the data version the load is asked for.
type listKey struct {
	kind, version, builtIn, slot string
	builtInSig, slotSig, dirSig  fileSig
	// slotSafe is the outcome of the folder checks a load makes on the slot
	// path (datafile.SlotSafe). A result is reused only when it is the same.
	slotSafe bool
}

type kept struct {
	key  listKey
	data firewall.ListData
}

// keyFor stats the places of a kind and runs the load's folder checks on the
// slot path (stats only, no read). ok is false when a stat failed or found a
// link: the load is then full and its result is not kept.
func keyFor(p datafile.Places, kind, version string) (listKey, bool) {
	k := listKey{kind: kind, version: version, builtIn: p.BuiltIn, slot: p.Slot}
	var ok1, ok2, ok3 bool
	k.builtInSig, ok1 = sigOf(p.BuiltIn, false)
	slotFile := ""
	if p.Slot != "" {
		slotFile = filepath.Join(p.Slot, kind+".pdat")
	}
	k.slotSig, ok2 = sigOf(slotFile, false)
	k.dirSig, ok3 = sigOf(p.Slot, true)
	if p.Slot != "" {
		k.slotSafe = datafile.SlotSafe(p.Slot) == nil
	}
	return k, ok1 && ok2 && ok3
}

// Lists gives the Lists func of the firewall service: each built-in
// list loaded from the places of its kind, signature first, for this Preen
// version. A kind that does not load (no file, a bad signature, any datafile
// error) is absent: it blocks nothing and raises no error.
//
// A list is read, checked and parsed again only when its files changed: same
// device, inode, size, modification time and change time by a no-follow stat,
// and the same version asked for. The files are stat'ed again after a load and
// the result is kept only if both stats agree. A load that fails is never
// kept. The func is safe for concurrent use.
func Lists(places func(kind string) datafile.Places, version string) func() map[string]firewall.ListData {
	var mu sync.Mutex
	cache := map[string]kept{}
	return func() map[string]firewall.ListData {
		mu.Lock()
		defer mu.Unlock()
		out := make(map[string]firewall.ListData, len(Kinds))
		for id, kind := range Kinds {
			p := places(kind)
			pre, stable := keyFor(p, kind, version)
			if k, ok := cache[id]; ok {
				if stable && k.key == pre {
					out[id] = k.data
					continue
				}
				delete(cache, id)
			}
			b, v, err := loadBlocklist(p, kind, version)
			if err != nil {
				continue
			}
			d := firewall.ListData{Name: b.Name, Source: b.Source, Licence: b.Licence, Domains: b.Domains, Version: v}
			out[id] = d
			if post, ok := keyFor(p, kind, version); stable && ok && post == pre {
				cache[id] = kept{key: pre, data: d}
			}
		}
		return out
	}
}

// Damaged says, per built-in list id, whether its data has a file that cannot
// be used. A geography list reads the country table.
func Damaged(places func(kind string) datafile.Places, version string) func(id string) bool {
	return func(id string) bool {
		kind := Kinds[id]
		if _, geo := firewall.GeographyList(id); geo {
			kind = datafile.GeoIPKind
		}
		return kind != "" && datafile.Unusable(places(kind), kind, version)
	}
}
