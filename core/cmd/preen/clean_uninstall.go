package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/scanner"
)

// The quit, the jobs and the permissions of an uninstall on the command line.
// The plan decides what is asked and reset; the engine
// does it; this file asks the person at a terminal and words what happened.

// uninstallApps picks, among the bundles --app takes, the apps that run (their
// quit is planned) and, unless --keep-settings, every one of them (their
// permissions and settings are handled with them).
func uninstallApps(sess *scanner.Session, bundles []string, keepSettings bool) (quitApps, settingsApps []string) {
	for _, id := range bundles {
		it, ok := sess.Item(id)
		if !ok || it.AppKey == "" {
			continue
		}
		if it.Blocked == string(plan.ReasonOwnerRunning) {
			quitApps = append(quitApps, it.AppKey)
		}
		if !keepSettings {
			settingsApps = append(settingsApps, it.AppKey)
		}
	}
	return quitApps, settingsApps
}

// askedToQuit names the apps of the plan that a real run will ask to quit.
func askedToQuit(p *plan.Plan) []string {
	var out []string
	for _, q := range p.Quits {
		if q.Refused == nil && len(q.Ask) > 0 {
			out = append(out, q.Name)
		}
	}
	return out
}

// resetNote says what a real run will do about the permissions of the apps it
// removes, or "" when it does nothing. It names the permissions macOS will be
// asked to reset, or, when Preen could not read them, all that macOS holds for
// the app's id.
func resetNote(p *plan.Plan) string {
	var parts []string
	for _, s := range p.Settings {
		switch {
		case s.ResetAll:
			parts = append(parts, fmt.Sprintf("%s: %s", visible(s.Name), s.ResetAllText()))
		case len(s.Reset) > 0:
			var names []string
			for _, r := range s.Reset {
				names = append(names, visible(r.Plain))
			}
			parts = append(parts, fmt.Sprintf("%s: %s", visible(s.Name), strings.Join(names, ", ")))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "It will also reset the permissions of the apps it removes (" + strings.Join(parts, "; ") +
		"); they ask again the next time the app needs them. --keep-settings leaves them alone."
}

// confirmQuit asks the one yes of a run that quits apps: they will be asked to
// quit the way the Dock's Quit does, and their permissions are reset. --yes says
// it in advance. Without a terminal and without --yes nothing is run. A run
// that asks no yes still says on stderr that it resets permissions. It returns
// nil to go on.
func (a *app) confirmQuit(p *plan.Plan, yes, asJSON bool) error {
	names := askedToQuit(p)
	note := resetNote(p)
	if len(names) == 0 || yes {
		if note != "" {
			fmt.Fprintln(a.stderr, note)
		}
		return nil
	}
	list := visibleList(names)
	if !a.isTerminal(a.stdin) {
		fmt.Fprintf(a.stderr, "preen: %s will be asked to quit, which asks for a yes, and stdin is not a terminal; add --yes to say it in advance; nothing was run\n", list)
		return &exitCode{exitUsage, nil}
	}
	if note != "" {
		note = " " + note
	}
	fmt.Fprintf(a.stderr, "%s will be asked to quit, the way Quit in the Dock does, and then removed. An app with unsaved work may ask you to save it.%s [y/N] ", list, note)
	line, _ := a.answer()
	fmt.Fprintln(a.stderr)
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	}
	// With --json stdout stays one JSON object, or nothing.
	a.declined(asJSON, "Nothing was quit or removed.")
	return &exitCode{exitDeclined, nil}
}

// declined says that the person said no. With --json the words go to stderr, so
// that stdout stays one JSON object, or nothing.
func (a *app) declined(asJSON bool, text string) {
	if asJSON {
		fmt.Fprintln(a.stderr, text)
		return
	}
	fmt.Fprintln(a.stdout, text)
}

func visibleList(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = visible(n)
	}
	return strings.Join(out, ", ")
}

