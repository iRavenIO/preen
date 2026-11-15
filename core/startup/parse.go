package startup

import (
	"regexp"
	"strconv"
	"strings"

	"gitlab.com/koushamad/preen/core/apps"
)

// The parsers of launchctl text. launchctl's output is not an API, so each
// parser is strict: a text it does not expect makes its figure unknown (ok
// false), never "off" or "not loaded". They keep the few values they name and
// skip every block they do not name, so the arguments and the environment of a
// job, which print holds, are dropped as they are read. No error or result
// carries a line of the text.

// svcInfo is what the print of one service says that the list needs.
type svcInfo struct {
	Path       string // "path", the plist or "(submitted by ...)"
	HasPath    bool
	Type       string
	State      string
	ManagedBy  string
	Parent     string // "parent bundle identifier"
	Program    string // "program", only when an absolute path
	ProgramID  string // "program identifier"
	PID        int
	HasPID     bool
	HasProgram bool
}

// svcKeys are the one-level keys of a service block that parseService keeps.
var svcKeys = map[string]bool{
	"path": true, "type": true, "state": true, "managed_by": true,
	"parent bundle identifier": true, "program": true, "program identifier": true, "pid": true,
}

// standaloneLines are the lines of a service block at the first level that are
// text and not "key = value". The print of a service registered through
// service management has one. Each is read only as it is written.
var standaloneLines = map[string]bool{
	"\tsubmitted job. ignore execute allowed": true,
}

// splitBlock checks that text is one block: its first line is header + " = {"
// and its last is "}", and returns the lines between. Empty lines at both ends
// are ignored.
func splitBlock(text, header string) ([]string, bool) {
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	if len(lines) < 2 || lines[0] != header+" = {" || lines[len(lines)-1] != "}" {
		return nil, false
	}
	return lines[1 : len(lines)-1], true
}

// scanLevel reads the lines of a block one level deep. A line is "\tkey =
// value" or opens a nested block with "\tkey = {" and ends at the line "\t}".
// Of the values only those of the keys in want are returned, and of the nested
// blocks only those named in blocks (their inner lines). A key met twice, a
// line of another shape and a block that is not closed make it fail.
func scanLevel(body []string, want map[string]bool, blocks map[string]bool) (kv map[string]string, inner map[string][]string, ok bool) {
	kv, inner = map[string]string{}, map[string][]string{}
	seen := map[string]bool{}
	for i := 0; i < len(body); i++ {
		line := body[i]
		if line == "" {
			continue
		}
		if len(line) < 2 || line[0] != '\t' || line[1] == '\t' || line[1] == ' ' {
			return nil, nil, false
		}
		rest := line[1:]
		if name, found := strings.CutSuffix(rest, " = {"); found {
			j := -1
			for k := i + 1; k < len(body); k++ {
				if body[k] == "\t}" {
					j = k
					break
				}
			}
			if j < 0 {
				return nil, nil, false
			}
			for _, inside := range body[i+1 : j] {
				if inside != "" && !strings.HasPrefix(inside, "\t\t") {
					return nil, nil, false
				}
			}
			if blocks[name] {
				if seen["{"+name] {
					return nil, nil, false
				}
				seen["{"+name] = true
				inner[name] = body[i+1 : j]
			}
			i = j
			continue
		}
		if standaloneLines[line] {
			continue
		}
		key, val, found := strings.Cut(rest, " = ")
		if !found || key == "" {
			return nil, nil, false
		}
		if want[key] {
			if seen[key] {
				return nil, nil, false
			}
			seen[key] = true
			kv[key] = strings.TrimRight(val, " ")
		}
	}
	return kv, inner, true
}

// modeSuffix is the mode that launchctl prints after a program identifier, as
// in "Contents/MacOS/helper (mode: 1)". It is not part of the path.
var modeSuffix = regexp.MustCompile(` \(mode: [0-9]+\)$`)

