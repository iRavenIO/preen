// Package root is the engine's mode for work that needs an administrator. It
// does something only when the engine runs as root, and only one of a fixed
// list of typed actions: free (empty the file cache), remove-system-file,
// stop-daemon, disable-daemon, enable-daemon, stop-agent, startup-change, the
// steps of an uninstall (stop the jobs, move the bundle, move its files under
// /Library), move, restore, finish, wifi-forget, maintenance (with the deletion
// of local snapshots) and the reset of the list of background items. No action
// takes a command or a free path, and every argument is checked from scratch.
// No item of the person is deleted: it is renamed into their Trash. Restore
// unlinks only the staging copy that it made itself.
//
// The engine acts for one named person. The person comes from SUDO_UID or, in
// the helper, from the system's description of the XPC peer. An action writes
// an "asked" line to the operations log before it acts and an outcome line
// after; if the first cannot be written, nothing is done.
package root

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/records"
)

// The actions.
const (
	ActionFree             = "free"
	ActionRemoveSystemFile = "remove-system-file"
	ActionStopDaemon       = "stop-daemon"
	ActionDisableDaemon    = "disable-daemon"
	ActionEnableDaemon     = "enable-daemon"
	// ActionStopAgent stops one agent of /Library/LaunchAgents in the graphical
	// domain of the person, as a step of removing its plist.
	ActionStopAgent = "stop-agent"
	// ActionStartupChange is the line of one change of a startup row of the
	// system folders: the lines of the actions it runs come between its asked
	// line and its outcome line.
	ActionStartupChange = "startup-change"
	// ActionUninstallBundle is the line of a bundle that the root engine refused
	// before the root mover was asked.
	ActionUninstallBundle = "uninstall-bundle"
)

// States of a Result. StateWould comes only from a dry run and is never
// logged; the others are the states of the log.
const (
	StateDone    = "done"
	StateRefused = "refused"
	StateFailed  = "failed"
	StateWould   = "would"
)

// Reasons of a refusal or a failure.
const (
	ReasonNeedsRoot       = "needs-root"   // the engine is not root
	ReasonNoPerson        = "no-person"    // SUDO_UID does not name a usable person
	ReasonLogFailed       = "log-failed"   // the asked line could not be written
	ReasonBadID           = "bad-id"       // not shaped like a bundle id
	ReasonFewParts        = "id-parts"     // fewer than three parts
	ReasonApple           = "apple"        // an Apple id
	ReasonGeneric         = "generic"      // an id many apps share
	ReasonSystemID        = "system-id"    // an id of a command line tool or a system service
	ReasonInstalled       = "installed"    // an app carries the id, or Launch Services knows it
	ReasonIndexUnsure     = "index-unsure" // the list of installed apps is not complete
	ReasonBadPath         = "bad-path"     // not an absolute, clean path
	ReasonWrongFolder     = "wrong-folder" // not in one of the four folders
	ReasonNotDirect       = "not-direct"   // deeper than one entry of the folder
	ReasonWrongName       = "wrong-name"   // not named by the id in an allowed form
	ReasonLink            = "link"         // a link in the way, or as the entry
	ReasonKind            = "not-file-or-folder"
	ReasonGone            = "gone"                  // there is no such entry
	ReasonChanged         = "changed"               // the entry is not the one that was checked
	ReasonPlist           = "plist"                 // the plist cannot be read or parsed
	ReasonLabel           = "label"                 // the label is not the file name
	ReasonLoadedUnknown   = "load-unknown"          // cannot tell whether the daemon is loaded
	ReasonStopFailed      = "stop-failed"           // launchctl did not stop the daemon
	ReasonOtherVolume     = "other-volume"          // not a plain rename on one volume
	ReasonNoTrash         = "no-trash"              // the person's Trash cannot be used
	ReasonMoveFailed      = "move-failed"           // the rename failed
	ReasonNotGiven        = "not-given"             // moved, but not handed over to the person
	ReasonLoadedElsewhere = "loaded-from-elsewhere" // the service is loaded from another plist
	ReasonProgramPresent  = "program-present"       // the program of a plist is still there
	ReasonHelperInUse     = "helper-in-use"         // a daemon plist names the helper
	ReasonHelperRunning   = "helper-running"        // a running program is the helper, or cannot be told apart
	ReasonTooRecent       = "too-recent"            // changed in the last 30 days, or not measurable
	ReasonCancelled       = "cancelled"             // the caller stopped waiting
	ReasonRunError        = "run-error"             // launchctl could not be run
	ReasonSystemRoot      = "system-root"           // the system folders cannot be named

	// The reasons of disable-daemon and enable-daemon, besides the ones above.
	ReasonBadLabel              = "bad-label"        // not a label launchctl may be given
	ReasonPreen                 = "preen"            // Preen's own label or program
	ReasonProtected             = "protected"        // the daemon belongs to a protected app
	ReasonNotRoot               = "not-root"         // the plist is not owned by root
	ReasonWritable              = "writable"         // the plist can be written by the group or others
	ReasonHardLinks             = "hard-links"       // the plist has more than one hard link
	ReasonTooBig                = "too-big"          // the plist is larger than the cap
	ReasonDaemonLoadedElsewhere = "loaded-elsewhere" // the daemon is loaded from another plist
	ReasonDisableFailed         = "disable-failed"   // launchd did not take the override
	ReasonEnableFailed          = "enable-failed"    // launchd did not take the override
	ReasonLoadFailed            = "load-failed"      // the plist was not loaded
	ReasonUnverified            = "unverified"       // the state could not be read after the forms
	ReasonProgramUnknown        = "program-unknown"  // what the daemon runs cannot be judged
	ReasonFolderNotSafe         = "folder-not-safe"  // a folder of the plist is not root's alone
	ReasonThisSession           = "this-session"     // the daemon runs the engine or one of its ancestors
	ReasonProgramNotSafe        = "program-not-safe" // the program can be replaced by another user

	// The reasons of a change of a startup row.
	ReasonNotOffered   = "not-offered"   // the action is not one the snapshot offered for the row
	ReasonWithApp      = "with-app"      // the item goes with its app: the app is uninstalled, not the item removed
	ReasonPersonAction = "person-action" // the person switches an agent of /Library/LaunchAgents on and off for themselves
	ReasonUnreadable   = "unreadable"    // the two system folders could not be read again
)

