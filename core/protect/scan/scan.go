// Package scan is the read-only Protection scan. It looks at files, running
// processes and launch items, asks the rules of Preen's malware data and of
// Apple's XProtect which of them match, and names what looks wrong. It
// removes, stops and changes nothing.
package scan

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/protect/rules"
)

// Limits. Every time and size limit of the scan is named here.
const (
	// TotalTimeout is the longest the whole scan runs.
	TotalTimeout = 30 * time.Minute
	// PerFileTimeout is the longest one file may take to read.
	PerFileTimeout = 20 * time.Second
	// MaxFileEntries is the most files one scan looks at.
	MaxFileEntries = 3_000_000 // the most files one scan looks at (see maxFileEntries)
	// MaxDepth is the deepest folder level a walk enters.
	MaxDepth = 32
	// MaxHashBytes is the largest file that is hashed.
	MaxHashBytes int64 = 8 << 30
	// MaxPlistBytes is the largest launch plist that is read.
	MaxPlistBytes = 1 << 20
	// MaxLaunchItems is the most launch plists read from one folder.
	MaxLaunchItems = 20000
	// MaxSignatureReads is the most signature checks one scan makes.
	MaxSignatureReads = 2000
	// MaxListed is the longest list of places or files named in a result.
	MaxListed = 200
	// ProgressEvery is the number of files between two progress calls.
	ProgressEvery = 500
	// MaxFindings is the most findings a result holds.
	MaxFindings = 5000
	// chunkBytes is the size of one read.
	chunkBytes = 1 << 20
	// sniffBytes is how much of a file is read to tell what it is.
	sniffBytes = 4096
)

// bigFile is the size above which a file is read only when a hash rule could
// match. A variable so that a test can lower it.
var bigFile int64 = 512 << 20

// Group is the list a finding is shown in.
type Group string

// The three groups.
const (
	GroupMalware    Group = "Malware"
	GroupAdware     Group = "Adware and unwanted"
	GroupSuspicious Group = "Suspicious"
)

// Verdict is the one line answer of a scan.
type Verdict string

// The three verdicts. "clean" is said only when everything was checked.
const (
	VerdictClean      Verdict = "clean"
	VerdictFound      Verdict = "found"
	VerdictIncomplete Verdict = "incomplete"
)

// Source names, as shown to the person.
const (
	SourcePreen    = "Preen"
	SourceXProtect = "Apple XProtect"
)

// Finding is one thing the scan raises.
type Finding struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256,omitempty"`
	Group    Group  `json:"group"`
	Family   string `json:"family,omitempty"`
	Severity string `json:"severity,omitempty"` // malware, adware, pup, or suspicious
	Source   string `json:"source,omitempty"`   // Preen or Apple XProtect; empty for Suspicious
	RuleID   string `json:"rule_id,omitempty"`
	// Key names a finding that has no file or no hash, for the ignore list:
	// the rule id and the extension or item it was found in.
	Key       string   `json:"key,omitempty"`
	Desc      string   `json:"description,omitempty"`
	StartedBy string   `json:"started_by,omitempty"`
	Running   bool     `json:"running"`
	PIDs      []int    `json:"pids,omitempty"`
	User      string   `json:"user,omitempty"`
	Parent    string   `json:"parent,omitempty"`
	Signature string   `json:"signature,omitempty"`
	Reasons   []string `json:"reasons,omitempty"`
	// NoFile is set when the scan found the thing (a Firefox extension that a
	// rule matched) but no file or folder of it: Path is empty and nothing can
	// be moved.
	NoFile bool `json:"no_file,omitempty"`
	// HashOf is the file SHA256 was read from, when that is not Path itself: the
	// program or the manifest of an extension whose Path is its folder.
	HashOf string `json:"-"`
	// Seen is the object at Path that the scan looked at. It is empty when the
	// file changed during the scan; then SHA256 is empty too. A plan needs one of
	// the two. Both fields stay in this process: a finding that came as JSON has
	// neither and is never acted on without a hash.
	Seen Seen `json:"-"`
}

// Counts says how much was looked at.
type Counts struct {
	Files       int   `json:"files"`
	Read        int   `json:"read"`
	Bytes       int64 `json:"bytes"`
	Processes   int   `json:"processes"`
	LaunchItems int   `json:"launch_items"`
	Unreadable  int   `json:"unreadable_files"`
	TooLarge    int   `json:"too_large"`
	PartlyRead  int   `json:"partly_read"`
	Signatures  int   `json:"signature_checks"`
	Dataless    int   `json:"cloud_only_files"`
	Extensions  int   `json:"extensions"`
	LoginItems  int   `json:"login_items"`
}

