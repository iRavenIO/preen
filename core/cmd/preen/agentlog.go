package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/agentlog"
	"github.com/iRavenIO/preen/core/agentlog/look"
	"github.com/iRavenIO/preen/core/agentlog/price"
	"github.com/iRavenIO/preen/core/agentlog/store"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/serve"
)

// The commands of the agents' log: what AI agents did, read from their own
// session files. All text of an agent is data from outside and is printed
// through plain.

// Seams of the tests: the home whose log and agent files are read, the pace of
// --follow and how long a collection runs before it says so.
var (
	agentLogHome  = func() (string, error) { return paths.Expand("~") }
	agentLogEvery = 2 * time.Second
	agentLogSlow  = time.Second
)

const agentLogOffText = "The agent log is off, so no agent file is read. Turn it on with: preen agents log on"

const agentLogKeptText = `The log keeps what AI agents on this Mac did: your requests, their answers, the
outputs of their tools and the changes they made. Secrets are masked. It is kept
for 30 days, at most 1 GB, only on this Mac. The last 7 days of the agents' files
are read now.
`

const agentLogActionsText = `The log keeps the actions of AI agents on this Mac: the tool, what it was asked
and how it ended. Requests, answers, outputs and changes are not kept. Secrets
are masked. It is kept for 30 days, at most 200 MB, only on this Mac. The last
7 days of the agents' files are read the first time you run preen agents log.
`

// openAgentLog opens the person's log. progress, when set, says on stderr how
// far a slow collection is.
func (a *app) openAgentLog(progress bool) (*store.Store, error) {
	if a.isRoot() {
		return nil, &exitCode{exitError, errors.New("the agent log is the person's own; run this without sudo")}
	}
	home, err := agentLogHome()
	if err != nil {
		return nil, &exitCode{exitError, err}
	}
	var o store.Options
	if progress {
		start, last := time.Now(), time.Time{}
		o.Progress = func(p store.Progress) {
			if time.Since(start) < agentLogSlow || !last.IsZero() && time.Since(last) < time.Second {
				return
			}
			last = time.Now()
			fmt.Fprintf(a.stderr, "reading agent files: %d of %d\n", p.FilesDone, p.FilesTotal)
		}
	}
	o.Words = func() *look.Words { return serve.AgentLogWords(home, a.version) }
	st, err := serve.OpenAgentLog(home, o)
	if err != nil {
		return nil, &exitCode{exitError, errors.New(visible(err.Error()))}
	}
	return st, nil
}

func agentLogErr(err error) error {
	return &exitCode{exitError, errors.New(visible(err.Error()))}
}

// collectAgentLog reads what is new. A collection that cannot run leaves what
// is stored to be shown, and says why.
func (a *app) collectAgentLog(st *store.Store) error { return a.collectAgentLogAs(st, false) }

// collectAgentLogAs is collectAgentLog for a command that may print JSON.
func (a *app) collectAgentLogAs(st *store.Store, asJSON bool) error {
	set, err := st.Setting()
	if err != nil {
		return agentLogErr(err)
	}
	if !set.On {
		// What is past its age leaves also while the log is off.
		if _, err := st.Collect(a.context()); err != nil && !errors.Is(err, store.ErrOff) && !errors.Is(err, store.ErrBusy) {
			return agentLogErr(err)
		}
		// A program that asked for JSON expects nothing else on its output.
		out := a.stdout
		if asJSON {
			out = a.stderr
		}
		fmt.Fprintln(out, agentLogOffText)
		return &exitCode{exitError, nil}
	}
	_, err = st.Collect(a.context())
	switch {
	case errors.Is(err, store.ErrBusy):
		fmt.Fprintln(a.stderr, "preen: another collection is running; showing what is stored")
	case errors.Is(err, store.ErrNoRoom), errors.Is(err, store.ErrFull):
		fmt.Fprintf(a.stderr, "preen: %s\n", errorText(err))
	case err != nil:
		return agentLogErr(err)
	}
	return nil
}

// agentShort is the short id of an agent's name, as in the ID of its actions.
func agentShort(name string) string {
	return strings.ReplaceAll(strings.ToLower(name), " ", "-")
}

func agentNamed(s string) (string, error) {
	var known []string
	for _, r := range agentlog.Readers() {
		name := r.Agent()
		if strings.EqualFold(s, name) || strings.EqualFold(s, agentShort(name)) {
			return name, nil
		}
		known = append(known, fmt.Sprintf("%s (%s)", agentShort(name), name))
	}
	return "", usageErr("no agent is named %q; the known are %s", s, strings.Join(known, ", "))
}

