package scan

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/fsx"
)

// This file checks what the person points at: one file, a folder or an app.
// Every plain file in it is judged as ScanFile judges it, so a file gets the
// same answer alone and in its folder.

// Limits of a check of a folder. Variables so that a test can lower them.
var (
	maxCheckEntries = MaxBundleEntries
	checkTimeout    = TotalTimeout
)

// CheckPath gives a Result about the file or folder at path and nothing else.
// It only reads and follows no link. What could not be judged is named, and the
// result is then never clean.
func CheckPath(ctx context.Context, o Options, path string) (Result, error) {
	return checkPath(ctx, o, path, seams{})
}

func checkPath(ctx context.Context, o Options, path string, sm seams) (Result, error) {
	if !ValidPath(path) {
		return Result{}, ErrPath
	}
	s, err := newScanner(o, sm)
	if err != nil {
		return Result{}, err
	}
	if err := fsx.ApplyProcessPolicies(); err != nil {
		return Result{}, errors.New("Preen could not stop cloud files from being downloaded, so nothing was checked: " + err.Error())
	}
	// A person types /tmp. Only the links macOS itself keeps are resolved.
	if mapped, err := s.mapSystemLink(path); err == nil {
		path = mapped
	}
	d, err := fsx.OpenRoot(s.disk(path))
	if errors.Is(err, unix.ENOTDIR) {
		r, err := scanFile(ctx, o, path, sm)
		if err == nil && archive(path) {
			r.Notes = append(r.Notes, archiveNote(1))
		}
		return r, err
	}
	timed, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	s.ctx = timed
	s.loadRules()
	if err != nil {
		s.addNotRead(path, why(err))
		return s.finish(), nil
	}
	defer d.Close()
	s.checkFolder(d, path)
	if ctx.Err() == nil && timed.Err() != nil {
		// Out of time is not a stop by the person: what was found is kept.
		s.ctx = ctx
		s.capped = true
		s.notes = append(s.notes, "Not everything in it was checked: it took too long.")
	}
	return s.finish(), nil
}

func (s *scanner) checkFolder(d *fsx.Dir, path string) {
	ruleNotes := len(s.notes)
	s.only = path
	if !s.sm.SkipPersistence {
		s.scanPersistence()
	}
	if !s.sm.SkipProcesses {
		s.scanProcesses()
	}
	// What the lists of launch items and processes could not read says nothing
	// about this folder.
	s.notes, s.notRead, s.notReadMore, s.incomplete, s.partly = s.notes[:ruleNotes], nil, 0, nil, nil
	c := &folderCheck{s: s}
	if quarantined(s.home, path) {
		s.addNotRead(path, "Preen's quarantine, not checked again")
	} else if id, err := d.Identity(); err != nil {
		s.addNotRead(path, why(err))
	} else {
		c.dev = id.Dev
		c.walk(d, path, 0)
	}
	for p, x := range s.cands {
		if len(x.matches) == 0 {
			delete(s.cands, p) // never a finding from suspicion alone
		}
	}
	if s.capped {
		s.notes = append(s.notes, "Not everything in it was checked: it holds more than "+itoa(maxCheckEntries)+" files and folders.")
	}
	if c.more > 0 {
		s.notes = append(s.notes, plural(c.more, "more file was", "more files were")+" not fully checked.")
	}
	if c.links > 0 {
		s.notes = append(s.notes, plural(c.links, "link was", "links were")+" not followed.")
	}
	if c.archives > 0 {
		s.notes = append(s.notes, archiveNote(c.archives))
	}
	if c.kept {
		s.notes = append(s.notes, "What is in Preen's quarantine was not checked again.")
	}
}

type folderCheck struct {
	s                           *scanner
	dev                         uint64
	seen, more, links, archives int
	kept                        bool // a quarantine folder was left out
}

func (c *folderCheck) walk(d *fsx.Dir, path string, depth int) {
	s := c.s
	entries, err := d.List()
	if err != nil {
		if !errors.Is(err, unix.ENOENT) {
			s.addNotRead(path, why(err))
		}
		return
	}
	// The files of a folder come before its folders, and an app's programs
	// before its other parts, so that the limit cuts what matters least.
	rank := func(e fsx.Entry) int {
		switch {
		case e.Type != unix.S_IFDIR:
			return 0
		case e.Name == "Contents" || e.Name == "MacOS":
			return 1
		}
		return 2
	}
	sort.SliceStable(entries, func(i, j int) bool { return rank(entries[i]) < rank(entries[j]) })
	for _, e := range entries {
		if s.ctx.Err() != nil || s.capped {
			return
		}
		if c.seen >= maxCheckEntries {
			s.capped = true
			return
		}
		c.seen++
		child := filepath.Join(path, e.Name)
		switch e.Type {
		case unix.S_IFLNK:
			c.links++
		case unix.S_IFREG:
			c.file(child)
		case unix.S_IFDIR:
			if quarantined(s.home, child) {
				c.kept = true
				continue
			}
			c.folder(d, e.Name, child, depth)
		}
	}
}

func (c *folderCheck) folder(d *fsx.Dir, name, child string, depth int) {
	if depth >= MaxDepth {
		c.s.addNotRead(child, "too deep")
		return
	}
	sub, err := d.OpenDir(name)
	if err != nil {
		if !errors.Is(err, unix.ENOENT) {
			c.s.addNotRead(child, why(err))
		}
		return
	}
	defer sub.Close()
	if id, err := sub.Identity(); err != nil {
		c.s.addNotRead(child, why(err))
	} else if !sameDevice(id.Dev, c.dev) {
		c.s.addNotRead(child, "on another disk")
	} else {
		c.walk(sub, child, depth+1)
	}
}

func (c *folderCheck) file(path string) {
	s := c.s
	s.counts.Files++
	s.progress(filepath.Dir(path))
	h, reason := s.openStrict(path)
	if reason == "gone" {
		delete(s.cands, path)
		return
	}
	before := len(s.incomplete)
	if reason == "" {
		defer h.close()
		if h.st.Size > MaxHashBytes {
			reason = "the file is too large"
		} else {
			reason = s.judge(h, path, idOf(&h.st))
		}
	}
	if archive(path) {
		c.archives++
	}
	if reason == "" {
		return
	}
	// The name with its reason stands in for the bare name the read left.
	delete(s.cands, path)
	s.incomplete = s.incomplete[:before]
	if before >= MaxListed {
		c.more++
		return
	}
	s.incomplete = append(s.incomplete, display(path)+" ("+reason+")")
}

// archive says whether a file is one that holds other files. It is checked as
// one file: its hash can match a rule, but nothing is unpacked.
func archive(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".zip", ".dmg", ".pkg", ".xip", ".iso", ".tar", ".tgz", ".gz", ".bz2", ".xz", ".7z", ".rar":
		return true
	}
	return false
}

func archiveNote(n int) string {
	return plural(n, "archive or disk image was", "archives or disk images were") + " checked only as a whole, not what is inside."
}
