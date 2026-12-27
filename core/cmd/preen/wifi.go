package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/wifi"
)

func init() { commands = append(commands, wifiCommand) }

// wifiCommand lists the remembered networks. It forgets nothing: that needs the
// helper and the proof of the person, which the window has.
func wifiCommand(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "wifi",
		Short: "List the Wi-Fi networks this Mac remembers",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			device, err := wifi.Device(ctx)
			if errors.Is(err, wifi.ErrNoWifi) {
				fmt.Fprintln(a.stdout, "This Mac has no Wi-Fi.")
				return nil
			}
			if err != nil {
				return fmt.Errorf("the Wi-Fi networks could not be read: %w", err)
			}
			names, err := wifi.List(ctx, device)
			if err != nil {
				return fmt.Errorf("the Wi-Fi networks could not be read: %w", err)
			}
			current, known := wifi.Current(ctx, device)
			for _, n := range names {
				line := wifi.Shown(n)
				if known && n == current {
					line += "  (in use)"
				}
				fmt.Fprintln(a.stdout, line)
			}
			fmt.Fprintln(a.stdout, "Forget networks in the window.")
			return nil
		},
	}
}