// ErrLog is wrapped by the error of an action when a line of the operations
// log could not be written.
var ErrLog = errors.New("root: the operations log could not be written")

// Logger takes the lines of the root engine. *records.Store is one.
type Logger interface {
	memory.FreeLogger
	AppendRoot(records.RootRecord) error
}

// UserEntry is what the user database says about one user id. It is not a
// person: only a constructor of this package makes a Person from it, after the
// checks of resolvePerson.
type UserEntry struct {
	UID uint32
	GID uint32
	// Name is the account name the user database gives for UID.
	Name string
	// Home is the logical home folder, "/Users/<name>".
	Home string
}

// Person is the user the engine acts for. It is made by a constructor that
// checks it against the user database (FromSudo for the command line, FromPeer
// for the root helper), never from a
// request, and a Person that was not made by one is not Valid. Its fields are
// not exported: a copy cannot be changed into another person, and no caller can
// build one.
type Person struct {
	uid  uint32
	gid  uint32
	name string
	home string
	// source says where the user id came from: SourceSudo for the command line,
	// SourceHelper for the root helper.
	source string
	// phys is home below the system root: the same in a release build, a
	// folder of the fake system root in a test build.
	phys   string
	client int32
}

// UID is the user id of the person.
func (p Person) UID() uint32 { return p.uid }

// WithClient gives the person with the process number of the client that asks
// for them, 0 when it is not known.
func (p Person) WithClient(pid int32) Person {
	p.client = pid
	return p
}

// ClientPID is the process number of the client, 0 when unknown.
func (p Person) ClientPID() int { return int(p.client) }

// GID is the primary group id of the person.
func (p Person) GID() uint32 { return p.gid }

// MaxGroups is the most groups Groups gives. A person in more is an error, not
// a cut list: a missing group would make a folder look not writable.
const MaxGroups = 128

// ErrNoGroups is wrapped by the error of Groups when the person's groups cannot
// be read. The caller then does not know whether the person can write a folder
// and must not guess: it refuses the root route for that scan, with a note.
var ErrNoGroups = errors.New("root: the groups of the person cannot be read")

