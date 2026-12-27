package paths

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// RootReason says why a root path was refused. It is empty when allowed.
type RootReason string

const (
	RootReasonNone        RootReason = ""
	RootReasonNotAbsolute RootReason = "not-absolute"
	RootReasonNotClean    RootReason = "not-clean"    // ".", "..", doubled or trailing slash, NUL
	RootReasonProtected   RootReason = "protected"    // Detail names the protected entry
	RootReasonRestricted  RootReason = "restricted"   // System Integrity Protection; Detail names the folder
	RootReasonReadOnly    RootReason = "read-only"    // a place that is read, never acted on
	RootReasonNotAllowed  RootReason = "not-allowed"  // in no place of the allow-list
	RootReasonWritable    RootReason = "writable"     // a folder above it can be written by everybody
	RootReasonTooDeep     RootReason = "too-deep"     // below a place, deeper than the place allows
	RootReasonPlaceItself RootReason = "place-itself" // the place is never one of its own items
	RootReasonExcluded    RootReason = "excluded"     // a name the place leaves out
	RootReasonShape       RootReason = "shape"        // the name does not have the place's form
	RootReasonNotFile     RootReason = "not-a-file"   // the place holds files only
	RootReasonLink        RootReason = "link-in-path" // a link in a folder above the item
	RootReasonHardLink    RootReason = "hard-link"    // a file with more than one name
	RootReasonOtherDevice RootReason = "other-device" // on another device than its place
	RootReasonUnresolved  RootReason = "unresolvable" // the path or a folder above it could not be read
)

// RootVerdict is the answer of the root checks. Detail names the list entry
// or the folder that caused a refusal, or the place that allowed the path.
type RootVerdict struct {
	Allowed bool
	Reason  RootReason
	Detail  string
}

func rootRefuse(r RootReason, detail string) RootVerdict {
	return RootVerdict{Reason: r, Detail: detail}
}

// sfRestricted is SF_RESTRICTED of <sys/stat.h>.
const sfRestricted = 0x00080000

// RootChecker decides which paths a root engine may read and act on. It maps
// the logical paths of the allow-list below the system root, which is "/" in a
// release build and a fake folder in a test build.
type RootChecker struct {
	places    []RootPlace
	protected []RootProtect
	// restrict reports whether the restricted flag is set on the logical path.
	// It is a field, not an exported setter: only a test build reaches it
	// (NewRootCheckerWith), or a test inside the package.
	restrict func(logical string) (bool, error)
	// lstat reads the entry at a physical path without following a link, and
	// is replaced in the same way. A missing entry is fs.ErrNotExist.
	lstat    func(physical string) (rootStat, error)
	plain    string // the system root
	resolved string // the system root with its links resolved
}

// NewRootChecker returns the checker of a release build: the lists of this
// package, the system root, and the restricted flag read from the file system.
func NewRootChecker() (*RootChecker, error) {
	root, err := SystemRoot()
	if err != nil {
		return nil, err
	}
	return newRootChecker(rootPlaces, rootProtectedList, root, nil)
}

// rootStat is what the checker needs to know about one entry.
type rootStat struct {
	dir     bool
	regular bool
	link    bool
	nlink   uint64
	dev     uint64
	uid     uint32
	mode    uint32
}

func newRootChecker(places []RootPlace, prot []RootProtect, root string, restricted func(string) (bool, error)) (*RootChecker, error) {
	res, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, errors.New("paths: system root cannot be resolved")
	}
	c := &RootChecker{places: places, protected: prot, plain: root, resolved: res, lstat: lstatOnDisk}
	if restricted == nil {
		restricted = c.restrictedOnDisk
	}
	c.restrict = restricted
	return c, nil
}

// physical maps a logical path below the system root.
func (c *RootChecker) physical(logical string) string {
	if logical == "/" {
		return c.plain
	}
	return filepath.Join(c.plain, logical)
}

func lstatOnDisk(p string) (rootStat, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return rootStat{}, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return rootStat{}, errors.New("paths: no file identity")
	}
	return rootStat{dir: fi.IsDir(), regular: fi.Mode().IsRegular(), link: fi.Mode()&fs.ModeSymlink != 0, nlink: uint64(st.Nlink), dev: uint64(st.Dev), uid: st.Uid, mode: uint32(st.Mode)}, nil
}

func (c *RootChecker) restrictedOnDisk(logical string) (bool, error) {
	fi, err := os.Lstat(c.physical(logical))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return false, nil
		}
		return false, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return false, errors.New("paths: no file flags")
	}
	return st.Flags&sfRestricted != 0, nil
}

