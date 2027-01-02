package updates

// Replace is the rest of one update.
// Steps: quit, check both apps again, write the journal, change places
// in one step, move the old app to the Trash, open the app again. The old app
// is never deleted: at every moment it is at its place, in the work folder or
// in the Trash.

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/trash"
)

// What became of an install.
const (
	StateInstalled = "installed"
	StateUnchanged = "unchanged"
	StateUnknown   = "unknown"
)

// The reasons of a replacement, besides those of Prepare.
const (
	ReasonStillRunning  Reason = "still-running"
	ReasonProtected     Reason = "protected"
	ReasonAppManagement Reason = "app-management"
	ReasonTrash         Reason = "trash"
	// ReasonBackground: a program of the app runs that cannot be asked to quit.
	ReasonBackground Reason = "background"
	ReasonOtherCopy  Reason = "other-copy"
	// ReasonOtherUser: the app is open in another account of the Mac.
	ReasonOtherUser Reason = "other-user"
	// ReasonOpen: the app runs, and it was to be replaced only when closed.
	ReasonOpen Reason = "open"
)

// reopenLimit is for macOS to open the app.
const reopenLimit = 15 * time.Second

// AppControl is what a replacement asks about running programs: the same calls
// an uninstall makes (executor.SystemApps). Nothing here forces a program.
type AppControl interface {
	RunningSet(ctx context.Context, app memory.UninstallApp) (memory.QuitSet, error)
	Programs(app memory.UninstallApp) ([]string, error)
	Quit(ctx context.Context, l memory.Logger, app memory.UninstallApp, opt memory.UninstallOptions) (memory.UninstallResult, error)
	WaitClear(ctx context.Context, app memory.UninstallApp) ([]memory.SetMember, error)
	StillRunning(ctx context.Context, app memory.UninstallApp) ([]memory.SetMember, error)
}

// ReplaceDeps is what Replace works with.
type ReplaceDeps struct {
	// Step, which may be nil, is told "quit" before the app is asked to quit
	// and "replace" when a cancel no longer counts.
	Step func(name string)
	// Keep leaves the prepared update open when the app did not quit.
	Keep bool
	// OnlyClosed asks nothing to quit: an app of which anything runs stays as
	// it is, with ReasonOpen.
	OnlyClosed bool

	apps      AppControl
	log       memory.Logger
	mover     trash.Mover
	open      func(ctx context.Context, path, id string) error
	protected func(id string) bool
	sig       func(ctx context.Context, path string) (signed, error)
	// strict is the check of Gatekeeper, for the new app at its final place.
	strict func(ctx context.Context, path string) (signed, error)
	swap   func(fromfd int, from string, tofd int, to string) error
	// Owe notes a reopen before the app is asked to quit; Settle takes it out.
	// Nil keeps no record.
	Owe    func(name, bundlePath, bundleID string) error
	Settle func(bundlePath, bundleID string) error
	// stage is told where Replace is, so that a test can act in between. When
	// it says true Replace ends there, as a killed engine would. It is nil
	// outside tests.
	stage func(name string) bool
}

// NewReplaceDeps gives the dependencies of Replace: the quit, the log of the
// quits, the Trash, the opening of an app and the list of protected apps.
func NewReplaceDeps(apps AppControl, log memory.Logger, mover trash.Mover,
	open func(ctx context.Context, path, id string) error, protected func(id string) bool) ReplaceDeps {
	return ReplaceDeps{apps: apps, log: log, mover: mover, open: open, protected: protected,
		sig: func(_ context.Context, path string) (signed, error) {
			f, err := codesig.New().Bundle(path)
			return signed{facts: f, team: f.Team()}, err
		},
		strict: func(ctx context.Context, path string) (signed, error) {
			f, err := strict.VerifyStrict(ctx, path)
			return signed{facts: f, team: f.Team()}, err
		},
		swap: swapNames,
	}
}

// swapNames changes the places of two names in one step, following no link.
func swapNames(fromfd int, from string, tofd int, to string) error {
	return unix.RenameatxNp(fromfd, from, tofd, to, unix.RENAME_SWAP|unix.RENAME_NOFOLLOW_ANY)
}