// windowText words a time left for the question about an app that stayed.
func windowText(d time.Duration) string {
	if d >= 90*time.Second {
		return fmt.Sprintf("%d minutes", int((d+30*time.Second)/time.Minute))
	}
	n := int((d + 500*time.Millisecond) / time.Second)
	if n < 1 {
		n = 1
	}
	return plural(n, "second")
}

// armDelay is how long after a question is shown an answer counts: a line that
// arrives sooner was typed for something else (an earlier question, or ahead of
// time) and is dropped.
const armDelay = 1500 * time.Millisecond

func (a *app) now() time.Time {
	if a.clock != nil {
		return a.clock()
	}
	return time.Now()
}

// stampedLine is a line of stdin and the time it was read. eof says the input
// ended before the line did.
type stampedLine struct {
	text string
	at   time.Time
	eof  bool
}

// readLine reads the next line of stdin for a question that may run out of
// time, and says when it arrived. One read is in flight at most: a question that
// gave up leaves it, so that two questions never read stdin at the same time.
// What the line means is for the caller to judge by its arrival time. It reports
// false when the context ended first or early fired.
func (a *app) readLine(ctx context.Context, early <-chan time.Time) (stampedLine, bool) {
	a.lineMu.Lock()
	if a.lineCh == nil {
		if a.flushInput != nil {
			a.flushInput(a.stdin)
		}
		ch := make(chan stampedLine, 1)
		a.lineCh = ch
		in := a.stdin
		go func() {
			text, err := readOneLine(in)
			ch <- stampedLine{text: text, at: a.now(), eof: err != nil}
		}()
	}
	ch := a.lineCh
	a.lineMu.Unlock()
	select {
	case l := <-ch:
		a.lineMu.Lock()
		if a.lineCh == ch {
			a.lineCh = nil
		}
		a.lineMu.Unlock()
		return l, true
	case <-early:
		return stampedLine{}, false
	case <-ctx.Done():
		return stampedLine{}, false
	}
}

// decideQuit asks, at a terminal, what to do about an app that stayed running:
// ask again, Force Quit or skip. Force Quit is a word the person types; --yes
// never stands for it. Without a terminal the answer is skip. The question ends
// with the window the run allows: no answer by then is a skip, and says so.
//
// An answer counts only if its line arrived armDelay after the question was
// shown; an earlier line, or one already waiting, is dropped and said so once. A
// line is judged by when it arrived, whichever question started the read. After
// a question that ran out of time, Force Quit needs the app's name as well.
func (a *app) decideQuit(ctx context.Context, p executor.Pending) executor.Decision {
	if !a.isTerminal(a.stdin) {
		return executor.DecisionSkip
	}
	name := visible(p.Name)
	var left string
	if len(p.Running) > 0 {
		left = " (still running: " + visibleList(p.Running) + ")"
	}
	a.lineMu.Lock()
	afterTimeout := a.quitTimedOut
	a.lineMu.Unlock()
	forceWord := "force"
	if afterTimeout {
		forceWord = "force " + name
	}
	fmt.Fprintf(a.stderr, "\n%s did not quit%s. It may be asking you to save. Switch to it and answer.\n", name, left)
	var opts []string
	if p.TryAgainLeft {
		opts = append(opts, "type again to ask it to quit once more")
	}
	if p.ForceOK {
		opts = append(opts, fmt.Sprintf("type %s to Force Quit it (unsaved changes in %s are lost)", forceWord, name))
	}
	opts = append(opts, "press Enter to skip it and remove nothing of it")
	limit := ""
	var span time.Duration
	var early <-chan time.Time
	if dl, ok := ctx.Deadline(); ok {
		span = time.Until(dl)
		limit = " (no answer within " + windowText(span) + " skips it)"
		// The question ends a little before the window of the run does, so that
		// its last words are written before the run goes on and never after it.
		margin := min(span/10, time.Second)
		if a.windowTimer != nil {
			early = a.windowTimer(max(span-margin, 0))
		} else {
			timer := time.NewTimer(max(span-margin, 0))
			defer timer.Stop()
			early = timer.C
		}
	}
	fmt.Fprintf(a.stderr, "%s%s: ", strings.Join(opts, "; "), limit)
	armed := a.now().Add(armDelay)
	saidEarly := false
	for {
		l, ok := a.readLine(ctx, early)
		if !ok {
			// A run that was stopped writes nothing more; a window that ran out says so.
			// Either way the time ran out, so the next question takes Force Quit
			// only with the name.
			err := ctx.Err()
			if err == nil || errors.Is(err, context.DeadlineExceeded) {
				a.lineMu.Lock()
				a.quitTimedOut = true
				a.lineMu.Unlock()
			}
			if err == nil {
				fmt.Fprintf(a.stderr, "\nno answer in %s: %s skipped\n", windowText(span), name)
			}
			return executor.DecisionSkip
		}
		if l.eof {
			fmt.Fprintln(a.stderr)
			return executor.DecisionSkip
		}
		if l.at.Before(armed) {
			if !saidEarly {
				saidEarly = true
				fmt.Fprintf(a.stderr, "\nthat answer came too early and was ignored; type it again: ")
			}
			continue
		}
		fmt.Fprintln(a.stderr)
		got := strings.ToLower(strings.TrimSpace(l.text))
		switch {
		case got == "again" || got == "try again" || got == "try-again":
			if p.TryAgainLeft {
				return executor.DecisionTryAgain
			}
		case p.ForceOK && got == strings.ToLower(forceWord):
			return executor.DecisionForce
		case p.ForceOK && afterTimeout && got == "force":
			fmt.Fprintf(a.stderr, "type: force %s: ", name)
			continue
		}
		return executor.DecisionSkip
	}
}