// CheckAct decides whether the root engine may act on the item at path (move
// it). The path is a logical absolute path, clean, as macOS names it.
func (c *RootChecker) CheckAct(path string) RootVerdict { return c.check(path, true) }

// CheckRead decides whether the root engine may read path: a place of the
// allow-list, read-only ones included, or an item inside one.
func (c *RootChecker) CheckRead(path string) RootVerdict { return c.check(path, false) }

func (c *RootChecker) check(path string, act bool) RootVerdict {
	if !filepath.IsAbs(path) {
		return rootRefuse(RootReasonNotAbsolute, "")
	}
	if !isClean(path) {
		return rootRefuse(RootReasonNotClean, "")
	}
	// The path as written, then the folders above it with their links
	// resolved: both must pass, and the folders must not move the path.
	v := c.lexical(path, act)
	if !v.Allowed {
		return v
	}
	dir := filepath.Dir(path)
	real, err := resolvePath(c.physical(dir))
	if err != nil {
		return rootRefuse(RootReasonUnresolved, dir)
	}
	logicalDir, ok := c.logical(real)
	if !ok || logicalDir != dir {
		return rootRefuse(RootReasonLink, dir)
	}
	// The restricted flag on the entry and on every folder above it.
	for p := path; ; p = filepath.Dir(p) {
		r, err := c.restrict(p)
		if err != nil {
			return rootRefuse(RootReasonUnresolved, p)
		}
		if r {
			return rootRefuse(RootReasonRestricted, p)
		}
		if p == "/" {
			break
		}
	}
	if !act {
		return v
	}
	if pv := c.checkItem(path, v.Detail); !pv.Allowed {
		return pv
	}
	return v
}

// checkItem reads the item and the folders between its place and it, from the
// file system: they must be on the device of the place, a file may have no
// other name (a hard link would let a move hand over a file that is also
// somewhere else), and a place that holds files only holds only a file.
func (c *RootChecker) checkItem(path, place string) RootVerdict {
	pl, ok := c.placeOf(place)
	if !ok {
		return RootVerdict{Allowed: true}
	}
	var dev uint64
	haveDev := false
	if st, err := c.lstat(c.physical(place)); err == nil {
		dev, haveDev = st.dev, true
	} else if !missing(err) {
		return rootRefuse(RootReasonUnresolved, place)
	}
	rest := strings.TrimPrefix(path, place+"/")
	cur := place
	names := strings.Split(rest, "/")
	for i, n := range names {
		cur = cur + "/" + n
		st, err := c.lstat(c.physical(cur))
		if err != nil {
			if missing(err) {
				return RootVerdict{Allowed: true}
			}
			return rootRefuse(RootReasonUnresolved, cur)
		}
		if haveDev && st.dev != dev {
			return rootRefuse(RootReasonOtherDevice, cur)
		}
		if i < len(names)-1 {
			// A folder with Contents is a bundle, so an app in it is a part of it.
			if pl.Shape == RootShapeApp {
				if _, err := c.lstat(c.physical(cur + "/Contents")); err == nil {
					return rootRefuse(RootReasonShape, cur)
				} else if !missing(err) {
					return rootRefuse(RootReasonUnresolved, cur)
				}
			}
			continue
		}
		if pl.OnlyFiles && !st.regular {
			return rootRefuse(RootReasonNotFile, place)
		}
		// The places of apps and their parts hold bundles, plists, tools and
		// folders named by an id. A link there is never an item (Safari is a
		// link into the cryptex), so it is refused, not moved as a link.
		if st.link && pl.Shape != RootShapeAny {
			return rootRefuse(RootReasonLink, cur)
		}
		if !st.dir && st.nlink > 1 {
			return rootRefuse(RootReasonHardLink, cur)
		}
	}
	return RootVerdict{Allowed: true}
}

func missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func (c *RootChecker) isPlace(path string) bool {
	_, ok := c.placeOf(path)
	return ok
}

func (c *RootChecker) placeOf(path string) (RootPlace, bool) {
	for _, p := range c.places {
		if p.Path == path {
			return p, true
		}
	}
	return RootPlace{}, false
}