// Outcome is what became of one replacement.
type Outcome struct {
	State  string
	Reason Reason
	// Version is what is installed now; "" when that is not known.
	Version string
	// Trash is where the old app is, when it went there.
	Trash string
	// Ran says that the app's own program, or an app inside it, ran before;
	// Reopened that all of that runs or was opened again.
	Ran, Reopened bool
	NoKey         bool
	// Unnoted says that the app was quit and its reopen could not be noted.
	Unnoted bool
	// Kept says that the prepared update was not closed, for another try.
	Kept bool
}

// quitApp is the app as the quit of an uninstall knows it.
func (r ReplaceDeps) quitApp(name, bundleID, path string) memory.UninstallApp {
	app := memory.UninstallApp{Name: name, BundleID: bundleID, BundlePath: path,
		Owners: []string{bundleID}, Protected: r.protected}
	if progs, err := r.apps.Programs(app); err == nil {
		app.Programs = progs
	}
	return app
}

// BlockedBy says why a cannot be updated because of what runs now, so that it
// is said before anything is downloaded. "" when nothing seen stands in the
// way. For a protected app what cannot be read counts as running.
func BlockedBy(ctx context.Context, r ReplaceDeps, a App) Reason {
	set, err := r.apps.RunningSet(ctx, r.quitApp(appName(a.Path), a.BundleID, a.Path))
	if r.protected != nil && r.protected(a.BundleID) {
		if err != nil || len(set.Members) > 0 {
			return ReasonProtected
		}
		return ""
	}
	if err != nil {
		return ""
	}
	return refusedBy(set, a.Path)
}

// refusedBy says why what runs of the app at path cannot be asked to quit. A
// refusal with nothing running stands in no way.
func refusedBy(set memory.QuitSet, path string) Reason {
	for _, m := range set.Members {
		// A program of root is no other person.
		if m.UID != 0 && m.UID != uint32(os.Getuid()) {
			return ReasonOtherUser
		}
	}
	for _, m := range set.Members {
		if m.BundlePath != "" && !within(m.BundlePath, path) {
			return ReasonOtherCopy
		}
	}
	if set.Refusal != nil && len(set.Members) > 0 {
		return ReasonBackground
	}
	return ""
}

func appName(path string) string {
	n := filepath.Base(path)
	if isAppName(n) {
		return n[:len(n)-4]
	}
	return n
}

func within(path, bundle string) bool {
	return path == bundle || strings.HasPrefix(path, bundle+"/")
}

// mainRuns says whether the app's own program is among members.
func mainRuns(members []memory.SetMember, bundle string) bool {
	for _, m := range members {
		if m.Main && m.Kind == memory.MemberApplication && within(m.BundlePath, bundle) {
			return true
		}
	}
	return false
}

// place is one name in a folder that is held open.
type place struct {
	fd        int
	dir, name string
}

func openPlace(path string) (place, error) {
	p := place{dir: filepath.Dir(path), name: filepath.Base(path)}
	var err error
	if p.fd, err = unix.Open(p.dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC, 0); err != nil {
		return p, err
	}
	return p, nil
}

