package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/netview"
)

func init() { commands = append(commands, newNetCmd) }

const netInterval = 2 * time.Second

// Seams. Tests replace them; nothing else does.
var (
	// netSource is where the processes, their sockets and the user come from.
	netSource = netview.DefaultSource()
	// netGeoLoad loads the country table and the map, either may be nil.
	netGeoLoad = netview.LoadGeo
	// netWait waits for the next round and reports false when the run ended.
	netWait = func(ctx context.Context, d time.Duration) bool {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		}
	}
	// netMaxRounds ends --watch after that many rounds; 0 means no limit.
	netMaxRounds = 0
)

func newNetCmd(a *app) *cobra.Command {
	var asJSON, watch bool
	cmd := &cobra.Command{
		Use:   "net",
		Short: "Show which apps are connected to which addresses and countries",
		Long: "Lists the network connections of your own apps, grouped by app: address, country, remote port\n" +
			"with its service name, TCP or UDP, outgoing or listening, and state. --watch repeats every 2 seconds\n" +
			"until you stop it. Nothing is stored. Host names need the helper and are not shown here yet.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := a.context()
			g := netGeoLoad(a.version)
			for round := 1; ; round++ {
				rep, err := netview.Take(ctx, netSource, g)
				if err != nil {
					if ctx.Err() != nil {
						return nil // interrupted: a clean stop
					}
					return err
				}
				if asJSON {
					if watch {
						err = json.NewEncoder(a.stdout).Encode(rep)
					} else {
						err = writeJSON(a.stdout, rep)
					}
					if err != nil {
						return err
					}
				} else {
					if round > 1 {
						fmt.Fprintln(a.stdout)
					}
					printNet(a, rep)
				}
				if !watch || (netMaxRounds > 0 && round >= netMaxRounds) {
					return nil
				}
				if !netWait(ctx, netInterval) {
					return nil
				}
			}
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON (with --watch, one line per round)")
	cmd.Flags().BoolVar(&watch, "watch", false, "repeat every 2 seconds until interrupted")
	return cmd
}

func printNet(a *app, rep netview.Report) {
	w := a.stdout
	if len(rep.Rows) == 0 {
		fmt.Fprintln(w, "No connections were found.")
	}
	var last string
	for i, r := range rep.Rows {
		key := r.App + "\x00" + r.BundleID
		if i == 0 || key != last {
			n := 0
			for _, o := range rep.Rows[i:] {
				if o.App+"\x00"+o.BundleID != key {
					break
				}
				n++
			}
			if i > 0 {
				fmt.Fprintln(w)
			}
			fmt.Fprintf(w, "%s (%s)\n", visible(r.App), plural(n, "connection"))
			last = key
		}
		host := "no name"
		if r.Host != "" {
			host = visible(r.Host)
		}
		country := ""
		if r.Country != "" {
			country = r.Country
			if r.CountryName != "" {
				country += " " + visible(r.CountryName)
			}
		}
		port := fmt.Sprintf("%d", r.Port)
		if r.Service != "" {
			port += " " + r.Service
		}
		printLine(w, "  %-8s  %-39s  %-22s  %-18s  %-3s %-9s  %s", host, r.IP, country, port, r.Proto, r.Direction, r.State)
	}
	if rep.Unread == 1 {
		fmt.Fprintln(w, "\n1 process could not be read, so its sockets are not listed.")
	} else if rep.Unread > 1 {
		fmt.Fprintf(w, "\n%d processes could not be read, so their sockets are not listed.\n", rep.Unread)
	}
	if rep.Partial > 0 {
		fmt.Fprintf(w, "\n%s more open files than are read, so some of their connections may be missing.\n",
			map[bool]string{true: "1 process has", false: fmt.Sprintf("%d processes have", rep.Partial)}[rep.Partial == 1])
	} else if rep.Truncated {
		fmt.Fprintln(w, "\nThe list stopped at its limit, so some connections are missing.")
	}
	fmt.Fprintln(w)
	for _, n := range rep.Notes {
		fmt.Fprintln(w, visible(n))
	}
}
