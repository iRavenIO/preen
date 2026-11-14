package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/memory"
)

func init() { commands = append(commands, newMemoryCmd) }

// memoryFormulas is the one line that says how the two figures that are not
// Apple's own are worked out. It is part of the usage text.
const memoryFormulas = "\"Used\" is app memory + wired + compressed; \"cached files\" is file-backed + purgeable memory. " +
	"They are worked out from the kernel's page counts, not taken from Apple's definitions."

// defaultTop is how many consumers `preen memory` lists unless told otherwise.
const defaultTop = 15

// formatMem prints a memory size in binary units, which is how a Mac counts
// its memory: 16 GiB is the 16 GB the machine is sold with.
func formatMem(n uint64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	f := float64(n)
	for _, u := range []string{"KiB", "MiB", "GiB", "TiB"} {
		f /= 1024
		if f < 1024 || u == "TiB" {
			return fmt.Sprintf("%.1f %s", f, u)
		}
	}
	return ""
}

// jsonMemory is what `preen memory --json` prints: the figures and the
// consumers that were listed. Rows hold what the person needs to choose an
// app; process start times and executable paths stay inside the engine.
type jsonMemory struct {
	Taken  string       `json:"taken"`
	Stats  memory.Stats `json:"stats"`
	Rows   []jsonRow    `json:"rows"`
	Shown  int          `json:"shown"`
	Total  int          `json:"total"`
	Unread int          `json:"unread"`
}

type jsonRow struct {
	Name       string  `json:"name"`
	BundleID   string  `json:"bundle_id,omitempty"`
	BundlePath string  `json:"bundle_path,omitempty"`
	Pids       []int   `json:"pids"`
	Footprint  uint64  `json:"footprint"`
	Share      float64 `json:"share"`
	Quittable  bool    `json:"quittable"`
	WhyNot     string  `json:"why_not,omitempty"`
}

// whyNotText says in words why a row has no Quit.
func whyNotText(why string) string {
	switch why {
	case memory.WhyNotApp:
		return "not an app"
	case memory.WhyBackground:
		return "background program"
	case memory.WhySystem:
		return "system app"
	case memory.WhyPreen:
		return "part of Preen or what runs it"
	case memory.WhyOtherUser:
		return "belongs to another user"
	case memory.WhyHelperOnly:
		return "the app itself is not running; only a helper of it is"
	case memory.WhyUnknown, "":
		return "cannot be checked"
	}
	return why
}

