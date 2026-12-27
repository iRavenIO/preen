package root

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/records"
)

// The root mover. It is what a root executor does
// instead of calling the Trash: it renames one item into the person's own
// Trash through folder handles, gives the item to the person, and keeps a record
// that lets Preen build it again in its old place. It never calls the Trash API
// (as root that would fill root's Trash, and the person's Trash mover is a
// different type that this one never implements), and it never deletes: the
// item only changes its name and place.

// The actions of the mover.
const (
	ActionMove    = "move"
	ActionRestore = "restore"
)

// More reasons.
const (
	ReasonOwnerUnexpected = "owner-unexpected" // the item's owner is not one the entry expects
	ReasonRestricted      = "restricted"       // the system's restricted flag, on the item or a folder above
	ReasonNotAllowed      = "not-allowed"      // the root allow-list or protected list refuses the path
	ReasonTooLarge        = "too-large"        // more entries than the bound
	ReasonTooDeep         = "too-deep"         // folders nested deeper than the bound
	ReasonBusy            = "busy"             // another root run holds the lock
	ReasonNoRecord        = "no-record"        // no entry record, or no completed one
	ReasonNotRestorable   = "not-restorable"   // the move's record does not allow Restore
	ReasonPlaceTaken      = "place-taken"      // the old place is not free
	ReasonAlreadyRestored = "already-restored" // the move was put back before
	ReasonNotYours        = "not-yours"        // the move was for another person
	ReasonRecordFailed    = "record-failed"    // the entry record could not be stored
	ReasonUnknownMove     = "unknown-move"     // no outcome line of a move has this id
	ReasonNoOwners        = "no-owners"        // the request names no expected owner
	ReasonOtherDevice     = "other-device"     // an item, a folder or an entry on another device than its place
	ReasonFlags           = "flags"            // an entry carries a flag that stops the hand-over
	ReasonOtherPerson     = "other-person"     // an entry belongs to another person's account
	ReasonSetID           = "setid"            // an entry that is not the person's is setuid or setgid
	ReasonUnfinished      = "unfinished"       // the move stopped between the rename and its outcome line
	ReasonStaging         = "staging"          // Restore's staging folder cannot be used
	ReasonNoSpace         = "no-space"         // not enough free space for Restore's copy
	ReasonNotUnfinished   = "not-unfinished"   // the move has an outcome line: there is no hand-over to finish
	ReasonInterrupted     = "interrupted"      // an earlier Restore or hand-over stopped without an outcome
	// ReasonMayHaveBeenPutBack: a marker says an earlier Restore of this move
	// reached its rename and did not clear the marker.
	ReasonMayHaveBeenPutBack = "may-have-been-put-back"
	ReasonMoveDenied         = "move-denied" // the system answered "Operation not permitted" to the rename
)

// ErrBusy is wrapped by the error of an action refused because another root run
// holds the lock.
var ErrBusy = errors.New("root: another root run is in progress")

// MoveError is the error of a move or a restore that ended as a refusal or a
// failure. State is StateRefused or StateFailed. The outcome line of the log
// was written (unless ErrLog is also wrapped).
type MoveError struct {
	State, Reason, Detail string
}

func (e *MoveError) Error() string {
	return fmt.Sprintf("root: %s: %s: %s", e.State, e.Reason, e.Detail)
}

// Identity says which object a name led to, as the scan saw it.
type Identity struct {
	Dev, Ino uint64
	// Type is the mode's file type bits (mode & S_IFMT).
	Type  uint32
	Birth time.Time
}

func (i Identity) is(st unix.Stat_t) bool {
	return i.Dev == uint64(uint32(st.Dev)) && i.Ino == st.Ino && i.Type == uint32(st.Mode)&unix.S_IFMT &&
		i.Birth.Equal(time.Unix(int64(st.Btim.Sec), int64(st.Btim.Nsec)))
}

