package main

import (
	"fmt"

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
			ring := make([]records.Record, 0, n)
			err = e.Records().ReadLog(func(r records.Record) error {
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
				return writeJSON(a.stdout, append([]records.Record{}, ring...))
			}
			for _, r := range ring {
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
