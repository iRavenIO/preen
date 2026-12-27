package root

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/paths"
)

// The root engine's part of an uninstall. For one app it stops the jobs tied to
// it (StopJobs), moves its bundle with every check made again here (MoveBundle),
// and moves the files under /Library that its id ties (MovePart), each with the
// evidence that the app is gone read fresh. Each of the three is one request of
// the root run: the caller takes the lock of the run (Begin) and calls them in
// that order for each app.
//
// The labels to stop are tied to the app again by a fresh read of the two system
// folders; the bundle's id, identity, owner and signature are read again through
// handles; a file's name, kind and identity are read again. Which app the id of a
// file belongs to is not checked again: it comes from the plan. Nothing here
// deletes: an item only goes to the person's Trash by the root mover.

// The reasons of an uninstall, besides the ones of the mover.
const (
	ReasonAppRunning      = "owner-running"    // something of the app runs
	ReasonSystemExtension = "system-extension" // the app holds a system extension
	ReasonMacOS           = "macos"            // macOS keeps the app
	ReasonNoID            = "no-id"            // the bundle has no id
	ReasonAppManagement   = "app-management"   // macOS's App Management refused the move
	ReasonStartupLocked   = "startup-locked"   // a startup item of the app cannot be stopped
	ReasonStillLoaded     = "still-loaded"     // launchd still holds the job of a plist
	ReasonBundleNotMoved  = "bundle-not-moved" // this run did not move the bundle of the app
)

// AppManagementText is what the person reads when the move of a bundle was
// refused by macOS while Preen has Full Disk Access.
const AppManagementText = "macOS did not let Preen remove apps. Open Privacy and Security, App Management, and switch Preen on."

// bundleSignerAPI reads and checks the signature of a bundle. *codesig.Checker is
// one; a test gives its own.
type bundleSignerAPI interface {
	Bundle(path string) (codesig.Facts, error)
	VerifyBundle(path string) (codesig.Facts, error)
}

func refused(reason, format string, args ...any) error {
	return &MoveError{State: StateRefused, Reason: reason, Detail: fmt.Sprintf(format, args...)}
}

func failedWith(reason, format string, args ...any) error {
	return &MoveError{State: StateFailed, Reason: reason, Detail: fmt.Sprintf(format, args...)}
}

// subjectOf is the person as package apps wants it: the home folder with its
// links resolved, the user id and the primary group. Nothing of the engine's own
// user is in it.
func subjectOf(p Person) (apps.Subject, error) {
	home, err := filepath.EvalSymlinks(p.phys)
	if err != nil {
		return apps.Subject{}, fmt.Errorf("the home folder of the person cannot be resolved: %w", err)
	}
	return apps.Subject{Home: home, UID: p.UID(), GIDs: []uint32{p.GID()}}, nil
}

// ---- the stops ----

// StopRequest names the app and the labels the plan says to stop. The labels are
// only compared with a fresh read: they are never run on the plan's word.
type StopRequest struct {
	// App is the app's bundle id and AppPath the bundle's path as the scan
	// named it.
	App     string
	AppPath string
	Labels  []string
	DryRun  bool
}

// StopResult says what was stopped, and what was not loaded and so needed no
// stop.
type StopResult struct {
	Stopped   []string
	NotLoaded []string
	Steps     []string
}

// jobsTied picks the jobs of the two system folders that are tied to exactly this app by
// their program, their registration or their id, from rows that were just read. It is
// the rule of the scan's jobsOf, applied again here: stops are the labels that
// can be ended, sorted, and locked says why a job cannot.
func jobsTied(rows []StartupRow, appID string, appPaths ...string) (stops []string, locked string, byLabel map[string]StartupRow) {
	byLabel = map[string]StartupRow{}
	seen := map[string]bool{}
	for _, row := range rows {
		switch row.Match {
		case "program", "registered", "id":
		default:
			continue
		}
		if len(row.Apps) > 0 || row.Label == "" || row.State != rowOK {
			continue
		}
		if appID == "" || !strings.EqualFold(row.App, appID) {
			continue
		}
		if row.AppPath != "" {
			match := false
			for _, ap := range appPaths {
				if strings.EqualFold(row.AppPath, ap) {
					match = true
				}
			}
			if !match {
				continue
			}
		}
		why := ""
		switch {
		case row.WhyNot != "":
			why = row.WhyNot
		case len(row.Locks) > 0:
			why = row.Locks[0]
		case !safeJobLabel(row.Label) || validLabel(row.Label) != nil:
			why = "its label cannot be named safely"
		}
		// A locked job of either domain refuses: the bundle must not move while a
		// job of it stays loaded without the person having been told.
		if why != "" && locked == "" {
			locked = why
		}
		if why != "" || seen[row.Label] {
			continue
		}
		seen[row.Label] = true
		stops = append(stops, row.Label)
		byLabel[row.Label] = row
	}
	sort.Strings(stops)
	return stops, locked, byLabel
}