// Groups are all the groups the person belongs to, the primary group first, no
// group twice, at most MaxGroups. They are read now from the user database for the
// user id this Person was made for, by the engine itself; a request never names
// them. An error (wrapping ErrNoGroups) means the list is not known: a person that
// is not Valid, a database that cannot be read, an answer that does not parse or
// holds more than MaxGroups. A list that is not the whole list is never returned.
func (p Person) Groups() ([]uint32, error) {
	if !p.Valid() {
		return nil, fmt.Errorf("%w: no valid person", ErrNoGroups)
	}
	ids, err := lookupGroups(p.uid)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoGroups, err)
	}
	out := []uint32{p.gid}
	seen := map[uint32]bool{p.gid: true}
	for _, g := range ids {
		if seen[g] {
			continue
		}
		seen[g] = true
		out = append(out, g)
		if len(out) > MaxGroups {
			return nil, fmt.Errorf("%w: more than %d groups", ErrNoGroups, MaxGroups)
		}
	}
	return out, nil
}

// Name is the account name the user database gives for the user id.
func (p Person) Name() string { return p.name }

// Home is the logical home folder, "/Users/<name>".
func (p Person) Home() string { return p.home }

// Source says where the user id came from: SourceSudo for the command line,
// SourceHelper for the root helper.
func (p Person) Source() string { return p.source }

// The sources of a person.
const (
	// SourceSudo is the user that sudo ran the command line for.
	SourceSudo = "sudo"
	// SourceHelper is the user whose connection the root helper answers: the
	// user id comes from the system's description of the XPC peer (FromPeer).
	SourceHelper = "helper"
	// SourceSelf is the user that started a dry run of an action without root.
	SourceSelf = "self"
)

// Valid says whether the person was made by a constructor of this package: a
// user id of at least 501, a home folder directly under /Users that was looked
// at, and a source. A Person built by hand elsewhere is not valid.
func (p Person) Valid() bool {
	return p.uid >= minPersonUID && p.phys != "" && p.home != "" && p.source != ""
}

// The person must be an ordinary account: a user id of at least this, and a
// home folder directly under /Users.
const (
	minPersonUID = 501
	usersFolder  = "/Users"
)

// Options are the same for every action.
type Options struct {
	// DryRun makes every check and reports what would happen. It changes
	// nothing, writes no line and needs no root.
	DryRun bool
}

// Result is what became of one action.
type Result struct {
	Action   string
	State    string
	Reason   string
	Detail   string
	BundleID string
	Path     string
	Label    string
	// TrashedTo is where a moved item is in the person's Trash.
	TrashedTo string
	// Left is how many entries of a moved item stayed owned by someone other
	// than the person when it was given to them.
	Left int
	// GiveStopped is set when giving a moved item to the person stopped at
	// the bound of the walk, so that more than Left stayed as it was.
	GiveStopped bool
	// Steps says in words what a dry run would do, in order.
	Steps []string
	// Stopped is set when the daemon was stopped in this action.
	Stopped bool
	// Free is the result of emptying the file cache, for the free action.
	Free *memory.FreeResult
	// Person is the user id the action was for, 0 when it was not known.
	Person uint32
	// Runs lists the forms of launchctl that were run, in order, with their
	// exit status.
	Runs []records.StartupRun
	// Enabled and Loaded are the state of the daemon read again after the
	// forms: on, off or unknown; yes, no or unknown. They are empty when it
	// was not read.
	Enabled string
	Loaded  string
	// App is the bundle id of the app the plist was tied to, "" for none.
	App string
	// Signature says what the check of a restored bundle found: "ok" when it has
	// the identifier and the code directory hash it had and verifies, "mismatch"
	// when it does not, "unsigned" when it had no signature to check, and "" for
	// a restore of anything else.
	Signature string
	// Entries and Restorable say how many entries the moved item held and
	// whether it can be restored.
	// ID names a move into the Trash in root's log; Restore is asked for it.
	ID         string
	Entries    int
	Restorable bool
}

// OpenLog opens the engine's own operations log: the one in the home of the
// user the engine runs as, which under sudo is root's.
func OpenLog() (*records.Store, error) {
	dir, err := paths.Expand("~/Library/Application Support/preen")
	if err != nil {
		return nil, fmt.Errorf("root: records folder: %w", err)
	}
	return records.Open(dir)
}

// IsRoot reports whether the engine runs as root.
func IsRoot() bool { return effectiveUID() == 0 }

