package memory

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/wallclock"
)

// The outcomes of a quit.
const (
	StateQuit         = "quit"          // the main process is gone after the request
	StateStillRunning = "still-running" // the app did not quit within the wait
	StateGone         = "gone"          // the app was gone before anything was asked
	StateRefused      = "refused"       // nothing was asked of the app
	StateFailed       = "failed"        // the request could not be made or confirmed
)

// The reasons that come with an outcome.
const (
	ReasonNotQuittable    = "not-quittable"     // detail: the row's WhyNot
	ReasonStale           = "stale"             // the snapshot is too old
	ReasonChanged         = "changed"           // a pid is not the process the snapshot saw
	ReasonForceNotAllowed = "force-not-allowed" // no graceful quit of this row stayed running
	ReasonBusy            = "busy"              // another quit of this row is under way
	ReasonAlreadyGone     = "already-gone"
	ReasonNotSent         = "not-sent"      // the system took no request for the app
	ReasonRequestError    = "request-error" // the request call failed
	ReasonCancelled       = "cancelled"     // the caller stopped waiting
	ReasonUnverified      = "unverified"    // the process could not be read after the request
	ReasonLogFailed       = "log-failed"    // the operations log could not be written, so nothing was asked
)

// staleAfter is how old a snapshot may be when it is acted on. A snapshot
// dated further ahead than clockSkew is just as unusable.
const (
	staleAfter = 60 * time.Second
	clockSkew  = 5 * time.Second
)

// How long Quit waits for the main process to end after a request, and how
// often it looks. Variables so that tests can shorten them.
var (
	quitWait  = 10 * time.Second
	forceWait = 3 * time.Second
	pollEvery = 200 * time.Millisecond
)

