package scan

import (
	"errors"

	"gitlab.com/koushamad/preen/core/datafile"
	"gitlab.com/koushamad/preen/core/protect/rules"
)

// loadRules reads Preen's malware data and Apple's XProtect rules and merges
// them. A failure of either is a plain line in the notes: the scan goes on
// with what loaded, and is never called clean when a part is missing.
func (s *scanner) loadRules() {
	var entries []rules.PreenEntry
	if s.sm.PreenEntries != nil {
		entries = s.sm.PreenEntries
		s.preenOK = true
	} else {
		places := s.sm.DataPlaces
		if places == (datafile.Places{}) {
			places = datafile.DefaultPlaces(datafile.MalwareKind, false)
		}
		l, err := datafile.Load(places, datafile.MalwareKind, s.o.Version, datafile.MalwareValidator)
		if l.Ignored != "" {
			s.notes = append(s.notes, l.Ignored)
		}
		if err != nil {
			if errors.Is(err, datafile.ErrNoData) {
				s.notes = append(s.notes, "Preen's own malware data is missing, so only Apple's rules were used. Reinstall Preen to get it back.")
			} else {
				s.notes = append(s.notes, "Preen's own malware data could not be used ("+err.Error()+"), so only Apple's rules were used.")
			}
		} else if me, err := datafile.DecodeMalware(l.Entries); err != nil {
			s.notes = append(s.notes, "Preen's own malware data could not be used ("+err.Error()+"), so only Apple's rules were used.")
		} else {
			for _, e := range me {
				entries = append(entries, rules.PreenEntry{ID: e.ID, Family: e.Family, Severity: e.Severity, Desc: e.Desc,
					Hash: e.Hash, Team: e.Team, CDHash: e.CDHash, Name: e.Name, Path: e.Path, Bytes: e.Bytes})
			}
			s.preenOK = true
		}
	}
	var preen *rules.Set
	if s.preenOK {
		p, err := rules.FromPreen(entries)
		if err != nil {
			s.preenOK = false
			s.notes = append(s.notes, "Preen's own malware data could not be used ("+err.Error()+"), so only Apple's rules were used.")
		} else {
			preen = p
			s.preenRules = len(entries)
		}
	}
	for _, e := range entries {
		if !s.preenOK {
			break
		}
		if e.Hash != "" {
			s.hasHash = true
		}
		if e.Team != "" || e.CDHash != "" {
			s.needSig = true
		}
	}
	dir := s.sm.XProtectDir
	if dir == "" {
		dir = rules.XProtectDir
	}
	xp, st, err := rules.LoadXProtect(dir)
	s.xpRules = st.Loaded
	switch {
	case st.Loaded == 0:
		s.xpRules = 0
		line := "Apple's XProtect rules could not be read, so this scan cannot say the Mac is clean."
		if err != nil {
			line += " (" + err.Error() + ")"
		}
		s.notes = append(s.notes, line)
	case err != nil:
		s.notes = append(s.notes, "Some of Apple's XProtect rule files could not be read ("+err.Error()+").")
	}
	if st.Loaded > 0 && st.Skipped > 0 {
		s.notes = append(s.notes, plural(st.Skipped, "of Apple's rules uses", "of Apple's rules use")+" something Preen does not read, and was left out.")
	}
	if s.preenOK {
		var pe []rules.PreenEntry
		for _, e := range entries {
			if e.Path != "" {
				pe = append(pe, e)
			}
		}
		if len(pe) > 0 {
			s.pathSet, _ = rules.FromPreen(pe)
		}
	}
	s.set = rules.Merge(preen, xp)
	// Apple's blocked Safari extensions need a Team ID too, so the merged set
	// decides whether app main programs get their signature read.
	if s.set.NeedsSignature() {
		s.needSig = true
	}
}
