package overview

import (
	"sort"
	"strings"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/scanner"
)

// Storage is the split over the storage modules.
type Storage struct {
	Ready      Ready   `json:"ready"`
	Look       Look    `json:"look"`
	Blocked    Blocked `json:"blocked"`
	Unreadable Count   `json:"unreadable"`
	// Unremovable holds items that can be listed and not ticked for a reason
	// other than the ones above: the tool says it will not remove them, or the
	// command that removes them is not known. They are counted so that no
	// finding is hidden.
	Unremovable Count `json:"unremovable"`
	// NoAccess lists the groups that could not be opened for lack of
	// permission.
	NoAccess []string `json:"no_access"`
	// PartAccess lists the groups that list items but have a folder that could not be read.
	PartAccess []string `json:"part_access"`
	// Modules is the state of each storage step, so that a card whose step
	// failed, timed out or was skipped can say so instead of showing figures.
	Modules []ModuleState `json:"modules"`
}

// Count is a number of items and their size on disk.
type Count struct {
	Items int   `json:"items"`
	Size  int64 `json:"size"`
}

// ModuleState is the state of one storage step.
type ModuleState struct {
	Module string            `json:"module"`
	State  scanner.StepState `json:"state"`
	Error  string            `json:"error,omitempty"`
}

// ModuleCount is the share of one module.
type ModuleCount struct {
	Module string `json:"module"`
	Items  int    `json:"items"`
	Size   int64  `json:"size"`
}

// Ready is what the main button cleans when left as it is. About is true when
// a size was reported by a tool and not measured.
type Ready struct {
	Items   int           `json:"items"`
	Size    int64         `json:"size"`
	About   bool          `json:"about"`
	Modules []ModuleCount `json:"modules"`
}

// Look is what could be ticked and is not preselected, by group.
type Look struct {
	Items  int         `json:"items"`
	Size   int64       `json:"size"`
	About  bool        `json:"about"`
	Groups []LookGroup `json:"groups"`
}

// LookGroup is one group of Look. Risk is the strictest risk of its items.
// Remove is trash, delete, command or mixed; ToTrash is true when every item
// goes to the Trash.
type LookGroup struct {
	Group   string `json:"group"`
	Module  string `json:"module"`
	Risk    string `json:"risk"`
	Remove  string `json:"remove"`
	ToTrash bool   `json:"to_trash"`
	Items   int    `json:"items"`
	Size    int64  `json:"size"`
}

// Blocked is every item that cannot be ticked now: a running app holds it, the
// state of its app cannot be told, or there is another reason.
type Blocked struct {
	Items int   `json:"items"`
	Size  int64 `json:"size"`
	// By lists the apps a person quits that hold more than 0 B. Owners of
	// 0 B are in EmptyOwners, background processes of macOS in Background.
	// The totals above hold everything.
	By []BlockedBy `json:"by"`
	// Background is what background processes of macOS hold (more than 0 B).
	// They are not apps a person quits, and their items are left alone.
	Background Count `json:"background"`
	// EmptyOwners is how many running owners hold items of 0 B in all, so
	// that the list does not name them.
	EmptyOwners int `json:"empty_owners"`
	// Unknown is what belongs to an app of which nobody can tell whether it runs.
	UnknownItems int   `json:"unknown_items"`
	UnknownSize  int64 `json:"unknown_size"`
	// Other is what is left alone for any other reason, such as the keep list,
	// a path rule or an item that needs an administrator.
	OtherItems int   `json:"other_items"`
	OtherSize  int64 `json:"other_size"`
}

// BlockedBy is the share of one running app.
type BlockedBy struct {
	Name  string `json:"name"`
	Items int    `json:"items"`
	Size  int64  `json:"size"`
}

func isCommand(it scanner.Item) bool { return it.Remove == catalogue.RemoveCommand }

// CanSelect is the rule of the window's canSelect for an item: not partial
// (a partial command item is allowed, its size may be incomplete and the tool
// removes the whole thing), not blocked, not refused by its tool, and, for a
// command item, with a known command.
func CanSelect(it scanner.Item) bool {
	if it.Partial && !isCommand(it) {
		return false
	}
	if it.Blocked != "" || it.ToolRefuses {
		return false
	}
	if isCommand(it) && len(it.Command) == 0 {
		return false
	}
	return true
}

// IsReady says whether an item is preselected and can be ticked.
func IsReady(it scanner.Item) bool { return it.Preselected && CanSelect(it) }

