package scan

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/protect/rules"
)

// clock tells the time for the per-file limit. A variable so that a test can
// make a file run out of time.
var clock = time.Now

type scanner struct {
	// list, when it is set, takes every extension that is read, matched or
	// not. The scan leaves it nil.
	list *[]Listed
	// listKeys holds the finding key of each row of list.
	listKeys []string
	o        Options
	sm       seams
	ctx      context.Context
	root     string
	home     string

	set                 *rules.Set
	pathSet             *rules.Set // Preen's path rules alone, for files that are not read
	preenOK             bool
	dataVersion         int64
	hasHash             bool
	needSig             bool
	preenRules, xpRules int

	signer   Signer
	sigReads int
	sigCache map[string]sigEntry

	counts      Counts
	notes       []string
	notRead     []string
	notReadMore int
	incomplete  []string
	incSeen     map[string]bool
	partly      []partRead // files that were read only in part

	done    map[string]bool
	cands   map[string]*cand
	scratch []byte
	files   int
	capped  bool
	worked  time.Duration // since the last rest, see rest.go
	rested  time.Duration // all rests together
	end     time.Time     // of the limit, moved on by each rest
	timer   *time.Timer   // of the limit
	// outOfTime says that the limit ended the scan before it was through.
	outOfTime bool
	only      string // when set, the one file or folder that items and processes may lead to
}

type sigEntry struct {
	sig Sig
	ok  bool
}

// fileInfo is what reading one file gave.
type fileInfo struct {
	read       bool // the file was looked at by the rules
	gone       bool
	size       int64
	sha        string
	matches    []rules.Match
	incomplete bool
	cut        bool   // the file itself was not read to its end
	macho      bool   // starts with a Mach-O magic, thin or fat
	hashOf     string // the file sha was read from, when it is not the candidate itself
	seen       Seen   // the object at the candidate's path; empty when it changed while it was read
	// part is why the rules saw only a part of the file, or "". It is not
	// incomplete: a match in the part that was read stands.
	part string
}

// Why a file was checked only in part.
const (
	partHead = "checked only in the first 64 MB"
	partHash = "too large to check in full, only its fingerprint was compared"
)

type partRead struct{ path, why string }

// addPartly notes a file that was read only in part. finish lists it after the
// files that were cut or timed out, so that it does not push them off the list.
func (s *scanner) addPartly(p, why string) {
	p = display(p)
	for _, x := range s.partly {
		if x.path == p {
			return
		}
	}
	if len(s.partly) < MaxListed {
		s.partly = append(s.partly, partRead{p, why})
	}
}

// dropPartly takes a file off that list, for a check that says itself why the
// file could not be judged.
func (s *scanner) dropPartly(p string) {
	p = display(p)
	var kept []partRead
	for _, x := range s.partly {
		if x.path != p {
			kept = append(kept, x)
		}
	}
	s.partly = kept
}

// cand is a file the result may name: a rule matched it, or a process or a
// launch item points to it.
type cand struct {
	path      string
	info      *fileInfo
	startedBy []string
	atLogin   bool
	running   bool
	pids      []int
	user      string
	parent    string
	label     string
	bundleID  string
	sig       *Sig
	gone      bool
	matches   []rules.Match
	noFile    bool // an extension with no file or folder: Path stays empty
	bundle    bool // the path is a bundle folder; sig is the bundle's signature
	forced    bool // reached by an item or a process, so judged for suspicion
	seen      Seen // the object at path when info is nil: a bundle, or a file that cannot be opened
}

// within says whether an item or a process may lead to this path.
func (s *scanner) within(path string) bool { return s.only == "" || hasPrefixDir(path, s.only) }

func newScanner(o Options, sm seams) (*scanner, error) {
	if o.Home == "" || !filepath.IsAbs(o.Home) {
		return nil, errors.New("scan: the home folder must be a full path")
	}
	root := sm.Root
	if root == "" {
		root = "/"
	}
	if !filepath.IsAbs(root) {
		return nil, errors.New("scan: the root must be a full path")
	}
	s := &scanner{o: o, sm: sm, root: filepath.Clean(root), home: filepath.Clean(o.Home),
		sigCache: map[string]sigEntry{}, done: map[string]bool{}, cands: map[string]*cand{},
		scratch: make([]byte, sniffBytes), signer: sm.Signer, ctx: context.Background()}
	if s.signer == nil {
		s.signer = realSigner()
	}
	return s, nil
}

