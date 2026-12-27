package firewall

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
)

// Turn Off and Turn On when the rule file cannot take them: it is of a newer
// version, its repair is not saved yet, or the disk refuses the write. The
// choice is held until the Mac starts again, in memory and in a marker only
// root can write, in a folder macOS clears at a start. Neither rule file is
// written.

// How long a View's Enabled holds when the rule file does not say it.
const (
	UntilRestart = "restart" // until the Mac starts again
	UntilHelper  = "helper"  // no marker could be written: while this process runs
)

// maxMarker is the most bytes of a marker that are read.
const maxMarker = 8 << 10

type choice struct {
	on     bool
	stamp  string // of the rule file the choice was made over
	marked bool   // a marker holds it
}

// writeMarker is writeAtomic. A variable so that a test can fill the disk.
var writeMarker = writeAtomic

// activeChoice gives the choice in force, or nil. One made over another rule
// file than the one there now is dropped. The caller holds s.mu.
func (s *Service) activeChoice() *choice {
	if !s.choiceRead {
		s.choiceRead = true
		s.choice = s.readMarker()
	}
	if s.choice != nil && s.choice.stamp != StatStamp(s.Path) {
		// A change of rules beside the helper keeps the old switch in the file.
		// The choice holds until the file says the same, or the person switches.
		if st, err := Load(s.Path); !s.choice.on && err == nil && st.Enabled {
			s.keepChoice(false)
		} else {
			s.dropChoice()
		}
	}
	return s.choice
}

func (s *Service) until() string {
	switch c := s.activeChoice(); {
	case c == nil:
		return ""
	case c.marked:
		return UntilRestart
	}
	return UntilHelper
}

func (s *Service) dropChoice() {
	s.choice, s.choiceRead = nil, true
	if s.MarkerPath != "" {
		_ = os.Remove(s.MarkerPath)
	}
}

// readMarker reads the marker of this boot. One that is a link, not root's,
// open to others' writes, of another boot or of another shape counts as none.
func (s *Service) readMarker() *choice {
	if s.MarkerPath == "" {
		return nil
	}
	f, err := os.OpenFile(s.MarkerPath, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || !ownFile(fi) {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(f, maxMarker+1))
	if err != nil || len(b) > maxMarker {
		return nil
	}
	p := strings.Split(string(b), "\n")
	boot, err := bootID()
	if err != nil || len(p) != 4 || p[0] != boot || (p[1] != "on" && p[1] != "off") || p[3] != "" {
		return nil
	}
	return &choice{on: p[1] == "on", stamp: p[2], marked: true}
}

func (s *Service) keepChoice(on bool) {
	c := &choice{on: on, stamp: StatStamp(s.Path)}
	s.choice, s.choiceRead = c, true
	if s.MarkerPath == "" {
		return
	}
	boot, err := bootID()
	if err != nil {
		return
	}
	word := "off"
	if on {
		word = "on"
	}
	if writeMarker(s.MarkerPath, []byte(boot+"\n"+word+"\n"+c.stamp+"\n")) == nil {
		c.marked = true
	} else {
		_ = os.Remove(s.MarkerPath) // an older choice must not come back
	}
}

// cannotKeep says that a change failed because the rule file cannot take it
// now, not because it was refused.
func (s *Service) cannotKeep(err error) bool {
	return errors.Is(err, ErrSave) || errors.Is(err, ErrNewer) || (errors.Is(err, ErrDamaged) && (s.stand != nil || s.seen != [32]byte{}))
}

// chooseForNow turns the firewall on or off without writing a rule file. The
// caller holds s.mu; failed is why the file did not take the change.
func (s *Service) chooseForNow(ctx context.Context, on bool, failed error) (View, error) {
	st, err := s.load()
	if errors.Is(err, ErrDamaged) || errors.Is(err, ErrNewer) {
		var from string
		if st, from, err = standIn(s.Path); err == nil && from != "" {
			s.standOn(st, from)
		}
	}
	if err != nil {
		return View{}, failed
	}
	s.keepChoice(on)
	st.Enabled = on
	s.putInForce(ctx, st)
	return s.viewLocked(st), nil
}
