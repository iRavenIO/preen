package main

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/agentcheck"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/serve"
)

func init() { commands = append(commands, newAgentsCmd) }

// Where jobs are read from; nil means /usr/bin/crontab and the launchd folders.
// The tests of this package replace both, so that none reads the real ones.
var (
	agentsCrontab agentcheck.CronRunner
	agentsFolders []string
)

func newAgentsCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agents",
		Short: "Check and watch what coding agents do on this Mac",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprint(a.stderr, cmd.UsageString())
			return &exitCode{exitUsage, nil}
		},
	}
	cmd.AddCommand(newAgentsScanCmd(a), newAgentsAccessCmd(a), newAgentsIgnoreCmd(a), newAgentsLogCmd(a), newAgentsActivityCmd(a), newAgentsSessionCmd(a))
	cmd.AddCommand(newAgentsControlCmds(a)...)
	return cmd
}

// checkAgents runs one check of the home and the given folders. A relative
// folder is taken from the current one.
func (a *app) checkAgents(dirs []string, kept bool) ([]serve.AgentsFile, []serve.AgentsJob, []agentcheck.Access, serve.AgentsCounts, error) {
	var none serve.AgentsCounts
	home, err := paths.Expand("~")
	if err != nil {
		return nil, nil, nil, none, &exitCode{exitError, err}
	}
	projects := make([]string, 0, len(dirs))
	for _, d := range dirs {
		p, err := filepath.Abs(d)
		if d == "" || err != nil {
			return nil, nil, nil, none, usageErr("--project takes a folder")
		}
		projects = append(projects, p)
	}
	if err := serve.CheckAgentProjects(home, projects); err != nil {
		return nil, nil, nil, none, &exitCode{exitUsage, err}
	}
	data, version, err := serve.LoadAgentRules(a.version)
	if err != nil {
		return nil, nil, nil, none, &exitCode{exitError, fmt.Errorf("nothing was checked: %s", visible(err.Error()))}
	}
	o := agentcheck.Options{Home: home, Projects: projects, Rules: data.Rules, Places: data.Places,
		Programs: data.Programs, Crontab: agentsCrontab, LaunchFolders: agentsFolders}
	var notes []string
	if kept {
		m, note, err := serve.AgentsKept(home)
		if err != nil {
			notes = []string{note, err.Error()}
		}
		o.Ignore = m
	}
	res, err := agentcheck.Scan(a.ctx, o)
	stopped := a.ctx.Err() != nil
	if err != nil && !stopped {
		return nil, nil, nil, none, &exitCode{exitError, fmt.Errorf("%s", visible(err.Error()))}
	}
	files, jobs, counts := serve.AgentsResult(res)
	counts.RulesVersion, counts.Cancelled, counts.Notes = version, stopped, notes
	return files, jobs, res.Access, counts, nil
}

