package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/sizes"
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
}

func newSizesCmd(a *app) *cobra.Command {
	var asJSON bool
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
			return a.runSizes(cmd, args, depth, asJSON)
		},
	}
	cmd.Flags().IntVar(&depth, "depth", sizesDepthDefault, "how many levels below the folder are printed, 1 to 20")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the nodes as JSON")
	return cmd
}

func (a *app) runSizes(cmd *cobra.Command, args []string, depth int, asJSON bool) error {
	home, err := paths.Expand("~")
	if err != nil {
		return fmt.Errorf("the home folder is unknown: %w", err)
	}
	folder := home
	if len(args) == 1 {
		if strings.TrimSpace(args[0]) == "" {
			return usageErr("preen sizes needs a folder")
		}
		abs, err := filepath.Abs(args[0])
		if err != nil {
			return usageErr("%q: %v", args[0], err)
		}
		if err := checkFilesFolder(abs); err != nil {
			return err
		}
		folder = abs
	}
	// The folder is opened below the resolved home, as the files scan opens it;
	// a link on the way is refused when the root is opened.
	rel := ""
	if folder != home {
		if !strings.HasPrefix(folder, home+"/") {
			return usageErr("%s is not inside the home folder %s", folder, home)
		}
		rel = folder[len(home)+1:]
	}
	resolvedHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return fmt.Errorf("the home folder cannot be read: %w", err)
	}
	root := resolvedHome
	if rel != "" {
		root = filepath.Join(resolvedHome, rel)
	}
	cat, err := catalogue.Default()
	if err != nil {
		return fmt.Errorf("the catalogue cannot be read: %w", err)
	}
	res, err := sizes.Walk(cmd.Context(), sizes.NewSource(root, cat), sizes.Options{}, nil)
	if err != nil {
		if cerr := cmd.Context().Err(); cerr != nil {
			return cerr
		}
		return fmt.Errorf("sizes of %s: %w", visible(folder), err)
	}
	if asJSON {
		out := make([]jsonNode, 0, len(res.Nodes))
		for _, n := range res.Nodes {
			out = append(out, jsonNode{ID: n.ID, Parent: n.Parent, Name: visible(n.Name), Kind: n.Kind,
				SizeOnDisk: n.OnDisk, Size: n.Logical, Cloud: n.Cloud, Entries: n.Entries, Partial: n.Partial})
		}
		return writeJSON(a.stdout, out)
	}
	a.printSizes(res, folder, depth)
	return nil
}

// printSizes prints the tree to the depth asked, one line per node, children
// indented two spaces per level, in the order of the result.
func (a *app) printSizes(res sizes.Result, folder string, depth int) {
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
		fmt.Fprintln(a.stdout, strings.Repeat("  ", lvl)+sizesLine(n, name))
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
