package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"gitlab.com/koushamad/preen/core/paths"
)

func init() { commands = append(commands, newIgnoreCmd) }

const defaultModule = "cleanup"

// ignorePath turns the argument into an absolute path. It must be absolute
// or start with "~/".
func ignorePath(arg string) (string, error) {
	if arg == "~" || strings.HasPrefix(arg, "~/") {
		p, err := paths.Expand(arg)
		if err != nil {
			return "", usageErr("%v", err)
		}
		return p, nil
	}
	if !filepath.IsAbs(arg) {
		return "", usageErr("the path must be absolute or start with ~/: %q", arg)
	}
	return arg, nil
}

func newIgnoreCmd(a *app) *cobra.Command {
	var module string
	cmd := &cobra.Command{
		Use:   "ignore",
		Short: "Manage the ignore list",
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
	cmd.PersistentFlags().StringVar(&module, "module", defaultModule, "the module the list belongs to")

	cmd.AddCommand(&cobra.Command{
		Use:   "add PATH",
		Short: "Never offer PATH, or anything inside or above it",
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
			added, err := e.Records().AddIgnore(module, p)
			if err != nil {
				return err
			}
			if added {
				fmt.Fprintf(a.stdout, "Ignoring %s (%s)\n", p, module)
			} else {
				fmt.Fprintf(a.stdout, "Already ignored: %s (%s)\n", p, module)
			}
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "remove PATH",
		Short: "Take PATH off the ignore list",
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
			removed, err := e.Records().RemoveIgnore(module, p)
			if err != nil {
				return err
			}
			if removed {
				fmt.Fprintf(a.stdout, "No longer ignoring %s (%s)\n", p, module)
			} else {
				fmt.Fprintf(a.stdout, "Not on the list: %s (%s)\n", p, module)
			}
			return nil
		},
	})
	var asJSON bool
	list := &cobra.Command{
		Use:   "list",
		Short: "Show the ignore list",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := a.engine()
			if err != nil {
				return err
			}
			list, err := e.Records().Ignored(module)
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
				fmt.Fprintf(a.stdout, "Nothing is ignored (%s).\n", module)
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
