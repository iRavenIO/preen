package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

func init() { commands = append(commands, newVersionCmd) }

func newVersionCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintf(a.stdout, "preen %s\n", a.version)
			return nil
		},
	}
}

// noArgs refuses extra arguments as a usage error.
func noArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usageErr("unexpected argument %q for %q", args[0], cmd.CommandPath())
	}
	return nil
}

// exactlyOne wants one argument and calls anything else a usage error.
func exactlyOne(cmd *cobra.Command, args []string) error {
	if len(args) != 1 {
		return usageErr("%q takes exactly one argument", cmd.CommandPath())
	}
	return nil
}
