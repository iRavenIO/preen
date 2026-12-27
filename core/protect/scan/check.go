package scan

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/protect/rules"
)

// This file checks one file with the rules of the scan, for real-time
// protection.

// maxCheckPath is the longest path Check takes.
const maxCheckPath = 1024

// FileID is the version of a file as the monitor names it.
//
// Dev is st_dev, which is a signed 32-bit number. The monitor sends it as an
// Int64, so a high device number arrives sign extended. Both that form and the
// plain unsigned 32-bit form of the same stat field are taken.
type FileID struct {
	Dev, Ino            uint64
	Size                int64
	CtimeSec, CtimeNsec int64
}

// sameFile says whether a stat result is the version want names.
func sameFile(st *unix.Stat_t, want FileID) bool {
	return (want.Dev == uint64(int64(st.Dev)) || want.Dev == uint64(uint32(st.Dev))) &&
		want.Ino == st.Ino && want.Size == st.Size &&
		want.CtimeSec == int64(st.Ctim.Sec) && want.CtimeNsec == int64(st.Ctim.Nsec)
}

// What IdentityOf finds instead of a plain file.
var (
	ErrGone    = errors.New("scan: nothing is there")
	ErrFolder  = errors.New("scan: a folder, not a plain file")
	ErrNotFile = errors.New("scan: a link or a special file, not a plain file")
)

// IdentityOf gives the version of the plain file at path, with no link
// followed, for a changed file that came with none.
func IdentityOf(path string) (FileID, error) {
	if len(path) > maxCheckPath || strings.IndexByte(path, 0) >= 0 || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return FileID{}, errors.New("scan: the path is not one Preen takes")
	}
	d, err := fsx.OpenRootSearch(filepath.Dir(path))
	if err != nil {
		return FileID{}, gone(err)
	}
	defer d.Close()
	_, st, err := d.Lstat(filepath.Base(path))
	if err != nil {
		return FileID{}, gone(err)
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		return idOf(&st), nil
	case unix.S_IFDIR:
		return FileID{}, ErrFolder
	}
	return FileID{}, ErrNotFile
}

// gone names the errors that mean there is nothing at the path.
func gone(err error) error {
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) {
		return ErrGone
	}
	return err
}

func idOf(st *unix.Stat_t) FileID {
	return FileID{Dev: uint64(int64(st.Dev)), Ino: st.Ino, Size: st.Size,
		CtimeSec: int64(st.Ctim.Sec), CtimeNsec: int64(st.Ctim.Nsec)}
}

// CheckVerdict is the answer for one file.
type CheckVerdict string

// The four answers. Unknown is never to be read as clean.
const (
	CheckClean    CheckVerdict = "clean"
	CheckMalware  CheckVerdict = "malware"
	CheckUnwanted CheckVerdict = "unwanted" // adware or a potentially unwanted program
	CheckUnknown  CheckVerdict = "unknown"
)

// CheckResult is what Check found.
type CheckResult struct {
	Verdict  CheckVerdict
	ID       FileID
	Path     string
	SHA256   string
	Family   string
	RuleID   string
	Source   string
	Severity string
	Desc     string
	Why      string // a short plain reason, only for unknown
	// PartOnly says that the answer is unknown for one reason alone: the file
	// is too large to be checked in full. The same version gets the same answer
	// again, so it is no failure to tell anyone of.
	PartOnly bool
}

// Checker holds the rules, loaded once. It is safe for concurrent use.
type Checker struct {
	sm      seams
	set     *rules.Set
	pathSet *rules.Set
	hasHash bool
	version uint64
	watched []string // the rule files, present or not
	stamps  string
}

// NewChecker loads the rules.
func NewChecker(version string) (*Checker, error) { return newChecker(version, seams{}) }

// ruleLoader is a scanner that only loads rules, so it needs no home.
func ruleLoader(version string, sm seams) *scanner {
	return &scanner{o: Options{Version: version}, sm: sm}
}

// xprotectFiles are the files rules.LoadXProtect reads, in sorted order.
var xprotectFiles = []string{"XPScripts.yr", "XProtect.meta.plist", "XProtect.plist", "XProtect.yara"}

