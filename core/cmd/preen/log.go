package main

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"gitlab.com/koushamad/preen/core/records"
)

func init() { commands = append(commands, newLogCmd) }

func newLogCmd(a *app) *cobra.Command {
	var (
		asJSON bool
		n      int
	)
	cmd := &cobra.Command{
		Use:   "log",
		Short: "Show the operations log, newest last",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if n < 1 {
				return usageErr("-n must be at least 1")
			}
			e, err := a.engine()
			if err != nil {
				return err
			}
			// Keep only the last n records while reading.
			ring := make([]records.Entry, 0, n)
			err = e.Records().ReadEntries(func(r records.Entry) error {
				if len(ring) == n {
					copy(ring, ring[1:])
					ring = ring[:n-1]
				}
				ring = append(ring, r)
				return nil
			})
			if err != nil {
				return err
			}
			if asJSON {
				return writeJSON(a.stdout, append([]records.Entry{}, ring...))
			}
			for _, en := range ring {
				if en.Run != nil {
					printRun(a.stdout, *en.Run)
					continue
				}
				r := en.Record
				dry := ""
				if r.DryRun {
					dry = " (dry run)"
				}
				reason := r.Reason
				if reason == "" {
					reason = "-"
				}
				fmt.Fprintf(a.stdout, "%s  %-8s %-16s %10s  %s%s\n",
					r.Time.Local().Format("2006-01-02 15:04:05"), r.State, reason,
					formatSize(r.Bytes), r.Path, dry)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print a JSON list")
	cmd.Flags().IntVarP(&n, "lines", "n", 50, "how many of the last lines to show")
	return cmd
}

// printRun shows the line that closes a run.
func printRun(w io.Writer, r records.Run) {
	line := fmt.Sprintf("%s  run  %d deleted, %d trashed, %d skipped, %d failed  %s freed",
		r.Time.Local().Format("2006-01-02 15:04"), r.Deleted, r.Trashed, r.Skipped, r.Failed,
		formatSize(r.FreedBytes))
	if r.FreeBefore != nil && r.FreeAfter != nil {
		line += fmt.Sprintf("  free space %s -> %s", formatSize(*r.FreeBefore), formatSize(*r.FreeAfter))
	}
	fmt.Fprintln(w, line)
}