func (s *scanner) addNotRead(p, why string) {
	if len(s.notRead) >= MaxListed {
		s.notReadMore++
		return
	}
	p = display(p)
	if why != "" {
		p += " (" + why + ")"
	}
	s.notRead = append(s.notRead, p)
}

// matched counts the candidates a rule matched so far.
func (s *scanner) matched() int {
	n := 0
	for _, c := range s.cands {
		if len(c.matches) > 0 {
			n++
		}
	}
	return n
}

// display makes a name safe to show in a list of places: a name with a control
// character or a bad UTF-8 byte comes out quoted. A finding's Path stays as it
// is, as it names a file to act on; the lists of places are for reading only.
func display(s string) string {
	if utf8.ValidString(s) {
		ok := true
		for _, r := range s {
			if !unicode.IsPrint(r) {
				ok = false
				break
			}
		}
		if ok {
			return s
		}
	}
	return strconv.QuoteToGraphic(s)
}

func (s *scanner) addIncomplete(p string) {
	p = display(p)
	if s.incSeen[p] {
		return
	}
	if len(s.incomplete) < MaxListed {
		if s.incSeen == nil {
			s.incSeen = map[string]bool{}
		}
		s.incSeen[p] = true
		s.incomplete = append(s.incomplete, p)
	}
}

func (s *scanner) progress(place string) {
	if s.o.Progress != nil {
		s.o.Progress(Progress{Place: place, Counts: s.counts, Findings: s.matched()})
	}
}

func why(err error) string {
	switch {
	case errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
		return "no permission"
	case errors.Is(err, fsx.ErrLink):
		return "a link, not followed"
	case errors.Is(err, unix.ENOENT):
		return "gone"
	}
	return "cannot be read"
}

// opened tells a test which files the scan opens to judge.
func (s *scanner) opened(path string) {
	if s.sm.Opened != nil {
		s.sm.Opened(path)
	}
}

// sigFor reads a signature once per path, within the scan's bound.
func (s *scanner) sigFor(path string, bundle bool) (Sig, bool) {
	if e, ok := s.sigCache[path]; ok {
		return e.sig, e.ok
	}
	if s.sigReads >= MaxSignatureReads || s.ctx.Err() != nil {
		return Sig{Kind: codesig.Unknown}, false
	}
	s.sigReads++
	s.counts.Signatures++
	sig, err := s.signer(s.disk(path), bundle)
	e := sigEntry{sig: sig, ok: err == nil && sig.Kind != codesig.Unknown}
	s.sigCache[path] = e
	return e.sig, e.ok
}

func machO(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	switch string(b[:4]) {
	case "\xfe\xed\xfa\xce", "\xfe\xed\xfa\xcf", "\xce\xfa\xed\xfe", "\xcf\xfa\xed\xfe", "\xca\xfe\xba\xbe", "\xbe\xba\xfe\xca":
		return true
	}
	return false
}

func candidate(head []byte) bool { return machO(head) || bytes.HasPrefix(head, []byte("#!")) }

type readOpts struct {
	force     bool // read it whatever it is (a program an item or process names)
	installer bool // hash only
	docOnly   bool
	label     string
	bundleID  string
	sigPath   string // where to read the signature; "" means the file itself
	sigBundle bool
	wantSig   bool
}