func newMemoryCmd(a *app) *cobra.Command {
	var (
		asJSON bool
		top    int
		all    bool
	)
	cmd := &cobra.Command{
		Use:   "memory",
		Short: "Show how memory is used and which apps use the most",
		Long: "Show the memory figures and the apps that use the most memory. Nothing is changed.\n\n" +
			memoryFormulas + "\n\n" +
			"  preen memory quit NAME   ask one app to quit, after a yes\n" +
			"  sudo preen memory free   empty the file cache (needs root; the effect is temporary)",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("top") && all {
				return usageErr("use --top or --all, not both")
			}
			if top < 1 {
				return usageErr("--top must be at least 1")
			}
			e, err := a.engine()
			if err != nil {
				return err
			}
			snap, err := e.MemorySnapshot(a.context())
			if err != nil {
				return fmt.Errorf("cannot read the memory figures: %w", err)
			}
			rows := snap.Rows
			if !all && len(rows) > top {
				rows = rows[:top]
			}
			if asJSON {
				return writeJSON(a.stdout, memoryJSON(snap, rows))
			}
			a.printMemory(snap, rows)
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	cmd.Flags().IntVar(&top, "top", defaultTop, "how many of the biggest consumers to list")
	cmd.Flags().BoolVar(&all, "all", false, "list every consumer")
	cmd.AddCommand(a.newMemoryQuitCmd(), a.newMemoryFreeCmd())
	return cmd
}

// context is the context of the run, never nil.
func (a *app) context() context.Context {
	if a.ctx == nil {
		return context.Background()
	}
	return a.ctx
}

func memoryJSON(snap *memory.Snapshot, rows []memory.Row) jsonMemory {
	out := jsonMemory{Taken: snap.Taken.UTC().Format("2006-01-02T15:04:05Z"), Stats: snap.Stats,
		Rows: []jsonRow{}, Shown: len(rows), Total: len(snap.Rows), Unread: snap.Unread}
	for _, r := range rows {
		pids := []int{}
		for _, p := range r.PIDs {
			pids = append(pids, p.PID)
		}
		out.Rows = append(out.Rows, jsonRow{Name: r.Name, BundleID: r.BundleID, BundlePath: r.BundlePath, Pids: pids,
			Footprint: r.Footprint, Share: r.Share, Quittable: r.Quittable, WhyNot: r.WhyNot})
	}
	return out
}

// printMemory prints the figures of the design, then the rows given.
func (a *app) printMemory(snap *memory.Snapshot, rows []memory.Row) {
	w, s := a.stdout, snap.Stats
	fmt.Fprintf(w, "Memory   %s installed\n", formatMem(s.Installed))
	fmt.Fprintf(w, "  Used          %10s  (app %s, wired %s, compressed %s)\n",
		formatMem(s.Used), formatMem(s.App), formatMem(s.Wired), formatMem(s.Compressed))
	fmt.Fprintf(w, "  Cached files  %10s\n", formatMem(s.Cached))
	fmt.Fprintf(w, "  Free          %10s\n", formatMem(s.Free))
	fmt.Fprintf(w, "  Swap          %10s  of %s\n", formatMem(s.SwapUsed), formatMem(s.SwapTotal))
	fmt.Fprintf(w, "  Pressure      %10s\n", s.Pressure)
	fmt.Fprintln(w)
	if len(rows) == 0 {
		fmt.Fprintln(w, "No consumers were found.")
	} else {
		fmt.Fprintf(w, "Biggest consumers (%d of %d)\n", len(rows), len(snap.Rows))
		fmt.Fprintf(w, "  %10s  %6s  %-44s  %s\n", "Memory", "Share", "Name", "Quit")
		for _, r := range rows {
			quit := "yes"
			if !r.Quittable {
				quit = "no (" + whyNotText(r.WhyNot) + ")"
			}
			name := visible(r.Name)
			if r.BundleID != "" {
				name += " (" + visible(r.BundleID) + ")"
			}
			fmt.Fprintf(w, "  %10s  %5.1f%%  %-44s  %s\n", formatMem(r.Footprint), r.Share*100, name, quit)
		}
	}
	if snap.Unread > 0 {
		who := "processes"
		if snap.Unread == 1 {
			who = "process"
		}
		fmt.Fprintf(w, "\n%d %s could not be read, so they are not listed.\n", snap.Unread, who)
	}
}

// memoryChange is "before -> after" of one figure, or "" when either is
// missing.
func memoryChange(label string, before, after *memory.Stats, pick func(memory.Stats) uint64) string {
	if before == nil || after == nil {
		return ""
	}
	return fmt.Sprintf("  %-13s %s -> %s\n", label, formatMem(pick(*before)), formatMem(pick(*after)))
}

func (a *app) printMemoryChange(before, after *memory.Stats) {
	if before == nil || after == nil {
		fmt.Fprintln(a.stdout, "The memory figures before and after could not be read.")
		return
	}
	fmt.Fprint(a.stdout, "Memory before -> after\n")
	fmt.Fprint(a.stdout, memoryChange("Free", before, after, func(s memory.Stats) uint64 { return s.Free }))
	fmt.Fprint(a.stdout, memoryChange("Used", before, after, func(s memory.Stats) uint64 { return s.Used }))
	fmt.Fprint(a.stdout, memoryChange("Cached files", before, after, func(s memory.Stats) uint64 { return s.Cached }))
}

// matchRows picks every row, quittable or not, whose name or bundle id is
// exactly the argument, without regard to case.
func matchRows(rows []memory.Row, arg string) []memory.Row {
	var hits []memory.Row
	for _, r := range rows {
		if strings.EqualFold(r.Name, arg) || (r.BundleID != "" && strings.EqualFold(r.BundleID, arg)) {
			hits = append(hits, r)
		}
	}
	return hits
}

// rowLabel names a row for a sentence.
func rowLabel(r memory.Row) string {
	s := visible(r.Name)
	if r.BundleID != "" {
		s += " (" + visible(r.BundleID) + ")"
	}
	return s
}

// ask prints a question to stderr and reads one line. The answer is true when
// it is one of the accepted words, without regard to case.
func (a *app) ask(in *bufio.Reader, question string, accept ...string) bool {
	fmt.Fprint(a.stderr, question)
	line, _ := in.ReadString('\n')
	got := strings.ToLower(strings.TrimSpace(line))
	for _, w := range accept {
		if got == w {
			return true
		}
	}
	return false
}

func (a *app) newMemoryQuitCmd() *cobra.Command {
	var yes, force bool
	cmd := &cobra.Command{
		Use:   "quit NAME",
		Short: "Ask one app to quit, after a yes",
		Long: "Ask one app to quit the normal way, as the Dock's Quit does. NAME is the app's name or its bundle\n" +
			"id, matched exactly without regard to case, among the apps that can be quit. If more than one fits,\n" +
			"nothing is selected and they are listed. The app may ask to save documents, or refuse.\n\n" +
			"A yes is asked on the terminal. Without a terminal, --yes stands for it.\n\n" +
			"--force goes one step further when the app stays running after the normal quit: it asks a second,\n" +
			"separate question and then asks the system to force the app to end. Unsaved work in it is lost. --yes does not\n" +
			"answer that question: it is always asked at a terminal.",
		Args: exactlyOne,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.memoryQuit(args[0], yes, force)
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "answer the question to quit with yes (not the one for --force)")
	cmd.Flags().BoolVar(&force, "force", false, "ask the system to force the app to end if it stays running after the normal quit")
	return cmd
}

func (a *app) memoryQuit(arg string, yes, force bool) error {
	terminal := a.isTerminal(a.stdin)
	// Refuse before anything is asked of any app: with --force the second
	// question has to be answerable, and --yes never answers it.
	if force && !terminal {
		return usageErr("--force asks for its own yes at a terminal and --yes does not stand for it; nothing was asked of the app")
	}
	if !yes && !terminal {
		return usageErr("quitting an app asks for a yes, and stdin is not a terminal; add --yes to say it in advance")
	}
	e, err := a.engine()
	if err != nil {
		return err
	}
	ctx := a.context()
	snap, err := e.MemorySnapshot(ctx)
	if err != nil {
		return fmt.Errorf("cannot read the memory figures: %w", err)
	}
	hits := matchRows(snap.Rows, arg)
	switch {
	case len(hits) > 1:
		var b strings.Builder
		fmt.Fprintf(&b, "%q fits %d apps, so nothing is selected; give the bundle id of one:", arg, len(hits))
		for _, r := range hits {
			fmt.Fprintf(&b, "\n  %s  %s", rowLabel(r), formatMem(r.Footprint))
			if !r.Quittable {
				fmt.Fprintf(&b, "  (cannot be quit: %s)", whyNotText(r.WhyNot))
			}
		}
		return usageErr("%s", b.String())
	case len(hits) == 0:
		return usageErr("no app is named %q; see preen memory for the list", arg)
	case !hits[0].Quittable:
		return usageErr("%s cannot be quit from Preen: %s", rowLabel(hits[0]), whyNotText(hits[0].WhyNot))
	}
	row := hits[0]
	in := bufio.NewReader(a.stdin)
	if !yes {
		q := fmt.Sprintf("Ask %s to quit? It may ask to save documents first. [y/N] ", rowLabel(row))
		if !a.ask(in, q, "y", "yes") {
			fmt.Fprintln(a.stdout, "Nothing was asked of the app.")
			return &exitCode{exitFailed, nil}
		}
	}
	res, err := e.MemoryQuit(ctx, snap.ID, row.Key, false)
	if err := a.quitError(err, res); err != nil {
		return err
	}
	a.printQuitResult(row, res)
	if res.State == memory.StateStillRunning && force {
		return a.memoryForce(e, in, row)
	}
	return a.quitExit(res, force)
}

// quitError turns an error of the engine into the error the command ends
// with. A log failure that comes with a result is not one: the outcome is
// still printed, with its note.
func (a *app) quitError(err error, res memory.Result) error {
	switch {
	case err == nil, errors.Is(err, memory.ErrLog) && res.State != "":
		return nil
	case errors.Is(err, memory.ErrNoSnapshot), errors.Is(err, engine.ErrUnknownRow):
		return fmt.Errorf("the list of apps is out of date, nothing was asked: %w", err)
	}
	return err
}

// memoryForce is the second step of --force: the app stayed running after the
// normal quit. It reads the figures again, finds the same app, asks its own
// question, and sends the force request on that snapshot.
func (a *app) memoryForce(e *engine.Engine, in *bufio.Reader, row memory.Row) error {
	ctx := a.context()
	q := fmt.Sprintf("%s is still running.\nForce it to end? Unsaved work in it is lost and Preen cannot bring it back.\nType yes to force it, anything else to leave it running: ", rowLabel(row))
	if !a.ask(in, q, "yes") {
		fmt.Fprintln(a.stdout, "The app was left running.")
		return &exitCode{exitFailed, nil}
	}
	snap, err := e.MemorySnapshot(ctx)
	if err != nil {
		return fmt.Errorf("cannot read the memory figures, so nothing was forced: %w", err)
	}
	var now *memory.Row
	newInstance := false
	for i := range snap.Rows {
		r := &snap.Rows[i]
		if r.Key != row.Key {
			continue
		}
		if r.Main.PID == row.Main.PID && r.Main.Start.Equal(row.Main.Start) {
			now = r
		} else {
			newInstance = true
		}
	}
	if now == nil {
		fmt.Fprintf(a.stdout, "%s is no longer the process that was asked to quit; nothing was forced.\n", rowLabel(row))
		if newInstance {
			fmt.Fprintln(a.stdout, "A new instance of it is running now.")
			return &exitCode{exitFailed, nil}
		}
		return nil
	}
	res, err := e.MemoryQuit(ctx, snap.ID, now.Key, true)
	if err := a.quitError(err, res); err != nil {
		return err
	}
	a.printQuitResult(*now, res)
	return a.quitExit(res, true)
}

func (a *app) printQuitResult(row memory.Row, res memory.Result) {
	who := rowLabel(row)
	verb := "quit"
	if res.Force {
		verb = "force quit"
	}
	switch res.State {
	case memory.StateQuit:
		fmt.Fprintf(a.stdout, "%s ended after the request to %s.\n", who, verb)
	case memory.StateStillRunning:
		fmt.Fprintf(a.stdout, "%s is still running after the request to %s: %s.\n", who, verb, res.Detail)
	case memory.StateGone:
		fmt.Fprintf(a.stdout, "%s was no longer running; nothing was asked.\n", who)
	case memory.StateRefused:
		fmt.Fprintf(a.stdout, "The request to %s %s was refused (%s): %s.\n", verb, who, res.Reason, res.Detail)
	default:
		fmt.Fprintf(a.stdout, "The request to %s %s failed (%s): %s.\n", verb, who, res.Reason, res.Detail)
	}
	if res.Before != nil && res.After != nil {
		a.printMemoryChange(res.Before, res.After)
	}
}

// quitExit is the exit status of a quit: 0 when the app ended or was already
// gone. An app that stays running, a refusal and a failure are not successes.
func (a *app) quitExit(res memory.Result, force bool) error {
	switch res.State {
	case memory.StateQuit, memory.StateGone:
		return nil
	case memory.StateStillRunning:
		if !force {
			fmt.Fprintln(a.stderr, "Run it again with --force to be asked about forcing it to end.")
		}
	}
	return &exitCode{exitFailed, nil}
}

func (a *app) newMemoryFreeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "free",
		Short: "Empty the file cache (needs root)",
		Long: "Empty the system's file cache with /usr/sbin/purge and show the free memory and the cached files\n" +
			"before and after. It needs root: run it as sudo preen memory free. The effect is temporary: macOS\n" +
			"fills the cache again as you work, and it would have given that memory back when asked.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !a.isRoot() {
				return &exitCode{exitUsage, fmt.Errorf("emptying the file cache needs root: run sudo preen memory free; nothing was run")}
			}
			e, err := a.engine()
			if err != nil {
				return err
			}
			res, err := e.MemoryFree(a.context())
			if err != nil && !(errors.Is(err, memory.ErrLog) && res.State != "") {
				return err
			}
			err = a.printFreeResult(res)
			// Under sudo the engine's home is root's, so the lines are in the
			// administrator's log. Say where, so that they can be found.
			fmt.Fprintf(a.stdout, "Recorded in %s.\nThis is the administrator's log, not yours: preen log run as yourself does not show it.\n", e.Records().LogPath())
			return err
		},
	}
}

func (a *app) printFreeResult(res memory.FreeResult) error {
	w := a.stdout
	if res.State != memory.StateDone {
		fmt.Fprintf(w, "The file cache was not emptied (%s): %s\n", res.Reason, res.Detail)
		return &exitCode{exitFailed, nil}
	}
	if res.Before == nil || res.After == nil {
		fmt.Fprintln(w, "The file cache was emptied. The memory figures before and after could not be read.")
	} else {
		fmt.Fprintln(w, "The file cache was emptied.")
		fmt.Fprint(w, memoryChange("Free memory", res.Before, res.After, func(s memory.Stats) uint64 { return s.Free }))
		fmt.Fprint(w, memoryChange("Cached files", res.Before, res.After, func(s memory.Stats) uint64 { return s.Cached }))
	}
	fmt.Fprintln(w, "This is temporary: macOS fills the cache again as you work.")
	if res.Detail != "" {
		fmt.Fprintln(a.stderr, res.Detail)
	}
	return nil
}
