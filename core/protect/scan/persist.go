package scan

import (
	"errors"
	"io"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/protect/rules"
	"github.com/iRavenIO/preen/core/startup"
)

type launchFolder struct {
	path string
	kind string // shown to the person
}

func (s *scanner) launchFolders() []launchFolder {
	return []launchFolder{
		{filepath.Join(s.home, "Library/LaunchAgents"), "Launch agent"},
		{"/Library/LaunchAgents", "Launch agent"},
		{"/Library/LaunchDaemons", "Launch daemon"},
	}
}

// scanPersistence reads the launch agents and daemons. Each item names a
// program, and that program is scanned. The plist itself is matched too, by
// its path and label.
func (s *scanner) scanPersistence() {
	for _, lf := range s.launchFolders() {
		if s.ctx.Err() != nil {
			return
		}
		s.progress(lf.path)
		d, err := fsx.OpenRoot(s.disk(lf.path))
		if err != nil {
			if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ENOTDIR) {
				s.addNotRead(lf.path, why(err))
			}
			continue
		}
		entries, err := d.List()
		if err != nil {
			s.addNotRead(lf.path, why(err))
			d.Close()
			continue
		}
		n := 0
		for _, e := range entries {
			if s.ctx.Err() != nil {
				break
			}
			if !strings.HasSuffix(e.Name, ".plist") {
				continue
			}
			if e.Type == unix.S_IFLNK {
				s.addNotRead(filepath.Join(lf.path, e.Name), "a link, not followed")
				continue
			}
			if e.Type != unix.S_IFREG {
				continue
			}
			if n++; n > MaxLaunchItems {
				s.notes = append(s.notes, "More launch items than Preen reads in one folder: "+lf.path+".")
				break
			}
			s.launchItem(d, lf, e.Name)
		}
		d.Close()
	}
}

func (s *scanner) launchItem(d *fsx.Dir, lf launchFolder, name string) {
	plist := filepath.Join(lf.path, name)
	f, err := d.OpenFile(name)
	if err != nil {
		if !errors.Is(err, unix.ENOENT) {
			s.addNotRead(plist, why(err))
		}
		return
	}
	var self Seen
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) == nil {
		self = SeenOf(&st)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxPlistBytes+1))
	f.Close()
	if err != nil || len(data) > MaxPlistBytes || len(data) == 0 {
		s.addNotRead(plist, "too large or not readable")
		return
	}
	keys, err := apps.ParseLaunchKeysFound(data, name, startup.IsInterpreter, s.exists)
	if err != nil {
		s.addNotRead(plist, "not a valid launch item")
		return
	}
	s.counts.LaunchItems++
	label := keys.Label
	disabled := keys.Disabled != nil && *keys.Disabled
	// Any enabled item starts by itself: at login, on a timer, or when a file
	// changes.
	atLogin := !disabled
	if keys.BundleProgram != "" && keys.Program == "" {
		s.addNotRead(plist, "its program is inside an app and was not checked")
	}
	started := lf.kind + " " + describeLabel(label, name)

	// The item's own file: its path and label may match a rule.
	var facts rules.Facts
	facts.Path, facts.Size, facts.Label, facts.Head = plist, int64(len(data)), label, data
	facts.SHA256 = sha256Of(data)
	if res := s.set.MatchFileResult(facts); len(res.Matches) > 0 && s.within(plist) {
		c := s.cands[plist]
		if c == nil {
			c = &cand{path: plist}
			s.cands[plist] = c
		}
		c.info = &fileInfo{read: true, size: int64(len(data)), sha: hexOf(facts.SHA256), matches: res.Matches, seen: self}
		c.matches = res.Matches
		c.startedBy = append(c.startedBy, "It is the "+strings.ToLower(started)+" itself.")
		c.atLogin = atLogin
	}
	progs := []string{keys.Program, keys.Script}
	if keys.ProgramHidden {
		// The parser would not name the program (a path with a character it
		// does not show, or a whole command line). Take the raw entries.
		raw, _ := apps.ParsePrograms(data, name)
		for _, r := range raw {
			if r != keys.BundleProgram {
				progs = append(progs, r)
			}
		}
		if len(raw) == 0 || (len(raw) == 1 && raw[0] == keys.BundleProgram) {
			s.addNotRead(plist, "its program could not be named")
		}
	}
	seen := map[string]bool{}
	for _, prog := range progs {
		if prog == "" || seen[prog] {
			continue
		}
		seen[prog] = true
		if !filepath.IsAbs(prog) {
			s.addNotRead(plist, "its program could not be named")
			continue
		}
		if !s.within(prog) {
			continue
		}
		c := s.program(prog, label, "")
		if c == nil {
			continue
		}
		if (keys.ProgramHidden || filepath.Clean(prog) != prog) && (c.gone || c.info == nil) {
			s.addNotRead(plist, "its program could not be named or read")
		}
		c.startedBy = appendOnce(c.startedBy, started+" ("+plist+")")
		c.atLogin = c.atLogin || atLogin
	}
}

// exists says whether a file or folder is at a path of the Mac. A link is not
// followed.
func (s *scanner) exists(p string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	m, err := s.mapSystemLink(filepath.Clean(p))
	if err != nil {
		return false
	}
	var st unix.Stat_t
	return unix.Lstat(s.disk(m), &st) == nil
}

func describeLabel(label, file string) string {
	if label == "" {
		label = strings.TrimSuffix(file, ".plist")
	}
	return label
}

func appendOnce(l []string, v string) []string {
	for _, x := range l {
		if x == v {
			return l
		}
	}
	return append(l, v)
}
