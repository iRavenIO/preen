package act

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/paths"
)

// The quarantine is a folder of entries. Each entry is a folder with a random
// 16-hex name that holds the moved item, the moved launch agent plist (when
// there was one) and record.json.
const (
	recordName = "record.json"
	slotItem   = "item"
	slotAgent  = "agent"
	recordVer  = 1
	maxListed  = 10000
	tmpRecord  = "record.json.tmp"
)

var entryIDRE = regexp.MustCompile(`^[0-9a-f]{16}$`)

// Part is one moved object of an entry.
type Part struct {
	Slot string `json:"slot"`
	// Note says that the object is not the one that was checked.
	Note         string       `json:"note,omitempty"`
	Name         string       `json:"name"`
	Original     string       `json:"original"`
	Parent       string       `json:"parent"`
	ParentID     Ident        `json:"parent_id"`
	ItemID       Ident        `json:"item_id"`
	Modes        []ModeChange `json:"modes,omitempty"`
	ModesPartial bool         `json:"modes_partial,omitempty"`
	// Marked lists the files inside the item that Preen gave the quarantine
	// attribute (base64 of the relative path).
	Marked []string `json:"marked_b64,omitempty"`
	// Planned says that the modes and marks above are what was about to be
	// changed: the record was not written again after the change.
	Planned bool `json:"planned,omitempty"`
	HadAttr bool `json:"had_quarantine_attr"`
	AttrSet bool `json:"quarantine_attr_set"`
}

// Record is record.json of one entry.
type Record struct {
	Version   int       `json:"version"`
	ID        string    `json:"id"`
	FindingID string    `json:"finding_id"`
	Family    string    `json:"family,omitempty"`
	RuleID    string    `json:"rule_id,omitempty"`
	Group     string    `json:"group,omitempty"`
	Time      time.Time `json:"time"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256,omitempty"`
	Parts     []Part    `json:"parts"`
	// Origin is set when the entry is not from a scan.
	Origin *Origin `json:"origin,omitempty"`
}

// openQuarantine opens the quarantine folder without following a link in any
// component. With create it makes the last two folders (mode 0700). A folder
// that another user owns is refused.
func openQuarantine(home string, create bool) (int, error) {
	return openQuarantineAt(quarantineRootOf(home), create, false)
}

// openRootQuarantine opens the helper's quarantine. The folder above it is
// shared with Preen's other root files, so it is made with mode 0755 and never
// changed: only the quarantine folder itself is 0700. Both must belong to the
// user that runs this code (root in the helper), and the one above must not be
// writable by others.
func openRootQuarantine(create bool) (int, error) {
	return openQuarantineAt(rootQuarantineDir(), create, true)
}

func openQuarantineAt(path string, create, shared bool) (int, error) {
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "\x00") || strings.Contains(path, "//") {
		return -1, errors.New("the quarantine folder has no clean path")
	}
	comps := strings.Split(strings.Trim(path, "/"), "/")
	fd, err := openAbs("/")
	if err != nil {
		return -1, err
	}
	me := personUID()
	for i, c := range comps {
		if c == "" || c == "." || c == ".." {
			unix.Close(fd)
			return -1, errors.New("the quarantine folder has no clean path")
		}
		next, err := openChild(fd, c)
		if err == unix.ENOENT && create && i >= len(comps)-2 {
			mode := uint32(0o700)
			if shared && i == len(comps)-2 {
				mode = 0o755
			}
			if e := unix.Mkdirat(fd, c, mode); e != nil && e != unix.EEXIST {
				unix.Close(fd)
				return -1, e
			}
			next, err = openChild(fd, c)
		}
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = next
		if i >= len(comps)-2 {
			st, err := fstat(fd)
			if err != nil {
				unix.Close(fd)
				return -1, err
			}
			if st.Uid != me {
				unix.Close(fd)
				return -1, fmt.Errorf("the quarantine folder %q belongs to another user", c)
			}
			if shared && i == len(comps)-2 {
				// Shared with other root files: never changed, but never open to others.
				if st.Mode&0o022 != 0 {
					unix.Close(fd)
					return -1, fmt.Errorf("the folder %q can be changed by others", c)
				}
				continue
			}
			if st.Mode&0o077 != 0 {
				if err := unix.Fchmod(fd, 0o700); err != nil {
					unix.Close(fd)
					return -1, err
				}
			}
		}
	}
	return fd, nil
}

