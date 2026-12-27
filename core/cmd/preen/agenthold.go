package main

// The files a session of an AI agent made, from the command line: listed, and
// with --apply held in Preen's quarantine. The yes is the number of files,
// typed at a terminal, and no flag stands for it.

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/runlock"
	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/agentlog/control"
	"github.com/iRavenIO/preen/core/agentlog/hold"
	"github.com/iRavenIO/preen/core/agentlog/store"
	"github.com/iRavenIO/preen/core/protect/act"
)

var holdWords = map[string]string{
	string(act.ReasonGone):        "it is gone",
	string(act.ReasonFolder):      "a folder",
	string(act.ReasonLink):        "a link is in its path",
	string(act.ReasonHardLink):    "it has a second name",
	string(act.ReasonNotFile):     "not a plain file",
	string(act.ReasonProtected):   "a place Preen never touches",
	string(act.ReasonSystem):      "a place of the system",
	string(act.ReasonOutside):     "outside your home folder",
	string(act.ReasonOtherVolume): "on another volume",
	string(act.ReasonOtherOwner):  "another user owns it",
	string(act.ReasonBadPath):     "its path cannot be used",
	hold.ReasonMasked:             "its path is masked or cut in the log",
	hold.ReasonNoFolder:           "the folder of its path is not known",
	hold.ReasonBefore:             "it was there before",
	hold.ReasonChanged:            "changed since the session wrote it",
	hold.ReasonOtherSession:       "another session wrote it too",
}

func newAgentsHoldCmd(a *app) *cobra.Command {
	var agent string
	var asJSON, apply, allMade bool
	cmd := &cobra.Command{
		Use:   "hold <session>",
		Short: "List the files a session of an AI agent made, and hold them in the quarantine",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 || args[0] == "" {
				return usageErr("%q takes one session id", cmd.CommandPath())
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.agentHold(args[0], agent, asJSON, apply, allMade)
		},
	}
	cmd.Flags().StringVar(&agent, "agent", "", "the agent, by short id or name, when two have a session of this id")
	cmd.Flags().BoolVar(&asJSON, "json", false, "the result as one JSON object")
	cmd.Flags().BoolVar(&apply, "apply", false, "move the ticked files into the quarantine; without it nothing changes")
	cmd.Flags().BoolVar(&allMade, "all-made", false, "take every file the agent made, not only those that can start")
	return cmd
}

