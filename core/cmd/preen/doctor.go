package main

import (
	"fmt"
	"runtime"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/access"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/paths"
)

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