// safeJobLabel says whether a label may be named to stop a job: letters, digits,
// dot, hyphen and underscore, at most 255 bytes.
func safeJobLabel(s string) bool {
	if s == "" || len(s) > 255 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// StopJobs stops the jobs of the app, in the order of their labels: a daemon of
// /Library/LaunchDaemons in the system domain, an agent of /Library/LaunchAgents
// in the graphical domain of the person only (it keeps running for other users
// who are logged in). The two sets are compared first: the labels of the plan
// and the jobs that a fresh read ties to the app must be the same, and none may
// be locked, or nothing is stopped. A stop that fails ends the request at once
// (reason stop-failed); so does a stop whose line could not be written, because
// root does not go on with a log that is not complete. The caller moves nothing
// of the app after a failure.
func (m *Mover) StopJobs(ctx context.Context, req StopRequest) (StopResult, error) {
	var res StopResult
	person, why := m.person()
	if why != "" {
		return res, refused(ReasonNoPerson, "%s", why)
	}
	if !req.DryRun && !IsRoot() {
		return res, refused(ReasonNeedsRoot, "this needs the engine to run as root")
	}
	if err := ctx.Err(); err != nil {
		return res, refused(ReasonCancelled, "%v", err)
	}
	if req.App == "" {
		return res, refused(ReasonBadID, "no app is named")
	}
	switch {
	case apps.IsAppleID(req.App):
		return res, refused(ReasonApple, "%s is Apple's", req.App)
	case strings.EqualFold(req.App, apps.PreenID):
		return res, refused(ReasonPreen, "%s is Preen's own app", req.App)
	}
	if !req.DryRun {
		end, herr := m.hold(ctx)
		if herr != nil {
			return res, fmt.Errorf("%w: %w", ErrBusy, refused(ReasonBusy, "%v", herr))
		}
		defer end()
	}
	want := map[string]bool{}
	for _, l := range req.Labels {
		if err := validLabel(l); err != nil || !safeJobLabel(l) || want[l] {
			return res, refused(ReasonBadLabel, "%q is not a label that can be stopped", l)
		}
		if isPreenLabel(l) {
			return res, refused(ReasonPreen, "%s is a job of Preen itself", l)
		}
		want[l] = true
	}
	list, err := readSystemRows(ctx, person)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return res, refused(ReasonCancelled, "%v", cerr)
		}
		return res, refused(ReasonUnreadable, "the jobs of the two system folders could not be read again: %v", err)
	}
	rows := make([]StartupRow, 0, len(list.rows))
	for _, f := range list.rows {
		rows = append(rows, f.row)
	}
	paths := []string{req.AppPath}
	if phys, pr := resolveBelow(req.AppPath); pr == nil {
		paths = append(paths, phys)
	}
	stops, locked, byLabel := jobsTied(rows, req.App, paths...)
	if locked != "" {
		return res, refused(ReasonStartupLocked, "a startup item of %s cannot be stopped: %s", req.App, locked)
	}
	if len(stops) != len(want) {
		return res, refused(ReasonChanged, "the startup items of %s are not the ones the plan saw", req.App)
	}
	for _, l := range stops {
		if !want[l] {
			return res, refused(ReasonChanged, "the startup items of %s are not the ones the plan saw", req.App)
		}
	}
	if list.more > 0 {
		return res, refused(ReasonIndexUnsure, "the list of startup items was cut off, so the jobs of %s cannot be told for certain", req.App)
	}
	if len(stops) > 0 && len(list.indexIncomplete) > 0 {
		return res, refused(ReasonIndexUnsure, "the list of installed apps is not complete, so the jobs of %s cannot be tied to it", req.App)
	}
	for _, label := range stops {
		row := byLabel[label]
		loaded := row.Loaded == stateYes
		switch {
		case !loaded:
			res.NotLoaded = append(res.NotLoaded, label)
			res.Steps = append(res.Steps, fmt.Sprintf("%s is not loaded, so there is nothing to stop", label))
			continue
		case row.Kind == rowDaemon:
			if args, aerr := bootoutArgs(label); aerr == nil {
				res.Steps = append(res.Steps, "stop "+label+" with launchctl "+formText(args))
			}
		default:
			if args, aerr := bootoutAgentArgs(person.UID(), label); aerr == nil {
				res.Steps = append(res.Steps, "stop "+label+" with launchctl "+formText(args)+" (in your session only: it keeps running for other users who are logged in, until they log out)")
			}
		}
	}
	if req.DryRun {
		return res, nil
	}
	for _, label := range stops {
		row := byLabel[label]
		if row.Loaded != stateYes {
			continue
		}
		var failed string
		var serr error
		if row.Kind == rowDaemon {
			phys, pr := resolveBelow(daemonFolder)
			if pr != nil {
				return res, failedWith(ReasonStopFailed, "%s was not stopped: %s", label, pr.detail)
			}
			t := &target{id: req.App, folder: daemonFolder, name: label + ".plist", label: label, person: person, physFolder: phys}
			if row.Plist != daemonFolder+"/"+label+".plist" {
				return res, refused(ReasonChanged, "the plist of %s is not %s/%s.plist", label, daemonFolder, label)
			}
			now, lp := loadedFromPlist(ctx, t)
			if lp != nil {
				return res, failedWith(ReasonStopFailed, "%s was not stopped: %s", label, lp.detail)
			}
			if !now {
				// It was unloaded since the read: nothing to stop.
				res.NotLoaded = append(res.NotLoaded, label)
				continue
			}
			failed, serr = stopForRemoval(ctx, m.store, t)
		} else {
			failed, serr = stopAgent(ctx, m.store, person, label, row.Plist)
		}
		switch {
		case failed != "":
			rs := ReasonStopFailed
			if serr != nil && errors.Is(serr, ErrLog) {
				rs = ReasonLogFailed
			}
			return res, failedWith(rs, "%s", notStoppedText("", label, "nothing of "+req.App+" was moved", failed))
		case serr != nil:
			res.Stopped = append(res.Stopped, label)
			return res, failedWith(ReasonLogFailed, "%s was stopped and the line of the stop could not be written to root's log, so nothing of %s was moved: %v", label, req.App, serr)
		}
		res.Stopped = append(res.Stopped, label)
	}
	return res, nil
}

