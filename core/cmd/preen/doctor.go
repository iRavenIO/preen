package main

import (
	"fmt"
	"io"
	"runtime"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/access"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/perms"
)

// readTCC reads one privacy database. A test replaces it, so that no test
// opens a real one.
var readTCC = perms.ReadTCC

func init() { commands = append(commands, newDoctorCmd) }

type jsonDoctor struct {
	Version        string `json:"version"`
	Go             string `json:"go"`
	MacOS          string `json:"macos"`
	Arch           string `json:"arch"`
	FullDiskAccess string `json:"full_disk_access"`
	// Locations says, for each folder that needs Full Disk Access, whether it
	// can be read.
	Locations map[string]string `json:"locations"`
	// PrivacyDatabases says, for the person's and the system's privacy
	// database, where it lies and how far the read got.
	PrivacyDatabases map[string]jsonTCC `json:"privacy_databases"`
}

// jsonTCC is the doctor's report of one privacy database.
type jsonTCC struct {
	// Place is container, legacy or empty (the system's database, or none found).
	Place     string `json:"place,omitempty"`
	Container string `json:"container,omitempty"`
	Path      string `json:"path,omitempty"`
	// Result is "read" or "failed".
	Result string `json:"result"`
	// Step is the folder or file at which the read stopped; Error the name of
	// the system error there, for example EPERM; Reason the reason Preen gives.
	Step   string `json:"step,omitempty"`
	Error  string `json:"error,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// tccReport makes the doctor's report of one database from its result.
func tccReport(r perms.TCCResult) jsonTCC {
	out := jsonTCC{Place: r.Place, Container: r.Container, Path: r.Path, Result: "failed",
		Step: r.Step, Error: r.Errno, Reason: r.Reason}
	if r.State == perms.StateOK {
		out.Result, out.Reason = "read", ""
	}
	return out
}

// tccLines are the lines the doctor prints for one database.
func tccLines(title string, t jsonTCC) []string {
	place := "not found"
	switch {
	case t.Place == perms.PlaceContainer && t.Container != "":
		place = "container " + t.Container
	case t.Place != "":
		place = t.Place
	case t.Path != "":
		place = "system"
	}
	file := t.Path
	if file == "" {
		file = "not found"
	}
	result := "read"
	if t.Result != "read" {
		switch {
		case t.Step != "" && t.Error != "":
			result = fmt.Sprintf("failed at %s: %s", t.Step, t.Error)
		case t.Step != "":
			result = fmt.Sprintf("failed at %s: %s", t.Step, t.Reason)
		default:
			result = "not read: " + t.Reason
		}
		if t.Reason != "" && t.Step != "" && t.Error != "" {
			result += " (" + t.Reason + ")"
		}
	}
	return []string{
		fmt.Sprintf("%s %s", title, place),
		"  File:   " + file,
		"  Result: " + result,
	}
}

func printTCC(w io.Writer, person, system jsonTCC) {
	for _, l := range tccLines("Your privacy list:", person) {
		printLine(w, "%s", l)
	}
	for _, l := range tccLines("The Mac's privacy list:", system) {
		printLine(w, "%s", l)
	}
}

func newDoctorCmd(a *app) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Report versions, Full Disk Access and which folders can be read",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			mac, err := unix.Sysctl("kern.osproductversion")
			if err != nil || mac == "" {
				mac = "unknown"
			}
			if a.titles == nil {
				cat, err := catalogue.Default()
				if err != nil {
					return fmt.Errorf("cannot load the catalogue: %w", err)
				}
				a.titles = cat.GroupTitle
			}
			st := access.Prober{FDA: a.probeFDA, Location: a.probeLocation, Expand: paths.Expand}.Check()
			d := jsonDoctor{Version: a.version, Go: runtime.Version(), MacOS: mac,
				Arch: runtime.GOARCH, FullDiskAccess: st.FullDiskAccess, Locations: map[string]string{}}
			d.PrivacyDatabases = map[string]jsonTCC{
				string(perms.PersonDB): tccReport(readTCC(cmd.Context(), perms.PersonDB)),
				string(perms.SystemDB): tccReport(readTCC(cmd.Context(), perms.SystemDB)),
			}
			var unreadable []string
			locs := st.Locations
			for _, l := range locs {
				d.Locations[l.Location.Key()] = l.State
				if l.State == locNotReadable {
					unreadable = append(unreadable, a.groupTitle(l.Location.ID))
				}
			}
			if asJSON {
				return writeJSON(a.stdout, d)
			}
			fmt.Fprintf(a.stdout, "preen:            %s\n", d.Version)
			fmt.Fprintf(a.stdout, "Go:               %s\n", d.Go)
			fmt.Fprintf(a.stdout, "macOS:            %s\n", d.MacOS)
			fmt.Fprintf(a.stdout, "Architecture:     %s\n", d.Arch)
			fmt.Fprintf(a.stdout, "Full Disk Access: %s\n", d.FullDiskAccess)
			for _, l := range locs {
				fmt.Fprintf(a.stdout, "%-19s %s\n", a.groupTitle(l.Location.ID)+":", l.State)
			}
			printTCC(a.stdout, d.PrivacyDatabases[string(perms.PersonDB)], d.PrivacyDatabases[string(perms.SystemDB)])
			if d.FullDiskAccess == fdaDenied {
				fmt.Fprintln(a.stdout, "Without it some folders cannot be read, and their items show as partial.")
			}
			if d.FullDiskAccess == fdaDenied || len(unreadable) > 0 {
				a.printAccessHelp(unreadable)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print one JSON object")
	return cmd
}