// Progress is what the callback gets.
type Progress struct {
	Place    string
	Counts   Counts
	Findings int
}

// Ignorer says whether a finding was kept by the person.
type Ignorer interface {
	Has(sha256, path string) bool
}

// Options say what to scan. A release build has only these four fields: no
// field moves the scan to another folder, replaces the rules or the lists of
// programs. The test hooks are in the unexported seams type, which only code
// inside this package can set.
type Options struct {
	// Home is the person's home folder as the Mac names it.
	Home string
	// Version is the Preen version, for the data file's minimum.
	Version string
	// Ignore drops the findings the person kept.
	Ignore Ignorer
	// Progress is called as the scan moves on. It may be nil.
	Progress func(Progress)
}

// seams are the test hooks. The type is not exported, and only Scan's own
// callers inside the package (tests) can fill it.
type seams struct {
	// Root is the folder that stands for "/". Empty means "/".
	Root string
	// DataPlaces says where Preen's malware data is. The zero value means the
	// default places.
	DataPlaces datafile.Places
	// XProtectDir is Apple's rule folder. Empty means the system's.
	XProtectDir string
	// Busy says whether the Mac is loaded, and Wait waits. Nil means the real
	// ones, see rest.go.
	Busy func() bool
	Wait func(time.Duration)
	// Limit, when not zero, replaces the time a scan has, and Started is given
	// what makes that time pass at once.
	Limit   time.Duration
	Started func(pass func())
	// Budget is for tests only: the time the rules may spend on one file. Zero
	// leaves the budget of the rule set as it is.
	Budget time.Duration
	// PreenEntries, when not nil, replace Preen's data file.
	PreenEntries []rules.PreenEntry
	// DataVersion is the version that stands for PreenEntries.
	DataVersion int64
	// Processes lists running processes. Nil means the real list.
	Processes ProcessSource
	// Signer reads signatures. Nil means the real reader.
	Signer Signer
	// SkipProcesses and SkipPersistence leave those parts out.
	SkipProcesses   bool
	SkipPersistence bool
	// Opened, when set, is told each program file the scan opens to judge.
	Opened func(path string)
	// LoginItems lists the person's login items. Nil means the real reader.
	LoginItems loginSource
}

// Result is the whole answer.
type Result struct {
	Verdict  Verdict   `json:"verdict"`
	Summary  string    `json:"summary"`
	Findings []Finding `json:"findings"`
	// Notes are plain lines about the scan itself.
	Notes []string `json:"notes,omitempty"`
	// NotRead names the places and folders that could not be read.
	NotRead []string `json:"not_read,omitempty"`
	// Incomplete names the files that were cut, timed out or read only in part.
	Incomplete []string `json:"incomplete,omitempty"`
	Counts     Counts   `json:"counts"`
	// Ignored counts the findings dropped because the person kept them.
	Ignored int `json:"ignored"`
	// DataVersion is the version of Preen's malware data file the scan used (the
	// file's version field). It is 0 when the file was not used.
	DataVersion int64 `json:"data_version,omitempty"`
	// PreenRules and XProtectRules count the rules that loaded.
	PreenRules    int `json:"preen_rules"`
	XProtectRules int `json:"xprotect_rules"`
	// Cancelled is set when the scan stopped before it finished.
	Cancelled bool `json:"cancelled,omitempty"`
}

// Group returns the findings of one group.
func (r Result) Group(g Group) []Finding {
	var out []Finding
	for _, f := range r.Findings {
		if f.Group == g {
			out = append(out, f)
		}
	}
	return out
}

// Scan runs the scan. It stops with the context; what it found so far is
// returned with Cancelled set, never as clean. A scan that meets its own limit
// of time is not Cancelled: its findings stand, and it was checked only in part.
func Scan(ctx context.Context, o Options) (Result, error) { return run(ctx, o, seams{}) }

func run(ctx context.Context, o Options, sm seams) (Result, error) {
	s, err := newScanner(o, sm)
	if err != nil {
		return Result{}, err
	}
	// A file that is kept in the cloud only must not be downloaded by reading
	// it. If the Mac does not take the policy, nothing is read.
	if err := fsx.ApplyProcessPolicies(); err != nil {
		return Result{}, errors.New("Preen could not stop cloud files from being downloaded, so the scan did not start: " + err.Error())
	}
	ranOut := s.withLimit(ctx, TotalTimeout)
	s.loadRules()
	s.run()
	if ranOut() {
		s.outOfTime = true
		s.notes = append(s.notes, outOfTimeNote)
	}
	return s.finish(), nil
}

