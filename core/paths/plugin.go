package paths

import (
	"slices"
	"strings"
)

// The plug-ins that lie in folders. One table names
// the folders and their suffixes, below a Library folder, so that the person's
// Library and the system's are judged by the same list.

// ReasonPluginShape is a path that is not a plug-in of the table, or that is
// reached through a link.
const ReasonPluginShape Reason = "plugin-shape"

// PluginKind names one folder of the table.
type PluginKind string

// PluginFolder is one folder of plug-ins.
type PluginFolder struct {
	Kind     PluginKind
	Folder   string // below a Library folder
	Suffixes []string
	Name     string // the words shown for one plug-in of the folder
}

var pluginFolders = []PluginFolder{
	{"spotlight-importer", "Spotlight", []string{".mdimporter"}, "Spotlight importer"},
	{"preference-pane", "PreferencePanes", []string{".prefPane"}, "Preference pane"},
	{"quick-look", "QuickLook", []string{".qlgenerator"}, "Quick Look plug-in"},
	{"internet-plug-in", "Internet Plug-Ins", []string{".plugin", ".webplugin"}, "Internet plug-in"},
	{"audio-component", "Audio/Plug-Ins/Components", []string{".component"}, "Audio Unit"},
	{"vst", "Audio/Plug-Ins/VST", []string{".vst"}, "VST plug-in"},
	{"vst3", "Audio/Plug-Ins/VST3", []string{".vst3"}, "VST3 plug-in"},
	{"audio-driver", "Audio/Plug-Ins/HAL", []string{".driver"}, "Audio driver"},
}

// PluginFolders lists the folders, as a copy.
func PluginFolders() []PluginFolder {
	out := slices.Clone(pluginFolders)
	for i := range out {
		out[i].Suffixes = slices.Clone(out[i].Suffixes)
	}
	return out
}

// Holds says whether name is the name of a plug-in of this folder: its suffix,
// in any letter case, after a name that does not start with a dot.
func (f PluginFolder) Holds(name string) bool {
	if strings.HasPrefix(name, ".") || strings.Contains(name, "/") {
		return false
	}
	n := fold(name)
	for _, s := range f.Suffixes {
		if len(n) > len(s) && strings.EqualFold(n[len(n)-len(s):], fold(s)) {
			return true
		}
	}
	return false
}

// PluginAt says which folder of the table a path below a Library is a plug-in
// of. Only a direct child of a folder is one.
func PluginAt(rel string) (PluginFolder, bool) {
	i := strings.LastIndex(rel, "/")
	if i < 0 {
		return PluginFolder{}, false
	}
	for _, f := range PluginFolders() {
		if rel[:i] == f.Folder && f.Holds(rel[i+1:]) {
			return f, true
		}
	}
	return PluginFolder{}, false
}

// CheckPlugin decides whether path is one plug-in in the Library of home, which
// is the home of the person in either of its spellings: a real folder, directly
// in a folder of the table, reached through no link, on one device and owned by
// the person. The protected lists are asked last and are not opened for it.
func CheckPlugin(path, home string) Verdict {
	if v := cleanShape(path, ReasonPluginShape); !v.Allowed {
		return v
	}
	c, err := NewChecker()
	if err != nil {
		return refuse(ReasonUnresolvable, "")
	}
	if home != c.plain && home != c.resolved {
		return refuse(ReasonOutsideHome, "~")
	}
	rel, ok := strings.CutPrefix(path, home+"/")
	if !ok {
		return refuse(ReasonOutsideHome, "~")
	}
	below, ok := strings.CutPrefix(rel, "Library/")
	if !ok {
		return refuse(ReasonPluginShape, "")
	}
	if _, ok := PluginAt(below); !ok {
		return refuse(ReasonPluginShape, "")
	}
	comps := strings.Split(rel, "/")
	if v := walkReal(stepsOf(home, comps, 0), false, true, "", ReasonPluginShape); !v.Allowed {
		return v
	}
	if v := resolvedOK(c, comps, ReasonPluginShape, ""); !v.Allowed {
		return v
	}
	return c.Check(path)
}
