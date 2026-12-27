package executor

import (
	"errors"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plan"
)

// A plug-in: the whole folder moves to the Trash.
// Nothing inside it is opened or followed, and no program is asked to quit.

// plugin checks one plug-in again and moves it.
func (r *run) plugin(a plan.Accepted) Result {
	it := a.Item
	isRoot := r.e.d.IsRoot
	if isRoot == nil {
		isRoot = plan.RunsAsRoot
	}
	if isRoot() || a.Action != plan.ActionTrash || plan.PluginShape(it, r.plain) != "" {
		return r.fail(it, ReasonPolicy)
	}
	if _, _, hit := plan.IgnoredBy(it.Path, r.ignored); hit {
		return r.skip(it, ReasonIgnored)
	}
	switch v := paths.CheckPlugin(it.Path, r.plain); {
	case v.Allowed:
	case v.Reason == paths.ReasonGone:
		return r.skip(it, ReasonGone)
	default:
		return r.skip(it, ReasonProtected)
	}
	resolved := filepath.Join(r.home, strings.TrimPrefix(it.Path, r.plain+"/"))
	parent, name := filepath.Dir(resolved), filepath.Base(resolved)
	dir, err := fsx.OpenRoot(parent)
	if err != nil {
		switch {
		case errors.Is(err, fsx.ErrLink):
			return r.skip(it, ReasonLink)
		case errors.Is(err, unix.ENOENT):
			return r.skip(it, ReasonGone)
		}
		return r.fail(it, ReasonOpenFailed)
	}
	defer dir.Close()
	id, _, err := dir.Lstat(name)
	switch {
	case errors.Is(err, unix.ENOENT):
		return r.skip(it, ReasonGone)
	case err != nil:
		return r.fail(it, ReasonOpenFailed)
	case !sameIdentity(id, it.Identity):
		return r.skip(it, ReasonChanged)
	}
	if r.dryRun {
		res := r.result(it, Trashed, "")
		res.Bytes = it.SizeOnDisk
		return res
	}
	// The last look: the parent is opened again and the identity checked again.
	return r.trash(dir, parent, name, resolved, it)
}