func readRecord(entryFd int) (Record, error) {
	var rec Record
	fd, err := openAny(entryFd, recordName)
	if err != nil {
		return rec, err
	}
	f := os.NewFile(uintptr(fd), recordName)
	defer f.Close()
	st, err := fstat(fd)
	if err != nil {
		return rec, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size > maxRecordBytes {
		return rec, errors.New("the record is not a plain file of a fair size")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxRecordBytes))
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		return rec, err
	}
	if rec.Version != recordVer || !entryIDRE.MatchString(rec.ID) {
		return rec, errors.New("the record is not one of this version")
	}
	for _, p := range rec.Parts {
		if p.Slot != slotItem && p.Slot != slotAgent {
			return rec, errors.New("the record names an unknown part")
		}
	}
	if err := checkOrigin(rec); err != nil {
		return rec, err
	}
	return rec, nil
}

func writeRecord(entryFd int, rec Record) error {
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	_ = unix.Unlinkat(entryFd, tmpRecord, 0)
	var fd int
	err = eintr(func() (e error) {
		fd, e = unix.Openat(entryFd, tmpRecord, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
		return
	})
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), tmpRecord)
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return eintr(func() error { return unix.Renameat(entryFd, tmpRecord, entryFd, recordName) })
}

// List is one entry of the quarantine for the person to see.
type ListEntry struct {
	ID      string `json:"id"`
	Time    string `json:"time,omitempty"`
	Family  string `json:"family,omitempty"`
	Group   string `json:"group,omitempty"`
	Path    string `json:"path,omitempty"`
	Size    int64  `json:"size"`
	Damaged string `json:"damaged,omitempty"`
	// Note warns that the entry holds an object Preen did not check.
	Note string `json:"note,omitempty"`
	// Root says that the entry is in the helper's quarantine, not the person's.
	Root bool `json:"root"`
	// Origin is set for a file of a session of an agent.
	Origin *Origin `json:"origin,omitempty"`
}

// List reads the quarantine. A missing folder is an empty list.
func List(home string) ([]ListEntry, error) {
	qfd, err := openQuarantine(home, false)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil, nil
		}
		return nil, err
	}
	defer unix.Close(qfd)
	return listAt(qfd)
}

// ListRoot reads the helper's quarantine. It only reads. A missing folder is
// an empty list. No path comes from the caller.
func ListRoot() ([]ListEntry, error) {
	qfd, err := openRootQuarantine(false)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil, nil
		}
		return nil, err
	}
	defer unix.Close(qfd)
	es, err := listAt(qfd)
	for i := range es {
		es[i].Root = true
	}
	return es, err
}

func listAt(qfd int) ([]ListEntry, error) {
	nfd, err := unix.Openat(qfd, ".", childDirFlags, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(nfd), "q")
	names, err := f.Readdirnames(-1)
	f.Close()
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var out []ListEntry
	for _, n := range names {
		if !entryIDRE.MatchString(n) {
			continue
		}
		if len(out) >= maxListed {
			break
		}
		le := ListEntry{ID: n}
		efd, err := openChild(qfd, n)
		if err != nil {
			le.Damaged = "the entry is not a plain folder"
			out = append(out, le)
			continue
		}
		rec, err := readRecord(efd)
		unix.Close(efd)
		if err != nil {
			le.Damaged = "its record cannot be read"
			out = append(out, le)
			continue
		}
		le.Time, le.Family, le.Group, le.Size = rec.Time.Format(time.RFC3339), rec.Family, rec.Group, rec.Size
		le.Origin = rec.Origin
		for _, p := range rec.Parts {
			if p.Note != "" {
				le.Note = p.Note
			}
			if p.Slot == slotItem || le.Path == "" {
				le.Path = filepath.Join(p.Parent, p.Name)
			}
		}
		out = append(out, le)
	}
	return out, nil
}

