package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/scanner"
)

func init() { commands = append(commands, newScanCmd) }

// groupTitles are the display names of the catalogue groups. A group that is
// not listed shows under its id.
var groupTitles = map[string]string{
	"user-caches":    "User caches",
	"user-logs":      "User logs",
	"crash-reports":  "Crash and diagnostic reports",
	"browser-caches": "Browser caches",
	"trash":          "Trash",
	"installers":     "Old installers and disk images",
	"mail-downloads": "Mail downloads",
	"ios-backups":    "iOS device backups",
}

func groupTitle(id string) string {
	if t, ok := groupTitles[id]; ok {
		return t
	}
	return id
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
	}
	if !it.LastUsed.IsZero() {
		t := it.LastUsed.UTC()
		j.LastUsed = &t
	}
	return j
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

// moduleNames returns the module names of the catalogue, sorted.
func moduleNames(e *engine.Engine) []string {
	seen := map[string]bool{}
	var out []string
	for _, en := range e.Catalogue().Entries() {
		if !seen[en.Module] {
			seen[en.Module] = true
			out = append(out, en.Module)
		}
	}
	sort.Strings(out)
	return out
}

// scanModules scans the named modules, or all of them, and returns the
// finished session.
func (a *app) scanModules(ctx context.Context, e *engine.Engine, modules []string) (*scanner.Session, error) {
	if len(modules) == 0 {
		modules = moduleNames(e)
	}
	sess, err := e.Scan(ctx, modules, nil)
	if err != nil {
		if errors.Is(err, scanner.ErrUnknownModule) {
			return nil, usageErr("%v", err)
		}
		return nil, fmt.Errorf("scan: %w", err)
	}
	return sess, nil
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
	cmd := &cobra.Command{
		Use:   "scan [module...]",
		Short: "Scan and print what could be cleaned",
		Long: "Scan the named modules (default: all) and print what was found. Nothing is removed.\n\n" +
			"Every group is printed with its id and the ids of its rules, which preen clean takes\n" +
			"with --group and --rule. [x] marks an item that a plain clean would take, [ ] one\n" +
			"that needs to be asked for, and [-] one that cannot be cleaned now (partly unreadable,\n" +
			"or its app is running).",
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := a.engine()
			if err != nil {
				return err
			}
			sess, err := a.scanModules(cmd.Context(), e, args)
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
					out.Groups = append(out.Groups, jsonGroup{ID: g.ID, Title: groupTitle(g.ID),
						Rules: g.Rules, Items: g.Items, Size: g.Size, Selected: g.Selected,
						SelectedSize: g.SelectedSize, State: g.State})
				}
				for _, n := range notes {
					out.Notes = append(out.Notes, jsonNote{n.RuleID, n.Path, n.Reason})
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
			if titles := unreadableTitles(groups); len(titles) > 0 {
				a.printAccessHelp(titles)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print one JSON object")
	return cmd
}

// printGroups prints every group in the order given, each with its items.
// The items must be sorted by group.
func (a *app) printGroups(groups []scanner.GroupSummary, items []scanner.Item) {
	byGroup := map[string][]scanner.Item{}
	for _, it := range items {
		byGroup[it.Group] = append(byGroup[it.Group], it)
	}
	for _, g := range groups {
		head := fmt.Sprintf("%s [%s]: ", groupTitle(g.ID), g.ID)
		switch g.State {
		case scanner.GroupNoAccess:
			head += "cannot be read (needs Full Disk Access)"
		case scanner.GroupEmpty:
			head += "nothing found"
		default:
			head += fmt.Sprintf("%s, %s (selected: %s, %s)", plural(g.Items, "item"), formatSize(g.Size),
				plural(g.Selected, "item"), formatSize(g.SelectedSize))
		}
		fmt.Fprintln(a.stdout, head)
		fmt.Fprintf(a.stdout, "  rules: %s\n", strings.Join(g.Rules, ", "))
		for _, it := range byGroup[g.ID] {
			sel := "[ ]"
			switch {
			case it.Partial || it.Blocked != "":
				sel = "[-]"
			case it.Preselected:
				sel = "[x]"
			}
			line := fmt.Sprintf("  %s %10s  last used %-10s  %s  %s",
				sel, formatSize(it.SizeOnDisk), formatDate(it.LastUsed), it.Risk, it.Path)
			if it.Partial {
				line += "  partial"
			}
			switch it.Blocked {
			case scanner.BlockedOwnerRunning:
				line += "  quit " + it.BlockedBy + " to clean"
			case scanner.BlockedOwnerUnknown:
				line += "  cannot tell whether its app is running"
			}
			fmt.Fprintln(a.stdout, line)
		}
		fmt.Fprintln(a.stdout)
	}
}

// printNotes prints the notes section, if there are notes.
func (a *app) printNotes(notes []scanner.RuleNote) {
	if len(notes) == 0 {
		return
	}
	fmt.Fprintln(a.stdout, "Notes")
	for _, n := range notes {
		if n.Reason == scanner.ReasonOtherVolume {
			fmt.Fprintf(a.stdout, "  Trash on %s is not covered in this version\n", n.Path)
			continue
		}
		fmt.Fprintf(a.stdout, "  %-12s %s  (%s)\n", n.Reason, n.Path, n.RuleID)
	}
	fmt.Fprintln(a.stdout)
}

// unreadableTitles returns the titles of the groups that could not be read.
func unreadableTitles(groups []scanner.GroupSummary) []string {
	var out []string
	for _, g := range groups {
		if g.State == scanner.GroupNoAccess {
			out = append(out, groupTitle(g.ID))
		}
	}
	return out
}

// printAccessHelp says in plain words what could not be read and how to
// allow it. The first line is left out when no folder is named.
func (a *app) printAccessHelp(titles []string) {
	fmt.Fprintln(a.stdout)
	if len(titles) > 0 {
		fmt.Fprintf(a.stdout, "Preen could not read: %s.\n", strings.Join(titles, ", "))
	}
	fmt.Fprintln(a.stdout, "It needs Full Disk Access: System Settings > Privacy & Security > Full Disk Access,")
	fmt.Fprintln(a.stdout, "switch on the app you run preen from (your terminal), then quit and reopen it.")
}