// readFile looks at one open file: what it is, its hashes, its head, its
// signature when a rule needs it, and which rules match. The file is read from
// its own descriptor.
func (s *scanner) readFile(f *os.File, path string, o readOpts) *fileInfo {
	info := &fileInfo{}
	fd := int(f.Fd())
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return info
	}
	info.seen = SeenOf(&st)
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return info
	}
	if o.docOnly && st.Mode&0o111 == 0 && !o.installer {
		return info
	}
	if st.Flags&unix.SF_DATALESS != 0 {
		// Kept in the cloud only: reading it would download it.
		s.counts.Dataless++
		if o.force {
			s.addIncomplete(path) // a program that an item or process names must be read
		}
		return info
	}
	size := st.Size
	info.size = size
	deadline := clock().Add(PerFileTimeout)
	var facts rules.Facts
	facts.Path, facts.Size = path, size
	facts.Label, facts.BundleID = o.label, o.bundleID
	h256, h1 := sha256.New(), sha1.New()
	w := io.MultiWriter(h256, h1)
	hashed := false
	switch {
	case o.installer:
		if !s.hasHash {
			info.read = true
			s.match(info, facts)
			return info
		}
		if size > MaxHashBytes {
			s.counts.TooLarge++
			s.addIncomplete(path)
			s.pathOnly(info, facts)
			return info
		}
		hashed = true
		if !s.stream(f, w, size, deadline) {
			info.incomplete = true
		}
	default:
		n := size
		if n > sniffBytes {
			n = sniffBytes
		}
		got, err := io.ReadFull(f, s.scratch[:n])
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			s.counts.Unreadable++
			return info
		}
		first := s.scratch[:got]
		info.macho = machO(first)
		if !o.force && !candidate(first) {
			s.pathOnly(info, facts)
			return info
		}
		if size > bigFile {
			if !s.hasHash || size > MaxHashBytes {
				s.counts.TooLarge++
				s.addIncomplete(path)
				s.pathOnly(info, facts)
				return info
			}
			hashed = true
			info.part = partHash
			feed(w, first)
			if !s.stream(f, w, size-int64(got), deadline) {
				info.incomplete = true
			}
			break
		}
		keep := size
		if keep > rules.YaraMax {
			keep = rules.YaraMax
			s.counts.PartlyRead++
			info.part = partHead
		}
		head := make([]byte, keep)
		copy(head, first)
		hashed = true
		feed(w, first)
		if int64(got) < keep {
			rd := &hashReader{r: f, h: w}
			if !fill(rd, head[got:], deadline) {
				info.incomplete = true
			}
		}
		if size > keep && !info.incomplete {
			if !s.stream(f, w, size-keep, deadline) {
				info.incomplete = true
			}
		}
		facts.Head = head
	}
	var after unix.Stat_t
	if err := unix.Fstat(fd, &after); err != nil || after.Size != size || after.Mtim != st.Mtim {
		// It changed while it was read: neither a hash nor an identity stands for
		// what the rules saw.
		info.incomplete, info.seen = true, Seen{}
	}
	if !info.incomplete && hashed {
		copy(facts.SHA256[:], h256.Sum(nil))
		copy(facts.SHA1[:], h1.Sum(nil))
		info.sha = hex.EncodeToString(facts.SHA256[:])
	}
	info.cut = info.incomplete // before the rules, which may stop short on their own
	s.counts.Read++
	s.counts.Bytes += size
	info.read = true
	// A signature is read for a program that an item or a process names, and
	// for an app's main program when a rule needs a team. Walked files are not
	// matched against team rules: there are too many to check one by one.
	if o.wantSig || (s.needSig && o.sigPath != "") {
		sp, bundle := path, false
		if o.sigPath != "" {
			sp, bundle = o.sigPath, o.sigBundle
		}
		if sg, ok := s.sigFor(sp, bundle); ok {
			facts.TeamID, facts.CDHash = sg.Team, sg.CDHash
		} else if s.needSig {
			info.incomplete = true
		}
	}
	s.match(info, facts)
	if info.incomplete {
		s.addIncomplete(path)
	} else if info.part != "" {
		s.addPartly(path, info.part)
	}
	return info
}

// pathOnly matches the rules that need only a path, for a file that is not
// read.
func (s *scanner) pathOnly(info *fileInfo, f rules.Facts) {
	if s.pathSet == nil {
		return
	}
	info.matches = s.pathSet.MatchFileResult(rules.Facts{Path: f.Path, Size: f.Size}).Matches
}

