package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/protect/ignore"
	"gitlab.com/koushamad/preen/core/protect/scan"
)

func init() { commands = append(commands, newProtectCmd) }

// protectScan is the scan the command runs. A test replaces it.
var protectScan = scan.Scan

func newProtectCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "protect",
		Short: "Look for malware, adware and suspicious programs (read only)",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprint(a.stderr, cmd.UsageString())
			return &exitCode{exitUsage, nil}
		},
	}
	cmd.AddCommand(newProtectScanCmd(a), newProtectIgnoreCmd(a), newProtectCleanCmd(a), newProtectQuarantineCmd(a), newProtectRestoreCmd(a))
	return cmd
}

func newProtectScanCmd(a *app) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Scan files, running programs and launch items. Removes nothing",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := paths.Expand("~")
			if err != nil {
				return &exitCode{exitError, err}
			}
			o := scan.Options{Home: home, Version: a.version}
			var ignoreNote string
			if st, err := ignore.OpenAt(home); err == nil {
				if m, err := st.Matcher(); err == nil {
					o.Ignore = m
				} else {
					ignoreNote = err.Error()
				}
			}
			res, err := protectScan(context.Background(), o)
			if err != nil {
				return &exitCode{exitError, err}
			}
			if ignoreNote != "" {
				res.Notes = append(res.Notes, ignoreNote)
			}
			if asJSON {
				enc := json.NewEncoder(a.stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(res)
			}
			printScan(a.stdout, res)
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the result as JSON")
	return cmd
}

// plain makes a name safe to print: a name with a control character, a bad
// UTF-8 byte or a character that is not printable is shown quoted, so it can
// neither move the cursor nor fake a line.
func plain(s string) string {
	if utf8.ValidString(s) {
		ok := true
		for _, r := range s {
			if !unicode.IsPrint(r) {
				ok = false
				break
			}
		}
		if ok {
			return s
		}
	}
	return strconv.QuoteToGraphic(s)
}

func printScan(w io.Writer, r scan.Result) {
	fmt.Fprintln(w, plain(r.Summary))
	for _, g := range []scan.Group{scan.GroupMalware, scan.GroupAdware, scan.GroupSuspicious} {
		list := r.Group(g)
		if len(list) == 0 {
			continue
		}
		fmt.Fprintf(w, "\n%s (%d)\n", g, len(list))
		for _, f := range list {
			if f.NoFile {
				// An extension that a rule matched but that has no file or folder
				// Preen can name: nothing can be moved.
				fmt.Fprintf(w, "  (no file found)\n")
			} else {
				fmt.Fprintf(w, "  %s\n", plain(f.Path))
			}
			var facts []string
			if f.Family != "" {
				facts = append(facts, plain(f.Family))
			}
			if f.Source != "" {
				facts = append(facts, f.Source+" rule "+plain(f.RuleID))
			}
			facts = append(facts, formatSize(f.Size))
			if f.Running {
				facts = append(facts, "running")
			}
			fmt.Fprintf(w, "    %s\n", strings.Join(facts, ", "))
			if f.StartedBy != "" {
				fmt.Fprintf(w, "    Started by: %s\n", plain(f.StartedBy))
			}
			for _, why := range f.Reasons {
				fmt.Fprintf(w, "    - %s\n", plain(why))
			}
		}
	}
	if r.Ignored > 0 {
		fmt.Fprintf(w, "\n%d kept by you and not shown.\n", r.Ignored)
	}
	if len(r.NotRead) > 0 {
		fmt.Fprintf(w, "\nNot read:\n")
		for _, p := range r.NotRead {
			fmt.Fprintf(w, "  %s\n", plain(p))
		}
	}
	if len(r.Incomplete) > 0 {
		fmt.Fprintf(w, "\nNot fully read:\n")
		for _, p := range r.Incomplete {
			fmt.Fprintf(w, "  %s\n", plain(p))
		}
	}
	if len(r.Notes) > 0 {
		fmt.Fprintln(w)
		for _, n := range r.Notes {
			for _, line := range strings.Split(n, "\n") {
				fmt.Fprintln(w, plain(line))
			}
		}
	}
	c := r.Counts
	fmt.Fprintf(w, "\nLooked at %d files (%d read), %d running programs, %d launch items, %d browser extensions, %d login items.\n", c.Files, c.Read, c.Processes, c.LaunchItems, c.Extensions, c.LoginItems)
}

func openIgnore() (*ignore.Store, error) {
	home, err := paths.Expand("~")
	if err != nil {
		return nil, &exitCode{exitError, err}
	}
	st, err := ignore.OpenAt(home)
	if err != nil {
		return nil, &exitCode{exitError, err}
	}
	return st, nil
}

func newProtectIgnoreCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ignore",
		Short: "Manage the list of findings you chose to keep",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprint(a.stderr, cmd.UsageString())
			return &exitCode{exitUsage, nil}
		},
	}
	two := func(cmd *cobra.Command, args []string) error {
		if len(args) != 2 {
			return usageErr("%q takes a file path and its SHA-256", cmd.CommandPath())
		}
		return nil
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "add PATH SHA256",
		Short: "Never raise the file at PATH with this SHA-256 again",
		Args:  two,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := ignorePath(args[0])
			if err != nil {
				return err
			}
			st, err := openIgnore()
			if err != nil {
				return err
			}
			if err := st.Add(ignore.Entry{SHA256: args[1], Path: p}); err != nil {
				return &exitCode{exitError, err}
			}
			fmt.Fprintf(a.stdout, "Kept: %s\n", plain(p))
			return nil
		},
	}, &cobra.Command{
		Use:   "remove PATH SHA256",
		Short: "Raise the file at PATH with this SHA-256 again",
		Args:  two,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := ignorePath(args[0])
			if err != nil {
				return err
			}
			st, err := openIgnore()
			if err != nil {
				return err
			}
			ok, err := st.Remove(ignore.Entry{SHA256: args[1], Path: p})
			if err != nil {
				return &exitCode{exitError, err}
			}
			if !ok {
				fmt.Fprintln(a.stdout, "That entry was not on the list.")
				return nil
			}
			fmt.Fprintf(a.stdout, "Removed: %s\n", plain(p))
			return nil
		},
	}, &cobra.Command{
		Use:   "list",
		Short: "Show the findings you chose to keep",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := openIgnore()
			if err != nil {
				return err
			}
			es, err := st.List()
			if err != nil {
				return &exitCode{exitError, err}
			}
			if len(es) == 0 {
				fmt.Fprintln(a.stdout, "The list is empty.")
				return nil
			}
			for _, e := range es {
				fmt.Fprintf(a.stdout, "%s  %s\n", e.SHA256, plain(e.Path))
			}
			return nil
		},
	})
	return cmd
}