// logical turns a resolved physical folder back into a logical path. It is
// false for a folder outside the system root.
func (c *RootChecker) logical(real string) (string, bool) {
	if c.resolved == "/" {
		return real, filepath.IsAbs(real)
	}
	if real == c.resolved {
		return "/", true
	}
	if rest, ok := strings.CutPrefix(real, c.resolved+"/"); ok {
		return "/" + rest, true
	}
	return "", false
}

// lexical is the check that needs no file system: the protected list, then
// the allow-list. The protected list wins. On success Detail is the place.
func (c *RootChecker) lexical(path string, act bool) RootVerdict {
	// Protected, by whole components and without regard to case or Unicode
	// spelling, because the volume may be case-insensitive.
	for _, pr := range c.protected {
		rel := protectRelation(path, pr)
		if rel == None {
			continue
		}
		// A place of the allow-list holds items, and the rows below it protect
		// what must stay: the place itself is not made protected by them.
		if rel == Contains && c.isPlace(path) {
			continue
		}
		excepted := false
		if rel != Contains {
			for _, ex := range pr.Except {
				if r := Relate(path, ex); r == Equal || r == Inside {
					excepted = true
				}
			}
		}
		if !excepted {
			return rootRefuse(RootReasonProtected, pr.Path)
		}
	}
	// A read-only place is never acted on, whatever else allows the path.
	for _, pl := range c.places {
		if !pl.ReadOnly {
			continue
		}
		if r := Relate(path, pl.Path); act && (r == Equal || r == Inside || r == Contains) {
			return rootRefuse(RootReasonReadOnly, pl.Path)
		}
	}
	// In an act, no place is an item of another place.
	if act {
		for _, pl := range c.places {
			// By Relate, since the volume may ignore case and Unicode spelling.
			if !pl.ReadOnly && Relate(path, pl.Path) == Equal {
				return rootRefuse(RootReasonPlaceItself, pl.Path)
			}
		}
	}
	var first RootVerdict
	have := false
	note := func(v RootVerdict) {
		if !have {
			first, have = v, true
		}
	}
	for _, pl := range c.places {
		if act && pl.ReadOnly {
			continue
		}
		// The allow-list matches the place exactly as written; only the
		// protected list folds case.
		if path == pl.Path {
			return RootVerdict{Allowed: true, Detail: pl.Path}
		}
		rest, ok := strings.CutPrefix(path, pl.Path+"/")
		if !ok {
			continue
		}
		names := strings.Split(rest, "/")
		switch {
		case len(names) > pl.MaxDepth:
			note(rootRefuse(RootReasonTooDeep, pl.Path))
			continue
		case len(names) < pl.MinDepth:
			note(rootRefuse(RootReasonNotAllowed, pl.Path))
			continue
		}
		bad := RootVerdict{}
		for i, n := range names {
			if !rootNameOK(n) {
				bad = rootRefuse(RootReasonShape, pl.Path)
				break
			}
			if pl.Shape == RootShapeApp && (act && strings.HasPrefix(n, ".") || i < len(names)-1 && isPackageName(n)) {
				// A folder of apps is not itself a bundle. A hidden name may be
				// read, so that the scan lists it, and never acted on.
				bad = rootRefuse(RootReasonShape, pl.Path)
				break
			}
		}
		if bad.Reason == RootReasonNone {
			if len(names) == 1 {
				for _, ex := range pl.Exclude {
					if sameName(names[0], ex) {
						bad = rootRefuse(RootReasonExcluded, pl.Path)
					}
				}
			}
		}
		if bad.Reason == RootReasonNone && !rootShapeOK(pl.Shape, names[len(names)-1]) {
			bad = rootRefuse(RootReasonShape, pl.Path)
		}
		if bad.Reason != RootReasonNone {
			note(bad)
			continue
		}
		return RootVerdict{Allowed: true, Detail: pl.Path}
	}
	if have {
		return first
	}
	return rootRefuse(RootReasonNotAllowed, "")
}

// protectRelation says how path stands to a row of the protected list. For a
// row with Prefix, the path is Inside when it is under the row's folder and
// the name there begins with the row's name.
func protectRelation(path string, pr RootProtect) Relation {
	if !pr.Prefix {
		return Relate(path, pr.Path)
	}
	parent, pre := filepath.Dir(pr.Path), filepath.Base(pr.Path)
	pc, comps := split(parent), split(path)
	if len(comps) <= len(pc) || relateComps(comps[:len(pc)], pc) != Equal {
		return None
	}
	if strings.HasPrefix(strings.ToLower(comps[len(pc)]), strings.ToLower(fold(pre))) {
		return Inside
	}
	return None
}
