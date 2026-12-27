package scan

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/protect/rules"
)

// This file scans one file, so that a file real-time protection holds can be
// planned and moved like any other finding. The monitor's word is not taken:
// the file is judged again as it is now.

// ErrPath is returned for a path ScanFile does not take.
var ErrPath = errors.New("scan: the path is not one Preen takes")

// ScanFile gives a Result about this one file. It reads, hashes and checks the
// signature of no other file. A finding is made only when a rule matches; a
// file that cannot be judged is named in Incomplete, never called clean.
func ScanFile(ctx context.Context, o Options, path string) (Result, error) {
	return scanFile(ctx, o, path, seams{})
}

func scanFile(ctx context.Context, o Options, path string, sm seams) (Result, error) {
	if !ValidPath(path) {
		return Result{}, ErrPath
	}
	s, err := newScanner(o, sm)
	if err != nil {
		return Result{}, err
	}
	if err := fsx.ApplyProcessPolicies(); err != nil {
		return Result{}, errors.New("Preen could not stop cloud files from being downloaded, so the file was not checked: " + err.Error())
	}
	ranOut := s.withLimit(ctx, TotalTimeout)
	s.loadRules()
	ruleNotes := len(s.notes)
	s.only = path
	reason := s.judgeOnly(path)
	// What the lists of launch items and processes could not read says nothing
	// about this file.
	s.notes, s.notRead, s.notReadMore = s.notes[:ruleNotes], nil, 0
	if reason == "" && len(s.cands) == 0 && (!s.preenOK || s.xpRules == 0) {
		reason = "not every rule list could be loaded"
	}
	if reason != "" {
		clear(s.cands)
		s.partly = nil
		s.incomplete = []string{display(path) + " (" + reason + ")"}
	}
	if ranOut() {
		s.outOfTime = true
		s.notes = append(s.notes, outOfTimeNote)
	}
	return s.finish(), nil
}

// judgeOnly leaves at most one candidate, the file itself with its matches. It
// returns why the file could not be judged, or "".
func (s *scanner) judgeOnly(path string) string {
	// The version is taken before anything reads the file, and held to the end.
	h, reason := s.openStrict(path)
	if reason != "" {
		return reason
	}
	defer h.close()
	s.counts.Files++
	want := idOf(&h.st)
	if h.st.Size > MaxHashBytes {
		return "the file is too large"
	}
	// The same order as a full scan: items, processes, then the file itself.
	if !s.sm.SkipPersistence {
		s.scanPersistence()
	}
	if !s.sm.SkipProcesses {
		s.scanProcesses()
	}

	return s.judge(h, path, want)
}

// judge reads the opened file and leaves its candidate only when a rule
// matches. It returns why the file could not be judged, or "".
func (s *scanner) judge(h *held, path string, want FileID) string {
	walked, o := s.walkedAs(h, path)
	info, reason := s.readHeld(h, path, want, o)
	if reason != "" {
		s.dropPartly(path)
		return reason
	}
	c := s.cands[path]
	incomplete := info.incomplete
	if c != nil && c.info != nil {
		incomplete = incomplete || c.info.incomplete
		if c.info.sha != info.sha && !incomplete {
			return "the file changed"
		}
	}
	// As in a full scan, what the walk matches stands over what an item or a
	// process gave.
	if c == nil || len(c.matches) == 0 || walked {
		s.note(path, info, "", o.bundleID)
	}
	c = s.cands[path]
	matched := c != nil && len(c.matches) > 0
	if !matched {
		delete(s.cands, path) // never a finding from suspicion alone
	}
	switch {
	case matched && worst(c.matches).Severity == rules.Malware:
		return "" // malware stands even when another rule could not be checked
	case s.ctx.Err() != nil:
		return "the check was stopped"
	case incomplete:
		return "not every rule could be checked in time"
	case !matched && info.part != "":
		s.dropPartly(path)
		return info.part
	}
	return ""
}

// walkedAs says whether a full scan's walk would come to the file, and how to
// read it. It is read whatever its head looks like.
func (s *scanner) walkedAs(h *held, path string) (bool, readOpts) {
	lower := strings.ToLower(h.name)
	o := readOpts{force: true, installer: strings.HasSuffix(lower, ".pkg") || strings.HasSuffix(lower, ".dmg")}
	walked := false
	for _, p := range s.places() {
		if path != p.path && hasPrefixDir(path, p.path) {
			walked = !strings.HasSuffix(lower, ".zip") && (!p.docOnly || h.st.Mode&0o111 != 0 || o.installer)
			break
		}
	}
	macos := filepath.Dir(path)
	contents := filepath.Dir(macos)
	bundle := filepath.Dir(contents)
	if filepath.Base(macos) == "MacOS" && filepath.Base(contents) == "Contents" && strings.HasSuffix(strings.ToLower(bundle), ".app") {
		// An app's main program is judged with its bundle.
		if d, err := fsx.OpenRoot(s.disk(bundle)); err == nil {
			if info, err := apps.ReadInfo(d); err == nil {
				o.bundleID = info.ID
			}
			d.Close()
		}
		o.sigPath, o.sigBundle = bundle, true
		return walked, o
	}
	if strings.Contains(strings.ToLower(path), ".app/") {
		walked = false // the walk reads no other file of an app
	}
	// A program can be harmful by its signer alone, which the monitor sees.
	var magic [4]byte
	if n, _ := h.f.ReadAt(magic[:], 0); n == len(magic) && machO(magic[:]) {
		o.sigPath = path
	}
	return walked, o
}