// RestoreResult says what Restore did or would do.
type RestoreResult struct {
	ID       string   `json:"id"`
	DryRun   bool     `json:"dry_run"`
	Done     bool     `json:"done"`
	Reason   string   `json:"reason,omitempty"`
	Line     string   `json:"line"`
	Restored []string `json:"restored,omitempty"`
	Left     []string `json:"left,omitempty"`
}

const agentStaysOff = "The launch agent stays switched off."

// Restore puts an entry back where it came from. It never overwrites: the
// original folder must still be the recorded one and the name must be free.
// The record is checked before anything moves: the place it names must pass
// the rules of a plan. Parts that can go back do; the others stay and the
// record keeps only them. Without apply it only checks.
func Restore(home, id string, apply bool) (RestoreResult, error) {
	res := RestoreResult{ID: id, DryRun: !apply}
	fail := func(reason Reason, line string) (RestoreResult, error) {
		res.Reason, res.Line = string(reason), line
		return res, nil
	}
	if !entryIDRE.MatchString(id) {
		return fail(ReasonChanged, "That is not the id of a quarantine entry.")
	}
	rhome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return fail(ReasonChanged, "The home folder could not be resolved.")
	}
	home = rhome
	qfd, err := openQuarantine(home, false)
	if err != nil {
		if errors.Is(err, errLink) {
			return fail(ReasonLink, "The quarantine folder is a link, so Preen did not use it.")
		}
		return fail(ReasonChanged, "The quarantine folder could not be opened.")
	}
	defer unix.Close(qfd)
	return restoreFrom(qfd, home, id, apply, false)
}

// RestoreRoot puts an entry of the helper's quarantine back. The entry is
// named by its id only. Its record is the helper's own: the original place
// must still be free, its folder must be the one recorded, and the place must
// pass the root place rules. The item keeps the owner and mode it was moved
// with, and the recorded modes come back. Without apply it only checks.
func RestoreRoot(id string, apply bool) (RestoreResult, error) {
	res := RestoreResult{ID: id, DryRun: !apply}
	fail := func(reason Reason, line string) (RestoreResult, error) {
		res.Reason, res.Line = string(reason), line
		return res, nil
	}
	if !entryIDRE.MatchString(id) {
		return fail(ReasonChanged, "That is not the id of a quarantine entry.")
	}
	qfd, err := openRootQuarantine(false)
	if err != nil {
		if errors.Is(err, errLink) {
			return fail(ReasonLink, "The quarantine folder is a link, so Preen did not use it.")
		}
		return fail(ReasonChanged, "The quarantine folder could not be opened.")
	}
	defer unix.Close(qfd)
	return restoreFrom(qfd, "", id, apply, true)
}

