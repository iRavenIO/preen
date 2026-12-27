package main

// Pause, Continue and Stop of one session of an AI agent from the command
// line. Pause and Stop ask at a terminal, and no flag stands for the answer.

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/agentlog/control"
	"github.com/iRavenIO/preen/core/agentlog/store"
)

// agentControlSystem is what the control reads of the Mac. Tests replace it.
var agentControlSystem = control.Mac

// controlLoose is said before the question: the command line watched nothing
// before it was run.
const controlLoose = "Programs that cut themselves loose from the agent earlier are not known to this command."

var controlWords = map[string]string{
	control.ReasonOff:        "the agent log is off, so Preen does not know the programs",
	control.ReasonNotRunning: "no program of this session is running or paused",
	control.ReasonShared:     "more than one session fits, so nothing was touched",
	control.ReasonUnknown:    "the session is not known, or what it needs could not be read",
	control.ReasonBusy:       "another Preen is at work, try again",
	control.ReasonChanged:    "the programs are not the ones that were listed, so nothing was touched",
	control.SparedPreen:      "Preen itself, or a program that runs it",
	control.SparedApp:        "an app, or a program it started",
	control.SparedTerminal:   "tmux, screen or zellij, or what runs in it",
	control.SparedOtherUser:  "a program of another user",
}

func newAgentsControlCmds(a *app) []*cobra.Command {
	var out []*cobra.Command
	for _, v := range []struct{ action, short string }{
		{control.ActionPause, "Freeze one session of an AI agent with every program it started"},
		{control.ActionContinue, "Let a paused session go on"},
		{control.ActionStop, "End one session of an AI agent with every program it started"},
	} {
		var agent string
		var asJSON bool
		action := v.action
		cmd := &cobra.Command{
			Use:   action + " <session>",
			Short: v.short,
			Args: func(cmd *cobra.Command, args []string) error {
				if len(args) != 1 || args[0] == "" {
					return usageErr("%q takes one session id", cmd.CommandPath())
				}
				return nil
			},
			RunE: func(cmd *cobra.Command, args []string) error {
				return a.agentControl(action, args[0], agent, asJSON)
			},
		}
		cmd.Flags().StringVar(&agent, "agent", "", "the agent, by short id or name, when two have a session of this id")
		cmd.Flags().BoolVar(&asJSON, "json", false, "the result as one JSON object")
		out = append(out, cmd)
	}
	var asJSON bool
	held := &cobra.Command{
		Use:   "held",
		Short: "List the sessions that Preen paused",
		Args:  noArgs,
		RunE:  func(cmd *cobra.Command, args []string) error { return a.agentHeld(asJSON) },
	}
	held.Flags().BoolVar(&asJSON, "json", false, "one JSON object per line")
	return append(append(out, held, newAgentsHoldCmd(a)), newAgentsCutCmds(a)...)
}

func (a *app) agentHeld(asJSON bool) error {
	st, err := a.openAgentLog(false)
	if err != nil {
		return err
	}
	got, err := (&control.Controller{Store: st, Sys: agentControlSystem()}).Held()
	if err != nil {
		return agentLogErr(err)
	}
	if asJSON {
		for _, h := range got {
			if err := writeAgentJSON(a.stdout, h); err != nil {
				return err
			}
		}
		return nil
	}
	if len(got) == 0 {
		fmt.Fprintln(a.stdout, "No session is paused.")
	}
	for _, h := range got {
		fmt.Fprintf(a.stdout, "%s  %s  paused since %s, %d programs\n", visible(h.Agent), visible(h.Session),
			h.Since.Local().Format("2006-01-02 15:04"), h.Alive)
	}
	return nil
}

// controlAgent says which agent the session is of: what is paused is known
// without the log.
func (a *app) controlAgent(st *store.Store, c *control.Controller, session string) (string, error) {
	held, _ := c.Held()
	var found []string
	for _, h := range held {
		if h.Session == session {
			found = append(found, h.Agent)
		}
	}
	if len(found) == 0 {
		var err error
		if found, err = st.AgentsWith(a.context(), session); err != nil {
			return "", agentLogErr(err)
		}
	}
	slices.Sort(found)
	switch found = slices.Compact(found); len(found) {
	case 0:
		return "", agentLogErr(store.ErrNoSession)
	case 1:
		return found[0], nil
	}
	for i := range found {
		found[i] = agentShort(found[i])
	}
	return "", usageErr("more than one agent has this session; name one with --agent: %s", visible(strings.Join(found, ", ")))
}