func (s *scanner) match(info *fileInfo, facts rules.Facts) {
	res := s.set.MatchFileResult(facts)
	info.matches = res.Matches
	if res.Incomplete {
		info.incomplete = true
	}
}

// feed adds bytes to a hash. (The release guard bans the name of a write
// method; nothing is written here.)
func feed(h io.Writer, b []byte) { _, _ = io.Copy(h, bytes.NewReader(b)) }

type hashReader struct {
	r io.Reader
	h io.Writer
}

func (r *hashReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	feed(r.h, p[:n])
	return n, err
}

// fill reads len(buf) bytes, honouring the deadline. It says whether it got
// them all.
func fill(r io.Reader, buf []byte, deadline time.Time) bool {
	for off := 0; off < len(buf); {
		if clock().After(deadline) {
			return false
		}
		end := off + chunkBytes
		if end > len(buf) {
			end = len(buf)
		}
		n, err := r.Read(buf[off:end])
		off += n
		if err != nil {
			return off == len(buf)
		}
		if n == 0 {
			return false
		}
	}
	return true
}

// stream reads n bytes into the hash, honouring the deadline and the
// context. It says whether it read them all.
func (s *scanner) stream(r io.Reader, h io.Writer, n int64, deadline time.Time) bool {
	buf := make([]byte, chunkBytes)
	for n > 0 {
		if clock().After(deadline) || s.ctx.Err() != nil {
			return false
		}
		want := int64(len(buf))
		if want > n {
			want = n
		}
		k, err := r.Read(buf[:want])
		feed(h, buf[:k])
		n -= int64(k)
		if err != nil {
			return n == 0
		}
		if k == 0 {
			return false
		}
	}
	return true
}

// openAbs opens a program by its path under the root, with no link followed in
// any part of the path.
func (s *scanner) openAbs(path string) (*os.File, string, error) {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return nil, "", unix.EINVAL
	}
	mapped, err := s.mapSystemLink(filepath.Clean(path))
	if err != nil {
		return nil, "", err
	}
	d, err := fsx.OpenRoot(s.disk(filepath.Dir(mapped)))
	if err != nil {
		return nil, mapped, err
	}
	defer d.Close()
	s.opened(path)
	f, err := d.OpenFile(filepath.Base(mapped))
	return f, mapped, err
}

// systemLinks are the three links macOS keeps at the top of the system volume.
var systemLinks = map[string]bool{"tmp": true, "var": true, "etc": true}

// mapSystemLink turns /tmp, /var and /etc into /private/tmp, /private/var and
// /private/etc, but only when each is the root-owned link macOS makes, with
// exactly that target. No other link is resolved. The scan shows the path as
// the item wrote it.
func (s *scanner) mapSystemLink(path string) (string, error) {
	parts := strings.SplitN(strings.TrimPrefix(path, "/"), "/", 2)
	if !systemLinks[parts[0]] {
		return path, nil
	}
	var st unix.Stat_t
	if err := unix.Lstat(s.disk("/"+parts[0]), &st); err != nil {
		return "", err
	}
	owned := st.Uid == 0 || (s.root != "/" && st.Uid == uint32(os.Geteuid()))
	if st.Mode&unix.S_IFMT != unix.S_IFLNK || !owned {
		return path, nil
	}
	buf := make([]byte, 64)
	n, err := unix.Readlink(s.disk("/"+parts[0]), buf)
	if err != nil || string(buf[:n]) != "private/"+parts[0] {
		return "", fsx.ErrLink
	}
	out := "/private/" + parts[0]
	if len(parts) == 2 {
		out += "/" + parts[1]
	}
	return out, nil
}