func newAgentsScanCmd(a *app) *cobra.Command {
	var asJSON bool
	var dirs []string
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Check agent files. Changes nothing",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			files, jobs, _, counts, err := a.checkAgents(dirs, true)
			if err != nil {
				return err
			}
			if asJSON {
				// The path to act with may hold characters that must not reach a
				// terminal: only the display path is printed.
				for i := range files {
					files[i].Path = ""
				}
				for i := range jobs {
					jobs[i].Path = ""
				}
				enc := json.NewEncoder(a.stdout)
				enc.SetEscapeHTML(false)
				enc.SetIndent("", "  ")
				if err := enc.Encode(struct {
					Files []serve.AgentsFile `json:"files"`
					// The list takes the place of the count of the same name.
					Jobs []serve.AgentsJob `json:"jobs"`
					serve.AgentsCounts
				}{files, jobs, counts}); err != nil {
					return &exitCode{exitError, err}
				}
			} else {
				home, err := paths.Expand("~")
				if err != nil {
					return &exitCode{exitError, err}
				}
				printAgents(a.stdout, home, files, jobs, counts)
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

var jobKinds = map[string]string{
	agentcheck.JobHook: "Hook", agentcheck.JobTask: "Scheduled task",
	agentcheck.JobLaunchd: "Launch job", agentcheck.JobCron: "Cron line",
}

func jobPlace(j serve.AgentsJob) string {
	if j.Kind == agentcheck.JobCron {
		return "your cron table"
	}
	return visible(j.DisplayPath)
}

// printJobs writes the jobs that were read; the others are with what was not
// checked.
func printJobs(w io.Writer, home string, jobs []serve.AgentsJob) {
	titled := false
	for _, j := range jobs {
		if j.Unreadable {
			continue
		}
		if !titled {
			titled = true
			fmt.Fprintln(w, "Jobs that run by themselves")
			fmt.Fprintln(w, "Preen cannot tell who set these up.")
		}
		fmt.Fprintf(w, "  %s: %s\n", jobKinds[j.Kind], jobPlace(j))
		fmt.Fprintf(w, "    %s\n", visible(j.When))
		if j.Command != "" {
			fmt.Fprintf(w, "    %s\n", visible(j.Command))
		}
		if j.StartsAgent {
			fmt.Fprintln(w, "    starts an agent")
		}
		if j.StartsScript {
			fmt.Fprintln(w, "    starts a script that was not read")
		}
		if j.Kept {
			fmt.Fprintln(w, "    you chose to keep it")
		}
		for _, x := range j.Findings {
			if x.InFile {
				continue
			}
			fmt.Fprintf(w, "    line %d, %s: %s\n", x.Line, visible(x.Severity), visible(x.Reason))
			fmt.Fprintf(w, "      %s\n", visible(x.Excerpt))
		}
		switch {
		case j.Kind == agentcheck.JobCron:
			fmt.Fprintln(w, "    Remove it with crontab -e.")
			if len(j.Findings) > 0 {
				fmt.Fprintf(w, "    Keep it with preen agents ignore add --cron %s\n", visible(j.Key))
			}
		case j.Kind != agentcheck.JobLaunchd || len(j.Findings) == 0:
		// preen startup changes only the launch agents of the person.
		case filepath.Dir(j.Path) == filepath.Join(home, "Library/LaunchAgents"):
			fmt.Fprintln(w, "    Turn it off with preen startup.")
		default:
			fmt.Fprintln(w, "    Turn it off in System Settings, General, Login Items & Extensions.")
		}
	}
}

// printWhere says where a file was read from and what loads it.
func printWhere(w io.Writer, f serve.AgentsFile) {
	if f.DisplayRealPath != "" {
		fmt.Fprintf(w, "    links to %s\n", visible(f.DisplayRealPath))
	}
	if f.ImportedBy != "" {
		fmt.Fprintf(w, "    named in %s\n", visible(f.ImportedBy))
	}
}

func printAgents(w io.Writer, home string, files []serve.AgentsFile, jobs []serve.AgentsJob, c serve.AgentsCounts) {
	agent := ""
	for _, f := range files {
		if len(f.Findings) == 0 {
			continue
		}
		if f.Agent != agent {
			agent = f.Agent
			fmt.Fprintf(w, "%s\n", visible(agent))
		}
		fmt.Fprintf(w, "  %s\n", visible(f.DisplayPath))
		for _, p := range f.DisplayAlsoAt {
			fmt.Fprintf(w, "    the same file also at %s\n", visible(p))
		}
		printWhere(w, f)
		for _, x := range f.Findings {
			fmt.Fprintf(w, "    line %d, %s: %s\n", x.Line, visible(x.Severity), visible(x.Reason))
			fmt.Fprintf(w, "      %s\n", visible(x.Excerpt))
		}
		if f.MoreFindings > 0 {
			fmt.Fprintf(w, "    and %d more that are not shown\n", f.MoreFindings)
		}
	}
	printJobs(w, home, jobs)
	not := c.NotChecked.TooLarge + c.NotChecked.Unreadable + c.NotChecked.Incomplete + c.JobsNotChecked
	if not > 0 {
		fmt.Fprintln(w, "Not checked:")
		for _, f := range files {
			why := ""
			switch {
			case f.TooLarge:
				why = "too large"
			case f.Unreadable && f.ErrorKind == "link":
				why = "is a link"
			case f.Unreadable && f.ErrorKind == "secret":
				why = "has the name of a secret file, so it is not opened"
			case f.Unreadable && f.ErrorKind == "outside":
				why = "is outside your home folder, so it is not opened"
			case f.Unreadable && f.ErrorKind == "refused":
				why = "is in a place Preen does not read through a link or an @ line"
			case f.Unreadable:
				why = "cannot be read"
			case f.Incomplete:
				why = "only partly checked"
			default:
				continue
			}
			fmt.Fprintf(w, "  %s (%s)\n", visible(f.DisplayPath), why)
			printWhere(w, f)
		}
		for _, j := range jobs {
			if j.Unreadable {
				why := "cannot be read"
				switch j.ErrorKind {
				case "link":
					why = "is a link"
				case "parse":
					why = "could not be understood"
				}
				fmt.Fprintf(w, "  %s (%s)\n", jobPlace(j), why)
				if j.Command != "" {
					fmt.Fprintf(w, "    %s\n", visible(j.Command))
				}
			}
		}
	}
	if c.Truncated {
		fmt.Fprintln(w, "Some files or jobs were not checked: there were too many, a folder was too deep, or the check took too long.")
	}
	if c.Cancelled {
		fmt.Fprintln(w, "The check was stopped, so some files were not checked.")
	}
	for _, n := range c.Notes {
		fmt.Fprintln(w, visible(n))
	}
	if c.High+c.Medium+c.Low == 0 && c.Complete() {
		// What was kept may hold findings, which are not sent again.
		kept := c.Kept > 0 || slices.ContainsFunc(jobs, func(j serve.AgentsJob) bool { return j.Kept })
		if kept {
			fmt.Fprintln(w, "Nothing new was found.")
		} else {
			fmt.Fprintln(w, "Nothing found.")
		}
	}
	fmt.Fprintf(w, "%d files, %d kept, %d not checked. Findings: %d high, %d medium, %d low.\n",
		c.Files, c.Kept, not, c.High, c.Medium, c.Low)
}

func openAgentsIgnore() (*ignore.Store, error) {
	home, err := paths.Expand("~")
	if err != nil {
		return nil, &exitCode{exitError, err}
	}
	st, err := ignore.OpenAgentsAt(home)
	if err != nil {
		return nil, &exitCode{exitError, err}
	}
	return st, nil
}

func newAgentsIgnoreCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ignore",
		Short: "Manage the list of agent files you chose to keep",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprint(a.stderr, cmd.UsageString())
			return &exitCode{exitUsage, nil}
		},
	}
	one := func(cmd *cobra.Command, args []string) error {
		if len(args) != 1 || args[0] == "" {
			return usageErr("%q takes one file path", cmd.CommandPath())
		}
		return nil
	}
	var dirs []string
	var cron string
	add := &cobra.Command{
		Use:   "add PATH | add --cron KEY",
		Short: "Keep a file, a launch job or a cron line until it changes",
		Args: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("cron") {
				return one(cmd, args)
			}
			if len(args) != 0 || cron == "" {
				return usageErr("%q takes a path or --cron KEY, not both", cmd.CommandPath())
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if cron != "" {
				return a.keepCronLine(cron, dirs)
			}
			return a.keepAgentFile(args[0], dirs)
		},
	}
	add.Flags().StringVar(&cron, "cron", "", "the key of a cron line, as scan prints it")
	add.Flags().StringArrayVar(&dirs, "project", nil, "the project folder the file belongs to")
	cmd.AddCommand(add, &cobra.Command{
		Use:   "remove PATH|KEY",
		Short: "Raise a file or a job again",
		Args:  one,
		RunE: func(cmd *cobra.Command, args []string) error {
			abs, err := filepath.Abs(args[0])
			if err != nil {
				return &exitCode{exitError, err}
			}
			st, err := openAgentsIgnore()
			if err != nil {
				return err
			}
			es, err := st.List()
			if err != nil {
				return &exitCode{exitError, err}
			}
			found := false
			for _, e := range es {
				// Also by the form the list command prints.
				match := e.Path == abs || visible(e.Path) == args[0]
				if e.Key != "" {
					match = e.Key == args[0] || visible(e.Key) == args[0]
				}
				if !match {
					continue
				}
				if _, err := st.Remove(e); err != nil {
					return &exitCode{exitError, err}
				}
				found = true
				fmt.Fprintf(a.stdout, "Removed: %s\n", visible(e.Path+e.Key))
			}
			if !found {
				fmt.Fprintln(a.stdout, "That file was not on the list.")
			}
			return nil
		},
	}, &cobra.Command{
		Use:   "list",
		Short: "Show what you chose to keep",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := openAgentsIgnore()
			if err != nil {
				return err
			}
			es, err := st.List()
			if err != nil {
				return &exitCode{exitError, err}
			}
			if len(es) == 0 {
				fmt.Fprintln(a.stdout, "The list is empty.")
			}
			for _, e := range es {
				if e.Key != "" {
					fmt.Fprintln(a.stdout, visible(e.Key))
					continue
				}
				fmt.Fprintf(a.stdout, "%s  %s\n", e.SHA256, visible(e.Path))
			}
			return nil
		},
	})
	return cmd
}