// ---- the bundle ----

// BundleRequest is one bundle, as the plan names it.
type BundleRequest struct {
	// Path is the bundle's path as the scan named it and Identity the object it
	// led to. App is the app's id and AppIdentity the bundle as the index saw it.
	Path        string
	Identity    Identity
	App         string
	AppIdentity Identity
	// ExpectedOwners are those of the item's entry. NeedRestore says that the
	// person agreed on the word that Restore would be available.
	ExpectedOwners []string
	NeedRestore    bool
	DryRun         bool
}

// bundleParts splits a bundle's logical path into the names below the system
// root: one or two folders below /Applications.
func bundleParts(path string) ([]string, bool) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.IndexByte(path, 0) >= 0 {
		return nil, false
	}
	comps := strings.Split(strings.Trim(path, "/"), "/")
	if len(comps) < 2 || len(comps) > 3 || comps[0] != "Applications" || !strings.HasSuffix(comps[len(comps)-1], ".app") {
		return nil, false
	}
	for _, c := range comps[1 : len(comps)-1] {
		if strings.HasSuffix(strings.ToLower(c), ".app") {
			return nil, false
		}
	}
	return comps, true
}

// systemRootResolved is the system root with its links resolved: "/" in a
// release build.
func systemRootResolved() (string, error) {
	root, err := paths.SystemRoot()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(root)
}