// restoreFrom is Restore and RestoreRoot after the quarantine folder is open.
// A root restore has no home: its places are checked by the root rules.
func restoreFrom(qfd int, home, id string, apply, isRoot bool) (res RestoreResult, _ error) {
	res = RestoreResult{ID: id, DryRun: !apply}
	noteFront := ""
	defer func() {
		if noteFront != "" && res.Line != "" {
			res.Line = noteFront + " " + res.Line
		}
	}()
	fail := func(reason Reason, line string) (RestoreResult, error) {
		res.Reason, res.Line = string(reason), line
		return res, nil
	}
	qst, err := fstat(qfd)
	if err != nil {
		return fail(ReasonChanged, "The quarantine folder could not be read.")
	}
	efd, err := openChild(qfd, id)
	if err != nil {
		if errors.Is(err, errLink) {
			return fail(ReasonLink, "The entry is a link, so Preen did not use it.")
		}
		return fail(ReasonChanged, "There is no such entry in the quarantine.")
	}
	defer unix.Close(efd)
	rec, err := readRecord(efd)
	if err != nil || rec.ID != id {
		return fail(ReasonChanged, "The record of the entry cannot be read.")
	}
	var chk *paths.Checker
	if !isRoot {
		var err error
		if chk, err = paths.NewChecker(); err != nil {
			return fail(ReasonProtected, "Preen could not read its list of protected places.")
		}
	}
	// The record is not trusted: every place in it is checked before anything moves.
	hasAgent := false
	for _, p := range rec.Parts {
		if p.Note != "" && noteFront == "" {
			noteFront = "Note: " + p.Note
		}
		var r Reason
		var line string
		if isRoot {
			r, line = checkRootPart(p, uint64(uint32(qst.Dev)))
		} else {
			r, line = checkPart(p, home, chk, uint64(uint32(qst.Dev)))
		}
		if r != "" {
			return fail(r, "The record names a place Preen will not write to ("+line+")")
		}
		hasAgent = hasAgent || p.Slot == slotAgent
	}
	if len(rec.Parts) == 0 {
		return fail(ReasonChanged, "The record names nothing to put back.")
	}
	var left []Part
	var leftWhy, notes []string
	remaining := append([]Part(nil), rec.Parts...)
	for _, p := range rec.Parts {
		where := filepath.Join(p.Parent, p.Name)
		var r Reason
		var line string
		if x := extensionOf(p.Original, home); !isRoot && x != nil {
			if br, bl := browserLine(x, "put it back"); br != "" {
				r, line = br, strings.TrimSuffix(bl, ".")
			}
		}
		if r == "" {
			r, line = restorePart(efd, p, apply)
		}
		if r != "" {
			left = append(left, p)
			leftWhy = append(leftWhy, where+": "+line)
			res.Left = append(res.Left, where)
			if res.Reason == "" {
				res.Reason = string(r)
			}
			continue
		}
		res.Restored = append(res.Restored, where)
		if line != "" {
			notes = append(notes, line)
		}
		if apply {
			remaining = removePart(remaining, p.Slot)
			if len(remaining) > 0 {
				rec.Parts = remaining
				_ = writeRecord(efd, rec)
			}
		}
	}
	if !apply {
		switch {
		case len(left) == 0:
			res.Line = fmt.Sprintf("Dry run. %s could be put back.", joinWhere(res.Restored))
		case len(res.Restored) == 0:
			res.Line = "Dry run. It cannot be put back: " + leftWhy[0]
		default:
			res.Line = fmt.Sprintf("Dry run. %s could be put back; %s cannot.", joinWhere(res.Restored), joinWhere(res.Left))
		}
		if len(left) == 0 {
			res.Reason = ""
		}
		if hasAgent {
			res.Line += " " + agentStaysOff
		}
		return res, nil
	}
	switch {
	case len(left) == 0:
		_ = unix.Unlinkat(efd, recordName, 0)
		_ = unix.Unlinkat(efd, tmpRecord, 0)
		_ = unix.Unlinkat(qfd, id, unix.AT_REMOVEDIR)
		res.Done, res.Reason = true, ""
		res.Line = joinWhere(res.Restored) + " is back where it was."
	case len(res.Restored) == 0:
		res.Line = "Nothing was put back. " + leftWhy[0]
		res.Left = nil
		return res, nil
	default:
		res.Done, res.Reason = true, string(ReasonPartly)
		res.Line = "Partly restored. Back: " + joinWhere(res.Restored) + ". Still in the quarantine: " + strings.Join(leftWhy, "; ")
	}
	if len(notes) > 0 {
		res.Line += " Note: " + strings.Join(notes, "; ") + "."
	}
	if hasAgent {
		res.Line += " " + agentStaysOff
	}
	return res, nil
}

func joinWhere(l []string) string { return strings.Join(l, ", ") }

func removePart(ps []Part, slot string) []Part {
	var out []Part
	for _, p := range ps {
		if p.Slot != slot {
			out = append(out, p)
		}
	}
	return out
}

// checkPart checks one part of a record against the place rules.
func checkPart(p Part, home string, chk *paths.Checker, qdev uint64) (Reason, string) {
	if err := checkPartName(p); err != nil {
		return ReasonChanged, "bad name or folder"
	}
	if filepath.Clean(p.Parent) != p.Parent || p.Original != filepath.Join(p.Parent, p.Name) {
		return ReasonChanged, "the original path is not its folder and name"
	}
	if p.Slot == slotAgent && p.Parent != filepath.Join(home, "Library", "LaunchAgents") {
		return ReasonProtected, "a launch agent goes back only to your launch agents folder"
	}
	if r, line, _ := placeRefusal(p.Original, home, chk); r != "" {
		return r, strings.TrimSuffix(line, ".")
	}
	if dev, ok := nearestDev(p.Parent); !ok || !sameVolume(dev, qdev) {
		return ReasonOtherVolume, "another volume than the quarantine"
	}
	return "", ""
}

