package scan

import (
	"path/filepath"
	"strconv"
	"strings"
)

// protectedPrefixes are the places macOS guards: a program there is not
// scanned, and a process that runs from there is not judged.
var protectedPrefixes = []string{"/System", "/usr/bin", "/usr/sbin", "/usr/libexec", "/usr/lib", "/bin", "/sbin", "/Library/Apple"}

func protectedPath(p string) bool {
	// The data volume is mounted inside /System, but it holds the person's and
	// the programs' own files, so it is not protected.
	if hasPrefixDir(p, "/System/Volumes/Data") {
		p = strings.TrimPrefix(p, "/System/Volumes/Data")
		if p == "" {
			p = "/"
		}
	}
	for _, d := range protectedPrefixes {
		if hasPrefixDir(p, d) {
			return true
		}
	}
	return false
}

// scanProcesses looks at the running processes. A process matches a rule
// through its file. A process whose file is gone is looked at for suspicion
// only.
func (s *scanner) scanProcesses() {
	src := s.sm.Processes
	if src == nil {
		src = realProcesses
	}
	list, unreadable, err := src()
	if err != nil {
		s.notes = append(s.notes, "The list of running programs could not be read: "+err.Error())
	}
	if unreadable > 0 {
		s.notes = append(s.notes, plural(unreadable, "running program", "running programs")+" could not be inspected.")
	}
	s.progress("Running programs")
	byPID := map[int]Proc{}
	for _, p := range list {
		byPID[p.PID] = p
	}
	noPath := 0
	defer func() {
		if noPath > 0 {
			s.notes = append(s.notes, plural(noPath, "running program has", "running programs have")+" no file path, so Preen could not look at it.")
		}
	}()
	for _, p := range list {
		if s.ctx.Err() != nil {
			return
		}
		s.counts.Processes++
		if p.Exe == "" || !filepath.IsAbs(p.Exe) {
			noPath++
			continue
		}
		if !s.within(p.Exe) {
			continue
		}
		if protectedPath(p.Exe) {
			continue
		}
		c := s.program(p.Exe, "", p.BundleID)
		if c == nil {
			continue
		}
		c.running = true
		c.pids = append(c.pids, p.PID)
		if c.user == "" {
			c.user = p.User
			if c.user == "" {
				c.user = "user " + strconv.Itoa(int(p.UID))
			}
		}
		if par, ok := byPID[p.PPID]; ok && c.parent == "" {
			c.parent = filepath.Base(par.Exe) + " (" + strconv.Itoa(par.PID) + ")"
		} else if c.parent == "" && p.PPID == 1 {
			c.parent = "launchd (1)"
		}
	}
}
