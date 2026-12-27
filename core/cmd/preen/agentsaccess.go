package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/agentcheck"
	"github.com/iRavenIO/preen/core/paths"
)

var permWords = map[string]string{
	agentcheck.PermCommands: "Runs commands without asking",
	agentcheck.PermEdits:    "Edits files without asking",
	agentcheck.PermNetwork:  "Reaches the network without asking",
	agentcheck.PermSandbox:  "Leaves its sandbox or has none",
}

func newAgentsAccessCmd(a *app) *cobra.Command {
	var asJSON bool
	var dirs []string
	cmd := &cobra.Command{
		Use:   "access",
		Short: "List what each coding agent may do. Changes nothing",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, _, access, counts, err := a.checkAgents(dirs, true)
			if err != nil {
				return err
			}
			if asJSON {
				enc := json.NewEncoder(a.stdout)
				enc.SetEscapeHTML(false)
				enc.SetIndent("", "  ")
				if err := enc.Encode(struct {
					Agents    []agentcheck.Access `json:"agents"`
					Truncated bool                `json:"truncated"`
					Cancelled bool                `json:"cancelled"`
					Notes     []string            `json:"notes,omitempty"`
				}{access, counts.Truncated, counts.Cancelled, counts.Notes}); err != nil {
					return &exitCode{exitError, err}
				}
			} else {
				home, err := paths.Expand("~")
				if err != nil {
					return &exitCode{exitError, err}
				}
				printAccess(a.stdout, home, access)
				if counts.Truncated || counts.Cancelled {
					fmt.Fprintln(a.stdout, "Not every file was checked, so this list may be short.")
				}
				for _, n := range counts.Notes {
					fmt.Fprintln(a.stdout, visible(n))
				}
			}
			if counts.Cancelled {
				return &exitCode{exitError, nil}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the result as JSON")
	cmd.Flags().StringArrayVar(&dirs, "project", nil, "also check this project folder (can be given more than once)")
	return cmd
}

// printAccess writes one block for each agent.
func printAccess(w io.Writer, home string, access []agentcheck.Access) {
	// The paths of the list are masked, so the home is compared in that form.
	masked, _ := agentcheck.MaskSecrets(home, true)
	short := func(p string) string {
		if rest, ok := strings.CutPrefix(p, masked+"/"); ok {
			p = "~/" + rest
		}
		return visible(p)
	}
	found := func(r *agentcheck.FindingRef) string {
		if r == nil {
			return ""
		}
		return fmt.Sprintf(" [finding %s, %s]", visible(r.ID), visible(r.Level))
	}
	if len(access) == 0 {
		fmt.Fprintln(w, "No agent settings were found.")
	}
	for _, a := range access {
		fmt.Fprintln(w, visible(a.Agent))
		for _, f := range a.Permissions {
			where := ""
			switch {
			case f.Default:
				where = " (default)"
			case f.Profile != "":
				where = fmt.Sprintf(" (%s, profile %s)", short(f.File), visible(f.Profile))
			case f.File != "":
				where = fmt.Sprintf(" (%s)", short(f.File))
			}
			fmt.Fprintf(w, "  %s: %s%s%s\n", permWords[f.Permission], f.Answer, where, found(f.Finding))
		}
		for _, n := range a.Settings {
			if n.Allow+n.Ask+n.Deny > 0 {
				fmt.Fprintf(w, "  Entries: %d allow, %d ask, %d deny (%s)\n", n.Allow, n.Ask, n.Deny, short(n.File))
			}
			if n.Trusted > 0 {
				fmt.Fprintf(w, "  Trusted projects: %d (%s)\n", n.Trusted, short(n.File))
			}
			if n.SkipsWarning {
				fmt.Fprintf(w, "  Skips the warning of the mode with no questions (%s)\n", short(n.File))
			}
		}
		for _, s := range a.Servers {
			uses := "program unknown"
			switch {
			case s.Program != "":
				uses = "runs " + visible(s.Program)
			case s.Host != "":
				uses = "reaches " + visible(s.Host)
			}
			off := ""
			if s.Off {
				off = ", switched off"
			}
			fmt.Fprintf(w, "  Tool server %s: %s%s (%s, %s)%s\n", visible(s.Name), uses, off, s.Scope, short(s.File), found(s.Finding))
		}
		for _, h := range a.Hooks {
			count := fmt.Sprint(h.Count)
			if len(h.Events) > 0 {
				count += " on " + visible(strings.Join(h.Events, ", "))
			}
			if h.Unknown {
				count += ", and others that could not be read"
			}
			fmt.Fprintf(w, "  Hooks: %s (%s)%s\n", count, short(h.File), found(h.Finding))
		}
		for _, p := range a.NotRead {
			fmt.Fprintf(w, "  Not read in full: %s\n", short(p))
		}
		if a.Cut {
			fmt.Fprintln(w, "  There is more than this list holds.")
		}
	}
}