// MoveBundle makes every check of the scan again, as root, and moves the
// bundle into the person's Trash with the root mover. The checks are: the path
// is a bundle one or two folders below /Applications; the id read again through
// handles is the plan's and is not empty, Apple's or Preen's; the identity is the
// plan's; the bundle is not kept by macOS (judged from open handles, not from a
// name) and not the one that holds the running engine; it holds no system
// extension; it is on the volume of its folder; it is not another person's;
// nothing of the app runs (root sees every process); and then the mover's own:
// the root lists, no hard link, no set-id program that is not the person's, an
// owner the entry expects. Its signature is read first and kept in the record,
// so that Restore can check the bundle it puts back. If the system answers
// "Operation not permitted" to the rename and Preen has Full Disk Access, the
// bundle was refused by App Management, and the result says so.
func (m *Mover) MoveBundle(ctx context.Context, req BundleRequest) (MoveResult, error) {
	person, why := m.person()
	if why != "" {
		return MoveResult{}, refused(ReasonNoPerson, "%s", why)
	}
	fail := func(err error) (MoveResult, error) { return MoveResult{}, m.noteRefusal(req, person, err) }
	comps, ok := bundleParts(req.Path)
	if !ok {
		return fail(refused(ReasonBadPath, "%q is not a bundle one or two folders below /Applications", req.Path))
	}
	if req.App == "" {
		return fail(refused(ReasonBadID, "the plan names no app id"))
	}
	if req.Identity.Ino == 0 || req.AppIdentity.Ino == 0 {
		return fail(refused(ReasonChanged, "the plan holds no identity for %s", req.Path))
	}
	phys, pr := resolveBelow(req.Path)
	if pr != nil {
		return fail(refused(pr.reason, "%s", pr.detail))
	}
	sub, err := subjectOf(person)
	if err != nil {
		return fail(refused(ReasonNoPerson, "%v", err))
	}
	facts, err := apps.InspectBundleAs(phys, sub)
	if err != nil {
		return fail(refused(ReasonUnreadable, "the bundle cannot be read again: %v", err))
	}
	switch {
	case facts.ID == "":
		return fail(refused(ReasonNoID, "%s has no id", req.Path))
	case facts.ID != req.App:
		return fail(refused(ReasonChanged, "the id of %s is not the one that was scanned", req.Path))
	case apps.IsAppleID(facts.ID):
		return fail(refused(ReasonApple, "%s is Apple's", req.Path))
	case strings.EqualFold(facts.ID, apps.PreenID):
		return fail(refused(ReasonPreen, "%s is Preen's own app", req.Path))
	case !sameIdentity(req.Identity, facts.Identity) || !sameIdentity(req.AppIdentity, facts.Identity):
		return fail(refused(ReasonChanged, "%s is not the object that was scanned", req.Path))
	case facts.OwnerUID >= firstPersonUID && facts.OwnerUID != person.UID():
		return fail(refused(ReasonOtherPerson, "%s belongs to another person's account (user %d)", req.Path, facts.OwnerUID))
	case facts.SystemExtension:
		return fail(refused(ReasonSystemExtension, "%s holds a system extension: macOS removes it only when the app is dragged to the Trash in the Finder", req.Path))
	case facts.Dev != facts.ParentDev:
		return fail(refused(ReasonOtherDevice, "%s is on another device than its folder", req.Path))
	}
	exe := selfExe()
	if exe == "" {
		return fail(refused(ReasonPreen, "the engine cannot tell which program it is, so it cannot tell whether %s holds it", req.Path))
	}
	if apps.HoldsEngine(phys, exe) || apps.HoldsEngine(req.Path, exe) {
		return fail(refused(ReasonPreen, "%s holds the program that is running this engine", req.Path))
	}
	root, err := systemRootResolved()
	if err != nil {
		return fail(refused(ReasonSystemRoot, "%v", err))
	}
	j, jerr := apps.JudgeBundleAt(root, comps, nil)
	switch {
	case jerr != nil:
		return fail(refused(ReasonUnreadable, "the folders of %s cannot be read: %v", req.Path, jerr))
	case j.Kept:
		return fail(refused(ReasonMacOS, "macOS keeps this app. It cannot be removed."))
	case j.Dev != 0 && (j.Dev != facts.Identity.Dev || j.Ino != facts.Identity.Ino):
		return fail(refused(ReasonChanged, "%s is not the object that was judged", req.Path))
	}
	// Nothing of the app runs: root sees the programs of every user. This holds
	// only after the person quit the app and the stops ran, so it is asked in the
	// real run and not in the dry run made before them.
	h := helperTarget{logical: req.Path, phys: phys, name: filepath.Base(req.Path), dev: facts.Identity.Dev, ino: facts.Identity.Ino}
	if !req.DryRun {
		if exe, pr := runningProgram(h); pr != nil {
			return fail(refused(ReasonAppRunning, "%s", m.runningDetail(req.Path, h, exe, pr)))
		}
	}
	if err := ctx.Err(); err != nil {
		return fail(refused(ReasonCancelled, "%v", err))
	}
	sg := signingOf(phys)
	mr, merr := m.Move(ctx, MoveRequest{Path: req.Path, Identity: req.Identity, ExpectedOwners: req.ExpectedOwners,
		NeedRestore: req.NeedRestore, DryRun: req.DryRun, Bundle: true, Signing: sg})
	if req.DryRun && merr == nil {
		mr.Steps = append(mr.Steps, "after the jobs of the app are stopped and the app is quit, check again that nothing of the app runs")
	}
	var me *MoveError
	if merr != nil && errors.As(merr, &me) && me.Reason == ReasonMoveDenied {
		if m.parentLocked(phys) {
			return mr, &MoveError{State: StateFailed, Reason: ReasonMoveDenied, Detail: "The folder " + filepath.Dir(req.Path) + " is locked by a file flag, so " + filepath.Base(req.Path) + " cannot be moved out of it. " + me.Detail}
		}
		if fullDiskAccess() {
			return mr, &MoveError{State: StateFailed, Reason: ReasonAppManagement, Detail: AppManagementText}
		}
	}
	if merr == nil && !req.DryRun {
		m.noteBundleMoved(ctx, req.App, req.Identity)
	}
	return mr, merr
}