func (a *app) agentHold(session, agent string, asJSON, apply, allMade bool) error {
	// Before anything is read: the yes can only come from a terminal.
	if apply && !a.isTerminal(a.stdin) {
		return usageErr("hold --apply asks at a terminal before it moves a file, and no flag stands for the answer; nothing was touched")
	}
	if agent != "" {
		name, err := agentNamed(agent)
		if err != nil {
			return err
		}
		agent = name
	}
	st, err := a.openAgentLog(true)
	if err != nil {
		return err
	}
	if err := a.collectAgentLogAs(st, asJSON); err != nil {
		return err
	}
	c := &control.Controller{Store: st, Sys: agentControlSystem()}
	if agent == "" {
		if agent, err = a.controlAgent(st, c, session); err != nil {
			return err
		}
	}
	home, err := agentLogHome()
	if err != nil {
		return &exitCode{exitError, err}
	}
	ctx := a.context()
	living := c.Plan(ctx, control.ActionPause, control.Key{Agent: agent, Session: session})
	running := living.Counts.Planned > 0 || living.Reason == control.ReasonShared
	p, err := hold.List(ctx, st, store.SessionKey{Agent: agent, Session: session}, home, running)
	if err != nil {
		return agentLogErr(err)
	}
	var ids []string
	for _, f := range p.Files {
		if f.Can && (f.Tick || allMade && f.State == hold.StateMade) {
			ids = append(ids, f.ID)
		}
	}
	more := len(ids) > act.MaxHold
	ids = ids[:min(len(ids), act.MaxHold)]

	if !apply {
		if asJSON {
			return writeAgentJSON(a.stdout, struct {
				Agent   string      `json:"agent"`
				Session string      `json:"session"`
				Running bool        `json:"running"`
				Cut     bool        `json:"cut"`
				Files   []hold.File `json:"files"`
			}{agent, session, running, p.Cut, append([]hold.File{}, p.Files...)})
		}
		printHoldFiles(a.stdout, p, ids)
		if more {
			fmt.Fprintf(a.stdout, "Only %d files are held at once. Run the command again for the rest.\n", act.MaxHold)
		}
		fmt.Fprintf(a.stdout, "Dry run. Nothing was changed. --apply would move %d files.\n", len(ids))
		return nil
	}
	printHoldFiles(a.stderr, p, ids)
	if len(ids) == 0 {
		fmt.Fprintln(a.stderr, "Nothing is ticked, so nothing was touched.")
		if asJSON {
			return writeAgentJSON(a.stdout, hold.Result{})
		}
		return nil
	}
	if more {
		fmt.Fprintf(a.stderr, "Only %d files are held at once. Run the command again for the rest.\n", act.MaxHold)
	}
	if running {
		fmt.Fprintf(a.stderr, "The session is running, so the agent can make the files again. To pause it first: preen agents pause %s\n", visible(session))
	}
	if !a.ask(fmt.Sprintf("Type the number of files (%d) to move them to the quarantine: ", len(ids)), strconv.Itoa(len(ids))) {
		fmt.Fprintln(a.stderr, "Nothing was touched.")
		return &exitCode{exitDeclined, nil}
	}
	log, err := openRunLog()
	if err != nil {
		return &exitCode{exitError, errors.New("the run log could not be opened, so nothing was moved")}
	}
	dir, err := paths.Expand("~/Library/Application Support/preen")
	if err != nil {
		return &exitCode{exitError, err}
	}
	// Not beside an update of an app.
	unlock, err := runlock.Take(dir, false)
	if err != nil {
		return &exitCode{exitError, err}
	}
	defer unlock()
	res, err := hold.Hold(ctx, p, ids, hold.Options{Apply: true, Log: log})
	if err != nil {
		return agentLogErr(err)
	}
	var failed error
	if len(res.Failed) > 0 {
		failed = &exitCode{exitError, nil}
	}
	if asJSON {
		if err := writeAgentJSON(a.stdout, res); err != nil {
			return err
		}
		return failed
	}
	for _, m := range res.Moved {
		fmt.Fprintf(a.stdout, "%s  %s  %s\n", m.Quarantine, visible(m.Path), visible(m.Line))
	}
	for _, f := range res.Failed {
		fmt.Fprintf(a.stdout, "not moved  %s  %s\n", f.ID, visible(f.Line))
	}
	fmt.Fprintf(a.stdout, "Moved %d files, %d not. To put one back: preen protect restore <id> --apply\n", len(res.Moved), len(res.Failed))
	if res.LoadedMaybe {
		fmt.Fprintln(a.stdout, "A startup item was held. What it started keeps running until you log in again.")
	}
	return failed
}

// printHoldFiles lists the files. A box is ticked for exactly the files in
// ids, which are the ones that move.
func printHoldFiles(w io.Writer, p *hold.Plan, ids []string) {
	if len(p.Files) == 0 {
		fmt.Fprintln(w, "This session wrote no file that the log knows.")
		return
	}
	for _, f := range p.Files {
		box := "   "
		switch {
		case slices.Contains(ids, f.ID):
			box = "[x]"
		case f.Can:
			box = "[ ]"
		}
		line := fmt.Sprintf("%s %-7s %-7s %9s  %s", box, f.State, f.Kind, formatSize(f.Size), visible(f.Path))
		if words := holdWords[f.Why]; words != "" && f.Why != f.State {
			line += "  (" + words + ")"
		}
		fmt.Fprintln(w, line)
	}
	if p.Cut {
		fmt.Fprintln(w, "There are more files than are listed.")
	}
}
