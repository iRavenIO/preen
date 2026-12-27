package agentcheck

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// MaxWatchFolders is the most folders one Watching names.
const MaxWatchFolders = 256

// Watching says what a client watches to see that an agent file may have
// changed. It is made from the same places as a scan. Every path is resolved,
// since that is how the system reports a change.
type Watching struct {
	// Folders are watched with everything below them. None is inside another.
	Folders []string
	// Files are places directly in the home, which is too wide to watch.
	Files []string
	// Cut is set when there were more than MaxWatchFolders folders.
	Cut   bool
	Match WatchMatch
}

// WatchMatch tells a changed path that could be a place from the rest, such as
// the session history an agent writes all day. A pattern reads as Place.Pattern.
type WatchMatch struct {
	Home     []string `json:"home"`     // full patterns of the places in the home
	Projects []string `json:"projects"` // the project folders
	Inside   []string `json:"inside"`   // patterns that hold at any depth of a project
	Skip     []string `json:"skip"`     // folder names of a project the check does not walk
}

// Watch gives what to watch for the places and projects of a scan. Only folders
// and files that exist are named, and none behind a link.
func Watch(home string, projects []string, places []Place) Watching {
	w := Watching{Folders: []string{}, Files: []string{},
		Match: WatchMatch{Home: []string{}, Projects: []string{}, Inside: []string{}, Skip: []string{}}}
	rh, err := filepath.EvalSymlinks(home)
	if err != nil || !filepath.IsAbs(rh) {
		return w
	}
	var folders, files []string
	seen := map[string]bool{}
	inProjects := false
	for _, p := range places {
		if seen[p.Root+"\x00"+p.Pattern] {
			continue
		}
		seen[p.Root+"\x00"+p.Pattern] = true
		if p.Root == RootProject {
			inProjects = true
			w.Match.Inside = append(w.Match.Inside, p.Pattern)
			continue
		}
		w.Match.Home = append(w.Match.Home, rh+"/"+p.Pattern)
		segs := strings.Split(p.Pattern, "/")
		n := 0
		for n < len(segs)-1 && !hasMeta(segs[n]) {
			n++
		}
		dir := strings.Join(segs[:n], "/")
		switch {
		case dir == "":
			// The home is never watched, so only a place that names one file
			// there is watched, as that file. ~/Library itself falls to the
			// refusals below, which take nothing that high up.
			if !hasMeta(p.Pattern) && !InSecretStore(p.Pattern) &&
				refusedPart(p.Pattern, p.Pattern == ".claude.json") == "" && plainBelow(rh, p.Pattern, false) {
				files = append(files, rh+"/"+p.Pattern)
			}
		// The name stands for a file in the folder, as the refusals judge files.
		case !InSecretStore(dir) && refusedPart(dir+"/x", false) == "" && plainBelow(rh, dir, true):
			folders = append(folders, rh+"/"+dir)
		}
	}
	if inProjects {
		w.Match.Skip = sortedKeys(skipDirs)
		var wide []os.FileInfo // the home, everything above it, and ~/Library
		for d := rh; ; d = filepath.Dir(d) {
			if st, err := os.Stat(d); err == nil {
				wide = append(wide, st)
			}
			if d == filepath.Dir(d) {
				break
			}
		}
		if st, err := os.Stat(filepath.Join(rh, "Library")); err == nil {
			wide = append(wide, st)
		}
	next:
		for _, pr := range projects {
			if !filepath.IsAbs(pr) {
				continue
			}
			if st, err := os.Lstat(pr); err != nil || !st.IsDir() {
				continue // a link is not followed, as in the scan
			}
			rp, err := filepath.EvalSymlinks(pr)
			if err != nil || InSecretStore(rp) {
				continue
			}
			st, err := os.Stat(rp)
			if err != nil {
				continue
			}
			for _, x := range wide {
				if os.SameFile(st, x) {
					continue next
				}
			}
			w.Match.Projects = append(w.Match.Projects, rp)
			folders = append(folders, rp)
		}
	}
	// The file system takes no note of letter case, so neither does this.
	listed := map[string]bool{}
	for _, f := range folders {
		listed[strings.ToLower(f)] = true
	}
	below := func(p string) bool {
		for d := filepath.Dir(p); d != filepath.Dir(d); d = filepath.Dir(d) {
			if listed[strings.ToLower(d)] {
				return true
			}
		}
		return false
	}
	added := map[string]bool{}
	for _, f := range folders {
		if key := strings.ToLower(f); !added[key] && !below(f) {
			added[key] = true
			if len(w.Folders) == MaxWatchFolders {
				w.Cut = true
				break
			}
			w.Folders = append(w.Folders, f)
		}
	}
	for _, f := range files {
		if !below(f) {
			w.Files = append(w.Files, f)
		}
	}
	return w
}

// plainBelow says whether rel exists under root as a folder (or a file) with no
// link anywhere on the way.
func plainBelow(root, rel string, folder bool) bool {
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		if part == ".." || part == "." {
			return false
		}
		root = filepath.Join(root, part)
		st, err := os.Lstat(root)
		if err != nil {
			return false
		}
		if i < len(parts)-1 || folder {
			if !st.IsDir() {
				return false
			}
		} else if !st.Mode().IsRegular() {
			return false
		}
	}
	return true
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
