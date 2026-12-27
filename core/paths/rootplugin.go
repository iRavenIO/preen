package paths

import (
	"path/filepath"
	"strings"
)

// CheckPlugin decides whether path is one plug-in in /Library that may be moved
// for the person with the user id uid. It is the
// only thing that opens the plug-in folders: they are no places of the
// allow-list, so no other item in them may be acted on.
//
// The path is a direct child of a folder of the table with that folder's
// suffix, and not protected. The item is a real folder on the device of the
// folder that holds it, owned by root or by the person. Every folder from
// /Library down to it is a real folder that not everybody can write, reached
// through no link, with no restricted flag. An item that is not there passes, so
// that a Restore can ask about the empty place.
func (c *RootChecker) CheckPlugin(path string, uid uint32) RootVerdict {
	if path == "" || !filepath.IsAbs(path) {
		return rootRefuse(RootReasonNotAbsolute, path)
	}
	if filepath.Clean(path) != path || strings.ContainsRune(path, 0) {
		return rootRefuse(RootReasonNotClean, path)
	}
	rel, ok := strings.CutPrefix(path, "/Library/")
	if !ok {
		return rootRefuse(RootReasonNotAllowed, "")
	}
	if _, ok := PluginAt(rel); !ok || !rootNameOK(filepath.Base(path)) {
		return rootRefuse(RootReasonShape, "")
	}
	for _, pr := range c.protected {
		if protectRelation(path, pr) != None {
			return rootRefuse(RootReasonProtected, pr.Path)
		}
	}
	dir := filepath.Dir(path)
	real, err := resolvePath(c.physical(dir))
	if err != nil {
		return rootRefuse(RootReasonUnresolved, dir)
	}
	if logicalDir, ok := c.logical(real); !ok || logicalDir != dir {
		return rootRefuse(RootReasonLink, dir)
	}
	for p := path; p != "/"; p = filepath.Dir(p) {
		r, err := c.restrict(p)
		if err != nil {
			return rootRefuse(RootReasonUnresolved, p)
		}
		if r {
			return rootRefuse(RootReasonRestricted, p)
		}
	}
	var dev uint64
	for p := "/Library"; ; {
		st, err := c.lstat(c.physical(p))
		switch {
		case err != nil:
			return rootRefuse(RootReasonUnresolved, p)
		case st.link || !st.dir:
			return rootRefuse(RootReasonLink, p)
		case st.mode&0o002 != 0:
			return rootRefuse(RootReasonWritable, p+" can be written by everybody")
		}
		dev = st.dev
		if p == dir {
			break
		}
		next, _, _ := strings.Cut(strings.TrimPrefix(dir, p+"/"), "/")
		p += "/" + next
	}
	st, err := c.lstat(c.physical(path))
	switch {
	case err != nil && missing(err):
	case err != nil:
		return rootRefuse(RootReasonUnresolved, path)
	case st.link:
		return rootRefuse(RootReasonLink, path)
	case !st.dir:
		return rootRefuse(RootReasonShape, "a plug-in is a folder")
	case st.dev != dev:
		return rootRefuse(RootReasonOtherDevice, path)
	case st.uid != 0 && st.uid != uid:
		return rootRefuse(RootReasonNotAllowed, "it belongs to another account")
	}
	return RootVerdict{Allowed: true, Detail: dir}
}