// keepAgentFile checks the file or launch job first and keeps it with the hash
// just read.
func (a *app) keepAgentFile(arg string, dirs []string) error {
	abs, err := filepath.Abs(arg)
	if err != nil {
		return &exitCode{exitError, err}
	}
	files, jobs, _, _, err := a.checkAgents(dirs, false)
	if err != nil {
		return err
	}
	var match []serve.AgentsFile
	for _, f := range files {
		if f.Path == abs || f.DisplayPath == arg {
			match = append(match, f)
		}
	}
	// A launch job is kept by its property list, in the same form as a file.
	for _, j := range jobs {
		if j.Kind == agentcheck.JobLaunchd && (j.Path == abs || j.DisplayPath == arg) {
			match = append(match, serve.AgentsFile{Path: j.Path, DisplayPath: j.DisplayPath, SHA256: j.SHA256,
				Unreadable: j.Unreadable, Findings: j.Findings})
		}
	}
	no := func(why string) error { return &exitCode{exitError, fmt.Errorf("%s: %s", visible(arg), why)} }
	switch {
	case len(match) != 1:
		return no("this is not one of the agent files or jobs that are checked. For a file of a project give --project DIR")
	case match[0].TooLarge || match[0].Unreadable || match[0].Incomplete:
		return no("the file could not be fully checked, so it is not kept")
	case len(match[0].Findings) == 0 && !jobFound(jobs, match[0].Path):
		fmt.Fprintf(a.stdout, "Nothing was found in %s, so nothing is kept.\n", visible(match[0].DisplayPath))
		return nil
	}
	st, err := openAgentsIgnore()
	if err != nil {
		return err
	}
	if err := st.Replace(ignore.Entry{SHA256: match[0].SHA256, Path: match[0].Path}); err != nil {
		return &exitCode{exitError, err}
	}
	fmt.Fprintf(a.stdout, "Kept: %s\n", visible(match[0].DisplayPath))
	return nil
}

// jobFound says whether a hook or task of the file has a finding: it is kept
// through its file.
func jobFound(jobs []serve.AgentsJob, path string) bool {
	for _, j := range jobs {
		if (j.Kind == agentcheck.JobHook || j.Kind == agentcheck.JobTask) && j.Path == path && len(j.Findings) > 0 {
			return true
		}
	}
	return false
}

// keepCronLine keeps a cron line that the table holds now and that has a finding.
func (a *app) keepCronLine(key string, dirs []string) error {
	if strings.TrimSpace(key) != key || !strings.HasPrefix(key, "cron:") {
		return usageErr("--cron takes a key, as scan prints it")
	}
	_, jobs, _, _, err := a.checkAgents(dirs, false)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if j.Kind != agentcheck.JobCron || j.Key != key || len(j.Findings) == 0 {
			continue
		}
		st, err := openAgentsIgnore()
		if err != nil {
			return err
		}
		if err := st.Add(ignore.Entry{Key: key}); err != nil {
			return &exitCode{exitError, err}
		}
		fmt.Fprintf(a.stdout, "Kept: %s\n", visible(key))
		return nil
	}
	return &exitCode{exitError, fmt.Errorf("%s: no cron line with a finding has this key", visible(key))}
}