// runningDetail words the refusal of a bundle whose app still runs: the program
// that runs, and, for a background item that root runs from inside the bundle,
// what the person can do about it.
func (m *Mover) runningDetail(path string, h helperTarget, exe string, pr *problem) string {
	d := pr.detail
	if exe == "" || !h.isHelperPath(exe) {
		return d
	}
	for _, r := range rootRunningExes() {
		if r == exe {
			app := strings.TrimSuffix(filepath.Base(path), ".app")
			return d + ". A background item of " + app + " is still running. Switch " + app +
				" off in System Settings, General, Login Items and Extensions, then uninstall it again."
		}
	}
	return d
}

// parentLocked says whether the folder that holds the bundle carries a file flag
// that stops a rename out of it.
func (m *Mover) parentLocked(phys string) bool {
	fd, p := openEntryFolder(filepath.Dir(phys))
	if p != nil {
		return false
	}
	defer unix.Close(fd)
	st, err := statFolder(fd)
	return err == nil && entryFlags(&st)&stuckFlags != 0
}

// signingOf reads how the bundle at phys is signed, for the record. An iPhone or
// iPad app is signed in the bundle inside its Wrapper folder, so that one is
// read. Whatever the reader says, a bundle with no readable signature is still
// moved: the fact is then "unknown".
func signingOf(phys string) *Signing {
	target, inner := phys, ""
	if _, err := os.Lstat(filepath.Join(phys, "Contents")); err != nil {
		if ents, derr := os.ReadDir(filepath.Join(phys, "Wrapper")); derr == nil {
			var names []string
			for _, e := range ents {
				if e.IsDir() && strings.HasSuffix(e.Name(), ".app") {
					names = append(names, e.Name())
				}
			}
			if len(names) == 1 {
				inner = "Wrapper/" + names[0]
				target = filepath.Join(phys, inner)
			}
		}
	}
	sg := &Signing{Kind: string(codesig.Unknown), Inner: inner}
	if f, serr := bundleSigner().Bundle(target); serr == nil && f.Kind != "" {
		sg = &Signing{Kind: string(f.Kind), Identifier: f.Identifier, CDHash: f.CDHash, SignedBy: f.SignedBy, Team: f.Team(), Valid: f.Valid, Inner: inner}
	}
	return sg
}

// noteRefusal writes the one line of a refusal that was made before the mover
// was asked, so that root's log shows it, and returns the error. A dry run
// writes nothing.
func (m *Mover) noteRefusal(req BundleRequest, person Person, err error) error {
	if req.DryRun {
		return err
	}
	var me *MoveError
	if !errors.As(err, &me) {
		return err
	}
	r := newRun(m.store, ActionUninstallBundle, req.App, req.Path, "")
	r.res.Person = person.UID()
	if _, lerr := r.end(me.State, me.Reason, me.Detail); lerr != nil {
		return fmt.Errorf("%w: %w", err, lerr)
	}
	return err
}