// agentSince reads --since: a span back from now, or a day where the Mac is.
func agentSince(s string, now time.Time) (time.Time, error) {
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return now.Add(-d), nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, time.Local); err == nil {
		return t, nil
	}
	return time.Time{}, usageErr("--since takes a span like 2h or 30m, or a day like 2026-12-24")
}

type agentLogFlags struct {
	agent, session, project, kind, result, since, search string
	limit                                                int
	full, asJSON, follow                                 bool
	look                                                 bool
}

func (o agentLogFlags) filter() (store.Filter, error) {
	f := store.Filter{Session: o.session, Kind: agentlog.Kind(o.kind), Result: agentlog.Result(o.result),
		Text: o.search, InEntries: true, NeedsLook: o.look}
	if o.limit < 1 {
		return f, usageErr("--limit is 1 or more")
	}
	if o.agent != "" {
		name, err := agentNamed(o.agent)
		if err != nil {
			return f, err
		}
		f.Agent = name
	}
	kinds := []string{"command", "file_read", "file_change", "web", "tool_server", "helper_agent", "question", "other"}
	if o.kind != "" && !slices.Contains(kinds, o.kind) {
		return f, usageErr("--kind is one of %s", strings.Join(kinds, ", "))
	}
	results := []string{"open", "done", "failed", "refused"}
	if o.result != "" && !slices.Contains(results, o.result) {
		return f, usageErr("--result is one of %s", strings.Join(results, ", "))
	}
	if o.project != "" {
		p, err := filepath.Abs(o.project)
		if err != nil {
			return f, usageErr("--project takes a folder")
		}
		f.Project = p
	}
	if o.since != "" {
		t, err := agentSince(o.since, time.Now())
		if err != nil {
			return f, err
		}
		f.From = t
	}
	return f, nil
}

