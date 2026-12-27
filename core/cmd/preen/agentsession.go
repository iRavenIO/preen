package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/agentlog/price"
	"github.com/iRavenIO/preen/core/agentlog/store"
)

// preen agents session: one session of an agent with its helpers. All text of
// it is data from outside and is printed through plain.

// maxSessionSteps is the most steps the command prints.
const maxSessionSteps = 1000

func newAgentsSessionCmd(a *app) *cobra.Command {
	var agent string
	var asJSON, files, programs bool
	var steps int
	cmd := &cobra.Command{
		Use:   "session <id>",
		Short: "Show one session of an AI agent: its figures, requests and last steps",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return usageErr("%q takes one session id", cmd.CommandPath())
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if files && programs {
				return usageErr("--files and --programs are two views; take one")
			}
			return a.agentSession(args[0], agent, steps, asJSON, files, programs)
		},
	}
	f := cmd.Flags()
	f.StringVar(&agent, "agent", "", "the agent, by short id or name, when two have a session of this id")
	f.BoolVar(&asJSON, "json", false, "one JSON object per line")
	f.IntVar(&steps, "steps", 20, "how many of the last steps to show")
	f.BoolVar(&files, "files", false, "show the files it read and changed, in place of requests and steps")
	f.BoolVar(&programs, "programs", false, "show the programs it really started, in place of requests and steps")
	return cmd
}