// sameIdentity compares two identities as instants.
func sameIdentity(a Identity, b apps.Identity) bool {
	return apps.SameIdentity(apps.Identity{Dev: a.Dev, Ino: a.Ino, Type: a.Type, Birth: a.Birth}, b)
}

// ---- the files under /Library ----

// PartRequest is one file under /Library that the id ties to an app, or to an
// app that is gone.
type PartRequest struct {
	Path     string
	Identity Identity
	// ID is the id the file's name carries. App is the id of the installed app
	// the file is tied to, empty for a leftover.
	ID  string
	App string
	// Leftover says that the app is gone already: the file stands alone.
	Leftover bool
	// Siblings are the logical paths of the other files of the same app in the
	// same plan. A launch daemon whose program is a helper tool among them is not
	// held back by that program: the tool goes after it.
	Siblings []string
	// AppPath is the logical path of the app's bundle, and Stops the labels the
	// plan stops before the bundle moves (only used by the dry run).
	AppPath        string
	Stops          []string
	ExpectedOwners []string
	NeedRestore    bool
	DryRun         bool
}

// MovePart moves one file under /Library into the person's Trash with the root
// mover, after the evidence that the app is gone, read fresh: the id passes the rules for an
// id, the name is one of the forms for that id, the entry is what the plan saw,
// and the app is gone now. For a file of an installed app the app is gone when
// this run moved its bundle (the mover recorded it) and a fresh read of the
// installed apps finds no other bundle with its id; Launch Services is not asked,
// because it may still list an app that sits in the Trash. A leftover keeps the
// every rule of RemoveSystemFile, the one about recent changes and Launch Services
// included. A plist moves only when launchd no longer holds its job (a loaded job
// of a leftover daemon is stopped first), and its program must be gone, a helper
// tool of this app that goes after it and that nothing else names or runs, or, in
// the dry run, a program inside the bundle that has not moved yet. A helper tool
// must be named by no other plist and run in no process.
func (m *Mover) MovePart(ctx context.Context, req PartRequest) (MoveResult, error) {
	person, why := m.person()
	if why != "" {
		return MoveResult{}, refused(ReasonNoPerson, "%s", why)
	}
	if req.ID == "" {
		return MoveResult{}, refused(ReasonBadID, "the plan names no id for %s", req.Path)
	}
	if !req.Leftover && req.App == "" {
		return MoveResult{}, refused(ReasonBadID, "a file of an installed app names the app")
	}
	if req.Identity.Ino == 0 {
		return MoveResult{}, refused(ReasonChanged, "the plan holds no identity for %s", req.Path)
	}
	opts := inspectOpts{}
	var veto *problem
	if !req.Leftover {
		siblings := map[string]bool{}
		for _, s := range req.Siblings {
			siblings[s] = true
		}
		skips := siblingPlists(req.Siblings)
		opts.skipRecent, opts.skipGone = true, true
		opts.helperSkips, opts.skipHelperRunning = skips, req.DryRun
		bundle := helperTarget{logical: req.AppPath}
		if phys, pr := resolveBelow(req.AppPath); pr == nil && req.AppPath != "" {
			bundle.phys = phys
		}
		opts.programOK = func(prog string) bool {
			// A program inside the bundle that is still there only because the
			// bundle has not moved yet (the dry run).
			if req.DryRun && req.AppPath != "" && bundle.isHelperPath(prog) {
				return true
			}
			// A program that is a helper tool of this app, named by the same id and
			// going in this plan, is not a reason to keep the plist, when the tool
			// can go too: nothing else names it and, in the real run, it is not
			// running.
			if filepath.Dir(prog) == helperFolder && siblings[prog] && fits(helperFolder, req.ID, filepath.Base(prog)) {
				if veto = toolCanGo(prog, req.DryRun, skips); veto != nil {
					return false
				}
				return true
			}
			return false
		}
	}
	t, pr := inspectWith(ctx, req.ID, req.Path, person, false, opts)
	if pr != nil {
		if veto != nil {
			pr = veto
		}
		return MoveResult{}, &MoveError{State: stateOf(pr.reason), Reason: pr.reason, Detail: pr.detail}
	}
	e := t.entry
	if e.Dev != req.Identity.Dev || e.Ino != req.Identity.Ino || e.Kind != req.Identity.Type || !time.Unix(e.BirthSec, e.BirthNsec).Equal(req.Identity.Birth) {
		return MoveResult{}, refused(ReasonChanged, "%s is not the object that was scanned", req.Path)
	}
	if !req.Leftover && !req.DryRun {
		if pr := m.goneByThisRun(ctx, req, person); pr != nil {
			return MoveResult{}, &MoveError{State: stateOf(pr.reason), Reason: pr.reason, Detail: pr.detail}
		}
	}
	var steps []string
	if t.folder == daemonFolder || t.folder == agentFolder {
		var err error
		if steps, err = m.plistNotLoaded(ctx, req, t, person); err != nil {
			return MoveResult{}, err
		}
	}
	if req.Leftover && !req.DryRun {
		// Right before the rename.
		known, kerr := apps.KnownToLaunchServices(req.ID)
		switch {
		case kerr != nil:
			return MoveResult{}, refused(ReasonIndexUnsure, "Launch Services could not be asked again about %s: %v", req.ID, kerr)
		case known:
			return MoveResult{}, refused(ReasonInstalled, "Launch Services now knows an app with the id %s", req.ID)
		}
	}
	mr, err := m.Move(ctx, MoveRequest{Path: req.Path, Identity: req.Identity, ExpectedOwners: req.ExpectedOwners,
		NeedRestore: req.NeedRestore, DryRun: req.DryRun})
	if req.DryRun && err == nil {
		mr.Steps = append(mr.Steps, steps...)
	}
	return mr, err
}