func newAgentsLogCmd(a *app) *cobra.Command {
	var o agentLogFlags
	cmd := &cobra.Command{
		Use:   "log",
		Short: "Show what AI agents did on this Mac",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.agentLogShow(o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.agent, "agent", "", "only this agent, by short id or name")
	f.StringVar(&o.session, "session", "", "only this session; with --full its requests and answers too")
	f.StringVar(&o.project, "project", "", "only this project folder")
	f.StringVar(&o.kind, "kind", "", "only this kind: command, file_read, file_change, web, tool_server, helper_agent, question, other")
	f.StringVar(&o.result, "result", "", "only this result: open, done, failed, refused")
	f.StringVar(&o.since, "since", "", "only since a span like 2h, or a day like 2026-12-24")
	f.StringVar(&o.search, "search", "", "only actions with this text, in their entries too")
	f.IntVar(&o.limit, "limit", 50, "at most this many of the newest actions")
	f.BoolVar(&o.look, "look", false, "only actions that need a look")
	f.BoolVar(&o.full, "full", false, "add the entries of each action")
	f.BoolVar(&o.asJSON, "json", false, "one JSON object per line")
	f.BoolVar(&o.follow, "follow", false, "keep showing what comes, until Ctrl-C; only new actions are printed")
	cmd.AddCommand(newAgentsLogOnCmd(a), newAgentsLogOffCmd(a), newAgentsLogStatusCmd(a), newAgentsLogClearCmd(a))
	return cmd
}

// newestAgentActions gives the newest limit actions, oldest first. More says
// that older ones pass the filter too.
func newestAgentActions(ctx context.Context, st *store.Store, f store.Filter, limit int) ([]store.Action, bool, error) {
	var out []store.Action
	page := store.Page{}
	for {
		page.Size = min(limit-len(out), store.MaxPage)
		got, err := st.Actions(ctx, f, page)
		if err != nil {
			return nil, false, err
		}
		out = append(out, got.Actions...)
		if got.Next == "" || len(out) >= limit {
			slices.Reverse(out)
			return out, got.Next != "", nil
		}
		page.Token = got.Next
	}
}

func agentEntries(ctx context.Context, st *store.Store, q store.EntryQuery) ([]agentlog.Entry, error) {
	var out []agentlog.Entry
	page := store.Page{}
	for {
		got, err := st.Entries(ctx, q, page)
		if err != nil {
			return nil, err
		}
		out = append(out, got.Entries...)
		if got.Next == "" {
			return out, nil
		}
		page.Token = got.Next
	}
}

func (a *app) agentLogShow(o agentLogFlags) error {
	f, err := o.filter()
	if err != nil {
		return err
	}
	st, err := a.openAgentLog(true)
	if err != nil {
		return err
	}
	if err := a.collectAgentLogAs(st, o.asJSON); err != nil {
		return err
	}
	ctx := a.context()
	// Taken before the list, so that nothing falls between the two.
	tail, err := st.Tail(ctx, "")
	if err != nil {
		return agentLogErr(err)
	}
	list, more, err := newestAgentActions(ctx, st, f, o.limit)
	if err != nil {
		return agentLogErr(err)
	}
	// The words of a session belong to no action: they stand between them.
	var words []agentlog.Entry
	if o.full && o.session != "" {
		all, err := agentEntries(ctx, st, store.EntryQuery{Agent: f.Agent, Session: o.session})
		if err != nil {
			return agentLogErr(err)
		}
		for _, e := range all {
			if e.Action == "" && (!more || len(list) > 0 && !e.Time.Before(list[0].Start)) && !e.Time.Before(f.From) {
				words = append(words, e)
			}
		}
	}
	shown := map[string]agentlog.Result{}
	show := func(v store.Action) error {
		shown[v.ID] = v.Result
		var entries []agentlog.Entry
		if o.full {
			var err error
			if entries, err = agentEntries(ctx, st, store.EntryQuery{Agent: v.Agent, Action: v.ID}); err != nil {
				return agentLogErr(err)
			}
		}
		return printAgentAction(a.stdout, v, entries, o.asJSON)
	}
	for _, v := range list {
		for len(words) > 0 && words[0].Time.Before(v.Start) {
			if err := printAgentWords(a.stdout, words[0], o.asJSON); err != nil {
				return err
			}
			words = words[1:]
		}
		if err := show(v); err != nil {
			return err
		}
	}
	for _, e := range words {
		if err := printAgentWords(a.stdout, e, o.asJSON); err != nil {
			return err
		}
	}
	if !o.follow {
		if len(list) == 0 && !o.asJSON {
			fmt.Fprintln(a.stdout, "No action matches.")
		}
		return nil
	}
	return a.followAgentLog(st, f, o, tail.Token, shown, show)
}

// followAgentLog prints what comes after the token until the context ends.
func (a *app) followAgentLog(st *store.Store, f store.Filter, o agentLogFlags, token string,
	shown map[string]agentlog.Result, show func(store.Action) error) error {
	ctx := a.context()
	t := time.NewTicker(agentLogEvery)
	defer t.Stop()
	told := ""
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		_, err := st.Collect(ctx)
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, store.ErrOff):
			fmt.Fprintln(a.stderr, "preen: the agent log was turned off")
			return nil
		case err != nil && !errors.Is(err, store.ErrBusy):
			// Told once, not at every pass.
			if msg := visible(err.Error()); msg != told {
				told = msg
				fmt.Fprintf(a.stderr, "preen: %s\n", msg)
			}
		default:
			told = ""
		}
		for {
			c, err := st.Tail(ctx, token)
			if ctx.Err() != nil {
				return nil
			}
			if err != nil {
				return agentLogErr(err)
			}
			token = c.Token
			if c.Reset {
				fmt.Fprintln(a.stderr, "preen: the agent log was cleared")
				clear(shown)
			}
			for _, v := range c.Actions {
				if r, ok := shown[v.ID]; ok && r == v.Result || !f.Matches(v, c.Entries) {
					continue
				}
				if err := show(v); err != nil {
					return err
				}
			}
			if !c.More {
				break
			}
		}
	}
}

// writeAgentJSON writes one line of JSON. The encoder leaves DEL, the C1
// controls and the bidi marks as they are; they are escaped here, so that none
// reaches a terminal.
func writeAgentJSON(w io.Writer, v any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return &exitCode{exitError, err}
	}
	_, err := fmt.Fprintln(w, escapeJSON(strings.TrimSuffix(b.String(), "\n")))
	return err
}

func agentTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.In(time.Local).Format("2006-01-02 15:04:05")
}

func agentDuration(v store.Action) string {
	if v.Start.IsZero() || v.End.IsZero() || v.End.Before(v.Start) {
		return "-"
	}
	return v.End.Sub(v.Start).Round(100 * time.Millisecond).String()
}

