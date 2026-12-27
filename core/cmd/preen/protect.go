package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/protect/scan"
)

func init() { commands = append(commands, newProtectCmd) }

// protectScan is the scan the command runs. A test replaces it.
var protectScan = scan.Scan

// protectCheck checks the one file or folder the person names. A test replaces it.
var protectCheck = scan.CheckPath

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
		Use:   "scan [PATH]",
		Short: "Scan files, running programs and launch items, or only the file, folder or app at PATH. Removes nothing",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 1 {
				return usageErr("%q takes at most one file or folder", cmd.CommandPath())
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := paths.Expand("~")
			if err != nil {
				return &exitCode{exitError, err}
			}
			o := scan.Options{Home: home, Version: a.version}
			var ignoreNote string
			st, err := ignore.OpenAt(home)
			if err == nil {
				m, merr := st.Matcher()
				if err = merr; err == nil {
					o.Ignore = m
				}
			}
			if err != nil {
				ignoreNote = err.Error()
			}
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			var res scan.Result
			if len(args) == 1 {
				var path string
				if path, err = checkedPath(args[0]); err != nil {
					return err
				}
				o.Progress = a.checkProgress()
				res, err = protectCheck(ctx, o, path)
			} else {
				res, err = protectScan(ctx, o)
			}
			if err != nil {
				return &exitCode{exitError, err}
			}
			if ignoreNote != "" {
				res.Notes = append(res.Notes, ignoreNote)
			}
			if asJSON {
				enc := json.NewEncoder(a.stdout)
				enc.SetIndent("", "  ")
				if err := enc.Encode(res); err != nil {
					return err
				}
			} else {
				printScan(a.stdout, res)
			}
			if res.Cancelled {
				return &exitCode{exitError, errors.New("the scan was stopped before it finished")}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the result as JSON")
	return cmd
}

// checkedPath makes the path a person typed a full one. Nothing there is an
// error, so a typing mistake never reads like an answer.
func checkedPath(arg string) (string, error) {
	path, err := filepath.Abs(arg)
	if err != nil || arg == "" || !scan.ValidPath(path) {
		return "", usageErr("the path is not one Preen takes")
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return "", &exitCode{exitError, errors.New("nothing is at " + visible(path))}
	}
	return path, nil
}

// checkProgress says every few seconds how far a check is, at a terminal only.
func (a *app) checkProgress() func(scan.Progress) {
	if a.isTerminalOut == nil || !a.isTerminalOut(a.stderr) {
		return nil
	}
	last := time.Now()
	return func(p scan.Progress) {
		if time.Since(last) >= 3*time.Second {
			last = time.Now()
			fmt.Fprintf(a.stderr, "%d files checked, %d found\n", p.Counts.Files, p.Findings)
		}
	}
}

func printScan(w io.Writer, r scan.Result) {
	fmt.Fprintln(w, visible(r.Summary))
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
				fmt.Fprintf(w, "  %s\n", visible(f.Path))
			}
			var facts []string
			if f.Family != "" {
				facts = append(facts, visible(f.Family))
			}
			if f.Source != "" {
				facts = append(facts, f.Source+" rule "+visible(f.RuleID))
			}
			facts = append(facts, formatSize(f.Size))
			if f.Running {
				facts = append(facts, "running")
			}
			fmt.Fprintf(w, "    %s\n", strings.Join(facts, ", "))
			if f.StartedBy != "" {
				fmt.Fprintf(w, "    Started by: %s\n", visible(f.StartedBy))
			}
			if len(f.Reasons) == 0 && f.Desc != "" {
				// The licence of some rules asks that their author is named here.
				fmt.Fprintf(w, "    %s\n", visible(f.Desc))
			}
			for _, why := range f.Reasons {
				fmt.Fprintf(w, "    - %s\n", visible(why))
			}
		}
	}
	if r.Ignored > 0 {
		fmt.Fprintf(w, "\n%d kept by you and not shown.\n", r.Ignored)
	}
	if len(r.NotRead) > 0 {
		fmt.Fprintf(w, "\nNot read:\n")
		for _, p := range r.NotRead {
			fmt.Fprintf(w, "  %s\n", visible(p))
		}
	}
	if len(r.Incomplete) > 0 {
		fmt.Fprintf(w, "\nNot fully read:\n")
		for _, p := range r.Incomplete {
			fmt.Fprintf(w, "  %s\n", visible(p))
		}
	}
	if len(r.Notes) > 0 {
		fmt.Fprintln(w)
		for _, n := range r.Notes {
			for _, line := range strings.Split(n, "\n") {
				fmt.Fprintln(w, visible(line))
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
			fmt.Fprintf(a.stdout, "Kept: %s\n", visible(p))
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
			fmt.Fprintf(a.stdout, "Removed: %s\n", visible(p))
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
				fmt.Fprintf(a.stdout, "%s  %s\n", e.SHA256, visible(e.Path))
			}
			return nil
		},
	})
	return cmd
}