// leads says whether the path of the folder still leads to the one held, with
// no link in it.
func (p place) leads() bool {
	fd, err := unix.Open(p.dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	var now, held unix.Stat_t
	return unix.Fstat(fd, &now) == nil && unix.Fstat(p.fd, &held) == nil && now.Dev == held.Dev && now.Ino == held.Ino
}

// is says whether the name in the held folder is the folder id.
func (p place) is(id Identity) bool {
	got, ok := p.identity()
	return ok && got == id
}

func (p place) identity() (Identity, bool) {
	var st unix.Stat_t
	if unix.Fstatat(p.fd, p.name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || uint32(st.Mode)&unix.S_IFMT != unix.S_IFDIR {
		return Identity{}, false
	}
	return Identity{Dev: uint64(uint32(st.Dev)), Ino: st.Ino}, true
}

// replacement is one run of Replace.
type replacement struct {
	r   ReplaceDeps
	p   *Prepared
	app memory.UninstallApp
	out Outcome
	// What ran before the quit: the app's own program, and, when that did not,
	// the apps inside it.
	mainRan bool
	nested  []memory.SetMember
	// asked says that a quit was really asked.
	asked bool
}

// Replace puts the prepared app in the place of the installed one and closes p.
// A cancel of ctx counts until the app has quit; after that nothing changes it.
func Replace(ctx context.Context, r ReplaceDeps, p *Prepared) Outcome {
	x := &replacement{r: r, p: p, out: Outcome{State: StateUnchanged, Version: p.InstalledVersion, NoKey: p.NoKey}}
	if x.run(ctx) {
		// An app that did not quit leaves the checked update for the next try.
		if r.Keep && x.out.State == StateUnchanged && (x.out.Reason == ReasonStillRunning || x.out.Reason == ReasonOpen) {
			x.out.Kept = true
		} else {
			// The folder stays while a journal is in it.
			_ = p.Close()
		}
	}
	return x.out
}

func (x *replacement) step(name string) {
	if x.r.Step != nil {
		x.r.Step(name)
	}
}

// killed ends the run as a killed engine would: nothing is cleaned.
func (x *replacement) killed(name string) bool {
	if x.r.stage == nil || !x.r.stage(name) {
		return false
	}
	x.out.State, x.out.Version = StateUnknown, ""
	x.p.work.release()
	return true
}

// unchanged ends a run that left the old app at its place.
func (x *replacement) unchanged(ctx context.Context, reason Reason, quit bool) bool {
	x.out.State, x.out.Reason = StateUnchanged, reason
	if quit {
		x.reopen(ctx)
	}
	return true
}

func (x *replacement) unknown() bool {
	x.out.State, x.out.Reason, x.out.Version = StateUnknown, ReasonFailed, ""
	return true
}

// owedApps are what the quit ends and has to open again.
func (x *replacement) owedApps() []memory.SetMember {
	if x.mainRan {
		return []memory.SetMember{{BundlePath: x.app.BundlePath, BundleID: x.app.BundleID}}
	}
	return x.nested
}

func (x *replacement) reopen(ctx context.Context) {
	if !x.out.Ran {
		return
	}
	// The notes go once the reopen was tried, whatever it gave.
	defer func() {
		if x.r.Settle != nil {
			for _, m := range x.owedApps() {
				_ = x.r.Settle(m.BundlePath, m.BundleID)
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), reopenLimit)
	defer cancel()
	left, err := x.r.apps.StillRunning(ctx, x.app)
	if x.mainRan {
		x.out.Reopened = err == nil && mainRuns(left, x.app.BundlePath) ||
			x.r.open(ctx, x.app.BundlePath, x.app.BundleID) == nil
		return
	}
	// An app inside it, such as one of the menu bar, ran alone.
	x.out.Reopened = true
	for _, n := range x.nested {
		runs := err == nil && slices.ContainsFunc(left, func(m memory.SetMember) bool {
			return m.Kind == memory.MemberApplication && m.BundlePath == n.BundlePath
		})
		if !runs && x.r.open(ctx, n.BundlePath, n.BundleID) != nil {
			x.out.Reopened = false
		}
	}
}

// quit asks the app to quit, as an uninstall does and never by force. It says
// why the run ends there, or "", and whether anything has to be opened again.
func (x *replacement) quit(ctx context.Context) (Reason, bool) {
	path := x.p.InstalledPath
	set, err := x.r.apps.RunningSet(ctx, x.app)
	if err != nil {
		return ReasonFailed, false
	}
	if why := refusedBy(set, path); why != "" {
		return why, false
	}
	if x.r.OnlyClosed {
		if len(set.Members) > 0 {
			return ReasonOpen, false
		}
		return "", false
	}
	// A refusal that is left is of an app of which nothing runs.
	if set.Refusal != nil {
		return "", false
	}
	x.mainRan = mainRuns(set.Members, path)
	if !x.mainRan {
		for _, m := range set.Applications() {
			if m.BundlePath != path && within(m.BundlePath, path) && filepath.Clean(m.BundlePath) == m.BundlePath {
				x.nested = append(x.nested, m)
			}
		}
	}
	x.out.Ran = x.mainRan || len(x.nested) > 0
	if x.r.Owe != nil {
		for _, m := range x.owedApps() {
			if x.r.Owe(x.p.Name, m.BundlePath, m.BundleID) != nil {
				x.out.Unnoted = true
			}
		}
	}
	res, err := x.r.apps.Quit(ctx, x.r.log, x.app, memory.UninstallOptions{Accept: func(m memory.SetMember) (bool, string) {
		if !within(m.BundlePath, path) {
			return false, "another copy of the app runs"
		}
		return true, ""
	}})
	// Refused: what runs changed, and nothing was asked.
	if err == nil && res.State == memory.StateRefused {
		why := ReasonFailed
		if now, err := x.r.apps.RunningSet(ctx, x.app); err == nil {
			why = cmp.Or(refusedBy(now, path), why)
		}
		return why, true
	}
	x.asked = len(set.Applications()) > 0
	if err != nil || res.State == memory.StateFailed {
		return ReasonStillRunning, true
	}
	if left, err := x.r.apps.WaitClear(ctx, x.app); err != nil || len(left) > 0 {
		return ReasonStillRunning, true
	}
	return "", false
}

// lastCheck says whether the app at its final place passes the check of
// Gatekeeper and is the one that was prepared. In the work folder any program
// of the person could still change a file inside it.
func (x *replacement) lastCheck(ctx context.Context) bool {
	s, err := x.r.strict(ctx, x.p.InstalledPath)
	return err == nil && x.p.newTeam != "" && x.p.NewSigning.CDHash != "" &&
		s.facts.Kind == codesig.DeveloperID && s.facts.Valid &&
		s.facts.CDHash == x.p.NewSigning.CDHash && s.team == x.p.newTeam
}

// run does the steps. It says false only when a test ended it in between.
func (x *replacement) run(ctx context.Context) bool {
	p := x.p
	if ctx.Err() != nil {
		return x.unchanged(ctx, ReasonCancelled, false)
	}
	if p.work == nil || p.work.fd < 0 {
		return x.unchanged(ctx, ReasonFailed, false)
	}
	x.app = x.r.quitApp(p.Name, p.BundleID, p.InstalledPath)

	// a: the quit.
	if !x.r.OnlyClosed {
		x.step("quit")
	}
	if why, quit := x.quit(ctx); why != "" {
		return x.unchanged(ctx, stopped(ctx, why), quit)
	}
	if x.killed("quit") {
		return false
	}

	// b: the last time a cancel counts.
	if ctx.Err() != nil {
		return x.unchanged(ctx, ReasonCancelled, true)
	}
	ctx = context.WithoutCancel(ctx)
	x.step("replace")

	// c: both apps are the ones that were checked.
	if !x.same(ctx, p.InstalledPath, p.Installed, p.InstalledSigning, p.installedTeam) ||
		!p.work.still() || !within(p.Path, p.work.path) ||
		!x.same(ctx, p.Path, p.New, p.NewSigning, p.newTeam) {
		return x.unchanged(ctx, ReasonChanged, true)
	}
	if x.killed("checked") {
		return false
	}

	old, err := openPlace(p.InstalledPath)
	if err != nil {
		return x.unchanged(ctx, ReasonChanged, true)
	}
	defer unix.Close(old.fd)
	fresh, err := openPlace(p.Path)
	if err != nil {
		return x.unchanged(ctx, ReasonChanged, true)
	}
	defer unix.Close(fresh.fd)

	// d: the journal, on the disk before anything moves.
	if err := writeJournal(p); err != nil {
		return x.unchanged(ctx, ReasonFailed, true)
	}
	if x.killed("journal") {
		return false
	}
	// From here an end that leaves both apps at their places takes the journal
	// away again.
	back := func(reason Reason) bool {
		// A journal that stays is settled by the next Sweep.
		_ = removeJournal(p.work)
		return x.unchanged(ctx, reason, true)
	}

	// The note of the reopen is out while the app at the place is not yet
	// checked: a later start must not open it then.
	if x.r.Settle != nil && x.out.Ran {
		for _, m := range x.owedApps() {
			_ = x.r.Settle(m.BundlePath, m.BundleID)
		}
	}

	// e: the change of places.
	if left, err := x.r.apps.StillRunning(ctx, x.app); err != nil || len(left) > 0 {
		if x.r.OnlyClosed && err == nil {
			return back(ReasonOpen)
		}
		if !x.asked {
			return back(ReasonChanged)
		}
		return back(ReasonStillRunning)
	}
	if x.killed("before-swap") {
		return false
	}
	if !old.leads() || !fresh.leads() || !old.is(p.Installed) || !fresh.is(p.New) {
		return back(ReasonChanged)
	}
	if err := x.r.swap(old.fd, old.name, fresh.fd, fresh.name); err != nil {
		if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
			return back(ReasonAppManagement)
		}
		return back(ReasonFailed)
	}
	if x.killed("swapped") {
		return false
	}
	if !old.leads() || !fresh.leads() || !old.is(p.New) || !fresh.is(p.Installed) {
		// Back only when that puts what was at the installed place there again
		// and returns the new app to the work folder.
		if !old.is(p.New) || !x.swapBack(old, fresh) {
			return x.unknown()
		}
		return back(ReasonChanged)
	}

	// The strict check, a last time: the old app is still here to come back.
	if !x.lastCheck(ctx) || !old.leads() || !old.is(p.New) {
		if !old.is(p.New) || !fresh.is(p.Installed) || !x.swapBack(old, fresh) || !old.is(p.Installed) {
			return x.unknown()
		}
		return back(ReasonChanged)
	}
	if x.r.Owe != nil && x.out.Ran {
		for _, m := range x.owedApps() {
			if x.r.Owe(x.p.Name, m.BundlePath, m.BundleID) != nil {
				x.out.Unnoted = true
			}
		}
	}

	// f: the old app goes to the Trash, and is never removed any other way.
	to, err := "", errors.New("updates: the old app is not where it was put")
	if p.work.still() && fresh.leads() && fresh.is(p.Installed) {
		to, err = x.r.mover.Move(filepath.Join(fresh.dir, fresh.name))
	}
	if err != nil || fresh.is(p.Installed) {
		if !old.is(p.New) || !fresh.is(p.Installed) || !x.swapBack(old, fresh) || !old.is(p.Installed) {
			return x.unknown()
		}
		return back(ReasonTrash)
	}
	x.out.State, x.out.Version, x.out.Trash = StateInstalled, p.NewVersion, to
	if x.killed("trashed") {
		return false
	}

	// g: the journal goes; Replace then removes the work folder.
	_ = removeJournal(p.work)
	if x.killed("unjournaled") {
		return false
	}

	// h
	x.reopen(ctx)
	return true
}

// swapBack changes the places once more and says whether the new app is in
// the work folder again.
func (x *replacement) swapBack(old, fresh place) bool {
	if x.r.swap(old.fd, old.name, fresh.fd, fresh.name) != nil {
		return false
	}
	return fresh.is(x.p.New) && !old.is(x.p.New)
}

// same says whether the app at path is still the one with these facts. Nothing
// of the app runs.
func (x *replacement) same(ctx context.Context, path string, id Identity, want codesig.Facts, team string) bool {
	if got, err := identityAt(path); err != nil || got != id {
		return false
	}
	s, err := x.r.sig(ctx, path)
	return err == nil && s.facts.Kind == codesig.DeveloperID && s.facts.Valid &&
		want.CDHash != "" && s.facts.CDHash == want.CDHash && team != "" && s.team == team
}

// stopped is the reason of an end that a cancel may have caused.
func stopped(ctx context.Context, otherwise Reason) Reason {
	if ctx.Err() != nil {
		return ReasonCancelled
	}
	return otherwise
}
