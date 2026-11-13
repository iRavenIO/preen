package plan

import (
	"errors"
	"io/fs"
	"path/filepath"
	"syscall"

	"gitlab.com/koushamad/preen/core/paths"
)

// resolveLoose resolves the links in p. For a path that does not exist it
// resolves the longest existing ancestor and puts the rest back.
func resolveLoose(p string) (string, bool) {
	rest := ""
	cur := filepath.Clean(p)
	for {
		r, err := filepath.EvalSymlinks(cur)
		if err == nil {
			if rest == "" {
				return r, true
			}
			return filepath.Join(r, rest), true
		}
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return "", false
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// IgnoredBy reports the first ignored path that the item equals, sits
// inside or contains. Each pair is compared as written and with links
// resolved, so an ignore entry written through a link, or with the other
// spelling of the home folder, still matches. A path that cannot be
// resolved is compared as written only.
func IgnoredBy(itemPath string, ignored []string) (path string, rel paths.Relation, ok bool) {
	item, itemRes := itemPath, ""
	if r, good := resolveLoose(itemPath); good {
		itemRes = r
	}
	for _, ig := range ignored {
		if r := paths.Relate(item, ig); r != paths.None {
			return ig, r, true
		}
		if itemRes == "" {
			continue
		}
		if r := paths.Relate(itemRes, ig); r != paths.None {
			return ig, r, true
		}
		if igRes, good := resolveLoose(ig); good {
			if r := paths.Relate(item, igRes); r != paths.None {
				return ig, r, true
			}
			if r := paths.Relate(itemRes, igRes); r != paths.None {
				return ig, r, true
			}
		}
	}
	return "", paths.None, false
}