func (a *app) agentSession(session, agent string, steps int, asJSON, files, programs bool) error {
	if steps < 0 || steps > maxSessionSteps {
		return usageErr("--steps is 0 to %d", maxSessionSteps)
	}
	if session == "" {
		return usageErr("the session id is empty")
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
	ctx := a.context()
	if agent == "" {
		found, err := st.AgentsWith(ctx, session)
		switch {
		case err != nil:
			return agentLogErr(err)
		case len(found) == 0:
			return agentLogErr(store.ErrNoSession)
		case len(found) > 1:
			for i := range found {
				found[i] = agentShort(found[i])
			}
			return usageErr("more than one agent has this session; name one with --agent: %s", visible(strings.Join(found, ", ")))
		}
		agent = found[0]
	}
	key := store.SessionKey{Agent: agent, Session: session}
	if files {
		return a.agentSessionFiles(st, key, asJSON)
	}
	if programs {
		return a.agentSessionPrograms(st, key, asJSON)
	}
	o, err := st.Overview(ctx, key, store.Span{})
	if err != nil {
		return agentLogErr(err)
	}
	var rows []store.Row
	page := store.Page{}
	for len(rows) < steps {
		page.Size = min(steps-len(rows), store.MaxPage)
		got, err := st.Steps(ctx, key, store.StepFilter{Helpers: true}, page)
		if err != nil {
			if errors.Is(err, store.ErrNoSession) {
				err = errors.New("the agent log was cleared")
			}
			return agentLogErr(err)
		}
		rows = append(rows, got.Steps...)
		if got.Next == "" {
			break
		}
		page.Token = got.Next
	}
	slices.Reverse(rows)
	if asJSON {
		if err := writeAgentJSON(a.stdout, struct {
			store.Overview
			Requests     []store.Request `json:"requests"`
			PricesReadOn string          `json:"prices_read_on"`
		}{o, o.Requests, price.ReadOn}); err != nil {
			return err
		}
		for _, r := range rows {
			if err := writeAgentJSON(a.stdout, r); err != nil {
				return err
			}
		}
		return nil
	}
	printAgentSession(a.stdout, o, rows)
	return nil
}

// agentSessionFiles prints one line for each file, or one JSON object.
func (a *app) agentSessionFiles(st *store.Store, key store.SessionKey, asJSON bool) error {
	got, err := st.Files(a.context(), key, store.Span{})
	if err != nil {
		return agentLogErr(err)
	}
	for _, f := range got.Files {
		if asJSON {
			if err := writeAgentJSON(a.stdout, f); err != nil {
				return err
			}
			continue
		}
		path := visible(f.Path)
		if f.Outside {
			path += " (outside the project)"
		}
		atLeast := ""
		if f.AtLeast {
			atLeast = "at least "
		}
		fmt.Fprintf(a.stdout, "%s  %d reads, %d changes, %d failed, %s+%d -%d\n",
			path, f.Reads, f.Changes, f.Failed, atLeast, f.Added, f.Removed)
	}
	if asJSON {
		return writeAgentJSON(a.stdout, struct {
			Cut        bool `json:"cut"`
			HelpersCut bool `json:"helpers_cut"`
		}{got.Cut, got.HelpersCut})
	}
	if got.Cut {
		fmt.Fprintf(a.stdout, "There are more than %d files; the others are left out.\n", store.MaxFiles)
	}
	if got.HelpersCut {
		fmt.Fprintf(a.stdout, "There are more than %d helpers; the others are left out.\n", store.MaxHelpers)
	}
	return nil
}

// agentSessionPrograms prints the tree of programs, or one JSON object for
// each program and a last one for the hosts and what is missing. The command
// watches nothing: it shows what the window's watch stored, so it cannot say
// which of them still run.
func (a *app) agentSessionPrograms(st *store.Store, key store.SessionKey, asJSON bool) error {
	got, err := st.Programs(a.context(), key, store.Span{}, nil)
	if err != nil {
		return agentLogErr(err)
	}
	if asJSON {
		for _, p := range got.Programs {
			if err := writeAgentJSON(a.stdout, p); err != nil {
				return err
			}
		}
		return writeAgentJSON(a.stdout, struct {
			Hosts   []store.HostSum `json:"hosts"`
			Since   time.Time       `json:"since,omitzero"`
			LeftOut int             `json:"left_out,omitempty"`
			Cut     bool            `json:"cut,omitempty"`
			Source  string          `json:"source"`
		}{append([]store.HostSum{}, got.Hosts...), got.Since, got.LeftOut, got.Cut, "list"})
	}
	printPrograms(a.stdout, got)
	return nil
}

func hostText(h store.Host) string {
	name := h.Host
	if name == "" {
		name = h.Address
	}
	return fmt.Sprintf("%s port %d %s", visible(name), h.Port, visible(h.Proto))
}

func printPrograms(w io.Writer, got store.Programs) {
	if len(got.Programs) == 0 {
		fmt.Fprintln(w, "No programs were recorded for this session.")
	}
	shown := map[string]bool{}
	children := map[string][]store.Program{}
	for _, p := range got.Programs {
		shown[p.ID] = true
	}
	for _, p := range got.Programs {
		up := p.Parent
		if !shown[up] {
			up = ""
		}
		children[up] = append(children[up], p)
	}
	var walk func(up, indent string)
	walk = func(up, indent string) {
		for _, p := range children[up] {
			line := fmt.Sprintf("%s%s  %s %d", indent, agentTime(p.Start), visible(p.Name), p.PID)
			if p.Args != "" {
				line += "  " + visible(p.Args)
			}
			switch {
			case p.Running:
				line += "  (running)"
			case p.EndUnknown:
				line += "  (end not recorded)"
			}
			if len(p.Shared) > 0 {
				line += "  (one of the sessions " + visible(strings.Join(p.Shared, ", ")) + ")"
			}
			if p.Unlogged {
				line += "  not in the agent's own log"
			}
			fmt.Fprintln(w, line)
			for _, h := range p.Hosts {
				fmt.Fprintf(w, "%s    to %s\n", indent, hostText(h))
			}
			if p.MoreHosts > 0 {
				fmt.Fprintf(w, "%s    and %d more hosts\n", indent, p.MoreHosts)
			}
			walk(p.ID, indent+"  ")
		}
	}
	walk("", "")
	if !got.Since.IsZero() {
		fmt.Fprintf(w, "Programs are watched since %s; earlier ones are missing.\n", agentTime(got.Since))
	}
	if got.LeftOut > 0 {
		fmt.Fprintf(w, "%d programs were not recorded, there were too many.\n", got.LeftOut)
	}
	if got.Cut {
		fmt.Fprintln(w, "There are more programs; the oldest are left out.")
	}
	fmt.Fprintln(w, "Programs that ran for less than 2 seconds can be missing.")
}

func printFigures(w io.Writer, head string, f store.Figures) {
	fmt.Fprintf(w, "%s: %d actions, %d failed, %d need a look (%d high), %s\n", head, f.Actions,
		f.Results[agentlog.ResultFailed], f.Marked, f.High, (time.Duration(f.Duration) * time.Millisecond).Round(time.Second))
	var kinds []string
	for k, n := range f.Kinds {
		kinds = append(kinds, fmt.Sprintf("%s %d", visible(string(k)), n))
	}
	slices.Sort(kinds)
	if len(kinds) > 0 {
		fmt.Fprintf(w, "  %s\n", strings.Join(kinds, ", "))
	}
	if !f.Tokens.Recorded {
		fmt.Fprintln(w, "  tokens not recorded")
		return
	}
	fmt.Fprintf(w, "  %d tokens (%d new input, %d from the cache, %d to the cache, %d output)",
		f.Tokens.Total(), f.Tokens.Input, f.Tokens.CacheRead, f.Tokens.CacheWrite, f.Tokens.Output)
	if f.Tokens.Calls > f.Tokens.Unpriced {
		fmt.Fprintf(w, ", $%.2f at API prices", f.Tokens.Cost)
	}
	fmt.Fprintln(w)
	for _, m := range f.Models {
		fmt.Fprintf(w, "  model %s: %d calls, %d tokens\n", visible(m.Model), m.Calls, m.Total())
	}
}

func printAgentSession(w io.Writer, o store.Overview, rows []store.Row) {
	fmt.Fprintf(w, "%s  %s  %s\n", visible(o.Agent), visible(o.Session), visible(o.Title))
	fmt.Fprintf(w, "project %s, version %s, %s\n", visible(o.Project), visible(o.Version), o.State)
	if o.Parent != "" {
		fmt.Fprintf(w, "helper of %s\n", visible(o.Parent))
	}
	fmt.Fprintf(w, "from %s to %s\n", agentTime(o.First), agentTime(o.Last))
	head := "figures"
	if o.Figures.Helpers > 0 {
		head = fmt.Sprintf("figures with %d helpers", o.Figures.Helpers)
	}
	printFigures(w, head, o.Figures)
	if o.Figures.Helpers > 0 {
		printFigures(w, "the session itself", o.Own)
	}
	if o.HelpersCut {
		fmt.Fprintf(w, "There are more than %d helpers; the others are left out.\n", store.MaxHelpers)
	}
	fmt.Fprintln(w, "requests:")
	for _, r := range o.Requests {
		text := r.Text
		if r.ID == "" {
			text = "(no request)"
		}
		fmt.Fprintf(w, "  %s  %s  (%d actions, %d failed, %d need a look, %d tokens)\n", agentTime(r.Start), visible(text),
			r.Actions, r.Failed, r.Marked, r.Tokens.Total())
	}
	if len(rows) > 0 {
		fmt.Fprintln(w, "last steps:")
	}
	for _, r := range rows {
		kind := r.Kind
		if r.Session != "" {
			kind += " (helper " + r.Session + ")"
		}
		mark := ""
		if len(r.Look) > 0 {
			mark = "! "
		}
		for _, m := range r.Look {
			if m.High {
				mark = "!! "
			}
		}
		fmt.Fprintf(w, "  %s%s  %s  %s  %s\n", mark, agentTime(r.Time), visible(kind), visible(r.Line), visible(r.Result))
		for _, m := range r.Look {
			fmt.Fprintf(w, "      %s\n", visible(m.Why))
		}
	}
}
