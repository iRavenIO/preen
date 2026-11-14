package main

import (
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"gitlab.com/koushamad/preen/core/catalogue"
)

func init() { commands = append(commands, newRulesCmd) }

type jsonRule struct {
	ID     string   `json:"id"`
	Module string   `json:"module"`
	Group  string   `json:"group"`
	Title  string   `json:"title"`
	Risk   string   `json:"risk"`
	Remove string   `json:"remove"`
	Paths  []string `json:"paths"`
	Owners []string `json:"owners"`
	// Tool and Args are the owner command of a command entry. Args holds the
	// argument template, with {value} where the item's value goes. List names
	// the list a tool gives the items from, as "tool list-name". Search names
	// the folders found by searching the folders the person named.
	Tool   string   `json:"tool,omitempty"`
	Args   []string `json:"args,omitempty"`
	List   string   `json:"list,omitempty"`
	Search []string `json:"search,omitempty"`
}

func newRulesCmd(a *app) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "rules",
		Short: "List the catalogue entries",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := a.engine()
			if err != nil {
				return err
			}
			rules := []jsonRule{}
			for _, en := range e.Catalogue().Entries() {
				if !e.Catalogue().ModuleReady(en.Module) {
					continue
				}
				r := jsonRule{ID: en.ID, Module: en.Module, Group: en.Group, Title: en.Title,
					Risk: string(en.Risk), Remove: string(en.Remove),
					Paths: []string{}, Owners: append([]string{}, en.Owners...)}
				for _, p := range en.Paths {
					r.Paths = append(r.Paths, p.String())
				}
				if en.Remove == catalogue.RemoveCommand {
					r.Tool, r.Args = en.Tool, append([]string{}, en.Args...)
				}
				if en.List != nil {
					r.List = en.List.Tool + " " + en.List.Name
				}
				if en.Found != nil {
					r.Search = append([]string{}, en.Found.Names...)
				}
				rules = append(rules, r)
			}
			sort.Slice(rules, func(i, j int) bool { return rules[i].ID < rules[j].ID })
			if asJSON {
				return writeJSON(a.stdout, rules)
			}
			tw := tabwriter.NewWriter(a.stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tGROUP\tRISK\tREMOVE\tPATHS\tOWNERS")
			for _, r := range rules {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Group, r.Risk, removeText(r),
					where(r), strings.Join(r.Owners, " "))
			}
			return tw.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print a JSON list")
	return cmd
}

// removeText is the removal method of a rule: delete, trash, or the command of
// the tool that owns the data, as "command: go clean -modcache".
func removeText(r jsonRule) string {
	if r.Remove != string(catalogue.RemoveCommand) {
		return r.Remove
	}
	return r.Remove + ": " + joinCommand(r.Tool, r.Args)
}

// where says where a rule looks: its paths, the list of a tool, or the folders
// it searches for.
func where(r jsonRule) string {
	switch {
	case len(r.Paths) > 0:
		return strings.Join(r.Paths, " ")
	case r.List != "":
		return "list: " + r.List
	case len(r.Search) > 0:
		return "search: " + strings.Join(r.Search, " ")
	}
	return ""
}
