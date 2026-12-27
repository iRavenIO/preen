package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
)

func init() { commands = append(commands, newScanCmd) }

// groupTitle returns the display name of a catalogue group. Without an
// engine a group shows under its id.
func (a *app) groupTitle(id string) string {
	if a.titles == nil {
		return id
	}
	return a.titles(id)
}

type jsonItem struct {
	ID          string     `json:"id"`
	Path        string     `json:"path"`
	Rule        string     `json:"rule"`
	Module      string     `json:"module"`
	Group       string     `json:"group"`
	Title       string     `json:"title"`
	Risk        string     `json:"risk"`
	Remove      string     `json:"remove"`
	Preselected bool       `json:"preselected"`
	SizeOnDisk  int64      `json:"size_on_disk"`
	NominalSize int64      `json:"nominal_size"`
	LastUsed    *time.Time `json:"last_used"`
	Partial     bool       `json:"partial"`
	IsLink      bool       `json:"is_link"`
	Owners      []string   `json:"owners"`
	Blocked     string     `json:"blocked"`
	BlockedBy   string     `json:"blocked_by"`
	// Command is the argument list of the owner command, only for command
	// items. Label names the listed thing, SizeFromTool says the sizes are
	// the tool's, ToolRefuses that the tool will not remove the item.
	Command []string `json:"command,omitempty"`
	Label   string   `json:"label"`
	// Members names the files of an item that is a set, for the person to see.
	Members      []string `json:"members,omitempty"`
	SizeFromTool bool     `json:"size_from_tool"`
	ToolRefuses  bool     `json:"tool_refuses"`

	// The fields below are the applications module's and are left out of every
	// other item. They mean what they mean in the protocol's item.
	AppKey     string   `json:"app_key,omitempty"`
	AppKeys    []string `json:"app_keys,omitempty"`
	App        string   `json:"app,omitempty"`
	AppName    string   `json:"app_name,omitempty"`
	Part       string   `json:"part,omitempty"`
	Match      string   `json:"match,omitempty"`
	Holds      string   `json:"holds,omitempty"`
	AppDefault bool     `json:"app_default,omitempty"`
	// ViaFinder and Note are set on an app bundle that only the Finder can
	// move, after the system asks for a password.
	ViaFinder bool   `json:"via_finder,omitempty"`
	Note      string `json:"note,omitempty"`
	// NeedsHelper is set on an app bundle that root owns: only Preen's helper can
	// remove it.
	NeedsHelper bool `json:"needs_helper,omitempty"`

	// The fields below are the files module's and are left out of every other
	// item. They mean what they mean in the protocol's item; last_used is the date
	// of last opening, and last_opened_source says where it comes from.
	Kind             string     `json:"kind,omitempty"`
	Package          bool       `json:"package,omitempty"`
	LastOpenedSource string     `json:"last_opened_source,omitempty"`
	Added            *time.Time `json:"added,omitempty"`
	Modified         *time.Time `json:"modified,omitempty"`
	SharesBlocks     string     `json:"shares_blocks,omitempty"`
	HardLinks        int        `json:"hard_links,omitempty"`
	Synced           string     `json:"synced,omitempty"`
	Recent           bool       `json:"recent,omitempty"`
	RecentDays       int        `json:"recent_days,omitempty"`
	OpenBy           string     `json:"open_by,omitempty"`
	OpenUnknown      bool       `json:"open_unknown,omitempty"`
	Elsewhere        string     `json:"elsewhere,omitempty"`
	ElsewhereInside  bool       `json:"elsewhere_inside,omitempty"`
	Locked           string     `json:"locked,omitempty"`
	Frees            *int64     `json:"frees,omitempty"`
	FreesUnknown     bool       `json:"frees_unknown,omitempty"`
	// Source, Folder and AlsoIn are the Downloads review's: the app that
	// downloaded the entry, whether it is a plain folder, and the other groups
	// whose list shows the same item.
	Source string   `json:"source,omitempty"`
	Folder bool     `json:"folder,omitempty"`
	AlsoIn []string `json:"also_in,omitempty"`
	// DupGroup and DupKeep are the duplicate scan's: the group of equal files
	// the item is a copy of (it changes with every scan) and whether it is the
	// copy suggested to stay.
	DupGroup string `json:"dup_group,omitempty"`
	DupKeep  bool   `json:"dup_keep,omitempty"`
	// FileID, Shot and Live are set for a picture of Similar photos only.
	FileID *scanner.FileID `json:"file_id,omitempty"`
	Shot   string          `json:"shot,omitempty"`
	Live   bool            `json:"live,omitempty"`
	// Version, Identifier and Developer are a plug-in's; Kind is its kind.
	Version    string `json:"version,omitempty"`
	Identifier string `json:"identifier,omitempty"`
	Developer  string `json:"developer,omitempty"`
}