func newChecker(version string, sm seams) (*Checker, error) {
	// As in a scan: a file kept in the cloud only must never be downloaded.
	if err := fsx.ApplyProcessPolicies(); err != nil {
		return nil, errors.New("Preen could not stop cloud files from being downloaded, so no file is checked: " + err.Error())
	}
	if sm.XProtectDir == "" {
		sm.XProtectDir = rules.XProtectDir
	}
	var watched []string
	if sm.PreenEntries == nil {
		if sm.DataPlaces == (datafile.Places{}) {
			sm.DataPlaces = defaultDataPlaces()
		}
		if p := sm.DataPlaces.BuiltIn; p != "" {
			watched = append(watched, p)
		}
		if p := sm.DataPlaces.Slot; p != "" {
			watched = append(watched, filepath.Join(p, datafile.MalwareKind+".pdat"))
		}
	}
	for _, n := range xprotectFiles {
		watched = append(watched, filepath.Join(sm.XProtectDir, n))
	}
	// A rule file that changes while it is loaded would give rules of one set
	// the number of another, so the load is made again.
	for try := 0; try < 3; try++ {
		before := stampsOf(watched)
		l := ruleLoader(version, sm)
		l.loadRules()
		if !l.preenOK && l.xpRules == 0 {
			return nil, errors.New("scan: no malware rules could be loaded: " + strings.Join(l.notes, " "))
		}
		v := rulesVersion(l.dataVersion, l.preenOK, sm.XProtectDir)
		if stampsOf(watched) != before {
			continue
		}
		return &Checker{sm: sm, set: l.set, pathSet: l.pathSet, hasHash: l.hasHash,
			version: v, watched: watched, stamps: before}, nil
	}
	return nil, errors.New("scan: the malware rules kept changing while they were loaded")
}

// stampsOf says which of the files exist, with their size and times.
func stampsOf(paths []string) string {
	var b []byte
	for _, p := range paths {
		var st unix.Stat_t
		if err := unix.Lstat(p, &st); err != nil {
			b = append(b, '-', ';')
			continue
		}
		for _, n := range []int64{st.Size, int64(st.Mtim.Sec), int64(st.Mtim.Nsec), int64(st.Ctim.Sec), int64(st.Ctim.Nsec)} {
			b = append(strconv.AppendInt(b, n, 10), ',')
		}
		b = append(b, ';')
	}
	return string(b)
}

func rulesVersion(data int64, preenOK bool, dir string) uint64 {
	parts := []string{"preen rules version 1", strconv.FormatInt(data, 10), strconv.FormatBool(preenOK)}
	for _, n := range xprotectFiles {
		if h, ok := contentHash(dir, n); ok {
			parts = append(parts, n, h)
		}
	}
	// keyOf is "k1:" and then the SHA-256 in hex.
	v, err := strconv.ParseUint(keyOf(parts...)[3:19], 16, 64)
	if err != nil || v == 0 {
		return 1
	}
	return v
}

// contentHash is the hash of a rule file, with no link followed. A file that is
// there but cannot be read has its own mark; a missing one is left out.
func contentHash(dir, name string) (string, bool) {
	d, err := fsx.OpenRootSearch(dir)
	if err != nil {
		return "", false
	}
	defer d.Close()
	f, err := d.OpenFile(name)
	if err != nil {
		return "unreadable", !errors.Is(err, unix.ENOENT)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, rules.MaxRuleFile+1))
	if err != nil {
		return "unreadable", true
	}
	return hexOf(sha256Of(b)), true
}

// RulesVersion is a fingerprint of the loaded rules. It is never 0.
func (c *Checker) RulesVersion() uint64 { return c.version }

// Stale says whether a rule file changed, came or went since the rules were
// loaded. No rule is read.
func (c *Checker) Stale() bool { return stampsOf(c.watched) != c.stamps }

// Teams gives the Team IDs that are malware, each with its family.
func (c *Checker) Teams() map[string]string {
	t, _ := c.set.SignerRules(rules.Malware)
	return t
}

// CDHashes gives the code directory hashes that are malware.
func (c *Checker) CDHashes() map[string]string {
	_, h := c.set.SignerRules(rules.Malware)
	return h
}

// Check looks at one file, if it is still the version want names. program true
// means the file is about to start, so it is read whatever its head looks like.
// No signature is read: the monitor has the team and hash from macOS.
func (c *Checker) Check(ctx context.Context, path string, want FileID, program bool) CheckResult {
	res := CheckResult{Verdict: CheckUnknown, ID: want, Path: path}
	unknown := func(why string) CheckResult {
		res.Why = why
		return res
	}
	if !ValidPath(path) {
		return unknown("the path is not one Preen takes")
	}
	if ctx.Err() != nil {
		return unknown("the check was stopped")
	}
	// A value of its own for each check: only the rules are shared.
	s := &scanner{sm: c.sm, ctx: ctx, root: "/", set: c.set, pathSet: c.pathSet, hasHash: c.hasHash,
		scratch: make([]byte, sniffBytes)}
	if c.sm.Root != "" {
		s.root = filepath.Clean(c.sm.Root)
	}
	h, reason := s.openStrict(path)
	if reason != "" {
		return unknown(reason)
	}
	defer h.close()
	if !sameFile(&h.st, want) {
		return unknown("the file changed")
	}
	if h.st.Size > MaxHashBytes {
		return unknown("the file is too large")
	}
	o := readOpts{force: program}
	if !program {
		lower := strings.ToLower(h.name)
		if strings.HasSuffix(lower, ".zip") {
			res.Verdict = CheckClean
			return res
		}
		o.installer = strings.HasSuffix(lower, ".pkg") || strings.HasSuffix(lower, ".dmg")
		if p, ok := placeOf(path); ok {
			o.docOnly = p.docOnly
		}
	}
	info, reason := s.readHeld(h, path, want, o)
	if reason != "" {
		return unknown(reason)
	}
	res.SHA256 = info.sha
	if len(info.matches) > 0 {
		m := worst(info.matches)
		// Malware stands even when another rule could not be evaluated.
		if m.Severity == rules.Malware || (!info.incomplete && ctx.Err() == nil) {
			res.Verdict = CheckUnwanted
			if m.Severity == rules.Malware {
				res.Verdict = CheckMalware
			}
			res.Family, res.RuleID, res.Source, res.Severity, res.Desc = m.Family, m.RuleID, sourceName(m.Source), string(m.Severity), m.Desc
			return res
		}
	}
	if ctx.Err() != nil {
		return unknown("the check was stopped")
	}
	if info.incomplete {
		return unknown("not every rule could be checked in time")
	}
	if info.part != "" {
		res.PartOnly = true
		return unknown(info.part)
	}
	res.Verdict = CheckClean
	return res
}

