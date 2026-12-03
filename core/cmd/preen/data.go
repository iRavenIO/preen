package main

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"gitlab.com/koushamad/preen/core/datafile"
)

func init() { commands = append(commands, newDataCmd) }

// dataKinds are the kinds of data files this version knows.
var dataKinds = []string{datafile.MalwareKind}

func newDataCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "data",
		Short: "Show and update Preen's signed data files",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprint(a.stderr, cmd.UsageString())
			return &exitCode{exitUsage, nil}
		},
	}
	cmd.AddCommand(newDataStatusCmd(a), newDataInstallCmd(a))
	return cmd
}

type dataStatus struct {
	Kind    string `json:"kind"`
	Version int64  `json:"version,omitempty"`
	Date    string `json:"date,omitempty"`
	Count   int    `json:"count,omitempty"`
	Source  string `json:"source,omitempty"`
	Ignored string `json:"ignored,omitempty"`
	Missing bool   `json:"missing,omitempty"`
}

func newDataStatusCmd(a *app) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the version, date and source of each data file",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var all []dataStatus
			missing := false
			for _, kind := range dataKinds {
				l, err := datafile.Load(datafile.DefaultPlaces(kind, false), kind, a.version, datafile.MalwareValidator)
				if err != nil {
					if !errors.Is(err, datafile.ErrNoData) {
						return err
					}
					missing = true
					all = append(all, dataStatus{Kind: kind, Missing: true, Ignored: l.Ignored})
					continue
				}
				all = append(all, dataStatus{Kind: kind, Version: l.Header.Version, Date: l.Header.Created.Format("2006-01-02"),
					Count: l.Header.Count, Source: l.Source, Ignored: l.Ignored})
			}
			if asJSON {
				enc := json.NewEncoder(a.stdout)
				enc.SetIndent("", "  ")
				if err := enc.Encode(all); err != nil {
					return err
				}
			} else {
				for _, s := range all {
					if s.Missing {
						fmt.Fprintf(a.stdout, "No %s data. Reinstall Preen.\n", s.Kind)
					} else {
						fmt.Fprintf(a.stdout, "%s: version %d, %s, %d entries, %s\n", s.Kind, s.Version, s.Date, s.Count, s.Source)
					}
					if s.Ignored != "" {
						fmt.Fprintln(a.stdout, s.Ignored)
					}
				}
			}
			if missing {
				return &exitCode{exitUsage, nil}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print a JSON list")
	return cmd
}

func newDataInstallCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "install FILE",
		Short: "Check a data file and install it as an update",
		Args:  exactlyOne,
		RunE: func(cmd *cobra.Command, args []string) error {
			var last error
			for _, kind := range dataKinds {
				h, err := datafile.Install(datafile.DefaultPlaces(kind, false), kind, a.version, args[0], datafile.MalwareSpec)
				if err == nil {
					fmt.Fprintf(a.stdout, "Installed %s data version %d.\n", kind, h.Version)
					return nil
				}
				if errors.Is(err, datafile.ErrWrongKind) && len(dataKinds) > 1 {
					last = err
					continue
				}
				return &exitCode{exitError, errors.New(installReason(err))}
			}
			return &exitCode{exitError, errors.New(installReason(last))}
		},
	}
}

// installReason says in plain words why a file was not installed.
func installReason(err error) string {
	switch {
	case errors.Is(err, datafile.ErrBadSignature):
		return "The file is not signed by Preen. Nothing was installed."
	case errors.Is(err, datafile.ErrWrongKind):
		return "The file is not a kind of data this Preen uses. Nothing was installed."
	case errors.Is(err, datafile.ErrTooNew):
		return "The file needs a newer Preen. Nothing was installed."
	case errors.Is(err, datafile.ErrNotNewer):
		return "The file is not newer than the data Preen already has. Nothing was installed."
	case errors.Is(err, datafile.ErrUnsafePlace):
		return "The update folder is not safe, so nothing was installed."
	case errors.Is(err, datafile.ErrBadFormat), errors.Is(err, datafile.ErrBadEntry), errors.Is(err, datafile.ErrTooLarge):
		return "The file is damaged or not a Preen data file. Nothing was installed."
	}
	return "The file could not be installed: " + err.Error()
}