func (s *scanner) run() {
	if !s.sm.SkipPersistence {
		s.scanPersistence()
		s.scanExtensions()
		s.scanLoginItems()
	}
	if !s.sm.SkipProcesses {
		s.scanProcesses()
	}
	for _, p := range s.places() {
		if s.ctx.Err() != nil {
			break
		}
		s.walkPlace(p)
	}
}

func (s *scanner) finish() Result {
	for _, p := range s.partly {
		if len(s.incomplete) < MaxListed && !s.incSeen[p.path] {
			s.incomplete = append(s.incomplete, p.path+" ("+p.why+")")
		}
	}
	r := Result{Counts: s.counts, Notes: s.notes, NotRead: s.notRead, Incomplete: s.incomplete,
		PreenRules: s.preenRules, XProtectRules: s.xpRules, DataVersion: s.dataVersion}
	if s.ctx.Err() != nil {
		r.Cancelled = true
		r.Notes = append(r.Notes, "The scan was stopped before it finished.")
	}
	if s.notReadMore > 0 {
		r.Notes = append(r.Notes, plural(s.notReadMore, "more place was", "more places were")+" not read.")
	}
	if s.counts.Unreadable > 0 {
		r.Notes = append(r.Notes, plural(s.counts.Unreadable, "file", "files")+" could not be opened. Preen could not look at "+
			map[bool]string{true: "it", false: "them"}[s.counts.Unreadable == 1]+".")
	}
	if s.counts.Dataless > 0 {
		r.Notes = append(r.Notes, plural(s.counts.Dataless, "file is", "files are")+" kept in iCloud only and not downloaded or read.")
	}
	if s.counts.PartlyRead > 0 {
		r.Notes = append(r.Notes, plural(s.counts.PartlyRead, "very large program was", "very large programs were")+
			" checked only in the first 64 MB.")
	}
	for _, f := range s.findings() {
		if s.kept(f) {
			r.Ignored++
			continue
		}
		r.Findings = append(r.Findings, f)
	}
	sort.SliceStable(r.Findings, func(i, j int) bool {
		a, b := r.Findings[i], r.Findings[j]
		if ga, gb := groupRank(a.Group), groupRank(b.Group); ga != gb {
			return ga < gb
		}
		return a.Path < b.Path
	})
	if len(r.Findings) > MaxFindings {
		r.Findings = r.Findings[:MaxFindings]
		r.Notes = append(r.Notes, "Only the first findings are listed.")
	}
	complete := !r.Cancelled && len(r.NotRead) == 0 && s.notReadMore == 0 && len(r.Incomplete) == 0 &&
		s.counts.Unreadable == 0 && !s.capped && !s.outOfTime && s.xpRules > 0 && s.preenOK
	kept := ""
	if r.Ignored > 0 {
		kept = " " + plural(r.Ignored, "finding was", "findings were") + " kept by you and not shown."
	}
	switch {
	case len(r.Findings) > 0:
		r.Verdict = VerdictFound
		r.Summary = plural(len(r.Findings), "item needs", "items need") + " a look."
		if !complete {
			r.Summary += " Not everything could be checked."
		}
	case complete:
		r.Verdict = VerdictClean
		r.Summary = "Nothing wrong was found."
	default:
		r.Verdict = VerdictIncomplete
		r.Summary = "Nothing wrong was found, but not everything could be checked."
	}
	r.Summary += kept
	return r
}

func groupRank(g Group) int {
	switch g {
	case GroupMalware:
		return 0
	case GroupAdware:
		return 1
	}
	return 2
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return itoa(n) + " " + many
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// join puts a path of the Mac under the root.
func (s *scanner) disk(p string) string {
	if s.root == "/" {
		return p
	}
	return filepath.Join(s.root, p)
}

func hasPrefixDir(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// keyed is an Ignorer that can also keep a finding by its key.
type keyed interface{ HasKey(key string) bool }

// kept says whether the person kept the finding, by hash and path or by key.
func (s *scanner) kept(f Finding) bool {
	if s.o.Ignore == nil {
		return false
	}
	if f.SHA256 != "" && s.o.Ignore.Has(f.SHA256, f.Path) {
		return true
	}
	if k, ok := s.o.Ignore.(keyed); ok && f.Key != "" && k.HasKey(f.Key) {
		return true
	}
	return false
}