// ValidPath says whether a path is one Preen takes for a single file.
func ValidPath(path string) bool {
	return len(path) <= maxCheckPath && utf8.ValidString(path) && strings.IndexByte(path, 0) < 0 &&
		filepath.IsAbs(path) && filepath.Clean(path) == path
}

// held is one file opened for a check, with the version it had then.
type held struct {
	dir  *fsx.SearchDir
	f    *os.File
	name string
	st   unix.Stat_t
}

func (h *held) close() {
	h.f.Close()
	h.dir.Close()
}

// openStrict opens a plain file with no link followed. The text says why it
// could not be opened.
func (s *scanner) openStrict(path string) (*held, string) {
	// Every component is opened with no link followed (O_NOFOLLOW_ANY for the
	// folder, O_NOFOLLOW for the file). The folder is opened for search only,
	// which works for a folder that cannot be listed too.
	d, err := fsx.OpenRootSearch(s.disk(filepath.Dir(path)))
	if err != nil {
		return nil, why(err)
	}
	h := &held{dir: d, name: filepath.Base(path)}
	s.opened(path)
	h.f, err = d.OpenFile(h.name) // never blocks, and takes a plain file only
	if err != nil {
		d.Close()
		return nil, why(err)
	}
	if err := unix.Fstat(int(h.f.Fd()), &h.st); err != nil {
		h.close()
		return nil, "cannot be read"
	}
	return h, ""
}

// readHeld reads an opened file and says why, if the answer cannot stand for
// the version want names.
func (s *scanner) readHeld(h *held, path string, want FileID, o readOpts) (*fileInfo, string) {
	before := s.counts // a check of a folder reads many files with one scanner
	info := s.readFile(h.f, path, o)
	// The handle and the name must both still be that version.
	var after unix.Stat_t
	if err := unix.Fstat(int(h.f.Fd()), &after); err != nil || !sameFile(&after, want) {
		return info, "the file changed"
	}
	if _, now, err := h.dir.Lstat(h.name); err != nil || !sameFile(&now, want) {
		return info, "the file changed"
	}
	switch {
	case s.counts.Dataless > before.Dataless || h.st.Flags&unix.SF_DATALESS != 0 && !(o.docOnly && h.st.Mode&0o111 == 0):
		return info, "the file is kept in the cloud only"
	case s.counts.Unreadable > before.Unreadable:
		return info, "cannot be read"
	case s.counts.TooLarge > before.TooLarge:
		return info, "the file is too large"
	case info.cut:
		return info, "the file could not be read to the end in time"
	}
	return info, ""
}

// worst picks the most severe of the matches, which must not be empty.
func worst(l []rules.Match) rules.Match {
	m := l[0]
	for _, o := range l[1:] {
		if severityRank(o.Severity) < severityRank(m.Severity) {
			m = o
		}
	}
	return m
}

// placeOf finds the place of the scan a path lies in, for any home under
// /Users. /tmp and /var/tmp name the same places as their /private forms.
func placeOf(path string) (place, bool) {
	if !filepath.IsAbs(path) {
		return place{}, false
	}
	path = filepath.Clean(path)
	if hasPrefixDir(path, "/tmp") || hasPrefixDir(path, "/var/tmp") {
		path = "/private" + path
	}
	home := ""
	if rest, ok := strings.CutPrefix(path, "/Users/"); ok {
		// /Users/Shared is a place of its own, not a home.
		if name, _, ok := strings.Cut(rest, "/"); ok && name != "Shared" {
			home = "/Users/" + name
		}
	}
	if quarantined(home, path) {
		return place{}, false
	}
	for _, p := range placesFor(home) {
		if path != p.path && hasPrefixDir(path, p.path) {
			return p, true
		}
	}
	return place{}, false
}

// InPlace says whether a changed file lies in one of the scan's places.
func InPlace(path string) (in bool) {
	_, in = placeOf(path)
	return in
}
