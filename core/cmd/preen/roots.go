package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"gitlab.com/koushamad/preen/core/records"
)

func init() { commands = append(commands, newRootsCmd) }

const defaultRootsModule = "developer"

// rootsErr turns a refused search folder into a usage error, so the exit code
// says the person's input was the problem.
func rootsErr(err error) error {
	if errors.Is(err, records.ErrRoot) {
		return &exitCode{exitUsage, err}
	}
	return err
}

func newRootsCmd(a *app) *cobra.Command {
	var module string
	cmd := &cobra.Command{
		Use:   "roots",
		Short: "Manage the folders searched for project build folders",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageErr("unknown command %q for %q", args[0], cmd.CommandPath())
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprint(a.stderr, cmd.UsageString())
			return &exitCode{exitUsage, nil}
		},
	}
	cmd.PersistentFlags().StringVar(&module, "module", defaultRootsModule, "the module the folders belong to")

	cmd.AddCommand(&cobra.Command{
		Use:   "add PATH",
		Short: "Search PATH, and the folders inside it, for build folders",
		Args:  exactlyOne,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := ignorePath(args[0])
			if err != nil {
				return err
			}
			e, err := a.engine()
			if err != nil {
				return err
			}
			added, err := e.Records().AddRoot(module, p)
			if err != nil {
				return rootsErr(err)
			}
			if added {
				fmt.Fprintf(a.stdout, "Searching %s (%s)\n", p, module)
			} else {
				fmt.Fprintf(a.stdout, "Already searching: %s (%s)\n", p, module)
			}
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "remove PATH",
		Short: "Stop searching PATH",
		Args:  exactlyOne,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := ignorePath(args[0])
			if err != nil {
				return err
			}
			e, err := a.engine()
			if err != nil {
				return err
			}
			removed, err := e.Records().RemoveRoot(module, p)
			if err != nil {
				return rootsErr(err)
			}
			if removed {
				fmt.Fprintf(a.stdout, "No longer searching %s (%s)\n", p, module)
			} else {
				fmt.Fprintf(a.stdout, "Not on the list: %s (%s)\n", p, module)
			}
			return nil
		},
	})
	var asJSON bool
	list := &cobra.Command{
		Use:   "list",
		Short: "Show the folders that are searched",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := a.engine()
			if err != nil {
				return err
			}
			list, err := e.Records().Roots(module)
			if err != nil {
				return err
			}
			if asJSON {
				return writeJSON(a.stdout, struct {
					Module string   `json:"module"`
					Paths  []string `json:"paths"`
				}{module, list})
			}
			if len(list) == 0 {
				fmt.Fprintf(a.stdout, "No folder is searched (%s). Add one with: preen roots add ~/Sites\n", module)
			}
			for _, p := range list {
				fmt.Fprintln(a.stdout, p)
			}
			return nil
		},
	}
	list.Flags().BoolVar(&asJSON, "json", false, "print one JSON object")
	cmd.AddCommand(list)
	return cmd
}
