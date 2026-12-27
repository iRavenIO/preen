package agentcheck

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plistx"
)

const maxLaunchFiles = 2000

// jobFolder is one folder of property lists: where it is read, and the path it
// is shown with.
type jobFolder struct{ abs, display string }

// launchFolders gives the folders of the options, else the three of launchd.
// In a test build the two of the system are in the fake system root, or left
// out when there is none.
func launchFolders(o Options, resolvedHome string) []jobFolder {
	var out []jobFolder
	if o.LaunchFolders != nil {
		for _, f := range o.LaunchFolders {
			out = append(out, jobFolder{f, f})
		}
		return out
	}
	const user = "Library/LaunchAgents"
	out = append(out, jobFolder{filepath.Join(resolvedHome, user), filepath.Join(o.Home, user)})
	for _, f := range []string{"/Library/LaunchAgents", "/Library/LaunchDaemons"} {
		if p, err := paths.SystemPath(f); err == nil {
			out = append(out, jobFolder{p, p})
		}
	}
	return out
}

// launchJobs reads the property lists of the folders. cut is set when a folder
// holds too many or the time ran out.
func (c *jobCheck) launchJobs(ctx context.Context, folders []jobFolder) (jobs []Job, cut bool) {
	for _, f := range folders {
		notRead := func(path, why string) {
			jobs = append(jobs, Job{Kind: JobLaunchd, Path: path, Unreadable: true, ErrorKind: why})
		}
		d, err := fsx.OpenRoot(f.abs)
		if err != nil {
			switch {
			case errors.Is(err, unix.ENOENT):
			case errors.Is(err, fsx.ErrLink):
				notRead(f.display, "link")
			default:
				notRead(f.display, errKind(err))
			}
			continue
		}
		names, err := d.Names()
		if err != nil {
			notRead(f.display, errKind(err))
		}
		n := 0
		for _, name := range names {
			if len(name) <= len(".plist") || !strings.EqualFold(name[len(name)-len(".plist"):], ".plist") {
				continue
			}
			if n >= maxLaunchFiles || c.stop(ctx) {
				cut = true
				break
			}
			n++
			shown := filepath.Join(f.display, name)
			id, _, err := d.Lstat(name)
			switch {
			case err != nil:
				notRead(shown, errKind(err))
				continue
			case id.Type == unix.S_IFLNK:
				notRead(shown, "link")
				continue
			case id.Type != unix.S_IFREG:
				continue
			}
			data, tooLarge, why := readFile(filepath.Join(f.abs, name), maxFileBytes)
			switch {
			case why != "":
				notRead(shown, why)
				continue
			case tooLarge:
				notRead(shown, "too-large")
				continue
			}
			v, err := plistx.Parse(data)
			dict, ok := v.(map[string]any)
			if err != nil || !ok {
				notRead(shown, "parse")
				continue
			}
			argv := programArguments(dict)
			if len(argv) == 0 {
				continue
			}
			j := Job{Kind: JobLaunchd, Path: shown, SHA256: hashOf(data), When: launchWhen(dict)}
			wd, _ := dict["WorkingDirectory"].(string)
			inDir := tempPath(wd, c.o.Home) || hiddenFolder(wd)
			unsplit, short := c.fillIn(ctx, &j, launchVariables(dict, c.o.Home)+quoteArgs(argv), 0, inDir)
			cut = cut || short
			flagged, show := len(j.Findings) > 0, listed(&j)
			if show {
				c.keep(&j, shown)
			}
			jobs = append(jobs, jobLines(j, unsplit, flagged, show)...)
		}
		d.Close()
	}
	return jobs, cut
}

// launchVariables writes the variables of a job that change what it runs or
// loads before its command, as a shell would set them.
func launchVariables(d map[string]any, home string) string {
	env, _ := d["EnvironmentVariables"].(map[string]any)
	out := ""
	for _, name := range []string{"BASH_ENV", "ENV", "ZDOTDIR", "DYLD_INSERT_LIBRARIES", "SHELL", "PATH"} {
		v, ok := env[name].(string)
		if !ok {
			continue
		}
		if loads, temp := variable(name+"="+v, home); loads || temp {
			out += name + "=" + quoteArgs([]string{v}) + " "
		}
	}
	return out
}