func printAgentAction(w io.Writer, v store.Action, entries []agentlog.Entry, asJSON bool) error {
	if asJSON {
		return writeAgentJSON(w, struct {
			store.Action
			Entries []agentlog.Entry `json:"entries,omitempty"`
		}{v, entries})
	}
	// ! marks an action that needs a look, !! one with a high mark.
	mark := ""
	if len(v.Look) > 0 {
		mark = "! "
		if slices.ContainsFunc(v.Look, func(m look.Mark) bool { return m.High }) {
			mark = "!! "
		}
	}
	fmt.Fprintf(w, "%s%s  %s  %s  %s  %s  %s\n", mark, agentTime(v.Start), visible(v.Agent), visible(string(v.Kind)),
		visible(cmp.Or(v.Target, v.Tool)), visible(string(v.Result)), agentDuration(v))
	for _, m := range v.Look {
		fmt.Fprintf(w, "    %s\n", visible(m.Why))
	}
	for _, e := range entries {
		printAgentEntry(w, e)
	}
	return nil
}

func printAgentWords(w io.Writer, e agentlog.Entry, asJSON bool) error {
	if asJSON {
		return writeAgentJSON(w, e)
	}
	printAgentEntry(w, e)
	return nil
}

// printAgentEntry prints the lines of an entry, each indented and plain.
func printAgentEntry(w io.Writer, e agentlog.Entry) {
	block := func(head, text string) {
		if text == "" {
			return
		}
		fmt.Fprintf(w, "    %s:\n", head)
		for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
			fmt.Fprintf(w, "      %s\n", visible(strings.ReplaceAll(l, "\t", "    ")))
		}
	}
	head := visible(string(e.Kind))
	if e.By != "" {
		head += " by " + visible(string(e.By))
	}
	if e.Path != "" {
		head += " " + visible(e.Path)
	}
	if e.Cut {
		head += fmt.Sprintf(" (cut, %d bytes in all)", e.Length)
	}
	if e.Text == "" && e.Removed == "" && e.Added == "" {
		fmt.Fprintf(w, "    %s\n", head)
		return
	}
	block(head, e.Text)
	block(head+", removed", e.Removed)
	block(head+", added", e.Added)
}

func newAgentsLogOnCmd(a *app) *cobra.Command {
	var actionsOnly bool
	cmd := &cobra.Command{
		Use:   "on",
		Short: "Turn the agent log on",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := a.openAgentLog(false)
			if err != nil {
				return err
			}
			keep, text := store.KeepEverything, agentLogKeptText
			if actionsOnly {
				keep, text = store.KeepActions, agentLogActionsText
			}
			fmt.Fprint(a.stdout, text)
			if err := st.SetSetting(true, keep); err != nil {
				return agentLogErr(err)
			}
			fmt.Fprintln(a.stdout, "The agent log is on. See it with: preen agents log")
			return nil
		},
	}
	cmd.Flags().BoolVar(&actionsOnly, "actions-only", false, "keep the actions only, no requests, answers, outputs or changes")
	return cmd
}

func newAgentsLogOffCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "off",
		Short: "Turn the agent log off. What it holds is kept",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := a.openAgentLog(false)
			if err != nil {
				return err
			}
			set, err := st.Setting()
			if err != nil {
				return agentLogErr(err)
			}
			if err := st.SetSetting(false, cmp.Or(set.Keep, store.KeepEverything)); err != nil {
				return agentLogErr(err)
			}
			fmt.Fprintln(a.stdout, "The agent log is off. What it holds is kept; remove it with: preen agents log clear")
			return nil
		},
	}
}

func newAgentsLogStatusCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Say whether the agent log is on and what it holds",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := a.openAgentLog(false)
			if err != nil {
				return err
			}
			v, err := st.Status()
			if err != nil {
				return agentLogErr(err)
			}
			w := a.stdout
			state := "off"
			switch {
			case v.Setting.On:
				state = "on, keeps " + string(v.Setting.Keep) + ", since " + agentTime(v.Setting.Since)
			case v.Setting.Damaged:
				state = "off: its setting file cannot be read"
			}
			fmt.Fprintln(w, "Agent log: "+state)
			limit := cmp.Or(v.Limit, store.MaxEverything)
			fmt.Fprintf(w, "Size: %s of at most %s\n", formatSize(v.Bytes), formatSize(limit))
			if v.NoRoom {
				fmt.Fprintln(w, "The disk is nearly full, nothing is written.")
			}
			if v.Full {
				fmt.Fprintln(w, "Today has reached the size limit, nothing more is written.")
			}
			fmt.Fprintf(w, "Last read: %s\n", agentTime(v.LastRun))
			for _, r := range agentlog.Readers() {
				s := v.Agents[r.Agent()]
				fmt.Fprintf(w, "  %s: last action %s", r.Agent(), agentTime(s.Last))
				if s.Unreadable > 0 {
					fmt.Fprintf(w, ", %d unreadable", s.Unreadable)
				}
				if s.Error != "" {
					fmt.Fprintf(w, ". %s", visible(s.Error))
				}
				fmt.Fprintln(w)
			}
			if len(v.Gaps) > 0 {
				g := v.Gaps[len(v.Gaps)-1]
				fmt.Fprintf(w, "Pauses in reading: %d, the last from %s to %s\n", len(v.Gaps), agentTime(g.From), agentTime(g.To))
			}
			return nil
		},
	}
}

func newAgentsLogClearCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "clear",
		Short: "Remove what the agent log holds",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// The log may be the only record left: no flag stands for the yes.
			if !a.isTerminal(a.stdin) {
				return usageErr("clear asks for the word yes at a terminal, and no flag stands for it; nothing was removed")
			}
			st, err := a.openAgentLog(false)
			if err != nil {
				return err
			}
			if !a.ask("Remove everything the agent log holds? This cannot be undone. Type yes: ", "yes") {
				fmt.Fprintln(a.stdout, "Nothing was removed.")
				return &exitCode{exitDeclined, nil}
			}
			if err := st.Clear(); err != nil {
				return agentLogErr(err)
			}
			fmt.Fprintln(a.stdout, "The agent log is empty.")
			return nil
		},
	}
}

// agentTokens says what the calls of models of today took. No call at all is
// not zero: the agent may not record it.
func agentTokens(t store.Tokens) string {
	if !t.Recorded {
		return "no tokens recorded today"
	}
	n := t.Total()
	s := fmt.Sprint(n)
	switch {
	case n >= 999_950:
		s = fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		s = fmt.Sprintf("%.1fK", float64(n)/1e3)
	}
	s += " tokens today"
	if t.Calls > t.Unpriced {
		s += fmt.Sprintf(", $%.2f at API prices", t.Cost)
		if t.Unpriced > 0 {
			s += fmt.Sprintf(" (%d of %d calls have no price)", t.Unpriced, t.Calls)
		}
	}
	return s
}

func newAgentsActivityCmd(a *app) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "activity",
		Short: "Show for each AI agent its last action, today's count and what is open",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := a.openAgentLog(true)
			if err != nil {
				return err
			}
			if err := a.collectAgentLogAs(st, asJSON); err != nil {
				return err
			}
			got, err := st.Activity(a.context(), time.Local)
			if err != nil {
				return agentLogErr(err)
			}
			status, err := st.Status()
			if err != nil {
				return agentLogErr(err)
			}
			if asJSON {
				for _, v := range got {
					if err := writeAgentJSON(a.stdout, struct {
						Agent  string         `json:"agent"`
						Last   *store.Action  `json:"last"`
						Today  int            `json:"today"`
						Marked int            `json:"marked"`
						High   int            `json:"high"`
						Open   []store.Action `json:"open"`

						Tokens       store.Tokens        `json:"tokens"`
						Models       []store.ModelTokens `json:"models,omitempty"`
						TokensSince  time.Time           `json:"tokens_since,omitzero"`
						PricesReadOn string              `json:"prices_read_on"`
					}{v.Agent, v.Last, v.Today, v.Marked, v.High, append([]store.Action{}, v.Open...),
						v.Tokens, v.Models, status.UsageSince, price.ReadOn}); err != nil {
						return err
					}
				}
				return nil
			}
			if len(got) == 0 {
				fmt.Fprintln(a.stdout, "No agent has done anything that the log holds.")
			}
			for _, v := range got {
				fmt.Fprintf(a.stdout, "%s: %d today, %d need a look (%d high), %d open\n  %s\n",
					visible(v.Agent), v.Today, v.Marked, v.High, len(v.Open), agentTokens(v.Tokens))
				if v.Last != nil {
					fmt.Fprint(a.stdout, "  last: ")
					_ = printAgentAction(a.stdout, *v.Last, nil, false)
				}
				for _, o := range v.Open {
					fmt.Fprint(a.stdout, "  open: ")
					_ = printAgentAction(a.stdout, o, nil, false)
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "one JSON object per agent and line")
	return cmd
}