// MoveRequest is one item for the root mover. The path and the owners come from
// the plan, which got them from the catalogue and the scan; the mover checks
// every one again.
type MoveRequest struct {
	// Path is the logical absolute path of the item, clean.
	Path string
	// Identity is what the scan saw at the path.
	Identity Identity
	// ExpectedOwners are the owners the item's catalogue entry names: "root", a
	// system user, or "any" alone.
	ExpectedOwners []string
	// NeedRestore says that the person agreed to the move on the word that
	// Restore would be available for the item (the dry run said so). If the
	// survey of the real move says it is not, nothing is moved.
	NeedRestore bool
	// DryRun makes every check and changes and writes nothing.
	DryRun bool
	// Bundle says the item is an app bundle, and Signing how it is signed: the
	// pre record keeps it, so that Restore can check the restored bundle. Only MoveBundle sets them.
	Bundle  bool
	Signing *Signing
	// Plugin says the item is one plug-in in a folder of /Library. It is checked
	// by the rules of that kind alone (plugin.go), and not by the lists of
	// places; ExpectedOwners is then not asked.
	Plugin bool
}

// Signing is what root's record keeps of how a bundle was signed, read just
// before it moved: the kind, the identifier, the code directory hash and the
// developer's name, and the team id, which is kept in root's record only and
// is never shown, logged for the person or put in an error.
type Signing struct {
	Kind       string `json:"kind"`
	Identifier string `json:"identifier,omitempty"`
	CDHash     string `json:"cdhash,omitempty"`
	SignedBy   string `json:"signed_by,omitempty"`
	Team       string `json:"team,omitempty"`
	Valid      bool   `json:"valid"`
	// Inner is the bundle that holds the signature when it is not the bundle
	// itself: Wrapper/<name>.app of an iPhone or iPad app.
	Inner string `json:"inner,omitempty"`
}

// MoveResult is how a move went.
type MoveResult struct {
	// ID names the move in root's log. Restore is asked for it.
	ID string
	// TrashedTo is where the item is in the person's Trash.
	TrashedTo string
	// Left is how many entries of the item were left owned by someone other than
	// the person; GiveStopped says the walk of the hand-over stopped at its bound.
	Left        int
	GiveStopped bool
	// Entries is how many entries the item held, itself included, and Bytes the
	// size of its files added up. Restorable says whether Restore is available
	// for it; Why says why not. A dry run says all four, so that the person
	// learns before the yes whether Restore will be offered.
	Entries    int
	Bytes      int64
	Restorable bool
	Why        string
	// Attributes says that the item has extended attributes, which Restore does
	// not put back.
	Attributes bool
	// Detail is what the person is to be told besides the result; Steps says in
	// words what a dry run would do.
	Detail string
	Steps  []string
}

// Store is root's log place: its operations log, the entry records beside it
// and the lock. *records.Store is one.
type Store interface {
	Logger
	RootLines(id string) ([]records.RootRecord, error)
	PutRestore(id, stage string, data []byte) error
	GetRestore(id, stage string) ([]byte, error)
	LockRun() (release func(), err error)
	// The marker of a Restore that is about to rename, or renamed, the copy
	// into the old place.
	PutRestoreMarker(id string) error
	HasRestoreMarker(id string) (bool, error)
	ClearRestoreMarker(id string) error
}

// Mover is the root executor's mover. Build it with NewMover.
type Mover struct {
	store Store
	// person names the person the mover acts for; resolvePerson unless a test
	// sets another.
	person func() (Person, string)
	// checker is made when first needed.
	checker func() (*paths.RootChecker, error)

	mu      sync.Mutex
	run     *runToken // the run that holds the lock, if one does
	release func()    // the lock, while a run or a request holds it
	// bundles are the ids (lower case) of the app bundles this run moved, with
	// the identity of each. Only a move made inside a run is written here, and
	// the table goes when the run ends.
	bundles map[string]Identity
	// act is held by every request for as long as it acts: one at a time in
	// this process, also among the requests of one run.
	act sync.Mutex
}

// runToken marks the requests of one run: Begin puts it in the context it
// returns, and only a request whose context carries it acts while that run
// holds the lock.
type runToken struct{}