// parseService reads the text of "launchctl print <domain>/<label>" for a
// service of domain (gui/<uid> or system).
func parseService(text, domain, label string) (svcInfo, bool) {
	body, ok := splitBlock(text, domain+"/"+label)
	if !ok {
		return svcInfo{}, false
	}
	kv, _, ok := scanLevel(body, svcKeys, nil)
	if !ok {
		return svcInfo{}, false
	}
	var s svcInfo
	s.Path, s.HasPath = kv["path"]
	s.Type, s.State, s.ManagedBy = kv["type"], kv["state"], kv["managed_by"]
	s.Parent, s.ProgramID = kv["parent bundle identifier"], modeSuffix.ReplaceAllString(kv["program identifier"], "")
	if v, has := kv["program"]; has && apps.ShownPath(v) {
		s.Program, s.HasProgram = v, true
	}
	if v, has := kv["pid"]; has {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return svcInfo{}, false
		}
		s.PID, s.HasPID = n, true
	}
	return s, true
}

// parseDomain reads the text of "launchctl print gui/<uid>" or "launchctl
// print system": the services of the domain with their pid, 0 when none runs.
func parseDomain(text, domain string) (map[string]int, bool) {
	body, ok := splitBlock(text, domain)
	if !ok {
		return nil, false
	}
	_, inner, ok := scanLevel(body, nil, map[string]bool{"services": true})
	if !ok {
		return nil, false
	}
	lines, has := inner["services"]
	if !has {
		return nil, false
	}
	out := map[string]int{}
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		pidTok, rest, ok1 := cutField(t)
		statusTok, label, ok2 := cutField(rest)
		if !ok1 || !ok2 || label == "" {
			return nil, false
		}
		pid, ok := pidField(pidTok)
		if !ok || !statusField(statusTok) {
			return nil, false
		}
		if prev, dup := out[label]; dup && prev != pid {
			return nil, false
		}
		out[label] = pid
	}
	return out, true
}

func cutField(s string) (field, rest string, ok bool) {
	i := strings.IndexAny(s, " \t")
	if i <= 0 {
		return "", "", false
	}
	return s[:i], strings.TrimLeft(s[i:], " \t"), true
}

func pidField(tok string) (int, bool) {
	if tok == "-" {
		return 0, true
	}
	n, err := strconv.Atoi(tok)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// statusParens is the status token launchctl prints for some services of a
// domain: a few lower-case letters in parentheses.
var statusParens = regexp.MustCompile(`^\([a-z]{1,8}\)$`)

func statusField(tok string) bool {
	if tok == "-" || statusParens.MatchString(tok) {
		return true
	}
	_, err := strconv.Atoi(tok)
	return err == nil
}

// parseList reads the text of "launchctl list": a header line and one line
// per job, "PID<tab>Status<tab>Label". The result maps a label to its pid, 0
// when it does not run, and -1 when the label is listed twice with different
// pids.
func parseList(text string) (map[string]int, bool) {
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 || lines[0] != "PID\tStatus\tLabel" {
		return nil, false
	}
	out := map[string]int{}
	for _, l := range lines[1:] {
		f := strings.Split(l, "\t")
		if len(f) != 3 || f[2] == "" {
			return nil, false
		}
		pid, ok := pidField(f[0])
		if !ok || !statusField(f[1]) {
			return nil, false
		}
		if prev, dup := out[f[2]]; dup && prev != pid {
			pid = -1
		}
		out[f[2]] = pid
	}
	return out, true
}

var disabledLine = regexp.MustCompile(`^"([^"]+)" => (disabled|enabled|true|false)$`)

// parseDisabled reads the text of "launchctl print-disabled": the overrides of
// a domain, label to true for disabled. Two shapes are read, each only as it
// is written: the block at the left edge with its entries one tab in, and the
// block one tab in, after a blank line, with its entries two tabs in.
func parseDisabled(text string) (map[string]bool, bool) {
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	if len(lines) < 2 {
		return nil, false
	}
	var indent string
	switch lines[0] {
	case "disabled services = {":
	case "\tdisabled services = {":
		indent = "\t"
	default:
		return nil, false
	}
	if lines[len(lines)-1] != indent+"}" {
		return nil, false
	}
	out := map[string]bool{}
	for _, l := range lines[1 : len(lines)-1] {
		if l == "" {
			continue
		}
		rest, ok := strings.CutPrefix(l, indent+"\t")
		if !ok {
			return nil, false
		}
		m := disabledLine.FindStringSubmatch(rest)
		if m == nil {
			return nil, false
		}
		off := m[2] == "disabled" || m[2] == "true"
		if prev, dup := out[m[1]]; dup && prev != off {
			return nil, false
		}
		out[m[1]] = off
	}
	return out, true
}
