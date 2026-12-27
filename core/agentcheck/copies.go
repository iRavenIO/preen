package agentcheck

// A marketplace keeps its own copy of each plugin beside the installed one.
// The copies are read like every other file, and a copy whose content is that
// of another plugin file is not listed again: the one that stays names where
// the others are (AlsoAt), so a finding in them is one finding.

import "strings"

const (
	pluginsDir      = "/.claude/plugins/"
	marketplacesDir = pluginsDir + "marketplaces/"
)

func mergeCopies(files []File) []File {
	key := func(f File) string { return f.Kind + "\x00" + f.SHA256 }
	plugin := func(f File) bool { return f.SHA256 != "" && strings.Contains(f.Path, pluginsDir) }
	copied := func(f File) bool { return strings.Contains(f.Path, marketplacesDir) }
	at := map[string]int{}
	out := make([]File, 0, len(files))
	// The installed files stand first; then the copies find them.
	for _, wantCopy := range []bool{false, true} {
		for _, f := range files {
			if copied(f) != wantCopy {
				continue
			}
			if wantCopy && plugin(f) {
				if i, ok := at[key(f)]; ok {
					out[i].AlsoAt = append(out[i].AlsoAt, f.DisplayPath)
					continue
				}
			}
			if plugin(f) {
				if _, ok := at[key(f)]; !ok {
					at[key(f)] = len(out)
				}
			}
			out = append(out, f)
		}
	}
	return out
}