type runKey struct{}

// NewMover returns the mover for root's log place. It is the only thing the
// package offers to a root executor for moving an item.
func NewMover(store Store) (*Mover, error) {
	if store == nil {
		return nil, errors.New("root: no log place for the mover")
	}
	return &Mover{store: store, person: resolvePerson, checker: paths.NewRootChecker}, nil
}

// NewMoverFor is NewMover for one person that was made by a constructor of this
// package (FromSudo or FromPeer): every request of the mover is for that
// person, whatever the environment says. A person that is not Valid is refused.
func NewMoverFor(store Store, p Person) (*Mover, error) {
	if store == nil {
		return nil, errors.New("root: no log place for the mover")
	}
	if !p.Valid() {
		return nil, ErrNoPerson
	}
	return &Mover{store: store, person: func() (Person, string) { return p, "" }, checker: paths.NewRootChecker}, nil
}

// lock takes the lock of the system (the file lock in root's log folder) and
// marks the holder; tok is nil for a single request.
func (m *Mover) lock(tok *runToken) (end func(), err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.release != nil {
		return nil, ErrBusy
	}
	rel, err := m.store.LockRun()
	if err != nil {
		if errors.Is(err, records.ErrRunLocked) {
			return nil, fmt.Errorf("%w: %v", ErrBusy, err)
		}
		return nil, err
	}
	m.release, m.run, m.bundles = rel, tok, nil
	return func() {
		// A request of the run that is still acting finishes first.
		m.act.Lock()
		defer m.act.Unlock()
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.release != nil && m.run == tok {
			m.release()
			m.release, m.run, m.bundles = nil, nil, nil
		}
	}, nil
}

// Begin takes the lock of the one root run at a time and returns the context
// for the moves of the run and the function that gives the lock up. While the
// run holds it, only a move made with that context acts; any other request, in
// this process or another, gets ErrBusy at once.
func (m *Mover) Begin(ctx context.Context) (context.Context, func(), error) {
	tok := &runToken{}
	end, err := m.lock(tok)
	if err != nil {
		return ctx, nil, err
	}
	return context.WithValue(ctx, runKey{}, tok), end, nil
}

// hold takes the lock for one request. Inside a run (ctx comes from Begin) the
// run's lock covers it; any other request takes the lock for itself, and is
// busy while a run or another request holds it. Either way the request then
// holds act, so that no two requests act at once in this process.
func (m *Mover) hold(ctx context.Context) (end func(), err error) {
	tok, _ := ctx.Value(runKey{}).(*runToken)
	m.mu.Lock()
	inRun := tok != nil && m.run == tok && m.release != nil
	m.mu.Unlock()
	if inRun {
		m.act.Lock()
		// The run may have ended between the look and the lock.
		m.mu.Lock()
		still := m.run == tok && m.release != nil
		m.mu.Unlock()
		if !still {
			m.act.Unlock()
			return nil, ErrBusy
		}
		return m.act.Unlock, nil
	}
	unlock, err := m.lock(nil)
	if err != nil {
		return nil, err
	}
	m.act.Lock()
	return func() { m.act.Unlock(); unlock() }, nil
}

// inRun says whether the context belongs to the run that holds the lock now.
func (m *Mover) inRun(ctx context.Context) bool {
	tok, _ := ctx.Value(runKey{}).(*runToken)
	m.mu.Lock()
	defer m.mu.Unlock()
	return tok != nil && m.run == tok && m.release != nil
}

// noteBundleMoved records that this run moved the bundle of the app with the
// id. It does nothing outside a run.
func (m *Mover) noteBundleMoved(ctx context.Context, id string, ident Identity) {
	if !m.inRun(ctx) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.bundles == nil {
		m.bundles = map[string]Identity{}
	}
	m.bundles[strings.ToLower(id)] = ident
}