// goneByThisRun proves that the app of a file is gone, for a real run: this run
// moved its bundle, and a fresh read of the installed apps finds no bundle that
// carries the id of the app or the id of the file.
func (m *Mover) goneByThisRun(ctx context.Context, req PartRequest, person Person) *problem {
	if !m.bundleMovedInRun(ctx, req.App) {
		return problemf(ReasonBundleNotMoved, "this run did not move the bundle of %s, so its files stay", req.App)
	}
	ix, err := apps.BuildForEveryone(ctx, person.phys)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return problemf(ReasonCancelled, "%v", cerr)
		}
		return problemf(ReasonIndexUnsure, "the list of installed apps could not be built: %v", err)
	}
	if why := ix.Incomplete(); len(why) > 0 {
		return problemf(ReasonIndexUnsure, "the list of installed apps is not complete: %s", strings.Join(why, "; "))
	}
	for _, id := range []string{req.App, req.ID} {
		if len(ix.ByID(id)) > 0 {
			return problemf(ReasonInstalled, "an app that is installed still carries %s", id)
		}
		if ix.IsPrefixOfInstalled(id) {
			return problemf(ReasonInstalled, "%s is the start of the id of an installed app", id)
		}
	}
	return nil
}

// siblingPlists names the launch plists among the paths, with the object each
// leads to now: the plists of the same app, which go before its helper tool. A
// path that cannot be looked at (it moved already) is left out.
func siblingPlists(paths []string) []plistSkip {
	var out []plistSkip
	for _, p := range paths {
		folder, name := filepath.Dir(p), filepath.Base(p)
		if folder != daemonFolder && folder != agentFolder {
			continue
		}
		phys, pr := resolveBelow(folder)
		if pr != nil {
			continue
		}
		fd, pr := openEntryFolder(phys)
		if pr != nil {
			continue
		}
		st, err := statEntry(fd, name)
		unix.Close(fd)
		if err != nil {
			continue
		}
		out = append(out, plistSkip{folder: folder, name: name, id: identityOf(&st)})
	}
	return out
}

// toolCanGo checks, before the plist that names a helper tool moves, that the
// tool can go too: no other plist of the two launch folders names it (the plists
// of the same app that go with it left out), and in a real run it does not run.
// A tool that is gone needs no check.
func toolCanGo(prog string, dry bool, skips []plistSkip) *problem {
	st, f := lookUp(prog, false)
	switch f {
	case foundNot:
		return nil
	case foundYes:
	default:
		return problemf(ReasonHelperInUse, "where %s leads cannot be told", prog)
	}
	phys, pr := resolveBelow(helperFolder)
	if pr != nil {
		return pr
	}
	name := filepath.Base(prog)
	h := helperTarget{logical: helperFolder + "/" + name, phys: phys + "/" + name, name: name,
		dev: uint64(uint32(st.Dev)), ino: st.Ino, more: skips}
	if p := checkHelperNotNamedIn(h, daemonFolder, agentFolder); p != nil {
		return p
	}
	if !dry {
		return checkHelperNotRunning(h)
	}
	return nil
}

