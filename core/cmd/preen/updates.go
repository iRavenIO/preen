package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/updates"
)

func init() { commands = append(commands, updatesCommand) }

// updatesNotice is said before any server is asked.
const updatesNotice = "Preen asks the server of each app for its newest version. The server sees your internet address, as it does when the app checks by itself."

// updatesProxy is said when the Mac uses a proxy.
const updatesProxy = "This Mac uses a proxy, and Preen does not use it, so Preen stopped. Look for updates in the apps themselves."

// The words of the states that are counted, in the order they are printed.
var updatesWords = []struct {
	state updates.State
	words string
}{
	{updates.StateFailed, "could not be checked"},
	{updates.StateNotSecure, "not checked: the address of its updates is not secure"},
	{updates.StateCurrent, "up to date"},
	{updates.StateStore, "Updates come from the App Store."},
	{updates.StateCannotCheck, "Preen cannot check this app. Look in the app itself."},
}

type jsonUpdate struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	BundleID   string `json:"bundle_id"`
	Version    string `json:"version"`
	Source     string `json:"source"`
	State      string `json:"state"`
	NewVersion string `json:"new_version,omitempty"`
	Size       int64  `json:"size,omitempty"`
}

type jsonUpdates struct {
	Apps      []jsonUpdate `json:"apps"`
	Cut       bool         `json:"cut"`
	CheckedAt string       `json:"checked_at"`
}

// updatesCommand lists the newer versions of apps. It installs nothing.
func updatesCommand(a *app) *cobra.Command {
	var all, asJSON bool
	cmd := &cobra.Command{
		Use:   "updates",
		Short: "List newer versions of your apps",
		Long: "List newer versions of your apps.\n\n" + updatesNotice + "\n\n" +
			"Nothing is installed. Apps in /Applications, one folder below it, and ~/Applications are looked at.\n" +
			"  --all    name the apps of every state\n" +
			"  --json   one JSON object",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if a.isRoot() {
				return errors.New("updates are not checked as root")
			}
			home, err := paths.Expand("~")
			if err != nil {
				return errors.New("the updates could not be checked")
			}
			fmt.Fprintln(a.stderr, updatesNotice)
			ctx := cmd.Context()
			list, err := checkUpdates(ctx, home)
			switch {
			case errors.Is(ctx.Err(), context.Canceled):
				return errors.New("stopped")
			case errors.Is(err, updates.ErrProxy):
				return errors.New(updatesProxy)
			case err != nil:
				return errors.New("the updates could not be checked")
			}
			updates.Sort(list.Apps)
			if asJSON {
				out := jsonUpdates{Apps: []jsonUpdate{}, Cut: list.Cut, CheckedAt: a.now().UTC().Format(time.RFC3339)}
				for _, r := range list.Apps {
					installed, offered := r.Versions()
					u := jsonUpdate{Name: r.Name, Path: r.Path, BundleID: r.BundleID, Version: installed,
						Source: string(r.Source), State: string(r.State), NewVersion: offered}
					if r.Release != nil {
						u.Size = max(r.Release.Length, 0)
					}
					out.Apps = append(out.Apps, u)
				}
				return writeJSON(a.stdout, out)
			}
			printUpdates(a.stdout, list, all)
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "name the apps of every state")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print one JSON object")
	return cmd
}

func printUpdates(w io.Writer, list updates.List, all bool) {
	if len(list.Apps) == 0 {
		fmt.Fprintln(w, "Preen found no app to check.")
		return
	}
	// The names are words of strangers.
	name := func(r updates.Result) string {
		if s := scanner.ShownText(r.Name, 80); s != "" {
			return s
		}
		return "No name"
	}
	byState := map[updates.State][]updates.Result{}
	for _, r := range list.Apps {
		byState[r.State] = append(byState[r.State], r)
	}
	if newer := byState[updates.StateNewer]; len(newer) > 0 {
		t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(t, "Name\tInstalled\tNew\tSize")
		for _, r := range newer {
			installed, offered := r.Versions()
			size := "-"
			if r.Release != nil && r.Release.Length > 0 {
				size = formatSize(r.Release.Length)
			}
			fmt.Fprintf(t, "%s\t%s\t%s\t%s\n", name(r), visible(installed), visible(offered), size)
		}
		t.Flush()
	} else if len(byState[updates.StateCurrent]) == len(list.Apps) && !list.Cut {
		fmt.Fprintln(w, "All apps are up to date.")
	} else if len(byState[updates.StateNewerInApp])+len(byState[updates.StateNeedsNewerMacOS])+len(byState[updates.StateNotForThisMac])+len(byState[updates.StateOwnUpdater]) > 0 {
		fmt.Fprintln(w, "No update that can be installed now was found.")
	} else {
		fmt.Fprintln(w, "No newer version was found.")
	}
	for _, r := range byState[updates.StateOwnUpdater] {
		_, offered := r.Versions()
		fmt.Fprintf(w, "%s %s is a newer version. It has its own updater: open the app.\n", name(r), visible(offered))
	}
	for _, r := range byState[updates.StateNewerInApp] {
		_, offered := r.Versions()
		fmt.Fprintf(w, "%s %s is a newer version. Look in the app itself.\n", name(r), visible(offered))
	}
	for _, r := range byState[updates.StateNotForThisMac] {
		_, offered := r.Versions()
		fmt.Fprintf(w, "%s %s is a newer version, but not for this Mac\n", name(r), visible(offered))
	}
	for _, r := range byState[updates.StateNeedsNewerMacOS] {
		_, offered := r.Versions()
		fmt.Fprintf(w, "%s %s needs a newer macOS\n", name(r), visible(offered))
	}
	for _, s := range updatesWords {
		rows := byState[s.state]
		if len(rows) == 0 {
			continue
		}
		noun := "apps"
		if len(rows) == 1 {
			noun = "app"
		}
		fmt.Fprintf(w, "%d %s: %s\n", len(rows), noun, s.words)
		if all {
			for _, r := range rows {
				fmt.Fprintf(w, "  %s\n", name(r))
			}
		}
	}
	if list.Cut {
		fmt.Fprintf(w, "There are more than %d apps. The rest were not checked.\n", updates.MaxApps)
	}
	fmt.Fprintln(w, "Update an app in the app itself.")
}