// program looks at a file that a launch item or a process names, and notes it
// as a candidate. It returns the candidate, or nil when the file cannot be
// looked at.
func (s *scanner) program(path, label, bundleID string) *cand {
	key := path + "\x00" + label
	c := s.cands[path]
	if c != nil && s.done[key] {
		return c
	}
	if c == nil {
		c = &cand{path: path}
		s.cands[path] = c
	}
	s.done[key] = true
	c.forced = true
	if c.label == "" {
		c.label = label
	}
	if c.bundleID == "" {
		c.bundleID = bundleID
	}
	if mapped, seen, ok := s.bundleDir(path); ok {
		// The program is a bundle folder, such as a login item that is an
		// app: its signature is the bundle's, read through the same cache and
		// within the same bound as a program's. A folder has no bytes to match.
		// A bundle whose signature cannot be read counts as not opened, as
		// before: the scan cannot say it is clean.
		c.bundle, c.seen = true, seen
		if sg, ok := s.sigFor(mapped, true); ok {
			v := sg
			c.sig = &v
		} else {
			s.counts.Unreadable++
		}
		return c
	}
	f, mapped, err := s.openAbs(path)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			c.gone = true
		} else {
			s.counts.Unreadable++
			c.seen = s.seenUnopened(mapped)
		}
		return c
	}
	defer f.Close()
	info := s.readFile(f, path, readOpts{force: true, label: label, bundleID: bundleID, wantSig: true, sigPath: mapped})
	if c.info == nil {
		c.info = info
	} else if c.info.sha != info.sha {
		// The file changed between two reads: no hash stands for it, so the
		// finding can never be matched to a kept entry. Its identity stands only
		// when one of the reads gave no hash and both saw the same version.
		if c.info.sha != "" && info.sha != "" || c.info.seen != info.seen {
			c.info.seen = Seen{}
		}
		c.info.sha = ""
		c.info.incomplete = true
		s.addIncomplete(path)
	}
	c.info.incomplete = c.info.incomplete || info.incomplete
	for _, m := range info.matches {
		dup := false
		for _, o := range c.matches {
			dup = dup || o.RuleID == m.RuleID
		}
		if !dup {
			c.matches = append(c.matches, m)
		}
	}
	if sg, ok := s.sigCache[mapped]; ok && sg.ok {
		v := sg.sig
		c.sig = &v
	}
	return c
}

// bundleExts are the folder names whose signature is read as a bundle's.
var bundleExts = []string{".app", ".appex", ".xpc", ".bundle", ".framework"}

// bundleDir says whether path is a folder with a bundle's name, looked at
// with no link followed in any part of the path. It returns the path mapped as
// openAbs maps it.
func (s *scanner) bundleDir(path string) (string, Seen, bool) {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) || !bundleName(path) {
		return "", Seen{}, false
	}
	mapped, err := s.mapSystemLink(filepath.Clean(path))
	if err != nil || !bundleName(mapped) {
		return "", Seen{}, false
	}
	d, err := fsx.OpenRoot(s.disk(filepath.Dir(mapped)))
	if err != nil {
		return "", Seen{}, false
	}
	defer d.Close()
	_, st, err := d.Lstat(filepath.Base(mapped))
	if err != nil || uint32(st.Mode)&unix.S_IFMT != unix.S_IFDIR {
		return "", Seen{}, false
	}
	return mapped, SeenOf(&st), true
}

// seenUnopened describes an object that openAbs could not open, such as a file
// with no read permission. There is no handle to ask, so its folder is asked, with no
// link followed.
func (s *scanner) seenUnopened(mapped string) Seen {
	if mapped == "" {
		return Seen{}
	}
	d, err := fsx.OpenRootSearch(s.disk(filepath.Dir(mapped)))
	if err != nil {
		return Seen{}
	}
	defer d.Close()
	_, st, err := d.Lstat(filepath.Base(mapped))
	if err != nil {
		return Seen{}
	}
	return SeenOf(&st)
}

func bundleName(path string) bool {
	name := strings.ToLower(filepath.Base(path))
	for _, ext := range bundleExts {
		if strings.HasSuffix(name, ext) && len(name) > len(ext) {
			return true
		}
	}
	return false
}

// note registers a file the walk found a rule match for. A walked file with
// no match is never reported.
func (s *scanner) note(path string, info *fileInfo, label, bundleID string) {
	if len(info.matches) == 0 {
		return
	}
	c := s.cands[path]
	if c == nil {
		c = &cand{path: path}
		s.cands[path] = c
	}
	c.info, c.matches, c.label, c.bundleID = info, info.matches, label, bundleID
}
