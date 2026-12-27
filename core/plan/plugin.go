package plan

import (
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/scanner"
)

// A plug-in moves as a whole folder to the Trash
// and nowhere else, with its own yes, and never as root.

// NotePluginOpen is what the confirmation of a plug-in states, before
// NoteTrashKeeps.
const NotePluginOpen = "An app that has this plug-in open uses it until it is quit."

// NotePluginSound is what the confirmation of an audio driver states too.
const NotePluginSound = "Sound may stop until you log out and in again."

const (
	rulePlugins     = "extensions." + catalogue.SourcePlugins
	ruleRootPlugins = "extensions.system-" + catalogue.SourcePlugins
)

// PluginNotes are what the confirmation of the plug-in at path states.
func PluginNotes(path string) []string {
	notes := []string{NotePluginOpen}
	_, rel, _ := strings.Cut(path, "/Library/")
	if f, ok := paths.PluginAt(rel); ok && f.Kind == "audio-driver" {
		notes = append(notes, NotePluginSound)
	}
	return append(notes, NoteTrashKeeps)
}

// IsPlugin says whether an item is, or claims to be, a plug-in. Each sign alone
// is enough, so that no such item is judged by the rules of an ordinary one.
func IsPlugin(it scanner.Item) bool {
	return it.Module == scanner.ExtensionsModule || it.Group == catalogue.SourcePlugins || it.RuleID == rulePlugins ||
		it.RuleID == ruleRootPlugins
}

// RootPluginShape says why an item is not a plug-in of /Library that the root
// engine takes, or returns "". It looks at the item only; the planner and the
// executor both ask, and the root mover checks the file system itself.
func RootPluginShape(it scanner.Item) string {
	switch {
	case it.Module != scanner.ExtensionsModule || it.Group != catalogue.SourcePlugins || it.RuleID != ruleRootPlugins:
		return "a plug-in is only taken from its own group"
	case it.Remove != catalogue.RemoveTrash || it.Risk != catalogue.RiskNeverAuto || it.Preselected ||
		it.Part != "" || it.AppKey != "" || len(it.Command) > 0 || len(it.Members) > 0 || len(it.Owners) > 0:
		return "a plug-in is never-auto and goes to the Trash"
	case it.Identity.Type != unix.S_IFDIR:
		return "a plug-in is a folder"
	}
	rel, ok := strings.CutPrefix(it.Path, "/Library/")
	if !ok || filepath.Clean(it.Path) != it.Path {
		return "the item is not in the Library folder"
	}
	if _, ok := paths.PluginAt(rel); !ok {
		return "the item is not a plug-in"
	}
	return ""
}

// checkRootPlugin runs the root planner's checks of a plug-in. What only the
// file system says is asked by the root mover, in the dry run of the plan.
func (p *Planner) checkRootPlugin(it scanner.Item, ignored []string, confirmed bool) (Action, *Rejected) {
	rej := func(r Reason, format string, args ...any) (Action, *Rejected) {
		return "", &Rejected{ItemID: it.ID, Path: it.Path, Reason: r, Detail: fmt.Sprintf(format, args...)}
	}
	if it.Blocked != "" {
		return rej(ReasonBlocked, "%s", it.BlockedBy)
	}
	if why := RootPluginShape(it); why != "" {
		return rej(ReasonPolicy, "%s", why)
	}
	if ent, ok := p.d.Entry(it.RuleID); !ok || ent.Scope != catalogue.ScopeRoot || ent.Source != catalogue.SourcePlugins {
		return rej(ReasonPolicy, "the item's entry is not an entry of scope root")
	}
	if it.Partial {
		return rej(ReasonPartial, "part of the item could not be read")
	}
	if ig, _, hit := IgnoredBy(it.Path, ignored); hit {
		return rej(ReasonIgnored, "the path is on the ignore list: %s", ig)
	}
	if !confirmed {
		return rej(ReasonNeedsConfirmation, "this item needs to be confirmed on its own")
	}
	return ActionTrash, nil
}

// PluginShape says why an item is not a plug-in, or returns "". home is the
// plain home. It looks at the item only; the executor asks the same.
func PluginShape(it scanner.Item, home string) string {
	switch {
	case it.Module != scanner.ExtensionsModule || it.Group != catalogue.SourcePlugins || it.RuleID != rulePlugins:
		return "a plug-in is only taken from its own group"
	case it.Remove != catalogue.RemoveTrash || it.Risk != catalogue.RiskNeverAuto || it.Preselected ||
		it.Part != "" || it.AppKey != "" || len(it.Command) > 0 || len(it.Members) > 0 || len(it.Owners) > 0:
		return "a plug-in is never-auto and goes to the Trash"
	case it.Identity.Type != unix.S_IFDIR:
		return "a plug-in is a folder"
	}
	rel, ok := strings.CutPrefix(it.Path, home+"/Library/")
	if !ok || filepath.Clean(it.Path) != it.Path {
		return "the item is not in your Library folder"
	}
	if _, ok := paths.PluginAt(rel); !ok {
		return "the item is not a plug-in"
	}
	return ""
}

// pluginSame says whether the folder at path is still the one the scan saw.
// CheckPlugin has refused links before.
func pluginSame(path string, it scanner.Item) bool {
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return false
	}
	d, err := fsx.OpenRoot(parent)
	if err != nil {
		return false
	}
	defer d.Close()
	id, _, err := d.Lstat(filepath.Base(path))
	return err == nil && apps.SameIdentity(id, it.Identity)
}

// checkPlugin runs the checks of a plug-in, in order.
func (p *Planner) checkPlugin(it scanner.Item, ignored []string, confirmed bool, st *makeState) (Action, *Rejected) {
	rej := func(r Reason, format string, args ...any) (Action, *Rejected) {
		return "", &Rejected{ItemID: it.ID, Path: it.Path, Reason: r, Detail: fmt.Sprintf(format, args...)}
	}
	isRoot := p.d.IsRoot
	if isRoot == nil {
		isRoot = RunsAsRoot
	}
	if p.d.RootEngine || isRoot() {
		return rej(ReasonPolicy, "a plug-in in your Library is never removed as root")
	}
	if it.Blocked != "" {
		return rej(ReasonBlocked, "%s", it.BlockedBy)
	}
	h, err := st.homeForms()
	if err != nil {
		return rej(ReasonProtected, "home folder: %v", err)
	}
	if why := PluginShape(it, h.Plain); why != "" {
		return rej(ReasonPolicy, "%s", why)
	}
	if it.Partial {
		return rej(ReasonPartial, "part of the item could not be read")
	}
	if v := paths.CheckPlugin(it.Path, h.Plain); !v.Allowed {
		return rej(ReasonProtected, "%s (%s)", v.Reason, v.Protected)
	}
	if ig, _, hit := IgnoredBy(it.Path, ignored); hit {
		return rej(ReasonIgnored, "the path is on the ignore list: %s", ig)
	}
	if !pluginSame(it.Path, it) {
		return rej(ReasonChanged, "the plug-in changed since the scan")
	}
	if !confirmed {
		return rej(ReasonNeedsConfirmation, "this item needs to be confirmed on its own")
	}
	return ActionTrash, nil
}
