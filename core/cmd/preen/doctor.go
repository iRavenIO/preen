package main

import (
	"fmt"
	"runtime"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
)

func init() { commands = append(commands, newDoctorCmd) }

type jsonDoctor struct {
	Version        string `json:"version"`
	Go             string `json:"go"`
	MacOS          string `json:"macos"`
	Arch           string `json:"arch"`
	FullDiskAccess string `json:"full_disk_access"`
}

func newDoctorCmd(a *app) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Report versions and Full Disk Access",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			mac, err := unix.Sysctl("kern.osproductversion")
			if err != nil || mac == "" {
				mac = "unknown"
			}
			d := jsonDoctor{Version: a.version, Go: runtime.Version(), MacOS: mac,
				Arch: runtime.GOARCH, FullDiskAccess: a.probeFDA()}
			if asJSON {
				return writeJSON(a.stdout, d)
			}
			fmt.Fprintf(a.stdout, "preen:            %s\n", d.Version)
			fmt.Fprintf(a.stdout, "Go:               %s\n", d.Go)
			fmt.Fprintf(a.stdout, "macOS:            %s\n", d.MacOS)
			fmt.Fprintf(a.stdout, "Architecture:     %s\n", d.Arch)
			fmt.Fprintf(a.stdout, "Full Disk Access: %s\n", d.FullDiskAccess)
			if d.FullDiskAccess == fdaDenied {
				fmt.Fprintln(a.stdout, "Without it some folders cannot be read, and their items show as partial.")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print one JSON object")
	return cmd
}