// checkRootPart checks one part of a root record: a clean place that the root
// rules allow, not inside the quarantine, on the quarantine's volume.
func checkRootPart(p Part, qdev uint64) (Reason, string) {
	if err := checkPartName(p); err != nil {
		return ReasonChanged, "bad name or folder"
	}
	if filepath.Clean(p.Parent) != p.Parent || p.Original != filepath.Join(p.Parent, p.Name) {
		return ReasonChanged, "the original path is not its folder and name"
	}
	q := rootQuarantineDir()
	if hasDirPrefixFold(p.Original, q) || hasDirPrefixFold(q, p.Original) {
		return ReasonProtected, "it is in Preen's own quarantine"
	}
	if v := rootCheck(p.Original); !v.Allowed {
		return ReasonProtected, "it is in a place the helper never touches"
	}
	if dev, ok := nearestDev(p.Parent); !ok || !sameVolume(dev, qdev) {
		return ReasonOtherVolume, "another volume than the quarantine"
	}
	return "", ""
}

// restorePart puts one part back, or only checks it without apply.
func restorePart(efd int, p Part, apply bool) (Reason, string) {
	st, err := statAt(efd, p.Slot)
	if err != nil || !sameObject(identOf(&st), p.ItemID) {
		return ReasonChanged, "what is in the quarantine is not what was put there, so it stays"
	}
	pfd, err := openAbs(p.Parent)
	if err != nil {
		if errors.Is(err, errLink) {
			return ReasonLink, "the original folder is now a link"
		}
		return ReasonChanged, "the original folder is gone"
	}
	defer unix.Close(pfd)
	pst, err := fstat(pfd)
	if err != nil || !sameObject(identOf(&pst), p.ParentID) {
		return ReasonChanged, "the original folder was replaced by another one"
	}
	if _, err := statAt(pfd, p.Name); err == nil {
		return ReasonChanged, "the name is taken in the original folder; Preen never overwrites"
	} else if err != unix.ENOENT {
		return ReasonChanged, "the original folder could not be read"
	}
	if !apply {
		return "", ""
	}
	// Modes and marks are set back while the part is still inside the entry,
	// which only its owner can change. After the move nothing is changed by name
	// in the old folder, where another user could have swapped a link in.
	problem := ""
	if err := restoreModes(efd, p.Slot, p.Modes); err != nil {
		problem = "some file modes could not be put back"
	}
	if err := unmarkFiles(efd, p.Slot, p.Marked); err != nil {
		problem = "the quarantine mark of some files could not be removed"
	}
	if p.AttrSet && !p.HadAttr {
		if err := unmarkQuarantined(efd, p.Slot); err != nil && err != unix.ENOATTR {
			problem = "the quarantine mark could not be removed"
		}
	}
	if err := restoreRename(efd, p.Slot, pfd, p.Name); err != nil {
		reason, line := ReasonChanged, "the move back failed"
		if err == unix.EEXIST {
			line = "the name was taken just now"
		}
		if !stripAgain(efd, p) {
			line += "; its mode in the quarantine could not be set back"
		}
		return reason, line
	}
	return "", problem
}

// restoreRename is renameExcl; a test replaces it to look at the moment of the move.
var restoreRename = renameExcl

// stripAgain puts a part that stays in the entry back into its quarantined
// state: execute bits off and the mark on, as the quarantine step did.
func stripAgain(efd int, p Part) bool {
	when := fmt.Sprintf("%x", now().Unix())
	w, err := stripExec(efd, p.Slot, when)
	ok := err == nil && !w.Partial
	if p.AttrSet && !p.HadAttr {
		if _, err := markQuarantined(efd, p.Slot, when); err != nil {
			ok = false
		}
	}
	return ok
}

func checkPartName(p Part) error {
	if p.Name == "" || p.Name == "." || p.Name == ".." || strings.ContainsAny(p.Name, "/\x00") {
		return errors.New("bad name")
	}
	if !strings.HasPrefix(p.Parent, "/") || strings.Contains(p.Parent, "\x00") {
		return errors.New("bad parent")
	}
	return nil
}