// bundleMovedInRun says whether this run moved the bundle of the app with the
// id.
func (m *Mover) bundleMovedInRun(ctx context.Context, id string) bool {
	if !m.inRun(ctx) {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.bundles[strings.ToLower(id)]
	return ok
}

// A variable so that a test can make it fail.
var newMoveID = func() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// lookupOwner reads the user database. A variable so that a test can stand in
// for it.
var lookupOwner = func(name string) (uint32, bool) {
	u, err := user.Lookup(name)
	if err != nil {
		return 0, false
	}
	var id uint32
	if _, err := fmt.Sscanf(u.Uid, "%d", &id); err != nil {
		return 0, false
	}
	return id, true
}

// ownerAllowed says whether an item owned by uid is one the entry expects. A
// name must be in the user database. "any" is root, the accounts of the system
// (user ids below 500) and the person, never another person's account.
func ownerAllowed(names []string, uid uint32, person Person) bool {
	for _, n := range names {
		switch n {
		case "any":
			if uid == 0 || uid < firstPersonUID || uid == person.UID() {
				return true
			}
		case "root":
			if uid == 0 {
				return true
			}
		default:
			if id, ok := lookupOwner(n); ok && id < firstPersonUID && id == uid {
				return true
			}
		}
	}
	return false
}

// reasonOf maps the reason of the root checker to the reason of the mover.
func reasonOf(r paths.RootReason) string {
	switch r {
	case paths.RootReasonProtected:
		return ReasonProtected
	case paths.RootReasonRestricted:
		return ReasonRestricted
	case paths.RootReasonLink:
		return ReasonLink
	case paths.RootReasonHardLink:
		return ReasonHardLinks
	case paths.RootReasonOtherDevice:
		return ReasonOtherDevice
	}
	return ReasonNotAllowed
}

func (m *Mover) checkerOnce() (*paths.RootChecker, *problem) {
	c, err := m.checker()
	if err != nil || c == nil {
		return nil, problemf(ReasonSystemRoot, "the path checker cannot be made: %v", err)
	}
	return c, nil
}

// prepared is an item that passed every check, held open.
type prepared struct {
	place     string
	dir, name string
	parent    *chain
	itemFd    int
	itemSt    unix.Stat_t
	survey    *survey
	person    Person
	trash     int // the person's Trash, open
	trashPath string
	trashID   identity
}

func (p *prepared) close() {
	if p.parent != nil {
		p.parent.close()
	}
	if p.itemFd >= 0 {
		unix.Close(p.itemFd)
		p.itemFd = -1
	}
	if p.trash >= 0 {
		unix.Close(p.trash)
		p.trash = -1
	}
}

// prepare makes every check of a move, from handles, and returns the item held
// open. It changes nothing. What still goes by path: the lexical rules of
// paths.RootChecker (the protected list and the allow-list, which are about the
// text of the path), and the checker's own first look at links, devices and
// link counts, which is repeated here from the descriptors and is the one that
// counts. hash makes the survey hash every file (a real move).
func (m *Mover) prepare(req MoveRequest, person Person, hash bool) (*prepared, *problem) {
	if req.Path == "" || !filepath.IsAbs(req.Path) || filepath.Clean(req.Path) != req.Path || strings.ContainsRune(req.Path, 0) {
		return nil, problemf(ReasonBadPath, "%q is not an absolute, clean path", req.Path)
	}
	if len(req.ExpectedOwners) == 0 && !req.Plugin {
		return nil, problemf(ReasonNoOwners, "no owner is expected for %s", req.Path)
	}
	checker, pr := m.checkerOnce()
	if pr != nil {
		return nil, pr
	}
	var v paths.RootVerdict
	if req.Plugin {
		v = checker.CheckPlugin(req.Path, person.UID())
	} else {
		v = checker.CheckAct(req.Path)
	}
	if !v.Allowed {
		return nil, problemf(reasonOf(v.Reason), "%s is refused: %s %s", req.Path, v.Reason, v.Detail)
	}
	p := &prepared{place: v.Detail, dir: filepath.Dir(req.Path), name: filepath.Base(req.Path), person: person,
		itemFd: -1, trash: -1}
	fail := func(pr *problem) (*prepared, *problem) { p.close(); return nil, pr }

	c, pr := openChain(p.dir)
	if pr != nil {
		return fail(pr)
	}
	p.parent = c
	// Every folder from the place down is on the place's device.
	placeDepth := len(strings.Split(strings.Trim(p.place, "/"), "/"))
	if placeDepth >= len(c.steps) {
		return fail(problemf(ReasonNotAllowed, "%s is not below its place", req.Path))
	}
	placeVol := volumeID("source", &c.steps[placeDepth])
	for i := placeDepth + 1; i < len(c.steps); i++ {
		if volumeID("source", &c.steps[i]) != placeVol {
			return fail(problemf(ReasonOtherDevice, "%s is on another device than %s", c.names[i], p.place))
		}
	}
	efd, est, err := openEntry(c.fd, p.name)
	if err != nil {
		switch {
		case errors.Is(err, errLink):
			return fail(problemf(ReasonLink, "%s is a link", req.Path))
		case isNotExist(err):
			return fail(problemf(ReasonGone, "%s is not there", req.Path))
		}
		return fail(problemf(ReasonMoveFailed, "%s cannot be opened: %v", req.Path, err))
	}
	p.itemFd, p.itemSt = efd, est
	switch k := kindOf(&est); {
	case k != unix.S_IFREG && k != unix.S_IFDIR:
		return fail(problemf(ReasonKind, "%s is neither a file nor a folder", req.Path))
	case !req.Identity.is(est):
		return fail(problemf(ReasonChanged, "%s is not the object that was scanned", req.Path))
	case entryFlags(&est)&sfRestricted != 0:
		return fail(problemf(ReasonRestricted, "%s is protected by the system (the restricted flag)", req.Path))
	case k != unix.S_IFDIR && est.Nlink > 1:
		return fail(problemf(ReasonHardLinks, "%s has %d names", req.Path, est.Nlink))
	case volumeID("source", &est) != placeVol:
		return fail(problemf(ReasonOtherDevice, "%s is on another device than %s", req.Path, p.place))
	case !req.Plugin && !ownerAllowed(req.ExpectedOwners, entryUID(&est), person):
		return fail(problemf(ReasonOwnerUnexpected, "%s belongs to user %d, which its entry does not expect", req.Path, entryUID(&est)))
	}
	if req.Plugin {
		if pr := pluginProblem(req.Path, c, efd, &est, person); pr != nil {
			return fail(pr)
		}
	}
	sv, pr := surveyItem(efd, &est, person.UID(), hash)
	if pr != nil {
		return fail(pr)
	}
	p.survey = sv
	tfd, tpath, tid, pr := openTrash(person, uint64(volumeID("source", &c.steps[len(c.steps)-1])))
	if pr != nil {
		return fail(pr)
	}
	p.trash, p.trashPath, p.trashID = tfd, tpath, tid
	return p, nil
}

func isNotExist(err error) bool { return errors.Is(err, unix.ENOENT) }

// preRecord is stored before the item moves; it names the item and what each
// entry of it was: owner, group, mode, kind, size, times, identity, the hash of
// a file's bytes and the target of a link.
type preRecord struct {
	Version   int        `json:"version"`
	ID        string     `json:"id"`
	Person    uint32     `json:"person"`
	Place     string     `json:"place"`
	Name      string     `json:"name"`
	ParentDev uint64     `json:"parent_dev"`
	ParentIno uint64     `json:"parent_ino"`
	Item      itemRecord `json:"item"`
	Count     int        `json:"count"`
	Bytes     int64      `json:"bytes"`
	Capped    bool       `json:"capped,omitempty"`
	// Restorable says whether the record allows Restore; Why says why not.
	Restorable bool   `json:"restorable"`
	Why        string `json:"why,omitempty"`
	// Attributes says that some file or folder has extended attributes, which
	// Restore does not put back.
	Attributes bool       `json:"attributes,omitempty"`
	Entries    []entryRec `json:"entries,omitempty"`
	// Signing is how a bundle was signed before it moved (only a bundle has it).
	Signing *Signing `json:"signing,omitempty"`
	// Plugin says the item was a plug-in of /Library: Restore checks the old
	// place by the same rules as the move.
	Plugin bool `json:"plugin,omitempty"`
}

type itemRecord struct {
	Dev, Ino  uint64
	Kind      uint32
	BirthSec  int64
	BirthNsec int64
}

// postRecord is stored after the hand-over; it names the item in the Trash and
// what each entry looked like right after it was given.
type postRecord struct {
	Version   int        `json:"version"`
	ID        string     `json:"id"`
	TrashName string     `json:"trash_name"`
	Left      int        `json:"left"`
	Stopped   bool       `json:"stopped,omitempty"`
	Entries   []entryRec `json:"entries"`
}

// recordVersion 2: the entries carry their identity, a file's hash and a
// link's target, and Restore builds the item anew from them.
const recordVersion = 2

func (i itemRecord) identity() Identity {
	return Identity{Dev: i.Dev, Ino: i.Ino, Type: i.Kind, Birth: time.Unix(i.BirthSec, i.BirthNsec)}
}

// stateOf maps a reason to the state of the outcome line. Reasons that say
// something failed, as against something that was refused before it began.
func stateOf(reason string) string {
	switch reason {
	case ReasonCancelled, ReasonOtherVolume, ReasonMoveFailed, ReasonMoveDenied, ReasonNotGiven, ReasonRecordFailed, ReasonLogFailed:
		return StateFailed
	}
	return StateRefused
}

func (r *run) endProblem(pr *problem) error {
	return r.endAs(stateOf(pr.reason), pr)
}

func (r *run) endAs(state string, pr *problem) error {
	_, err := r.end(state, pr.reason, pr.detail)
	if err != nil {
		return err
	}
	return &MoveError{State: state, Reason: pr.reason, Detail: pr.detail}
}

func (m *Mover) gate(r *run) (Person, bool, error) {
	if !IsRoot() {
		_, err := r.refuse(ReasonNeedsRoot, "this needs the engine to run as root: use sudo")
		if err == nil {
			err = &MoveError{State: StateRefused, Reason: ReasonNeedsRoot, Detail: "the engine is not root"}
		}
		return Person{}, false, err
	}
	p, why := m.person()
	if why != "" {
		_, err := r.refuse(ReasonNoPerson, why)
		if err == nil {
			err = &MoveError{State: StateRefused, Reason: ReasonNoPerson, Detail: why}
		}
		return Person{}, false, err
	}
	r.res.Person = p.UID()
	return p, true, nil
}

// Move renames the item into the person's Trash and gives it to the person.
//
// Order: the engine is root and knows the person; the lock; the asked line;
// every check, from handles (the path against the root lists, each folder of the
// path with no link and no restricted flag, the item by identity, link count,
// device, flags and expected owner, and everything inside it, each file hashed
// from its own descriptor); the person's Trash (opened from the home in the user
// database with no link, a folder of the person on the item's device); the entry
// record ("pre"); the folders and the item once more; the rename (exclusive, no
// link followed); right after it, the check that the name in the Trash leads to
// the object held open; the "moved" line; the hand-over, entry by entry by
// matched identity, with the record of each entry ("post"); the outcome line. A
// failure after the rename leaves the item in the Trash and says so in the
// outcome line; nothing is ever removed to clean up.
func (m *Mover) Move(ctx context.Context, req MoveRequest) (MoveResult, error) {
	if err := ctx.Err(); err != nil {
		return MoveResult{}, err
	}
	if req.DryRun {
		return m.dryMove(req)
	}
	r := newRun(m.store, ActionMove, "", req.Path, "")
	person, ok, err := m.gate(r)
	if !ok {
		return MoveResult{}, err
	}
	end, lerr := m.hold(ctx)
	if lerr != nil {
		_, err := r.refuse(ReasonBusy, lerr.Error())
		if err == nil {
			err = &MoveError{State: StateRefused, Reason: ReasonBusy, Detail: lerr.Error()}
		}
		return MoveResult{}, fmt.Errorf("%w: %w", ErrBusy, err)
	}
	defer end()
	id, ierr := newMoveID()
	if ierr != nil {
		_, err := r.fail(ReasonRecordFailed, ierr.Error())
		if err == nil {
			// The line was written, and the caller must still hear that nothing was done.
			err = &MoveError{State: StateFailed, Reason: ReasonRecordFailed, Detail: ierr.Error()}
		}
		return MoveResult{}, err
	}
	r.rec.ID, r.res.ID = id, id
	if ok, err := r.asked(); !ok {
		return MoveResult{ID: id}, err
	}
	p, pr := m.prepare(req, person, true)
	if pr != nil {
		return MoveResult{ID: id}, r.endProblem(pr)
	}
	defer p.close()
	sv := p.survey
	r.res.Entries, r.res.Restorable = sv.count, sv.restorable()
	out := MoveResult{ID: id, Entries: sv.count, Bytes: sv.bytes, Restorable: sv.restorable(), Why: sv.why, Attributes: sv.attrs}
	if req.NeedRestore && !sv.restorable() {
		return out, r.endProblem(problemf(ReasonChanged,
			"Restore was to be available for %s, and now it is not (%s), so nothing was moved", req.Path, sv.why))
	}
	last := p.parent.last()
	pre := preRecord{Version: recordVersion, ID: id, Person: person.UID(), Place: req.Path, Name: p.name,
		ParentDev: uint64(uint32(last.Dev)), ParentIno: last.Ino,
		Item: itemRecord{Dev: uint64(uint32(p.itemSt.Dev)), Ino: p.itemSt.Ino, Kind: kindOf(&p.itemSt),
			BirthSec: int64(p.itemSt.Btim.Sec), BirthNsec: int64(p.itemSt.Btim.Nsec)},
		Count: sv.count, Bytes: sv.bytes, Capped: sv.capped, Restorable: sv.restorable(), Why: sv.why, Attributes: sv.attrs, Entries: sv.entries,
		Signing: req.Signing, Plugin: req.Plugin}
	data, jerr := json.Marshal(pre)
	if jerr == nil {
		jerr = m.store.PutRestore(id, "pre", data)
	}
	if jerr != nil {
		return out, r.endProblem(problemf(ReasonRecordFailed, "the entry record could not be stored, so nothing was moved: %v", jerr))
	}

	beforeMove()
	if err := ctx.Err(); err != nil {
		return out, r.endProblem(problemf(ReasonCancelled, "%v", err))
	}
	// The folder is looked at again by its path, with no link: it must be the one
	// that is held. The move itself goes through the held handle, so a folder
	// swapped for another after this look cannot redirect it either.
	if pr := m.sameFolder(p); pr != nil {
		return out, r.endProblem(pr)
	}
	var ho handedOver
	final, h, pr := renameAndGive(p.parent.fd, p.name, identityOf(&p.itemSt), p.trash,
		func(final string) error {
			if err := crashAt(stageAfterRename); err != nil {
				return err
			}
			// Where the item is, before anything is given: a run that dies in the
			// hand-over leaves this trace.
			r.res.TrashedTo = filepath.Join(person.Home(), trashName, final)
			if err := r.line(records.RootMoved); err != nil {
				return fmt.Errorf("%w: %v", ErrLog, err)
			}
			return crashAt(stageAfterMovedLine)
		},
		func(efd int) (int, error) {
			var err error
			ho, err = handOverRecord(efd, person.UID(), person.GID(), sv.ids, sv.restorable())
			if err != nil && !errors.Is(err, errGiveStopped) {
				return ho.left, err
			}
			if cerr := crashAt(stageAfterHandover); cerr != nil {
				return ho.left, cerr
			}
			return ho.left, err
		})
	if final != "" {
		r.res.TrashedTo = filepath.Join(person.Home(), trashName, final)
	}
	out.TrashedTo, out.Left, out.GiveStopped = r.res.TrashedTo, h.left, h.stopped
	r.res.Left, r.res.GiveStopped = h.left, h.stopped
	if pr != nil {
		if final == "" {
			return out, r.endProblem(pr)
		}
		// Something went into the Trash: this is a failure, and Restore is not
		// available for it.
		r.res.Restorable, out.Restorable = false, false
		if pr.reason == ReasonChanged {
			// The name in the Trash is not confirmed to be the checked object. The
			// moved line says which name was moved to, not that the object is there.
			pr.detail += ". Look at " + r.res.TrashedTo + " and at " + req.Path
			r.res.Reason, r.res.Detail = pr.reason, pr.detail
			if err := r.line(records.RootMoved); err != nil {
				pr.detail += "; the log could not be written: " + err.Error()
			}
		}
		if pr.reason == ReasonNotGiven {
			pr.detail += "; Restore is not available for it, because the hand-over did not finish. The item is in your Trash"
		}
		return out, r.endAs(StateFailed, pr)
	}
	detail := leftDetail(h, maxSurveyEntries)
	if h.stopped {
		r.res.Restorable = false
		detail = joinDetail(detail, "the hand-over stopped at its bound, so Restore is not available for it")
	}
	if r.res.Restorable {
		post := postRecord{Version: recordVersion, ID: id, TrashName: final, Left: ho.left, Stopped: ho.stopped, Entries: ho.post}
		if data, err := json.Marshal(post); err != nil {
			r.res.Restorable = false
			detail = joinDetail(detail, "the entry record could not be made, so Restore is not available: "+err.Error())
		} else if err := m.store.PutRestore(id, "post", data); err != nil {
			r.res.Restorable = false
			detail = joinDetail(detail, "the entry record could not be stored, so Restore is not available: "+err.Error())
		}
	} else if sv.why != "" {
		detail = joinDetail(detail, "Restore is not available for it: "+sv.why)
	}
	res, err := r.end(StateDone, "", detail)
	out.Restorable, out.Detail = r.res.Restorable, res.Detail
	return out, err
}

func joinDetail(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

// sameFolder opens the folder of the item again by its path, with no link in
// any component, and says whether it is the folder that is held.
func (m *Mover) sameFolder(p *prepared) *problem {
	c, pr := openChain(p.dir)
	if pr != nil {
		return problemf(ReasonChanged, "the folder %s cannot be opened again: %s", p.dir, pr.detail)
	}
	defer c.close()
	now, held := c.last(), p.parent.last()
	if now.Dev != held.Dev || now.Ino != held.Ino {
		return problemf(ReasonChanged, "the folder %s is not the one that was checked", p.dir)
	}
	return nil
}

// dryMove makes every check of a move and changes and writes nothing. Its
// answer says how many entries and bytes the item holds and whether Restore
// would be available for it; it does not hash the files (the real move does,
// and refuses when NeedRestore no longer holds).
func (m *Mover) dryMove(req MoveRequest) (MoveResult, error) {
	person, why := m.person()
	if why != "" {
		return MoveResult{}, &MoveError{State: StateRefused, Reason: ReasonNoPerson, Detail: why}
	}
	p, pr := m.prepare(req, person, false)
	if pr != nil {
		return MoveResult{}, &MoveError{State: stateOf(pr.reason), Reason: pr.reason, Detail: pr.detail}
	}
	defer p.close()
	sv := p.survey
	res := MoveResult{Entries: sv.count, Bytes: sv.bytes, Restorable: sv.restorable(), Why: sv.why, Attributes: sv.attrs}
	res.Steps = []string{fmt.Sprintf("move %s into %s by a rename on one volume and give it to you; nothing is deleted", req.Path, p.trashPath)}
	if !sv.restorable() {
		res.Detail = "Restore would not be available for it: " + sv.why
	}
	if req.Bundle && sv.attrs {
		res.Detail = joinDetail(res.Detail, attributesBundleText)
	}
	return res, nil
}

// attributesBundleText is what the dry run says about a bundle whose files carry
// extended attributes: Restore does not put them back.
const attributesBundleText = "its files carry extended attributes, which Restore does not put back, so a restored copy may not check out"
