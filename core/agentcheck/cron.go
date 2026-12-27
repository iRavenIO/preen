package agentcheck

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	crontabPath  = "/usr/bin/crontab"
	cronTimeout  = 5 * time.Second
	maxCronBytes = 1 << 20
	maxCronJobs  = 1000
)

// CronOutput is what the listing of the cron table left behind. Bad is set
// when it did not end by itself or its output was cut.
type CronOutput struct {
	Exit   int
	Stdout []byte
	Stderr []byte
	Bad    bool
}

// CronRunner runs the program at path with args, without a shell.
type CronRunner func(ctx context.Context, path string, args []string) (CronOutput, error)

// cronJobs lists the person's own cron table. No table is no job and no fault;
// any other failure is one job that could not be read.
func (c *jobCheck) cronJobs(ctx context.Context) (jobs []Job, cut bool) {
	run := c.o.Crontab
	if run == nil {
		run = runCrontab
	}
	limited, cancel := context.WithTimeout(ctx, cronTimeout)
	defer cancel()
	out, err := run(limited, crontabPath, []string{"-l"})
	notRead := func(why string) []Job { return []Job{{Kind: JobCron, Unreadable: true, ErrorKind: why}} }
	switch {
	case limited.Err() != nil:
		return notRead("time"), false
	case err != nil || out.Bad:
		return notRead("io"), false
	case len(out.Stdout) > maxCronBytes:
		return notRead("too-large"), false
	case out.Exit == 1 && strings.Contains(string(out.Stderr), "no crontab for"):
		return nil, false
	case out.Exit != 0:
		return notRead("io"), false
	}
	for i, line := range strings.Split(string(out.Stdout), "\n") {
		when, command, ok := cronLine(line)
		if !ok {
			continue
		}
		if len(jobs) >= maxCronJobs || c.stop(ctx) {
			return jobs, true
		}
		command = cronInput(command)
		j := Job{Kind: JobCron, When: when, SHA256: hashOf([]byte(line))}
		j.Key = "cron:" + j.SHA256
		unsplit, short := c.fill(ctx, &j, command, i+1)
		cut = cut || short
		flagged, show := len(j.Findings) > 0, listed(&j)
		if show {
			c.keep(&j, j.Key)
		}
		jobs = append(jobs, jobLines(j, unsplit, flagged, show)...)
	}
	return jobs, cut
}

// cronVariables change what the lines below run or load.
var cronVariables = map[string]bool{"SHELL": true, "PATH": true, "BASH_ENV": true, "ENV": true, "ZDOTDIR": true, "DYLD_INSERT_LIBRARIES": true}

const whenForAll = "for every line below"

// cronInput turns the unescaped % of a command into line ends: cron gives what
// follows the first one to the program as its input, which a shell runs.
func cronInput(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var out []byte
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && s[i+1] == '%':
			out = append(out, '%')
			i++
		case s[i] == '%':
			out = append(out, '\n')
		default:
			out = append(out, s[i])
		}
	}
	return string(out)
}

// cronLine splits one line of a cron table. Blank lines, comments and most
// variable lines are no job; one that changes what runs is judged. A line with
// no readable schedule is judged whole.
func cronLine(line string) (when, command string, ok bool) {
	l := strings.Trim(line, " \t\r")
	if l == "" || l[0] == '#' {
		return "", "", false
	}
	if k, v, eq := strings.Cut(l, "="); eq && isAssignment(strings.TrimRight(k, " \t")+"=") {
		k = strings.TrimRight(k, " \t")
		if !cronVariables[k] {
			return "", "", false
		}
		v = strings.Trim(v, " \t\"'")
		return whenForAll, k + "=" + quoteArgs([]string{v}), true
	}
	// A flag of the cron of macOS, before the schedule or before the command.
	const onPower = "@AppleNotOnBattery"
	if rest, ok := strings.CutPrefix(l, onPower); ok {
		l = strings.TrimLeft(rest, " \t")
		if l == "" {
			return "", "", false
		}
	}
	n := 5
	if l[0] == '@' {
		n = 1
	}
	rest := l
	var fields []string
	for len(fields) < n {
		i := strings.IndexAny(rest, " \t")
		if i < 0 {
			return whenUnknown, l, true
		}
		fields = append(fields, rest[:i])
		rest = strings.TrimLeft(rest[i:], " \t")
	}
	if after, ok := strings.CutPrefix(rest, onPower); ok {
		rest = strings.TrimLeft(after, " \t")
	}
	return cronWhen(strings.Join(fields, " ")), rest, true
}

var cronNames = map[string]string{
	"@reboot": "when the Mac starts", "@hourly": "every hour", "@daily": "every day at midnight", "@midnight": "every day at midnight",
	"@weekly": "every week", "@monthly": "every month", "@yearly": "every year", "@annually": "every year",
	"hourly": "every hour", "daily": "every day", "weekly": "every week", "monthly": "every month",
}

const cronPart = `(\*|\d+|jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec|sun|mon|tue|wed|thu|fri|sat)`

// cronField is one of the five fields. Other words are no schedule.
var cronField = regexp.MustCompile(`(?i)^` + cronPart + `([,/-]` + cronPart + `)*$`)

// cronWhen says a cron schedule in plain words.
func cronWhen(expr string) string {
	if w, ok := cronNames[strings.ToLower(expr)]; ok {
		return w
	}
	f := strings.Fields(expr)
	if len(f) != 5 {
		return whenUnknown
	}
	for _, x := range f {
		if !cronField.MatchString(x) {
			return whenUnknown
		}
	}
	if m, ok := strings.CutPrefix(f[0], "*/"); ok && strings.Join(f[1:], " ") == "* * * *" {
		if n, err := strconv.Atoi(m); err == nil && n > 0 && n < 60 && 60%n == 0 {
			return every(int64(n) * 60)
		}
	}
	var v [5]int64
	for i, x := range f {
		if x == "*" {
			v[i] = -1
			continue
		}
		n, err := strconv.Atoi(x)
		if err != nil || n < 0 {
			// Lists, ranges and names are shown as they are written.
			return "at the cron times " + strings.Join(f, " ")
		}
		v[i] = int64(n)
	}
	return calendarWords(v[0], v[1], v[2], v[3], v[4])
}