// Result is what became of one quit. Before and After are the memory figures
// around the request, read through the same seam as a snapshot; they are nil
// when no request was sent or the figures could not be read. Nothing is
// computed from them: whoever shows the result decides what to say.
type Result struct {
	State    string `json:"state"`
	Reason   string `json:"reason,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Name     string `json:"name"`
	BundleID string `json:"bundle_id,omitempty"`
	// PID is the main process of the app, the one that was asked.
	PID    int    `json:"pid"`
	Force  bool   `json:"force"`
	Before *Stats `json:"before,omitempty"`
	After  *Stats `json:"after,omitempty"`
}

type forceKey struct {
	row   string
	pid   int
	start int64
}

// What a quit remembers between calls, guarded by one mutex.
var (
	quitMu sync.Mutex
	// stayed holds the rows whose graceful quit ended as still-running, by
	// bundle path and the main process's pid and start time. Only these may
	// be forced. An entry is used up by the force request that follows it,
	// and dropped when the app is seen gone. It lives in memory only.
	stayed = map[forceKey]time.Time{}
	// inflight holds the bundle paths (or lone keys) with a quit under way,
	// so that two quits of one app cannot overlap.
	inflight = map[string]bool{}
)

const maxStayed = 256

// forceFor is how long after a "still running" result a force of that app is
// allowed. The age is measured by stayClock, which tests replace.
const forceFor = 2 * time.Minute

var stayClock = time.Now

func markStayed(k forceKey) {
	quitMu.Lock()
	defer quitMu.Unlock()
	if len(stayed) >= maxStayed {
		var oldest forceKey
		var at time.Time
		first := true
		for key, t := range stayed {
			if first || t.Before(at) {
				oldest, at, first = key, t, false
			}
		}
		delete(stayed, oldest)
	}
	stayed[k] = stayClock()
}

func hasStayed(k forceKey) bool {
	quitMu.Lock()
	defer quitMu.Unlock()
	at, ok := stayed[k]
	if ok && wallclock.Stale(stayClock(), at, forceFor) {
		// The permission has run out: the app must be asked to quit
		// normally again first.
		delete(stayed, k)
		return false
	}
	return ok
}

func clearStayed(k forceKey) {
	quitMu.Lock()
	delete(stayed, k)
	quitMu.Unlock()
}

// QuitTarget describes the process a request to quit is meant for, as it was
// checked just before: the seam makes the system's application prove that it
// is this one.
type QuitTarget struct {
	PID        int
	BundlePath string
	Exe        string
	Start      time.Time
}

// ErrNotSame is what the request seam returns when the system's application
// for the pid is not the process described by the QuitTarget. Nothing was
// asked of it.
var ErrNotSame = errors.New("memory: the application is not the process that was checked")

// ErrNoSnapshot is returned by Quit when no snapshot of this engine has the
// given ID, or it has been dropped: the person looks again.
var ErrNoSnapshot = errors.New("memory: no such snapshot, look again")

// Quit asks the app of one row of a snapshot to quit, the way the Dock's Quit
// does, or with force the way Force Quit does, and reports what became of it.
// Every quit is recorded through l: a line "asked" before the request, so
// that a request that ends the engine itself still leaves a trace, and a line
// with the outcome after it.
//
// The snapshot is looked up by its ID among those the engine took itself
// (see Keep); a snapshot a caller built or decoded can never be passed in.
// A bare pid is never taken either: the row is found by its key, and before
// anything is asked every pid of the row must still be the same process
// (start time, executable, user), and the rules of the design (Preen's own
// processes and everything above them, the never list, a regular app, the
// engine's own user) are applied again to what is running now. Only the row's
// main process is asked; its helpers follow their app. Nothing else is ever
// done to a process.
//
// An error means nothing was asked. ErrNoSnapshot, an unknown key, no log, or
// a stopped context before the request give no Result. An error that wraps
// ErrLog comes with a Result: if the "asked" line could not be written the
// Result says failed and nothing was asked; if only the outcome line could
// not be written the Result is the outcome, with its Detail saying so.
func Quit(ctx context.Context, l Logger, snapshotID, key string, force bool) (Result, error) {
	if l == nil {
		return Result{}, errors.New("memory: no log to write to")
	}
	snap, ok := Find(snapshotID)
	if !ok {
		return Result{}, ErrNoSnapshot
	}
	return quitLogged(ctx, l, snap, key, force)
}

// quitLogged is quit followed by the outcome line.
func quitLogged(ctx context.Context, l Logger, snap *Snapshot, key string, force bool) (Result, error) {
	res, err := quit(ctx, l, snap, key, force)
	if err != nil {
		return res, err
	}
	if lerr := WriteLog(l, res); lerr != nil {
		note := "the operations log could not be written: " + lerr.Error()
		if res.Detail != "" {
			res.Detail += "; " + note
		} else {
			res.Detail = note
		}
		return res, fmt.Errorf("%w: %v", ErrLog, lerr)
	}
	return res, nil
}

// lockKey is what names an app for the busy lock and the force table: its
// bundle path without regard to case, or the key of a lone process.
func lockKey(r *Row) string {
	if r.BundlePath != "" {
		return strings.ToLower(r.BundlePath)
	}
	return r.Key
}

// quit does the work of Quit on a snapshot already in hand. With l nil it
// writes no line at all; only tests do that.
func quit(ctx context.Context, l Logger, snap *Snapshot, key string, force bool) (Result, error) {
	if snap == nil {
		return Result{}, errors.New("memory: no snapshot")
	}
	var row *Row
	for i := range snap.Rows {
		if snap.Rows[i].Key == key {
			row = &snap.Rows[i]
			break
		}
	}
	if row == nil {
		return Result{}, fmt.Errorf("memory: no row %q in the snapshot", key)
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	res := Result{Name: row.Name, BundleID: row.BundleID, PID: row.Main.PID, Force: force}
	refuse := func(reason, detail string) (Result, error) {
		res.State, res.Reason, res.Detail = StateRefused, reason, detail
		res.Before, res.After = nil, nil
		return res, nil
	}

	me, err := selfIdentity()
	if err != nil {
		return refuse(ReasonNotQuittable, WhyUnknown)
	}
	// An engine that runs as root could reach every user's apps: it quits
	// nothing.
	if me.EUID == 0 || me.UID == 0 {
		return refuse(ReasonNotQuittable, "root")
	}
	if age := wallclock.Age(time.Now(), snap.Taken); snap.Taken.IsZero() || age > staleAfter || age < -clockSkew {
		return refuse(ReasonStale, "the list is out of date: look again")
	}
	if !row.Quittable {
		return refuse(ReasonNotQuittable, row.WhyNot)
	}
	// The snapshot says quittable; it is not taken at its word. An app row
	// is named by its bundle path. The main process must be one the
	// snapshot lists, with the same start time.
	main := row.Main
	if (row.BundlePath != "" && row.Key != row.BundlePath) || main.PID <= 1 || !listsMain(row) {
		return refuse(ReasonNotQuittable, WhyUnknown)
	}

	lk := lockKey(row)
	quitMu.Lock()
	if inflight[lk] {
		quitMu.Unlock()
		return refuse(ReasonBusy, "another quit of this app is under way")
	}
	inflight[lk] = true
	quitMu.Unlock()
	defer func() {
		quitMu.Lock()
		delete(inflight, lk)
		quitMu.Unlock()
	}()

	// Is every process of the row the one the snapshot saw?
	var mainNow Process
	mainGone := false
	for _, ref := range row.PIDs {
		cur, ok, err := inspectPID(ref.PID)
		if err != nil {
			return refuse(ReasonChanged, fmt.Sprintf("process %d cannot be checked: %v", ref.PID, err))
		}
		if !ok {
			// A helper that ended is fine, and so is a main process that
			// ended: it is reported below.
			if ref.PID == main.PID {
				mainGone = true
			}
			continue
		}
		switch {
		case !cur.Start.Equal(ref.Start):
			return refuse(ReasonChanged, fmt.Sprintf("process %d started at another time", ref.PID))
		case filepath.Clean(cur.Exe) != filepath.Clean(ref.Exe):
			return refuse(ReasonChanged, fmt.Sprintf("process %d runs another program", ref.PID))
		case cur.UID != ref.UID:
			return refuse(ReasonChanged, fmt.Sprintf("process %d belongs to another user", ref.PID))
		}
		if ref.PID == main.PID {
			mainNow = cur
		}
	}

	// The rules again, on what is running now, through the seams M1 uses.
	if why, changed := recheck(me, row, mainNow, mainGone); why != "" {
		if changed {
			return refuse(ReasonChanged, why)
		}
		return refuse(ReasonNotQuittable, why)
	}
	if mainGone {
		res.State, res.Reason = StateGone, ReasonAlreadyGone
		res.Detail = "the app had ended before it was asked"
		clearStayed(forceKeyOf(row))
		return res, nil
	}

	fk := forceKeyOf(row)
	if force && !hasStayed(fk) {
		return refuse(ReasonForceNotAllowed, "ask the app to quit normally first, and force only if it stays running")
	}

	if before, err := readStats(); err == nil {
		res.Before = &before
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	// The line "asked" goes first. If it cannot be written, nothing is asked.
	if l != nil {
		asked := Record(Result{Name: row.Name, BundleID: row.BundleID, PID: main.PID, Force: force, State: string(records.QuitAsked)})
		if err := l.AppendQuit(asked); err != nil {
			res.State, res.Reason = StateFailed, ReasonLogFailed
			res.Detail = "the operations log could not be written, so nothing was asked of the app: " + err.Error()
			res.Before = nil
			return res, fmt.Errorf("%w: %v", ErrLog, err)
		}
	}

	// The one act of this package, exactly once, on what was just checked.
	sent, err := requestQuit(QuitTarget{PID: main.PID, BundlePath: row.BundlePath, Exe: mainNow.Exe, Start: mainNow.Start}, force)
	if errors.Is(err, ErrNotSame) {
		return refuse(ReasonChanged, "the system's application is not the process that was checked")
	}
	if err != nil {
		res.State, res.Reason, res.Detail = StateFailed, ReasonRequestError, err.Error()
		return res, nil
	}
	if !sent {
		// The system knows no such application now. Either it ended just
		// now, or it is not the kind of program that takes the request.
		if cur, ok, ierr := inspectPID(main.PID); ierr == nil && (!ok || !cur.Start.Equal(main.Start)) {
			res.State, res.Reason = StateGone, ReasonAlreadyGone
			res.Detail = "the app had ended before it was asked"
			return res, nil
		}
		res.State, res.Reason = StateFailed, ReasonNotSent
		res.Detail = "the system did not take the request"
		return res, nil
	}
	if force {
		clearStayed(fk) // a force is used up by the request
	}

	wait := quitWait
	if force {
		wait = forceWait
	}
	gone, cancelled, lastErr := waitGone(ctx, main, wait)
	if cancelled && !gone {
		// Stopped waiting: one last look, without the context.
		gone = isGone(main)
	}
	if after, err := readStats(); err == nil {
		res.After = &after
	}
	switch {
	case gone:
		res.State = StateQuit
		clearStayed(fk)
	case cancelled:
		res.State, res.Reason = StateFailed, ReasonCancelled
		res.Detail = "the request was sent; the app may still be quitting"
	case lastErr != nil:
		res.State, res.Reason = StateFailed, ReasonUnverified
		res.Detail = "the request was sent, but the app could not be checked afterwards: " + lastErr.Error()
	default:
		res.State = StateStillRunning
		res.Detail = "the app is still running; it may be asking to save"
		if !force {
			markStayed(fk)
		}
	}
	return res, nil
}

func forceKeyOf(r *Row) forceKey {
	return forceKey{row: lockKey(r), pid: r.Main.PID, start: r.Main.Start.UnixNano()}
}

// listsMain reports whether the row's own list of processes holds its main
// process, with the same start time.
func listsMain(r *Row) bool {
	for _, p := range r.PIDs {
		if p.PID == r.Main.PID && p.Start.Equal(r.Main.Start) {
			return true
		}
	}
	return false
}

// recheck applies the rules of quitting again, with the same
// functions and seams as a snapshot, to the row as it is now. It returns a
// reason in words, empty when all is well, and whether it means the row has
// changed since the snapshot. A main process that is gone is not looked at,
// but Preen's own row and the never list are answered the same way.
func recheck(me self, row *Row, mainNow Process, mainGone bool) (why string, changed bool) {
	// The never list is checked on what the snapshot says as well as on
	// what is read now.
	if row.BundleID != "" && onNeverList(row.BundleID) {
		return WhySystem, false
	}
	fresh := *row
	fresh.BundleID = ""
	if row.BundlePath != "" {
		fresh.BundleID = bundleID(row.BundlePath)
	}
	e := env{
		bundleID: bundleID,
		appKind:  appKind,
		self:     me,
	}
	if ok, w := decideStatic(&fresh, e); !ok {
		return w, false
	}
	if mainGone {
		return "", false
	}
	if fresh.BundleID != row.BundleID {
		return "the bundle identifier is not the one in the list", true
	}
	// The main process must be the bundle's own executable.
	bp, _ := outerBundle(mainNow.Exe)
	if !strings.EqualFold(bp, row.BundlePath) ||
		!strings.EqualFold(filepath.Dir(filepath.Clean(mainNow.Exe)), row.BundlePath+"/Contents/MacOS") {
		return WhyUnknown, false
	}
	if ok, w := decide(&fresh, row.Main.PID, e); !ok {
		return w, false
	}
	return "", false
}

// isGone reports whether the process is no longer the one named by ref.
func isGone(ref ProcRef) bool {
	cur, ok, err := inspectPID(ref.PID)
	if err != nil {
		return false
	}
	return !ok || !cur.Start.Equal(ref.Start)
}

// waitGone looks at the process every pollEvery until it is gone (ended, or
// its pid taken by another process) or wait has passed. lastErr is the error
// of the last look, nil when the last look worked.
func waitGone(ctx context.Context, ref ProcRef, wait time.Duration) (gone, cancelled bool, lastErr error) {
	deadline := time.Now().Add(wait)
	for {
		cur, ok, err := inspectPID(ref.PID)
		lastErr = err
		if err == nil && (!ok || !cur.Start.Equal(ref.Start)) {
			return true, false, nil
		}
		left := time.Until(deadline)
		if left <= 0 {
			return false, false, lastErr
		}
		d := pollEvery
		if left < d {
			d = left
		}
		t := time.NewTimer(d)
		select {
		case <-ctx.Done():
			t.Stop()
			return false, true, lastErr
		case <-t.C:
		}
	}
}

// readStats reads the memory figures once, through the kernel seam.
func readStats() (Stats, error) {
	raw, err := readKernel()
	if err != nil {
		return Stats{}, err
	}
	return statsFrom(raw)
}

// Logger takes the line of one quit. *records.Store is one.
type Logger interface {
	AppendQuit(records.QuitRecord) error
}

// ErrLog is returned, wrapped, when the quit happened but its line could not
// be written to the operations log.
var ErrLog = errors.New("memory: the operations log could not be written")

// Record turns a result into the line for the operations log.
func Record(r Result) records.QuitRecord {
	return records.QuitRecord{
		Name:     r.Name,
		BundleID: r.BundleID,
		PID:      r.PID,
		Force:    r.Force,
		State:    records.QuitState(r.State),
		Reason:   r.Reason,
		Detail:   r.Detail,
	}
}

// WriteLog writes the line of a result through l.
func WriteLog(l Logger, r Result) error {
	if l == nil {
		return errors.New("memory: no log to write to")
	}
	return l.AppendQuit(Record(r))
}