type jsonGroup struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Rules        []string `json:"rules"`
	Items        int      `json:"items"`
	Size         int64    `json:"size"`
	Selected     int      `json:"selected"`
	SelectedSize int64    `json:"selected_size"`
	State        string   `json:"state"`
}

type jsonNote struct {
	Rule   string `json:"rule"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
	Bytes  int64  `json:"bytes,omitempty"`
}

type jsonFree struct {
	Raw           int64 `json:"raw_bytes"`
	WithPurgeable int64 `json:"with_purgeable_bytes"`
}

type jsonScan struct {
	Session   string      `json:"session"`
	Modules   []string    `json:"modules"`
	Items     []jsonItem  `json:"items"`
	Groups    []jsonGroup `json:"groups"`
	Notes     []jsonNote  `json:"notes"`
	FreeSpace *jsonFree   `json:"free_space"`
}

func toJSONItem(it scanner.Item) jsonItem {
	j := jsonItem{
		ID: it.ID, Path: it.Path, Rule: it.RuleID, Module: it.Module, Group: it.Group,
		Title: it.Title, Risk: string(it.Risk), Remove: string(it.Remove),
		Preselected: it.Preselected, SizeOnDisk: it.SizeOnDisk, NominalSize: it.NominalSize,
		Partial: it.Partial, IsLink: it.IsLink, Owners: append([]string{}, it.Owners...),
		Blocked: it.Blocked, BlockedBy: it.BlockedBy,
		Label: it.Label, SizeFromTool: it.SizeFromTool, ToolRefuses: it.ToolRefuses,
		AppKey: it.AppKey, App: it.App, AppName: it.AppName, Part: it.Part, Match: it.Match,
		Holds: it.Holds, AppDefault: it.AppDefault, ViaFinder: it.ViaFinder, Note: it.Note, NeedsHelper: it.NeedsHelper,
		Members: it.MemberNames(),
	}
	if it.Module == scanner.ExtensionsModule {
		j.Kind, j.Version, j.Identifier, j.Developer = it.Kind, it.Version, it.Identifier, it.Developer
	}
	if len(it.AppKeys) > 0 {
		j.AppKeys = append([]string{}, it.AppKeys...)
	}
	if it.Remove == catalogue.RemoveCommand && len(it.Command) > 0 {
		j.Command = append([]string{}, it.Command...)
	}
	if !it.LastUsed.IsZero() {
		t := it.LastUsed.UTC()
		j.LastUsed = &t
	}
	if scanner.IsFiles(it) {
		j.Kind, j.Package, j.LastOpenedSource = it.Kind, it.Package, it.LastUsedSource
		j.SharesBlocks, j.HardLinks, j.Synced = it.SharesBlocks, it.HardLinks, it.Synced
		j.Recent, j.OpenBy, j.OpenUnknown, j.Elsewhere = it.Recent, it.OpenBy, it.OpenUnknown, it.Elsewhere
		j.ElsewhereInside, j.Locked = it.ElsewhereInside, it.Locked
		j.Source, j.Folder = it.Source, it.Folder
		j.DupGroup, j.DupKeep = it.DupGroup, it.DupKeep
		j.FileID, j.Shot, j.Live = it.FileID, it.Shot, it.Live
		if len(it.AlsoIn) > 0 {
			j.AlsoIn = append([]string{}, it.AlsoIn...)
		}
		if it.Recent {
			j.RecentDays = it.RecentDays
		}
		if !it.Added.IsZero() {
			t := it.Added.UTC()
			j.Added = &t
		}
		if !it.Modified.IsZero() {
			t := it.Modified.UTC()
			j.Modified = &t
		}
		if it.FreesKnown {
			n := it.Frees
			j.Frees = &n
		} else {
			j.FreesUnknown = true
		}
	}
	return j
}

// pluginWords says what a plug-in is, in the words of its row.
func pluginWords(it scanner.Item) string {
	w := "name: " + visible(it.Label)
	for _, f := range paths.PluginFolders() {
		if string(f.Kind) == it.Kind {
			w += "  " + f.Name
		}
	}
	if it.Version != "" {
		w += "  version " + visible(it.Version)
	}
	if it.Identifier != "" {
		w += "  " + visible(it.Identifier)
	}
	return w + "  " + visible(it.Developer)
}

// sortedItems orders items by group, then largest first, then path.
func sortedItems(items []scanner.Item) []scanner.Item {
	out := append([]scanner.Item(nil), items...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Group != b.Group {
			return a.Group < b.Group
		}
		if a.SizeOnDisk != b.SizeOnDisk {
			return a.SizeOnDisk > b.SizeOnDisk
		}
		return a.Path < b.Path
	})
	return out
}

func sortedNotes(notes []scanner.RuleNote) []scanner.RuleNote {
	out := append([]scanner.RuleNote(nil), notes...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		if out[i].RuleID != out[j].RuleID {
			return out[i].RuleID < out[j].RuleID
		}
		return out[i].Reason < out[j].Reason
	})
	return out
}

// defaultModules is what a scan or a clean looks at when no module is named.
// It is Cleanup only: the Developer, Virtual Machines and AI Models modules
// list things that are slow to get back or cannot be, so they are scanned only
// when the person names them, or names "all".
var defaultModules = []string{"cleanup"}

// allModules is the word that stands for every ready module but Files. Files
// walks the whole home for the person's own files, so it is scanned only when
// it is named, as the overview leaves it out.
const allModules = "all"

// moduleNames returns the ids of the ready modules of the catalogue, in
// catalogue order.
func moduleNames(e *engine.Engine) []string {
	var out []string
	for _, m := range e.Catalogue().Modules() {
		out = append(out, m.ID)
	}
	return out
}

// pickModules turns the modules named on the command line, as arguments or
// as --module values, into the list to scan. None named gives Cleanup only;
// "all" gives every ready module but Files, and the modules of the command line.
// A module named twice is scanned once.
func pickModules(e *engine.Engine, named []string) []string {
	if len(named) == 0 {
		return append([]string(nil), defaultModules...)
	}
	seen := map[string]bool{}
	var out []string
	add := func(m string) {
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	for _, m := range named {
		if m == allModules {
			for _, x := range e.Catalogue().AllModules() {
				if (x.Ready || x.CommandLine) && x.ID != scanner.FilesModule {
					add(x.ID)
				}
			}
			continue
		}
		add(m)
	}
	return out
}

// scanModules scans the named modules and returns the finished session.
func (a *app) scanModules(ctx context.Context, e *engine.Engine, modules []string) (*scanner.Session, error) {
	sess, err := e.ScanStaged(ctx, pickModules(e, modules), nil, a.stageHook())
	if err != nil {
		if errors.Is(err, scanner.ErrUnknownModule) {
			return nil, usageErr("%v", err)
		}
		return nil, fmt.Errorf("scan: %w", err)
	}
	return sess, nil
}

// stageText words the stages of a module's scan for the person.
var stageText = map[string]string{
	scanner.StageAppIndex:  "Reading the installed apps...",
	scanner.StageMatching:  "Matching their files...",
	scanner.StageMeasuring: "Measuring what was found...",
}

// stageHook returns the hook that tells the person which stage a slow scan has
// reached. It prints to stderr, and only when stderr is a terminal, so that a
// pipe or a log never gets it. It returns nil when there is nothing to print to.
func (a *app) stageHook() func(module, stage string) {
	if a.isTerminalOut == nil || !a.isTerminalOut(a.stderr) {
		return nil
	}
	return func(_, stage string) {
		if t, ok := stageText[stage]; ok {
			fmt.Fprintln(a.stderr, t)
		}
	}
}

func (a *app) free() (*jsonFree, error) {
	home, err := paths.Expand("~")
	if err != nil {
		return nil, err
	}
	raw, purge, err := a.freeSpace(home)
	if err != nil {
		return nil, err
	}
	return &jsonFree{Raw: raw, WithPurgeable: purge}, nil
}

func newScanCmd(a *app) *cobra.Command {
	var asJSON bool
	var modules []string
	var ff filesFlags
	cmd := &cobra.Command{
		Use:   "scan [module...]",
		Short: "Scan and print what could be cleaned",
		Long: "Scan the named modules and print what was found. Nothing is removed.\n\n" + moduleHelp +
			"Every group is printed with its id and the ids of its rules, which preen clean takes\n" +
			"with --group and --rule. [x] marks an item that a plain clean would take, [ ] one\n" +
			"that needs to be asked for, and [-] one that cannot be cleaned now (partly unreadable,\n" +
			"or its app is running).",
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := a.engine()
			if err != nil {
				return err
			}
			sess, err := a.scanModulesWith(cmd.Context(), e, append(modules, args...), &ff, cmd)
			if err != nil {
				return err
			}
			free, ferr := a.free()
			items := sortedItems(sess.Items())
			notes := sortedNotes(sess.Notes())
			groups := sess.Groups()

			if asJSON {
				out := jsonScan{Session: sess.ID(), Modules: sess.Modules(),
					Items: []jsonItem{}, Groups: []jsonGroup{}, Notes: []jsonNote{}, FreeSpace: free}
				for _, it := range items {
					out.Items = append(out.Items, toJSONItem(it))
				}
				for _, g := range groups {
					out.Groups = append(out.Groups, jsonGroup{ID: g.ID, Title: a.groupTitle(g.ID),
						Rules: g.Rules, Items: g.Items, Size: g.Size, Selected: g.Selected,
						SelectedSize: g.SelectedSize, State: g.State})
				}
				for _, n := range notes {
					out.Notes = append(out.Notes, jsonNote{n.RuleID, n.Path, n.Reason, n.Detail, n.Bytes})
				}
				return writeJSON(a.stdout, out)
			}

			a.printGroups(groups, items)
			a.printNotes(notes)
			if ferr != nil {
				fmt.Fprintf(a.stdout, "Free space: unknown (%v)\n", ferr)
			} else {
				fmt.Fprintf(a.stdout, "Free space: %s, %s including purgeable\n",
					formatSize(free.Raw), formatSize(free.WithPurgeable))
			}
			if titles := a.unreadableTitles(groups); len(titles) > 0 {
				a.printAccessHelpFor(titles, anyPartlyRead(groups))
			}
			if slices.ContainsFunc(items, scanner.IsSimilarPhoto) {
				fmt.Fprintln(a.stdout, "Compare them in the window.")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print one JSON object")
	cmd.Flags().StringArrayVar(&modules, "module", nil, moduleFlagHelp)
	ff.add(cmd)
	return cmd
}

// moduleHelp and moduleFlagHelp say how the modules are picked, for scan and
// clean alike.
const (
	moduleHelp = "Modules: cleanup, developer, virtual-machines, ai-models, extensions, applications, privacy and files.\n" +
		"With none named only cleanup is scanned. Name others as arguments or with --module (repeatable), or name\n" +
		"all for every module but files.\n\n"
	moduleFlagHelp = "a module to scan: cleanup, developer, virtual-machines, ai-models, extensions, applications, " +
		"privacy, files, or all for every module but files (repeatable)"
)

// printGroups prints every group in the order given, each with its items.
// The items must be sorted by group.
func (a *app) printGroups(groups []scanner.GroupSummary, items []scanner.Item) {
	byGroup := map[string][]scanner.Item{}
	for _, it := range items {
		byGroup[it.Group] = append(byGroup[it.Group], it)
	}
	dups := dupGroupsOf(items)
	for _, g := range groups {
		if g.ID == scanner.GroupDuplicates && len(dups) > 0 {
			// The groups of equal files are printed after the other groups.
			continue
		}
		head := fmt.Sprintf("%s [%s]: ", a.groupTitle(g.ID), g.ID)
		more := ""
		if g.Cannot > 0 {
			more = fmt.Sprintf(" (%d more cannot be cleaned, %s)", g.Cannot, formatSize(g.CannotSize))
		}
		switch g.State {
		case scanner.GroupNoAccess:
			head += "cannot be read (needs Full Disk Access)"
		case scanner.GroupEmpty:
			if g.Cannot > 0 {
				head += "nothing that can be cleaned" + more
			} else {
				head += "nothing found"
			}
		default:
			head += fmt.Sprintf("%s, %s (selected: %s, %s)", plural(g.Items, "item"), formatSize(g.Size),
				plural(g.Selected, "item"), formatSize(g.SelectedSize)) + more
		}
		if g.Unread && g.State != scanner.GroupNoAccess {
			head += "; some folders could not be read (needs Full Disk Access)"
		}
		fmt.Fprintln(a.stdout, head)
		fmt.Fprintf(a.stdout, "  rules: %s\n", strings.Join(g.Rules, ", "))
		if g.ID == scanner.GroupInstalledApps && g.State != scanner.GroupNoAccess {
			a.printInstalledApps(byGroup[g.ID])
			fmt.Fprintln(a.stdout)
			continue
		}
		rows := byGroup[g.ID]
		if g.ID == scanner.GroupDownloads {
			rows = downloadsOrder(rows)
		}
		lastSource := ""
		for _, it := range rows {
			if g.ID == scanner.GroupDownloads && strings.ToLower(it.Source) != lastSource {
				lastSource = strings.ToLower(it.Source)
				fmt.Fprintf(a.stdout, "  from %s:\n", visible(it.Source))
			}
			sel := "[ ]"
			switch {
			case it.Partial || it.Blocked != "" || scanner.IsFiles(it) && filesBlocked(it):
				sel = "[-]"
			case it.Preselected:
				sel = "[x]"
			}
			size := formatSize(it.SizeOnDisk)
			if it.Blocked == scanner.BlockedOldLibrary && it.Partial {
				size = "at least " + size
			}
			path := it.Path
			if it.Module == scanner.ExtensionsModule {
				path = visible(path)
			}
			line := fmt.Sprintf("  %s %10s  last used %-10s  %s  %s",
				sel, size, formatDate(it.LastUsed), it.Risk, path)
			if it.Label != "" {
				if it.Module == scanner.PrivacyModule {
					line += "  profile: " + visible(it.Label)
				} else if it.Module == scanner.ExtensionsModule {
					line += "  " + pluginWords(it)
				} else {
					line += "  name: " + it.Label
				}
			}
			if it.SizeFromTool {
				line += "  size from the tool"
			}
			if it.Partial {
				line += "  partial"
			}
			if it.ToolRefuses {
				line += "  the tool will not remove it"
			}
			if scanner.IsFiles(it) {
				if w := filesWords(it); len(w) > 0 {
					line += "  " + strings.Join(w, "; ")
				}
			} else if plan.IsAppItem(it) {
				if it.App != "" {
					line += "  app: " + it.App
				}
				if w := appWords(it); len(w) > 0 {
					line += "  " + strings.Join(w, "; ")
				}
			} else if it.Module == scanner.ExtensionsModule && it.Blocked != "" {
				// The reason of a plug-in is a whole sentence.
				line += "  " + it.BlockedBy
			} else {
				switch it.Blocked {
				case scanner.BlockedHotJournal, scanner.BlockedFirefoxHistory:
					line += "  " + it.BlockedBy
				case scanner.BlockedOldLibrary:
					line += "  " + it.BlockedBy + " " + it.Note
				case scanner.BlockedOwnerRunning:
					line += "  quit " + it.BlockedBy + " to clean"
				case scanner.BlockedOwnerUnknown:
					line += "  cannot tell whether its app is running"
				case scanner.BlockedOwnerUnexpected:
					line += "  belongs to " + it.BlockedBy + ", which its entry does not expect"
				case scanner.BlockedNotAllowed:
					line += "  not allowed to be moved (" + it.BlockedBy + ")"
				}
			}
			if it.Module == scanner.PrivacyModule && it.Note != "" {
				line += "  " + it.Note
			}
			if it.Remove == catalogue.RemoveCommand && len(it.Command) > 0 {
				line += "  runs: " + a.commandText(it.RuleID, it.Command)
			}
			printLine(a.stdout, "%s", line)
		}
		fmt.Fprintln(a.stdout)
	}
	if len(dups) > 0 {
		a.printDupGroups(dups)
	}
	a.printSystemCommands(items)
}

// commandText words an owner command for the person: the tool's name and its
// arguments, an argument with a space in quotes. It is for reading only; the
// engine runs the argument list, never this text.
func (a *app) commandText(rule string, args []string) string {
	return joinCommand(a.toolOf(rule), args)
}

// joinCommand writes a program name and its arguments as one line.
func joinCommand(tool string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	if tool != "" && tool != "." {
		parts = append(parts, tool)
	}
	for _, x := range args {
		if x == "" || strings.ContainsAny(x, " \t\"'") {
			x = strconv.Quote(x)
		}
		parts = append(parts, x)
	}
	return visible(strings.Join(parts, " "))
}

// toolOf returns the id of the tool of a command entry, or "".
func (a *app) toolOf(rule string) string {
	if a.cat == nil {
		return ""
	}
	if en, ok := a.cat.Entry(rule); ok {
		return en.Tool
	}
	return ""
}

// printNotes prints the notes section, if there are notes.
func (a *app) printNotes(notes []scanner.RuleNote) {
	if len(notes) == 0 {
		return
	}
	fmt.Fprintln(a.stdout, "Notes")
	for _, n := range notes {
		if text, ok := filesNoteText(n); ok {
			fmt.Fprintf(a.stdout, "  %s  (%s)\n", text, n.RuleID)
			continue
		}
		if n.Reason == scanner.ReasonOtherVolume {
			printLine(a.stdout, "  Trash on %s is not covered in this version", n.Path)
			continue
		}
		if text, ok := a.noteText(n); ok {
			fmt.Fprintf(a.stdout, "  %s  (%s)\n", text, n.RuleID)
			continue
		}
		printLine(a.stdout, "  %-12s %s  (%s)", n.Reason, n.Path, n.RuleID)
	}
	fmt.Fprintln(a.stdout)
}

// noteText says a note in plain words. It returns false for the reasons of
// the Cleanup module, which keep their short form.
func (a *app) noteText(n scanner.RuleNote) (string, bool) {
	// said puts the path before a remark; a note without a path is the remark.
	said := func(rest string) string {
		if n.Path == "" {
			return rest
		}
		return visible(n.Path) + ": " + rest
	}
	if text, ok := appNoteText(n); ok {
		return text, true
	}
	switch n.Reason {
	case scanner.ReasonToolMissing:
		tool := a.toolOf(n.RuleID)
		if tool == "" {
			tool = filepath.Base(n.Path)
		}
		return tool + " was not found, so nothing of it is listed", true
	case scanner.ReasonToolFailed:
		tool := a.toolOf(n.RuleID)
		if tool == "" {
			tool = "the tool"
		}
		return tool + " failed, so nothing of it is listed: " + visible(n.Detail), true
	case scanner.ReasonNoRoots:
		return "no folders to search yet: preen roots add <folder>", true
	case scanner.ReasonSharedBlobs:
		return visible(n.Detail) + " (" + formatSize(n.Bytes) + " on disk, counted once)", true
	case scanner.ReasonStoredTwice:
		return said("stored twice: " + visible(n.Detail)), true
	case scanner.ReasonSizeFromTool:
		return said("size as the tool reports it (" + formatSize(n.Bytes) + ")"), true
	case scanner.ReasonDuplicate:
		return said("already listed, so it is not offered a second time"), true
	case scanner.ReasonDepthLimit:
		return said("the search stopped at its depth limit: " + visible(n.Detail)), true
	case scanner.ReasonWalkCap:
		return said("the search stopped early: " + visible(n.Detail)), true
	case scanner.ReasonCheckIncomplete:
		return said(visible(n.Detail)), true
	case scanner.ReasonUnexpectedPath:
		return said("not where this kind of item lives: " + visible(n.Detail)), true
	case scanner.ReasonBadValue:
		return said("refused: " + visible(n.Detail)), true
	case scanner.ReasonNotFound:
		return said("not found on disk, so it is not listed"), true
	case scanner.ReasonUnsupportedList:
		return "the list " + visible(n.Detail) + " is not supported, so nothing of it is listed", true
	case scanner.ReasonToolRefuses:
		return said("the tool will not remove it: " + visible(n.Detail)), true
	case scanner.ReasonOtherUser, scanner.ReasonEmpty:
		return visible(n.Detail), true
	}
	return "", false
}

// unreadableTitles returns the titles of the groups that could not be read,
// or only in part (a folder of the group was unreadable).
func (a *app) unreadableTitles(groups []scanner.GroupSummary) []string {
	var out []string
	for _, g := range groups {
		if g.State == scanner.GroupNoAccess || g.Unread {
			out = append(out, a.groupTitle(g.ID))
		}
	}
	return out
}

// printAccessHelp says in plain words what could not be read and how to
// allow it. The first line is left out when no folder is named.
func (a *app) printAccessHelp(titles []string) {
	a.printAccessHelpFor(titles, false)
}

// anyPartlyRead reports whether a group that lists items has an unreadable
// folder.
func anyPartlyRead(groups []scanner.GroupSummary) bool {
	for _, g := range groups {
		if g.Unread && g.State != scanner.GroupNoAccess {
			return true
		}
	}
	return false
}

// printAccessHelpFor is printAccessHelp. When partly is true, at least one
// listed group was read only in part, and the first line says so.
func (a *app) printAccessHelpFor(titles []string, partly bool) {
	fmt.Fprintln(a.stdout)
	if len(titles) > 0 {
		lead := "Preen could not read"
		if partly {
			lead = "Preen could not read in full"
		}
		fmt.Fprintf(a.stdout, "%s: %s.\n", lead, strings.Join(titles, ", "))
	}
	fmt.Fprintln(a.stdout, "It needs Full Disk Access: System Settings > Privacy & Security > Full Disk Access,")
	fmt.Fprintln(a.stdout, "switch on the app you run preen from (your terminal), then quit and reopen it.")
}

// downloadsOrder puts the rows of Downloads in this order: grouped by source, the sources by name without case with Other last,
// and in each source by date added, oldest first, then by path. The JSON keeps
// the order the engine gave. The source group is the same whatever its case.
func downloadsOrder(items []scanner.Item) []scanner.Item {
	out := append([]scanner.Item(nil), items...)
	key := func(it scanner.Item) (int, string) {
		k := strings.ToLower(it.Source)
		if k == strings.ToLower(scanner.SourceOther) {
			return 1, k
		}
		return 0, k
	}
	sort.SliceStable(out, func(i, j int) bool {
		ai, ak := key(out[i])
		bi, bk := key(out[j])
		if ai != bi {
			return ai < bi
		}
		if ak != bk {
			return ak < bk
		}
		if !out[i].Added.Equal(out[j].Added) {
			return out[i].Added.Before(out[j].Added)
		}
		return out[i].Path < out[j].Path
	})
	return out
}