func inList(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func riskRank(r catalogue.Risk) int {
	switch r {
	case catalogue.RiskNeverAuto:
		return 2
	case catalogue.RiskReview:
		return 1
	}
	return 0
}

// groupModules maps each group to its module: from Input.GroupModules, then
// from the items.
func groupModules(in Input) map[string]string {
	m := map[string]string{}
	for g, mod := range in.GroupModules {
		m[g] = mod
	}
	for _, it := range in.Items {
		if _, ok := m[it.Group]; !ok {
			m[it.Group] = it.Module
		}
	}
	return m
}

func summarizeStorage(in Input, modules []string) Storage {
	st := Storage{NoAccess: []string{}, PartAccess: []string{}}
	st.Ready.Modules = []ModuleCount{}
	st.Look.Groups = []LookGroup{}
	st.Blocked.By = []BlockedBy{}
	perModule := map[string]*ModuleCount{}
	type gacc struct {
		g       LookGroup
		rank    int
		trash   int
		deleted int
		command int
	}
	groups := map[string]*gacc{}
	var groupOrder []string
	by := map[string]*BlockedBy{}
	background := map[string]bool{} // owner name -> every item says background
	for _, it := range in.Items {
		// An old library is in no figure, not even the blocked ones: it is not
		// Preen's to free, and nothing about it waits for an app.
		if !inList(modules, it.Module) || it.Blocked == scanner.BlockedOldLibrary {
			continue
		}
		switch {
		case it.Blocked != "":
			st.Blocked.Items++
			st.Blocked.Size += it.SizeOnDisk
			switch {
			case it.Blocked == scanner.BlockedOwnerRunning && it.BlockedBy != "":
				b := by[it.BlockedBy]
				if b == nil {
					b = &BlockedBy{Name: it.BlockedBy}
					by[it.BlockedBy] = b
					background[it.BlockedBy] = true
				}
				// One name is an app as soon as one of its items says so.
				background[it.BlockedBy] = background[it.BlockedBy] && it.BlockedBackground
				b.Items++
				b.Size += it.SizeOnDisk
			case it.Blocked == scanner.BlockedOwnerUnknown:
				st.Blocked.UnknownItems++
				st.Blocked.UnknownSize += it.SizeOnDisk
			default:
				st.Blocked.OtherItems++
				st.Blocked.OtherSize += it.SizeOnDisk
			}
		case isCommand(it) && len(it.Command) == 0:
			st.Unremovable.Items++
			st.Unremovable.Size += it.SizeOnDisk
		case it.Partial && !isCommand(it):
			st.Unreadable.Items++
			st.Unreadable.Size += it.SizeOnDisk
		case it.ToolRefuses:
			st.Unremovable.Items++
			st.Unremovable.Size += it.SizeOnDisk
		case IsReady(it):
			st.Ready.Items++
			st.Ready.Size += it.SizeOnDisk
			st.Ready.About = st.Ready.About || it.SizeFromTool
			mc := perModule[it.Module]
			if mc == nil {
				mc = &ModuleCount{Module: it.Module}
				perModule[it.Module] = mc
			}
			mc.Items++
			mc.Size += it.SizeOnDisk
		default:
			st.Look.Items++
			st.Look.Size += it.SizeOnDisk
			st.Look.About = st.Look.About || it.SizeFromTool
			g := groups[it.Group]
			if g == nil {
				g = &gacc{g: LookGroup{Group: it.Group, Module: it.Module, Risk: string(it.Risk)}, rank: -1}
				groups[it.Group] = g
				groupOrder = append(groupOrder, it.Group)
			}
			g.g.Items++
			g.g.Size += it.SizeOnDisk
			if r := riskRank(it.Risk); r > g.rank {
				g.rank, g.g.Risk = r, string(it.Risk)
			}
			switch it.Remove {
			case catalogue.RemoveTrash:
				g.trash++
			case catalogue.RemoveCommand:
				g.command++
			default:
				g.deleted++
			}
		}
	}
	for _, m := range modules {
		if mc := perModule[m]; mc != nil {
			st.Ready.Modules = append(st.Ready.Modules, *mc)
		}
	}
	for _, id := range groupOrder {
		g := groups[id]
		switch {
		case g.trash == g.g.Items:
			g.g.Remove, g.g.ToTrash = "trash", true
		case g.deleted == g.g.Items:
			g.g.Remove = "delete"
		case g.command == g.g.Items:
			g.g.Remove = "command"
		default:
			g.g.Remove = "mixed"
		}
		st.Look.Groups = append(st.Look.Groups, g.g)
	}
	// Largest group first; the order of discovery breaks ties.
	sort.SliceStable(st.Look.Groups, func(i, j int) bool { return st.Look.Groups[i].Size > st.Look.Groups[j].Size })
	for _, b := range by {
		switch {
		case b.Size == 0:
			st.Blocked.EmptyOwners++
		case background[b.Name]:
			st.Blocked.Background.Items += b.Items
			st.Blocked.Background.Size += b.Size
		default:
			st.Blocked.By = append(st.Blocked.By, *b)
		}
	}
	sort.Slice(st.Blocked.By, func(i, j int) bool {
		a, b := st.Blocked.By[i], st.Blocked.By[j]
		if a.Size != b.Size {
			return a.Size > b.Size
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	gm := groupModules(in)
	for _, g := range in.Groups {
		part := g.Unread && g.State != scanner.GroupNoAccess
		if g.State != scanner.GroupNoAccess && !part {
			continue
		}
		// A group of a module that is known and not a storage module is not
		// ours; a group with no known module is kept, so no finding is hidden.
		if mod, ok := gm[g.ID]; ok && mod != "" && !inList(modules, mod) {
			continue
		}
		if part {
			st.PartAccess = append(st.PartAccess, g.ID)
		} else {
			st.NoAccess = append(st.NoAccess, g.ID)
		}
	}
	for _, m := range modules {
		have := false
		for _, it := range in.Items {
			if it.Module == m {
				have = true
				break
			}
		}
		ms := ModuleState{Module: m, State: stateOf(in, m, have, nil)}
		if r, ok := stepRecord(in, m); ok && r.Err != nil {
			ms.Error = r.Err.Error()
		}
		st.Modules = append(st.Modules, ms)
	}
	return st
}