func jobsOf(in []executor.JobReport) []jsonJob {
	out := []jsonJob{}
	for _, j := range in {
		out = append(out, jsonJob{Label: j.Label, State: j.State, Ran: j.Ran, Reason: j.Reason, Detail: j.Detail})
	}
	return out
}

func quitOf(q executor.QuitReport) jsonQuit {
	asked, running := q.Asked, q.Running
	if asked == nil {
		asked = []string{}
	}
	if running == nil {
		running = []string{}
	}
	return jsonQuit{Name: q.Name, State: q.State, Reason: q.Reason, Detail: q.Detail, Asked: asked, Running: running,
		Jobs: jobsOf(q.Jobs), Forced: q.Forced}
}

func settingsOf(s executor.SettingsReport) jsonSettings {
	out := jsonSettings{Name: s.Name, Resets: []jsonReset{}, Stops: jobsOf(s.Stops), Left: []jsonLeft{}, ResetAll: s.ResetAll, Detail: s.Detail}
	for _, r := range s.Resets {
		out.Resets = append(out.Resets, jsonReset{Key: r.Key, Plain: r.Plain, State: r.State, Reason: r.Reason, Detail: r.Detail, Pane: r.Pane})
	}
	for _, l := range s.Left {
		out.Left = append(out.Left, jsonLeft{Plain: l.Plain, Pane: l.Pane})
	}
	return out
}

// quitText words what became of the quit of one app, or would.
func quitText(q jsonQuit) string {
	name := visible(q.Name)
	switch q.State {
	case "would-quit":
		return visible(q.Detail) + "; running now: " + visibleList(q.Running)
	case "gone":
		return name + " does not run; nothing to quit"
	case "quit":
		return name + " was asked to quit and quit"
	case "force-quit":
		return name + " did not quit; it was force quit at your word"
	case "quit-incomplete", "force-quit-incomplete":
		return name + " quit, but its jobs could not be stopped; " + visible(q.Detail)
	case "gone-incomplete":
		return name + " does not run, but its jobs could not be stopped; " + visible(q.Detail)
	}
	why := q.Reason
	if visible(q.Detail) != "" {
		why += ": " + visible(q.Detail)
	}
	return fmt.Sprintf("%s was not quit (%s); nothing of it was removed", name, why)
}