func (a *app) agentControl(action, session, agent string, asJSON bool) error {
	// Before anything is read: the yes can only come from a terminal.
	if action != control.ActionContinue && !a.isTerminal(a.stdin) {
		return usageErr("%s asks at a terminal before it acts, and no flag stands for the answer; nothing was touched", action)
	}
	if agent != "" {
		name, err := agentNamed(agent)
		if err != nil {
			return err
		}
		agent = name
	}
	st, err := a.openAgentLog(action != control.ActionContinue)
	if err != nil {
		return err
	}
	if action != control.ActionContinue {
		if err := a.collectAgentLogAs(st, asJSON); err != nil {
			return err
		}
	}
	c := &control.Controller{Store: st, Sys: agentControlSystem()}
	if agent == "" {
		if agent, err = a.controlAgent(st, c, session); err != nil {
			return err
		}
	}
	k := control.Key{Agent: agent, Session: session}
	ctx := a.context()
	var r control.Result
	switch action {
	case control.ActionContinue:
		r = c.Continue(ctx, k)
	default:
		plan := c.Plan(ctx, action, k)
		if plan.Reason == "" && plan.Counts.Planned == 0 && plan.Counts.Spared > 0 {
			printControlPrograms(a.stderr, plan)
			fmt.Fprintln(a.stderr, "Preen leaves these programs alone, so nothing was touched.")
			return &exitCode{exitError, nil}
		}
		if plan.Reason != "" || plan.Counts.Planned == 0 {
			if plan.Reason == "" {
				plan.State, plan.Reason = control.StateRefused, control.ReasonNotRunning
			}
			return a.controlResult(plan, asJSON)
		}
		verb, want, question := "pause", "yes", "Type yes to pause them: "
		if action == control.ActionStop {
			verb, want = "end", strconv.Itoa(plan.Counts.Planned)
			question = fmt.Sprintf("Type the number of programs (%s) to end them. This cannot be undone: ", want)
		}
		fmt.Fprintf(a.stderr, "Preen will %s %d programs of session %s:\n", verb, plan.Counts.Planned, visible(session))
		printControlPrograms(a.stderr, plan)
		// The programs are read again when they are acted on.
		if action == control.ActionPause {
			fmt.Fprintln(a.stderr, "Programs the session starts before it is held are paused too.")
		} else {
			fmt.Fprintln(a.stderr, "Programs the session starts until then are ended too.")
		}
		fmt.Fprintln(a.stderr, controlLoose)
		if !a.ask(question, want) {
			fmt.Fprintln(a.stderr, "Nothing was touched.")
			return &exitCode{exitDeclined, nil}
		}
		if action == control.ActionPause {
			r = c.Pause(ctx, k)
		} else {
			r = c.Stop(ctx, k)
		}
	}
	return a.controlResult(r, asJSON)
}

func printControlPrograms(w io.Writer, r control.Result) {
	for _, p := range r.Programs {
		line := fmt.Sprintf("  %-7d %s  %s", p.PID, visible(p.Name), strings.ReplaceAll(p.Outcome, "_", " "))
		if p.Outcome == control.OutcomeWill {
			line = fmt.Sprintf("  %-7d %s", p.PID, visible(p.Name))
		}
		if p.Reason != "" {
			if words := controlWords[p.Reason]; words != "" {
				line += ": " + words
			} else {
				line += ": not the program that was listed"
			}
		}
		fmt.Fprintln(w, line)
	}
}

func (a *app) controlResult(r control.Result, asJSON bool) error {
	var failed error
	if r.State == control.StateRefused || r.Counts.Failed > 0 || r.Counts.Still > 0 {
		failed = &exitCode{exitError, nil}
	}
	if asJSON {
		if err := writeAgentJSON(a.stdout, r); err != nil {
			return err
		}
		return failed
	}
	if r.Damaged {
		fmt.Fprintln(a.stdout, "The note of paused programs was damaged and was not used.")
	}
	if r.State == control.StateRefused {
		words := controlWords[r.Reason]
		if len(r.Sessions) > 0 {
			words += " (" + visible(strings.Join(r.Sessions, ", ")) + ")"
		}
		return &exitCode{exitError, errors.New(words)}
	}
	c := r.Counts
	fmt.Fprintf(a.stdout, "%s: paused %d, continued %d, ended %d, forced %d, still there %d, gone %d, left alone %d, failed %d\n",
		r.State, c.Paused, c.Continued, c.Ended, c.Forced, c.Still, c.Gone, c.Spared, c.Failed)
	printControlPrograms(a.stdout, r)
	if r.NeedsFg {
		fmt.Fprintln(a.stdout, "Type fg in its terminal to go on.")
	}
	if r.Incomplete {
		fmt.Fprintln(a.stdout, "New programs still came when the time ran out. Run the command again.")
	}
	return failed
}
