package main

import (
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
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
				rules = append(rules, r)
			}
			sort.Slice(rules, func(i, j int) bool { return rules[i].ID < rules[j].ID })
			if asJSON {
				return writeJSON(a.stdout, rules)
			}
			tw := tabwriter.NewWriter(a.stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tGROUP\tRISK\tREMOVE\tPATHS\tOWNERS")
			for _, r := range rules {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Group, r.Risk, r.Remove,
					strings.Join(r.Paths, " "), strings.Join(r.Owners, " "))
			}
			return tw.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print a JSON list")
	return cmd
}