// plistNotLoaded refuses a launch plist whose job launchd still holds. The state
// is read fresh; a job whose state cannot be told counts as loaded, and so does a
// plist that is not in the rows because the list was cut off. In the dry run a
// job that the plan stops first (req.Stops) is not a reason. A loaded job of a
// leftover daemon is stopped first, and a failed stop moves
// nothing. It returns the steps for the dry run.
func (m *Mover) plistNotLoaded(ctx context.Context, req PartRequest, t *target, person Person) ([]string, error) {
	list, err := readSystemRows(ctx, person)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, refused(ReasonCancelled, "%v", cerr)
		}
		return nil, refused(ReasonStillLoaded, "whether the job of %s is loaded could not be read: %v", req.Path, err)
	}
	var row *StartupRow
	for i := range list.rows {
		if list.rows[i].row.Plist == t.logicalPath() {
			row = &list.rows[i].row
			break
		}
	}
	if row == nil {
		if list.more > 0 {
			return nil, refused(ReasonIndexUnsure, "the list of startup items was cut off, so whether the job of %s is loaded cannot be told", req.Path)
		}
		return nil, refused(ReasonStillLoaded, "launchd's state of %s could not be read, so it counts as loaded", req.Path)
	}
	if row.Loaded == stateNo {
		return nil, nil
	}
	label := row.Label
	if req.DryRun {
		for _, l := range req.Stops {
			if l == label {
				return nil, nil
			}
		}
	}
	if req.Leftover && t.folder == daemonFolder && t.label != "" {
		if req.DryRun {
			return []string{"stop the launch daemon " + t.label + " with launchctl bootout " + systemDomain + t.label + ", then move its plist"}, nil
		}
		end, herr := m.hold(ctx)
		if herr != nil {
			return nil, fmt.Errorf("%w: %w", ErrBusy, refused(ReasonBusy, "%v", herr))
		}
		defer end()
		now, lp := loadedFromPlist(ctx, t)
		if lp != nil {
			return nil, failedWith(ReasonStopFailed, "%s was not stopped: %s", t.label, lp.detail)
		}
		if !now {
			return nil, nil
		}
		failed, serr := stopForRemoval(ctx, m.store, t)
		switch {
		case failed != "":
			return nil, failedWith(ReasonStopFailed, "%s", notStoppedText("", t.label, "its plist was not moved", failed))
		case serr != nil:
			return nil, failedWith(ReasonLogFailed, "%s was stopped and its line could not be written, so its plist was not moved: %v", t.label, serr)
		}
		return nil, nil
	}
	return nil, refused(ReasonStillLoaded, "the job of %s is still loaded, and it is not one of the jobs that were stopped first", req.Path)
}

// The words about the signature of a restored bundle.
const (
	SignatureOK       = "Restored. Its signature checks out."
	SignatureMismatch = "Restored, but its signature does not check out. Install it again from its maker."
	signatureNone     = "It was not signed when it was moved, so there is no signature to check."
	// SignatureUnread is for a bundle whose signature could not be read when it was
	// moved, or cannot be compared now.
	SignatureUnread = "Restored. Preen could not read its signature when it was moved, so there is nothing to compare."
)

// restoredSignature checks the bundle that Restore put back at its old place
// against what the record kept: the same identifier and code directory hash, and
// a signature that verifies, resources included. The team id of the record is
// never read here, and never in the sentence.
func restoredSignature(was *Signing, place string) (sentence, kind string) {
	switch codesig.Kind(was.Kind) {
	case codesig.Unsigned:
		return signatureNone, "unsigned"
	case codesig.Unknown:
		return SignatureUnread, "unknown"
	}
	phys, pr := resolveBelow(place)
	if pr != nil {
		return SignatureMismatch, "mismatch"
	}
	if was.Inner != "" {
		if strings.Contains(was.Inner, "..") || strings.HasPrefix(was.Inner, "/") {
			return SignatureUnread, "unknown"
		}
		phys = filepath.Join(phys, was.Inner)
	}
	f, err := bundleSigner().VerifyBundle(phys)
	if err != nil || !f.Valid || was.Identifier == "" || was.CDHash == "" || f.Identifier != was.Identifier || f.CDHash != was.CDHash {
		return SignatureMismatch, "mismatch"
	}
	return SignatureOK, "ok"
}
