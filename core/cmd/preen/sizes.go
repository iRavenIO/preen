package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/sizes"
)

func init() { commands = append(commands, newSizesCmd) }

// The depth of the printed tree: levels below the folder.
const (
	sizesDepthDefault = 1
	sizesDepthMax     = 20
)

// sizesCappedLine ends the list of a tree that reached the node cap.
const sizesCappedLine = "The folder has more levels than Preen lists; deeper folders are shown as one line."

// jsonNode is one node of `preen sizes --json`, with the field names of the
// protocol's node event.
type jsonNode struct {
	ID         int    `json:"id"`
	Parent     int    `json:"parent,omitempty"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	SizeOnDisk int64  `json:"size_on_disk"`
	Size       int64  `json:"size"`
	Cloud      int64  `json:"cloud,omitempty"`
	Entries    int64  `json:"entries"`
	Partial    bool   `json:"partial,omitempty"`
	// Filled with --ids only.
	ItemID    string `json:"item_id,omitempty"`
	Why       string `json:"why,omitempty"`
	OfferedIn string `json:"offered_in,omitempty"`
}

func newSizesCmd(a *app) *cobra.Command {
	var asJSON, ids bool
	var depth int
	cmd := &cobra.Command{
		Use:   "sizes [folder]",
		Short: "Print the sizes on disk of a folder and what it holds",
		Long: "Walk one folder, your home folder by default, and print what it holds by size on disk, the\n" +
			"largest first. Everything below is counted, hidden files and ~/Library included; a package\n" +
			"such as an app is one line. \"at least\" marks a size with parts that could not be read.\n" +
			"The folder must be one that preen scan files --in takes. Nothing is removed or changed.",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 1 {
				return usageErr("preen sizes takes one folder")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if depth < 1 || depth > sizesDepthMax {
				return usageErr("--depth is from 1 to %d", sizesDepthMax)
			}
			return a.runSizes(cmd, args, depth, asJSON, ids)
		},
	}
	cmd.Flags().BoolVar(&ids, "ids", false, "print the id of each item that preen clean --item can move to the Trash")
	cmd.Flags().IntVar(&depth, "depth", sizesDepthDefault, "how many levels below the folder are printed, 1 to 20")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the nodes as JSON")
	return cmd
}

func (a *app) runSizes(cmd *cobra.Command, args []string, depth int, asJSON, ids bool) error {
	folder := ""
	if len(args) == 1 {
		if strings.TrimSpace(args[0]) == "" {
			return usageErr("preen sizes needs a folder")
		}
		folder = args[0]
	}
	progress, clearProgress := a.sizesProgress(asJSON)
	res, folder, err := a.walkSizes(cmd.Context(), folder, progress)
	clearProgress()
	if err != nil {
		return err
	}
	var rows []scanner.SizeRow
	if ids {
		e, err := a.engine()
		if err != nil {
			return err
		}
		if rows, err = e.SizeItems(cmd.Context(), nil, folder, res.Nodes); err != nil {
			return err
		}
	}
	if asJSON {
		out := make([]jsonNode, 0, len(res.Nodes))
		for i, n := range res.Nodes {
			j := jsonNode{ID: n.ID, Parent: n.Parent, Name: n.Name, Kind: n.Kind,
				SizeOnDisk: n.OnDisk, Size: n.Logical, Cloud: n.Cloud, Entries: n.Entries, Partial: n.Partial}
			if rows != nil {
				j.ItemID, j.Why, j.OfferedIn = rows[i].ID, rows[i].Why, rows[i].Module
			}
			out = append(out, j)
		}
		return writeJSON(a.stdout, out)
	}
	a.printSizes(res, folder, depth, rows)
	return nil
}

// walkSizes walks a folder that preen scan files --in takes, "" for the home,
// and gives the tree and the folder as the person sees it.
func (a *app) walkSizes(ctx context.Context, asked string, progress func(entries, bytes int64)) (sizes.Result, string, error) {
	var none sizes.Result
	home, err := paths.Expand("~")
	if err != nil {
		return none, "", fmt.Errorf("the home folder is unknown: %w", err)
	}
	folder := home
	if asked != "" {
		abs, err := filepath.Abs(asked)
		if err != nil {
			return none, "", usageErr("%q: %v", asked, err)
		}
		if err := checkFilesFolder(abs); err != nil {
			return none, "", err
		}
		folder = abs
	}
	// The folder is opened below the resolved home, as the files scan opens it;
	// a link on the way is refused when the root is opened.
	rel := ""
	if folder != home {
		if !strings.HasPrefix(folder, home+"/") {
			return none, "", usageErr("%s is not inside the home folder %s", visible(folder), visible(home))
		}
		rel = folder[len(home)+1:]
	}
	resolvedHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return none, "", fmt.Errorf("the home folder cannot be read: %w", err)
	}
	root := resolvedHome
	if rel != "" {
		root = filepath.Join(resolvedHome, rel)
	}
	cat, err := catalogue.Default()
	if err != nil {
		return none, "", fmt.Errorf("the catalogue cannot be read: %w", err)
	}
	res, err := sizes.Walk(ctx, sizes.NewSource(root, cat), sizes.Options{}, progress)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return none, "", cerr
		}
		return none, "", fmt.Errorf("sizes of %s: %w", visible(folder), err)
	}
	return res, folder, nil
}

// sizesProgress returns the progress callback of the walk and a function that
// clears the line. Like the scan's stage lines, the line goes to stderr and
// only when stderr is a terminal; with --json there is none. Both returned
// values are safe to use when there is nothing to print: the callback is nil
// and the clear does nothing. The line is rewritten in place, as the walk
// reports many times a second.
func (a *app) sizesProgress(asJSON bool) (func(entries, bytes int64), func()) {
	if asJSON || a.isTerminalOut == nil || !a.isTerminalOut(a.stderr) {
		return nil, func() {}
	}
	shown := false
	progress := func(entries, bytes int64) {
		shown = true
		fmt.Fprintf(a.stderr, "\rLooked at %d items, %s so far\x1b[K", entries, formatSize(bytes))
	}
	return progress, func() {
		if shown {
			fmt.Fprint(a.stderr, "\r\x1b[K")
		}
	}
}

// printSizes prints the tree to the depth asked, one line per node, children
// indented two spaces per level, in the order of the result.
func (a *app) printSizes(res sizes.Result, folder string, depth int, rows []scanner.SizeRow) {
	byID := map[int]scanner.SizeRow{}
	for i, r := range rows {
		byID[res.Nodes[i].ID] = r
	}
	level := map[int]int{}
	kids := map[int][]sizes.Node{}
	var roots []sizes.Node
	for _, n := range res.Nodes {
		if n.Parent == 0 {
			roots = append(roots, n)
			continue
		}
		kids[n.Parent] = append(kids[n.Parent], n)
	}
	var walk func(n sizes.Node, lvl int)
	walk = func(n sizes.Node, lvl int) {
		level[n.ID] = lvl
		name := visible(n.Name)
		if lvl == 0 {
			name = visible(folder)
		}
		line := strings.Repeat("  ", lvl) + sizesLine(n, name)
		if r, ok := byID[n.ID]; ok {
			if r.ID != "" {
				line += "  [" + r.ID + "]"
			} else if lvl > 0 && n.Kind != sizes.KindSmaller {
				line += "  (no: " + scanner.NodeWhyText(r.Why, r.Module) + ")"
			}
		}
		fmt.Fprintln(a.stdout, line)
		if lvl >= depth {
			return
		}
		for _, c := range kids[n.ID] {
			walk(c, lvl+1)
		}
	}
	for _, r := range roots {
		walk(r, 0)
	}
	if res.Capped {
		fmt.Fprintln(a.stdout, sizesCappedLine)
	}
}

// sizesLine is one node: its size on disk right aligned, then its name with a
// slash for a folder or a package, "(package)" for a package, and the
// cloud-only part.
func sizesLine(n sizes.Node, name string) string {
	size := fmt.Sprintf("%10s", formatSize(n.OnDisk))
	if n.Partial {
		size = "at least " + size
	}
	if n.Kind == sizes.KindSmaller {
		return fmt.Sprintf("%s  %d smaller items", size, n.Entries)
	}
	var b strings.Builder
	b.WriteString(size)
	b.WriteString("  ")
	b.WriteString(name)
	if (n.Kind == sizes.KindFolder || n.Kind == sizes.KindPackage) && !strings.HasSuffix(name, "/") {
		b.WriteString("/")
	}
	if n.Kind == sizes.KindPackage {
		b.WriteString("  (package)")
	}
	if n.Cloud > 0 {
		fmt.Fprintf(&b, "  +%s in iCloud only", formatSize(n.Cloud))
	}
	return b.String()
}