// resetListText words the permissions of an app by what became of each.
func resetListText(rs []jsonReset) (done, trouble []string) {
	for _, r := range rs {
		name := visible(r.Plain)
		switch r.State {
		case "would-reset":
			done = append(done, name)
		case "gone":
			done = append(done, name+" (checked)")
		case "unknown":
			done = append(done, name+" (macOS took the request; Preen could not check it)")
		case "still-there":
			trouble = append(trouble, name+" is still listed; reset it in System Settings")
		case "not-held":
		default:
			why := r.Reason
			if r.Detail != "" {
				why = r.Detail
			}
			trouble = append(trouble, name+" was not reset ("+visible(why)+")")
		}
	}
	return done, trouble
}

// quitShowsJob says whether the Quit section already lists a job of an app.
func quitShowsJob(quits []jsonQuit, app, label string) bool {
	for _, q := range quits {
		if q.Name != app {
			continue
		}
		for _, j := range q.Jobs {
			if j.Label == label {
				return true
			}
		}
	}
	return false
}

// printUninstall says what became of the quit, the jobs and the permissions of
// the apps of an uninstall. It prints nothing for a run that had none.
func (a *app) printUninstall(o jsonClean) {
	if len(o.Quits) == 0 && len(o.Settings) == 0 {
		return
	}
	w := a.stdout
	if len(o.Quits) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Quit")
		for _, q := range o.Quits {
			fmt.Fprintf(w, "  %s\n", quitText(q))
			for _, j := range q.Jobs {
				switch {
				case j.State == "would-stop":
					fmt.Fprintf(w, "    would stop its job %s\n", visible(j.Label))
				case j.State == "done" && j.Ran:
					fmt.Fprintf(w, "    stopped its job %s\n", visible(j.Label))
				case j.State == "failed" || j.State == "refused":
					fmt.Fprintf(w, "    could not stop its job %s: %s\n", visible(j.Label), visible(j.Detail))
				}
			}
		}
	}
	if len(o.Settings) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Permissions and settings")
		for _, s := range o.Settings {
			done, trouble := resetListText(s.Resets)
			verb := "reset"
			if o.DryRun {
				verb = "would reset"
			}
			name := visible(s.Name)
			switch {
			case len(done) == 0 && len(trouble) == 0:
				fmt.Fprintf(w, "  %s: nothing of it to reset\n", name)
			case len(done) > 0:
				fmt.Fprintf(w, "  %s: %s: %s\n", name, verb, strings.Join(done, ", "))
			default:
				fmt.Fprintf(w, "  %s:\n", name)
			}
			for _, t := range trouble {
				fmt.Fprintf(w, "    %s\n", t)
			}
			for _, j := range s.Stops {
				if quitShowsJob(o.Quits, s.Name, j.Label) {
					continue
				}
				switch {
				case j.State == "would-stop":
					fmt.Fprintf(w, "    would stop its job %s\n", visible(j.Label))
				case j.State == "done" && j.Ran:
					fmt.Fprintf(w, "    stopped its job %s\n", visible(j.Label))
				case j.State == "failed" || j.State == "refused":
					fmt.Fprintf(w, "    could not stop its job %s: %s\n", visible(j.Label), visible(j.Detail))
				}
			}
			if s.ResetAll {
				resets := "it resets"
				if o.DryRun {
					resets = "it would reset"
				}
				fmt.Fprintf(w, "    Preen could not read which permissions it holds, so %s all that macOS holds for its id; permissions of its helpers may remain\n", resets)
			}
			if len(s.Left) > 0 {
				var left []string
				for _, l := range s.Left {
					left = append(left, visible(l.Plain))
				}
				fmt.Fprintf(w, "    left for you in System Settings: %s\n", strings.Join(left, ", "))
			}
		}
	}
}