// resolvePerson names the person the engine acts for. As root it is the user
// that SUDO_UID names, and only when that is the user the session was started
// for: the audit user id, set at login, which neither sudo nor the environment
// can change, must equal SUDO_UID, and SUDO_USER must be that account's name
// (so `sudo SUDO_UID=502 preen ...` from the session of another user is
// refused). Without root, which only a dry run may be, it is the user that
// started the engine. The person must be a real user other than root, with a
// home folder that is an absolute, clean path to an existing folder.
func resolvePerson() (Person, string) {
	var uid uint32
	root := IsRoot()
	if root {
		raw, ok := sudoUID()
		if !ok || raw == "" {
			return Person{}, "sudo did not say who it acts for (SUDO_UID is not set)"
		}
		for _, c := range raw {
			if c < '0' || c > '9' {
				return Person{}, "SUDO_UID is not a number"
			}
		}
		n, err := strconv.ParseUint(raw, 10, 32)
		if err != nil {
			return Person{}, "SUDO_UID is not a user id"
		}
		uid = uint32(n)
		aid, err := auditUID()
		if err != nil {
			return Person{}, fmt.Sprintf("the session has no login user to compare SUDO_UID with (%v)", err)
		}
		if aid != uid {
			return Person{}, "SUDO_UID is not the user this session was started for"
		}
	} else {
		uid = realUID()
	}
	var vouch func(UserEntry) string
	source := SourceSelf
	if root {
		source = SourceSudo
		vouch = func(u UserEntry) string {
			if name, ok := sudoUser(u.Name); !ok || name != u.Name {
				return fmt.Sprintf("SUDO_USER is not the account name of user %d", uid)
			}
			return ""
		}
	}
	return checkedPerson(uid, source, vouch)
}

