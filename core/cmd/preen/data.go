package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/datafile"
)

func init() { commands = append(commands, newDataCmd) }

// dataKinds are the kinds of data files this version knows.
var dataKinds = datafile.Kinds()

func newDataCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "data",
		Short: "Show and update Preen's signed data files",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprint(a.stderr, cmd.UsageString())
			return &exitCode{exitError, nil}
		},
	}
	cmd.AddCommand(newDataStatusCmd(a), newDataInstallCmd(a))
	return cmd
}

// builtInKinds are the kinds that ship inside the app (BUILT_IN in the
// Makefile). The others come from a server.
var builtInKinds = []string{datafile.MalwareKind, datafile.AgentRulesKind, datafile.BlocklistMalwareKind,
	datafile.BlocklistKind("cryptomining"), datafile.GeoCityKind}

type dataStatus struct {
	Kind    string `json:"kind"`
	Version int64  `json:"version,omitempty"`
	Date    string `json:"date,omitempty"`
	Count   int    `json:"count,omitempty"`
	// Bytes is the size of the body of a binary kind, which has no entry count.
	Bytes   int    `json:"bytes,omitempty"`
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
				l, err := datafile.LoadSpec(datafile.DefaultPlaces(kind, false), kind, a.version)
				if err != nil {
					if !errors.Is(err, datafile.ErrNoData) {
						return err
					}
					if kind != datafile.MalwareKind && l.Ignored == "" && !datafile.Present(datafile.DefaultPlaces(kind, false), kind) {
						// The network data is optional: when no file of the kind
						// exists at all, status stays quiet. A file that is
						// there but not usable is always shown.
						continue
					}
					missing = true
					all = append(all, dataStatus{Kind: kind, Missing: true, Ignored: l.Ignored})
					continue
				}
				st := dataStatus{Kind: kind, Version: l.Header.Version, Date: l.Header.Created.Format("2006-01-02"),
					Count: l.Header.Count, Source: l.Source, Ignored: l.Ignored}
				if l.Header.Encoding == datafile.EncodingBinary {
					st.Count, st.Bytes = 0, l.Header.Count
				}
				all = append(all, st)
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
						if slices.Contains(builtInKinds, s.Kind) {
							fmt.Fprintf(a.stdout, "No %s data. Reinstall Preen.\n", s.Kind)
						} else if datafile.Present(datafile.DefaultPlaces(s.Kind, false), s.Kind) {
							fmt.Fprintf(a.stdout, "The %s data file is damaged. It comes anew from the server after you sign in in the app.\n", s.Kind)
						} else {
							fmt.Fprintf(a.stdout, "No %s data. It comes from the server after you sign in in the app.\n", s.Kind)
						}
					} else {
						size := fmt.Sprintf("%d entries", s.Count)
						if s.Bytes > 0 {
							size = fmt.Sprintf("%d bytes", s.Bytes)
						}
						fmt.Fprintf(a.stdout, "%s: version %d, %s, %s, %s\n", s.Kind, s.Version, s.Date, size, s.Source)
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
				spec, _ := datafile.SpecOf(kind)
				h, err := datafile.Install(datafile.DefaultPlaces(kind, false), kind, a.version, args[0], spec)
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