// programArguments is what launchd runs. Program, when set, is the file that
// runs, and the first argument is only its name.
func programArguments(d map[string]any) []string {
	var out []string
	if a, ok := d["ProgramArguments"].([]any); ok {
		for _, x := range a {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	if p, ok := d["Program"].(string); ok && p != "" {
		if len(out) == 0 {
			return []string{p}
		}
		out[0] = p
	}
	return out
}

func number(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case uint64:
		return int64(n), n < 1<<62
	}
	return 0, false
}

func every(seconds int64) string {
	for _, u := range []struct {
		n    int64
		name string
	}{{86400, "day"}, {3600, "hour"}, {60, "minute"}, {1, "second"}} {
		if seconds%u.n == 0 {
			if seconds == u.n {
				return "every " + u.name
			}
			return fmt.Sprintf("every %d %ss", seconds/u.n, u.name)
		}
	}
	return whenUnknown
}

var weekdays = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

var months = []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}

// calendarWords says one calendar time in words; -1 means every value.
func calendarWords(minute, hour, day, month, weekday int64) string {
	if minute > 59 || hour > 23 || day > 31 || month > 12 || weekday > 7 || day == 0 || month == 0 {
		return whenUnknown
	}
	var at string
	switch {
	case hour >= 0 && minute >= 0:
		at = fmt.Sprintf("at %02d:%02d", hour, minute)
	case hour >= 0:
		at = fmt.Sprintf("every minute of hour %d", hour)
	case minute >= 0:
		at = fmt.Sprintf("every hour at minute %d", minute)
	default:
		at = "every minute"
	}
	var on []string
	switch {
	case weekday >= 0 && day >= 0:
		// cron and launchd run the job when either one matches.
		on = append(on, fmt.Sprintf("on %s or on day %d of the month", weekdays[weekday], day))
	case weekday >= 0:
		on = append(on, "on "+weekdays[weekday])
	case day >= 0:
		on = append(on, fmt.Sprintf("on day %d of the month", day))
	}
	if month >= 0 {
		on = append(on, "in "+months[month-1])
	}
	if len(on) == 0 && hour >= 0 {
		on = []string{"every day"}
	}
	return strings.Join(append(on, at), " ")
}

func calendarEntry(v any) string {
	d, ok := v.(map[string]any)
	if !ok {
		return whenUnknown
	}
	f := map[string]int64{"Minute": -1, "Hour": -1, "Day": -1, "Month": -1, "Weekday": -1}
	for k, x := range d {
		n, ok := number(x)
		if _, known := f[k]; !known || !ok || n < 0 {
			return whenUnknown
		}
		f[k] = n
	}
	return calendarWords(f["Minute"], f["Hour"], f["Day"], f["Month"], f["Weekday"])
}

// launchWhen says in plain words when launchd starts the job.
func launchWhen(d map[string]any) string {
	var parts []string
	if d["RunAtLoad"] == true {
		parts = append(parts, "when it is loaded")
	}
	if m, ok := d["KeepAlive"].(map[string]any); d["KeepAlive"] == true || ok && len(m) > 0 {
		parts = append(parts, "kept running")
	}
	if v, ok := d["StartInterval"]; ok {
		if n, ok := number(v); ok && n > 0 {
			parts = append(parts, every(n))
		} else {
			parts = append(parts, whenUnknown)
		}
	}
	if v, ok := d["StartCalendarInterval"]; ok {
		list, isList := v.([]any)
		if !isList {
			list = []any{v}
		}
		for i, e := range list {
			if i == 4 {
				parts = append(parts, "and at other times")
				break
			}
			parts = append(parts, calendarEntry(e))
		}
	}
	if list, ok := d["WatchPaths"].([]any); ok && len(list) > 0 {
		first, _ := list[0].(string)
		w := "when " + escapeString(first) + " changes"
		if len(list) > 1 {
			w = fmt.Sprintf("when %s or %d other paths change", escapeString(first), len(list)-1)
		}
		parts = append(parts, w)
	}
	if d["StartOnMount"] == true {
		parts = append(parts, "when a disk is mounted")
	}
	if list, ok := d["QueueDirectories"].([]any); ok && len(list) > 0 {
		parts = append(parts, "when a folder it watches holds files")
	}
	if m, ok := d["Sockets"].(map[string]any); ok && len(m) > 0 {
		parts = append(parts, "when a connection arrives")
	}
	if len(parts) == 0 {
		return whenUnknown
	}
	return strings.Join(parts, ", ")
}
