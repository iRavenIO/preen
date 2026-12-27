package main

// The cut of the network of one session of an AI agent from the command line.
// The root helper keeps the cut, and it takes requests from Preen's app only,
// so the command line has no way to it yet and says so. Cut asks at a
// terminal, and no flag stands for the answer.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/agentlog/control"
)

// cutSession is one cut as the helper tells it.
type cutSession struct {
	Agent    string    `json:"agent"`
	Session  string    `json:"session"`
	Since    time.Time `json:"since"`
	Programs int       `json:"programs"`
}

// cutHelper is the helper as these commands use it.
type cutHelper interface {
	Cuts(ctx context.Context) (filter bool, list []cutSession, err error)
	Cut(ctx context.Context, agent, session string, list []control.Member) (held, refused int, err error)
	Uncut(ctx context.Context, agent, session string) error
}

var errNoCutHelper = errors.New("cutting the network goes through Preen's root helper, which only the app can reach. " +
	"In Preen, open Agents, choose the running session, then More and \"Cut Its Network\"; \"Give Its Network Back\" undoes it")

// agentCutHelper gives the helper. Tests replace it.
var agentCutHelper = func() (cutHelper, error) { return nil, errNoCutHelper }

func newAgentsCutCmds(a *app) []*cobra.Command {
	var out []*cobra.Command
	for _, v := range []struct{ action, short string }{
		{"cut", "Cut the network of one session of an AI agent and of every program it started"},
		{"uncut", "Give a session its network back"},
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
				return a.agentCut(action, args[0], agent, asJSON)
			},
		}
		cmd.Flags().StringVar(&agent, "agent", "", "the agent, by short id or name, when two have a session of this id")
		cmd.Flags().BoolVar(&asJSON, "json", false, "the result as one JSON object")
		out = append(out, cmd)
	}
	var asJSON bool
	list := &cobra.Command{
		Use:   "cuts",
		Short: "List the sessions whose network is cut",
		Args:  noArgs,
		RunE:  func(cmd *cobra.Command, args []string) error { return a.agentCuts(asJSON) },
	}
	list.Flags().BoolVar(&asJSON, "json", false, "one JSON object per line")
	return append(out, list)
}

func (a *app) agentCuts(asJSON bool) error {
	h, err := agentCutHelper()
	if err != nil {
		return &exitCode{exitError, err}
	}
	filter, list, err := h.Cuts(a.context())
	if err != nil {
		return &exitCode{exitError, err}
	}
	if asJSON {
		for _, c := range list {
			if err := writeAgentJSON(a.stdout, c); err != nil {
				return err
			}
		}
		return nil
	}
	if !filter {
		fmt.Fprintln(a.stdout, "The network filter is not running: nothing is blocked now.")
	}
	if len(list) == 0 {
		fmt.Fprintln(a.stdout, "No session has its network cut.")
	}
	for _, c := range list {
		fmt.Fprintf(a.stdout, "%s  %s  cut since %s, %d programs\n", visible(c.Agent), visible(c.Session),
			c.Since.Local().Format("2006-01-02 15:04"), c.Programs)
	}
	return nil
}

func (a *app) agentCut(action, session, agent string, asJSON bool) error {
	// Before anything is read: the yes can only come from a terminal.
	if action == "cut" && !a.isTerminal(a.stdin) {
		return usageErr("cut asks at a terminal before it acts, and no flag stands for the answer; nothing was touched")
	}
	if agent != "" {
		name, err := agentNamed(agent)
		if err != nil {
			return err
		}
		agent = name
	}
	h, err := agentCutHelper()
	if err != nil {
		return &exitCode{exitError, err}
	}
	st, err := a.openAgentLog(action == "cut")
	if err != nil {
		return err
	}
	if action == "cut" {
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
	ctx := a.context()
	r := control.Result{Action: action, State: action, Programs: []control.Program{}}
	if action == "uncut" {
		if err := h.Uncut(ctx, agent, session); err != nil {
			return &exitCode{exitError, err}
		}
		return a.cutResult(r, asJSON)
	}
	k := control.Key{Agent: agent, Session: session}
	list, left, reason, sessions := c.Living(ctx, k)
	if reason == "" && len(list) == 0 {
		reason = control.ReasonNotRunning
	}
	if reason != "" {
		r.State, r.Reason, r.Sessions = control.StateRefused, reason, sessions
		return a.controlResult(r, asJSON)
	}
	fmt.Fprintf(a.stderr, "Preen will cut the network of %d programs of session %s and of what they start.\n", len(list), visible(session))
	fmt.Fprintln(a.stderr, controlLoose)
	if !a.ask("Type yes to cut their network: ", "yes") {
		fmt.Fprintln(a.stderr, "Nothing was touched.")
		return &exitCode{exitDeclined, nil}
	}
	// The programs are read again: the yes may have taken long.
	if list, left, reason, _ = c.Living(ctx, k); reason != "" || len(list) == 0 {
		r.State, r.Reason = control.StateRefused, control.ReasonChanged
		return a.controlResult(r, asJSON)
	}
	held, refused, err := h.Cut(ctx, agent, session, list)
	if err != nil {
		return &exitCode{exitError, err}
	}
	r.Counts = control.Counts{Planned: len(list), Cut: held, Spared: left, Failed: refused}
	switch {
	case held == 0 && refused > 0:
		fmt.Fprintln(a.stderr, "The helper refused every program, so the network was not cut.")
		return &exitCode{exitError, nil}
	case held == 0:
		r.State, r.Reason = control.StateRefused, control.ReasonNotRunning
	case refused > 0:
		r.State = control.StatePartly
	}
	return a.cutResult(r, asJSON)
}

func (a *app) cutResult(r control.Result, asJSON bool) error {
	if r.State == control.StateRefused || asJSON {
		return a.controlResult(r, asJSON)
	}
	if r.Action == "uncut" {
		fmt.Fprintln(a.stdout, "The session has its network back.")
		return nil
	}
	fmt.Fprintf(a.stdout, "%s: network cut for %d programs, left alone %d, refused %d\n", r.State, r.Counts.Cut, r.Counts.Spared, r.Counts.Failed)
	if r.Counts.Failed > 0 {
		return &exitCode{exitError, nil}
	}
	return nil
}