// checkedPerson is the part of making a person that every constructor shares,
// once the user id is known and where it came from is settled: the id is that
// of an ordinary account, the user database knows it and answers for that same
// id, vouch (when not nil) accepts the entry, and the home folder is directly
// under /Users and is a folder (not a link) that belongs to that user. It reads
// no environment variable and no audit id: whatever the source needs to read
// is done by the caller before, or by vouch. It returns a reason, "" when the
// person is made.
func checkedPerson(uid uint32, source string, vouch func(UserEntry) string) (Person, string) {
	if uid < minPersonUID {
		return Person{}, fmt.Sprintf("user %d is not an ordinary account (the user id is below %d)", uid, minPersonUID)
	}
	u, err := lookupPerson(uid)
	if err != nil {
		return Person{}, fmt.Sprintf("user %d cannot be looked up: %v", uid, err)
	}
	if u.UID != uid {
		return Person{}, "the user database answered for another user"
	}
	if vouch != nil {
		if why := vouch(u); why != "" {
			return Person{}, why
		}
	}
	if !filepath.IsAbs(u.Home) || filepath.Clean(u.Home) != u.Home ||
		filepath.Dir(u.Home) != usersFolder || filepath.Base(u.Home) == "." || filepath.Base(u.Home) == "/" {
		return Person{}, fmt.Sprintf("the home folder of user %d is not directly under %s", uid, usersFolder)
	}
	phys, err := paths.SystemPath(u.Home)
	if err != nil {
		return Person{}, fmt.Sprintf("the home folder of user %d cannot be placed: %v", uid, err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(phys, &st); err != nil {
		return Person{}, fmt.Sprintf("the home folder of user %d cannot be looked at: %v", uid, err)
	}
	switch {
	case kindOf(&st) != unix.S_IFDIR:
		return Person{}, fmt.Sprintf("the home folder of user %d is not a folder (or is a link)", uid)
	case st.Uid != uid:
		return Person{}, fmt.Sprintf("the home folder of user %d is not owned by that user", uid)
	}
	return Person{uid: u.UID, gid: u.GID, name: u.Name, home: u.Home, phys: phys, source: source}, ""
}

// run is one action in progress.
type run struct {
	log  Logger
	rec  records.RootRecord
	res  Result
	runs []records.StartupRun
	// who is the action that asks for the forms of launchctl.
	who caller
	// fixed is the person a constructor made (FromPeer, for the helper), for an
	// action that acts for one; nil means the person sudo named (resolvePerson).
	fixed *Person
}

// person is the person the action acts for: the fixed one when there is one,
// else the person sudo named. A fixed person that no constructor made is
// refused.
func (r *run) person() (Person, string) {
	if r.fixed == nil {
		return resolvePerson()
	}
	if !r.fixed.Valid() {
		return Person{}, "the person was not made by a constructor"
	}
	return *r.fixed, ""
}

func newRun(log Logger, action, id, path, label string) *run {
	return &run{
		log: log,
		rec: records.RootRecord{Action: action, BundleID: id, Path: path, Label: label},
		res: Result{Action: action, BundleID: id, Path: path, Label: label},
	}
}

func (r *run) line(state records.RootState) error {
	rec := r.rec
	rec.State = state
	rec.Person = r.res.Person
	rec.Reason, rec.Detail, rec.TrashedTo = r.res.Reason, r.res.Detail, r.res.TrashedTo
	rec.Entries, rec.Restorable = r.res.Entries, r.res.Restorable
	rec.Runs = append([]records.StartupRun(nil), r.runs...)
	return r.log.AppendRoot(rec)
}

// end writes the outcome line for the state in the result and returns the
// result. A line that cannot be written is noted in the result and wrapped in
// ErrLog.
func (r *run) end(state, reason, detail string) (Result, error) {
	r.res.State, r.res.Reason, r.res.Detail = state, reason, detail
	r.res.Runs = append([]records.StartupRun(nil), r.runs...)
	if err := r.line(records.RootState(state)); err != nil {
		note := "the operations log could not be written: " + err.Error()
		if r.res.Detail != "" {
			r.res.Detail += "; " + note
		} else {
			r.res.Detail = note
		}
		return r.res, fmt.Errorf("%w: %v", ErrLog, err)
	}
	return r.res, nil
}

func (r *run) refuse(reason, detail string) (Result, error) {
	return r.end(StateRefused, reason, detail)
}

func (r *run) fail(reason, detail string) (Result, error) {
	return r.end(StateFailed, reason, detail)
}

// gate is the check every action makes before it does anything but look: the
// engine is root, and it knows the person. It returns false when it ended the
// action with a refusal.
func (r *run) gate() (Person, bool, error) {
	if !IsRoot() {
		_, err := r.refuse(ReasonNeedsRoot, "this needs the engine to run as root: use sudo")
		return Person{}, false, err
	}
	p, why := r.person()
	if why != "" {
		_, err := r.refuse(ReasonNoPerson, why)
		return Person{}, false, err
	}
	r.res.Person = p.uid
	return p, true, nil
}

// asked writes the line that comes before the action. When it cannot be
// written nothing is done, and the action ends as failed.
func (r *run) asked() (ok bool, err error) {
	if e := r.line(records.RootAsked); e != nil {
		r.res.State, r.res.Reason = StateFailed, ReasonLogFailed
		r.res.Detail = "the operations log could not be written, so nothing was done: " + e.Error()
		return false, fmt.Errorf("%w: %v", ErrLog, e)
	}
	return true, nil
}

// Free empties the file cache, as memory.Free does, but only through the
// gate of this package: the engine must be root and know the person. The
// two logs agree: this package's asked and outcome lines surround the lines
// that memory.Free writes itself.
func Free(ctx context.Context, log Logger, o Options) (Result, error) {
	return free(ctx, log, o, (*run).gate)
}

// FreeFor is Free for a person that a constructor made (FromPeer, for the
// root helper). The person is the one the lines of the log name; nothing is
// read from the environment.
func FreeFor(ctx context.Context, log Logger, p Person, o Options) (Result, error) {
	return free(ctx, log, o, func(r *run) (Person, bool, error) { r.fixed = &p; return r.gate() })
}

func free(ctx context.Context, log Logger, o Options, gate func(*run) (Person, bool, error)) (Result, error) {
	if log == nil && !o.DryRun {
		return Result{}, errors.New("root: no log to write to")
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	r := newRun(log, ActionFree, "", "", "")
	if o.DryRun {
		r.res.State = StateWould
		r.res.Steps = []string{"empty the system's file cache with /usr/sbin/purge (needs root)"}
		return r.res, nil
	}
	if _, ok, err := gate(r); !ok {
		return r.res, err
	}
	if ok, err := r.asked(); !ok {
		return r.res, err
	}
	fr, ferr := memory.Free(ctx, log)
	r.res.Free = &fr
	var res Result
	var err error
	switch {
	case ferr != nil && !errors.Is(ferr, memory.ErrLog):
		res, err = r.fail(ReasonRunError, ferr.Error())
	case fr.State == memory.StateDone:
		res, err = r.end(StateDone, "", "")
	case fr.State == memory.StateRefused:
		res, err = r.end(StateRefused, fr.Reason, fr.Detail)
	default:
		reason := fr.Reason
		if reason == "" {
			reason = ReasonRunError
		}
		res, err = r.end(StateFailed, reason, fr.Detail)
	}
	if err == nil && ferr != nil {
		err = ferr
	}
	return res, err
}
