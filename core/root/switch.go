package root

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/launchd"
	"github.com/iRavenIO/preen/core/progpath"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/startup"
)

// The states a daemon is read in after the forms ran.
const (
	stateOn  = "on"
	stateOff = "off"
	stateYes = "yes"
	stateNo  = "no"
	// stateElsewhere says that launchd has the label loaded from another plist.
	stateElsewhere = "elsewhere"
	stateUnknown   = "unknown"
)

// checkedDaemon is a plist that passed every check of disable-daemon and
// enable-daemon, with what the later steps need to find it again.
type checkedDaemon struct {
	t     *target
	keys  apps.LaunchKeys
	stat  unix.Stat_t
	judge startup.DaemonJudgement
}

// plistPath is the one place a daemon's plist can be: named after the label, in
// the folder of the launch daemons.
func plistPath(label string) string { return daemonFolder + "/" + label + ".plist" }

// readDaemonPlist opens the plist called name through the handle of its folder
// without following a link and checks what it is: a regular file, owned by the
// user the plist must belong to (root), closed to the group and to others, with
// one hard link and within the size cap. It returns the bytes and what the
// handle reported.
func readDaemonPlist(fd int, name string) ([]byte, unix.Stat_t, *problem) {
	efd, st, err := openEntry(fd, name)
	switch {
	case errors.Is(err, errLink):
		return nil, st, problemf(ReasonLink, "%s is a symbolic link", name)
	case errors.Is(err, os.ErrNotExist):
		return nil, st, problemf(ReasonGone, "%s is not in %s", name, daemonFolder)
	case err != nil:
		return nil, st, problemf(ReasonPlist, "%s cannot be opened: %v", name, err)
	}
	defer unix.Close(efd)
	switch {
	case kindOf(&st) != unix.S_IFREG:
		return nil, st, problemf(ReasonKind, "%s is not a plain file", name)
	case st.Uid != plistOwner():
		return nil, st, problemf(ReasonNotRoot, "%s is not owned by root", name)
	case uint32(st.Mode)&0o022 != 0:
		return nil, st, problemf(ReasonWritable, "%s can be written by its group or by others", name)
	case st.Nlink > 1:
		return nil, st, problemf(ReasonHardLinks, "%s has more than one hard link", name)
	case st.Size > maxPlist:
		return nil, st, problemf(ReasonTooBig, "%s is larger than %d bytes", name, maxPlist)
	}
	data, err := readEntry(fd, name, st, maxPlist)
	if err != nil {
		return nil, st, problemf(ReasonPlist, "%s cannot be read: %v", name, err)
	}
	return data, st, nil
}

// checkFolders makes sure that the folder of the launch daemons, through its
// handle, and /Library are owned by root and closed to the group and to others:
// only root can then put another file under the plist's name.
func checkFolders(fd int) *problem { return checkFoldersOf(fd, daemonFolder) }

// checkFoldersOf is checkFolders for the folder of launch daemons or of launch
// agents, whose handle is fd.
func checkFoldersOf(fd int, folder string) *problem {
	var st unix.Stat_t
	if err := eintr(func() error { return unix.Fstat(fd, &st) }); err != nil {
		return problemf(ReasonFolderNotSafe, "%s cannot be looked at: %v", folder, err)
	}
	if p := folderSafe(fd, &st, folder); p != nil {
		return p
	}
	phys, p := resolveBelow(libraryFolder)
	if p != nil {
		return p
	}
	lfd, p := openEntryFolder(phys)
	if p != nil {
		return problemf(ReasonFolderNotSafe, "%s cannot be opened: %s", libraryFolder, p.detail)
	}
	defer unix.Close(lfd)
	lst, err := statFolder(lfd)
	if err != nil {
		return problemf(ReasonFolderNotSafe, "%s cannot be looked at: %v", libraryFolder, err)
	}
	return folderSafe(lfd, &lst, libraryFolder)
}

// libraryFolder holds the folder of the launch daemons.
const libraryFolder = "/Library"

// folderSafe says why others than root could change the folder open as fd.
func folderSafe(fd int, st *unix.Stat_t, name string) *problem {
	switch {
	case st.Uid != folderOwner(name):
		return problemf(ReasonFolderNotSafe, "%s is not owned by root", name)
	case uint32(st.Mode)&0o022 != 0:
		return problemf(ReasonFolderNotSafe, "%s can be written by its group or by others", name)
	}
	// The mode says nothing about an access list.
	switch allows, err := aclAllows(fd); {
	case err != nil:
		return problemf(ReasonFolderNotSafe, "the access list of %s cannot be read: %v", name, err)
	case allows:
		return problemf(ReasonFolderNotSafe, "the access list of %s allows others than root to use it", name)
	}
	return nil
}

// checkProgramSafe makes sure that what a daemon runs cannot be replaced by
// another user. Only a switch on asks it: a switch off never depends on who
// owns the program. See programSafe.
func checkProgramSafe(cd *checkedDaemon) *problem {
	path := cd.judge.JudgedAsWritten
	if path == "" {
		path = cd.judge.Judged
	}
	return programSafe(path)
}

// programSafe says why a program (the script of an interpreter) may not be
// started again by Preen. Every hop of the way counts: the look-up follows each
// link and returns each folder it walked through, each link and the last file,
// and each of them must be owned by root. The folders and the last file must
// also be closed to the group and to others. A link a person owns, or a folder a
// person can write, could be pointed elsewhere after the switch on, so what
// launchd then runs would be theirs. A program that fails this is not the
// system's own.
func programSafe(path string) *problem {
	if path == "" {
		return problemf(ReasonProgramNotSafe, "what the daemon runs is not known")
	}
	st, got, hops, f := progpath.LookUpHops(path, volumeID)
	if f != foundYes {
		return problemf(ReasonProgramNotSafe, "%s cannot be found, so it cannot be looked at", path)
	}
	if kindOf(&st) != unix.S_IFREG {
		return problemf(ReasonProgramNotSafe, "%s is not a plain file", got)
	}
	for _, h := range hops {
		if h.Uid != programOwner(h.Path) {
			return problemf(ReasonProgramNotSafe, "its program %s is not the system's own: %s is not owned by root, so Preen cannot switch it on again", got, h.Path)
		}
		if !h.Link && h.Mode&0o022 != 0 {
			return problemf(ReasonProgramNotSafe, "its program %s is not the system's own: its group or others can write %s, so Preen cannot switch it on again", got, h.Path)
		}
		if h.Link {
			continue
		}
		switch allows, err := hopAllows(h.Path); {
		case err != nil:
			return problemf(ReasonProgramNotSafe, "the access list of %s cannot be read, so Preen cannot switch %s on again: %v", h.Path, got, err)
		case allows:
			return problemf(ReasonProgramNotSafe, "its program %s is not the system's own: the access list of %s allows others than root to use it, so Preen cannot switch it on again", got, h.Path)
		}
	}
	return nil
}

// hopAllows reads the access list of one entry on the way to a program.
func hopAllows(logical string) (bool, error) {
	phys, p := resolveBelow(logical)
	if p != nil {
		return false, errors.New(p.detail)
	}
	fd, err := openToRead(phys)
	if err != nil {
		return false, err
	}
	defer unix.Close(fd)
	return aclAllows(fd)
}

// checkSession refuses a loaded daemon that runs the engine or one of its
// ancestors, a daemon that is loaded and whose running state cannot be told, and
// one that runs when the engine's chain of ancestors cannot be read in full.
func (r *run) checkSession(ctx context.Context, label string) *problem {
	out, err := launchctlForm(ctx, r.who, formPrint, label)
	if err != nil || out.Exit != 0 || out.TimedOut || out.Canceled || out.Incomplete || out.Cut {
		return problemf(ReasonThisSession, "whether %s runs could not be read, so it is not known whether it carries this session", label)
	}
	pid, running, ok := startup.ParseDaemonRun(out.Stdout, label)
	switch {
	case !ok || running == "unknown":
		return problemf(ReasonThisSession, "whether %s runs could not be told from launchd's answer", label)
	case running == "no":
		return nil
	}
	self := selfPID()
	if pid == self {
		return problemf(ReasonThisSession, "%s runs this engine", label)
	}
	parent, err := parentPID(self)
	chain, readable := []int(nil), err == nil
	if readable {
		chain, readable = startup.WalkAncestors(parent, parentPID)
	}
	for _, a := range chain {
		if a == pid {
			return problemf(ReasonThisSession, "%s runs a program that started this engine", label)
		}
	}
	if !readable {
		return problemf(ReasonThisSession, "%s runs, and the chain of programs above this engine could not be read in full", label)
	}
	return nil
}

// describe says what a read of the state showed, and nothing more.
func (st daemonState) describe() string {
	return fmt.Sprintf("launchd reads it as switched %s and loaded %s", st.enabled, st.loaded)
}

// sameFile says whether two looks at the plist saw the same file in the same
// state.
func sameFile(a, b *unix.Stat_t) bool {
	return identityOf(a) == identityOf(b) && a.Mode == b.Mode && a.Uid == b.Uid && a.Nlink == b.Nlink &&
		a.Size == b.Size && a.Mtim == b.Mtim
}

// inspectDaemon makes every check of disable-daemon and enable-daemon for one
// label, from scratch and in this order: the label, Apple's and Preen's own
// names, the plist through the handle of its folder, the list of installed apps
// and the app tie, then the locks that hold for the app and the program. It
// reads and changes nothing.
func inspectDaemon(ctx context.Context, label string, person Person) (*checkedDaemon, *problem) {
	if err := validLabel(label); err != nil {
		return nil, problemf(ReasonBadLabel, "%v", err)
	}
	switch {
	case apps.IsAppleID(label):
		return nil, problemf(ReasonApple, "%s is Apple's", label)
	case isPreenLabel(label):
		return nil, problemf(ReasonPreen, "%s is Preen's own", label)
	}
	name := label + ".plist"
	phys, p := resolveBelow(daemonFolder)
	if p != nil {
		return nil, p
	}
	fd, p := openEntryFolder(phys)
	if p != nil {
		return nil, p
	}
	defer unix.Close(fd)
	if p := checkFolders(fd); p != nil {
		return nil, p
	}
	names, err := folderNames(fd)
	if err != nil {
		return nil, problemf(ReasonPlist, "%s cannot be listed: %v", daemonFolder, err)
	}
	present, folded := false, false
	for _, n := range names {
		if n == name {
			present = true
		} else if strings.EqualFold(n, name) {
			folded = true
		}
	}
	if !present {
		if folded {
			return nil, problemf(ReasonWrongName, "%s exists only under a different spelling of its name", name)
		}
		return nil, problemf(ReasonGone, "%s is not in %s", name, daemonFolder)
	}
	data, st, p := readDaemonPlist(fd, name)
	if p != nil {
		return nil, p
	}
	keys, err := startup.ParseDaemonKeys(data, name)
	if err != nil {
		return nil, problemf(ReasonPlist, "%v", err)
	}
	switch {
	case keys.Label == "":
		return nil, problemf(ReasonLabel, "%s has no Label", name)
	case keys.Label != label:
		return nil, problemf(ReasonLabel, "the Label %q of %s is not its file name %q", keys.Label, name, label)
	}
	cat, err := loadCatalogue()
	if err != nil {
		return nil, problemf(ReasonProtected, "the list of protected apps cannot be read: %v", err)
	}
	exe := selfExe()
	if exe == "" {
		return nil, problemf(ReasonPreen, "the engine cannot tell which program it is, so it cannot tell whether %s runs it", label)
	}
	ix, err := apps.BuildForEveryone(ctx, person.phys)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, problemf(ReasonCancelled, "%v", cerr)
		}
		return nil, problemf(ReasonIndexUnsure, "the list of installed apps could not be built: %v", err)
	}
	j := startup.JudgeDaemon(startup.DaemonFacts{
		Label: label, Keys: keys, Index: ix,
		Protected: func(id string) bool { _, ok := cat.ProtectedApp(id); return ok },
		SelfExe:   exe,
	})
	if !j.Complete {
		why := ix.Incomplete()
		if len(why) > 3 {
			why = append(why[:3:3], fmt.Sprintf("and %d more", len(why)-3))
		}
		return nil, problemf(ReasonIndexUnsure, "the list of installed apps is not complete: %s", strings.Join(why, "; "))
	}
	for _, l := range j.Locks {
		switch l {
		case startup.ReasonApple:
			return nil, problemf(ReasonApple, "%s is Apple's, or belongs to an app or a program of Apple's", label)
		case startup.ReasonPreen:
			return nil, problemf(ReasonPreen, "%s is Preen's own, or runs Preen's own program", label)
		case startup.ReasonProtected:
			return nil, problemf(ReasonProtected, "%s belongs to an app that protects the Mac (a password manager, a VPN or a security tool): change it in that app", label)
		case startup.ReasonIndexUnsure:
			return nil, problemf(ReasonIndexUnsure, "the list of installed apps is not complete")
		}
	}
	// A program that the list does not show is judged by what the plist says.
	if keys.ProgramHidden {
		progs, err := apps.ParsePrograms(data, name)
		if err != nil {
			return nil, problemf(ReasonPlist, "%v", err)
		}
		for _, pr := range progs {
			if startup.SystemProgram(pr) {
				return nil, problemf(ReasonApple, "%s runs a program that is part of macOS", label)
			}
		}
	}
	if j.ProgramWhy != "" {
		return nil, problemf(ReasonProgramUnknown, "%s", j.ProgramWhy)
	}
	t := &target{folder: daemonFolder, name: name, label: label, person: person, physFolder: phys, entry: identityOf(&st)}
	return &checkedDaemon{t: t, keys: keys, stat: st, judge: j}, nil
}

// isPreenLabel says whether the label is Preen's bundle id or starts with it
// at a dot.
func isPreenLabel(label string) bool {
	l, id := strings.ToLower(label), strings.ToLower(apps.PreenID)
	return l == id || strings.HasPrefix(l, id+".")
}

// recheckPlist opens the folder and the plist again, right before the plist is
// loaded, and says why not when it is not the file that was checked: it must
// have the same identity and state, pass the plist checks again and still have
// its Label.
func recheckPlist(cd *checkedDaemon) *problem {
	fd, p := openEntryFolder(cd.t.physFolder)
	if p != nil {
		return problemf(ReasonChanged, "the folder of the plist cannot be opened again: %s", p.detail)
	}
	defer unix.Close(fd)
	if p := checkFolders(fd); p != nil {
		return problemf(ReasonChanged, "a folder of the plist is not what was checked: %s", p.detail)
	}
	data, st, p := readDaemonPlist(fd, cd.t.name)
	if p != nil {
		return problemf(ReasonChanged, "the plist is not what was checked: %s", p.detail)
	}
	if !sameFile(&st, &cd.stat) {
		return problemf(ReasonChanged, "%s is not the file that was checked", cd.t.name)
	}
	keys, err := startup.ParseDaemonKeys(data, cd.t.name)
	if err != nil || keys.Label != cd.t.label {
		return problemf(ReasonChanged, "the Label of %s changed", cd.t.name)
	}
	return nil
}

// DisableDaemon keeps one launch daemon off, also after a restart, until
// EnableDaemon: launchctl disable system/<label>, then launchctl bootout
// system/<label> when the daemon is loaded from its plist. The only argument is
// the label; the plist is /Library/LaunchDaemons/<label>.plist and nothing
// else. Nothing is removed.
func DisableDaemon(ctx context.Context, log Logger, label string, o Options) (Result, error) {
	return switchDaemon(ctx, log, ActionDisableDaemon, label, o)
}

// EnableDaemon takes the override of DisableDaemon away: launchctl enable
// system/<label>, then launchctl bootstrap system <the plist> when the daemon
// is not loaded. The only argument is the label.
func EnableDaemon(ctx context.Context, log Logger, label string, o Options) (Result, error) {
	return switchDaemon(ctx, log, ActionEnableDaemon, label, o)
}

func switchDaemon(ctx context.Context, log Logger, action, label string, o Options) (Result, error) {
	return switchDaemonAs(ctx, log, nil, action, label, o)
}

// switchDaemonAs is switchDaemon for the person that was named by a
// constructor (fixed), or for the person sudo named when fixed is nil.
func switchDaemonAs(ctx context.Context, log Logger, fixed *Person, action, label string, o Options) (Result, error) {
	if log == nil && !o.DryRun {
		return Result{}, errors.New("root: no log to write to")
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	path := ""
	if validLabel(label) == nil {
		path = plistPath(label)
	}
	r := newRun(log, action, "", path, label)
	r.fixed = fixed
	r.who = callerDisable
	if action == ActionEnableDaemon {
		r.who = callerEnable
	}
	if o.DryRun {
		return r.drySwitch(ctx, action, label)
	}
	person, ok, err := r.gate()
	if !ok {
		return r.res, err
	}
	if ok, err := r.asked(); !ok {
		return r.res, err
	}
	cd, loaded, pr := r.checkSwitch(ctx, label, person)
	if pr != nil {
		return r.refuseOrCancel(pr)
	}
	if action == ActionDisableDaemon {
		return r.doDisable(ctx, cd, loaded)
	}
	return r.doEnable(ctx, cd, loaded)
}

// checkSwitch makes the checks of both actions, and asks whether the daemon is
// loaded from the plist that was checked. A daemon loaded from another plist
// is refused for both, before anything runs.
func (r *run) checkSwitch(ctx context.Context, label string, person Person) (*checkedDaemon, bool, *problem) {
	cd, pr := inspectDaemon(ctx, label, person)
	if pr != nil {
		return nil, false, pr
	}
	r.res.App = cd.judge.App
	loaded, pr := loadedFor(ctx, r.who, cd.t)
	if pr != nil {
		if pr.reason == ReasonLoadedElsewhere {
			pr.reason = ReasonDaemonLoadedElsewhere
		}
		return nil, false, pr
	}
	switch {
	case r.who == callerDisable && loaded:
		if pr := r.checkSession(ctx, label); pr != nil {
			return nil, false, pr
		}
	case r.who == callerEnable:
		if pr := checkProgramSafe(cd); pr != nil {
			return nil, false, pr
		}
	}
	return cd, loaded, nil
}

func (r *run) drySwitch(ctx context.Context, action, label string) (Result, error) {
	refuse := func(reason, detail string) (Result, error) {
		r.res.State, r.res.Reason, r.res.Detail = StateRefused, reason, detail
		return r.res, nil
	}
	person, why := r.person()
	if why != "" {
		return refuse(ReasonNoPerson, why)
	}
	_, loaded, pr := r.checkSwitch(ctx, label, person)
	if pr != nil {
		return refuse(pr.reason, pr.detail)
	}
	line := func(f daemonForm) string {
		args, err := formArgs(f, label)
		if err != nil {
			return "(a form that cannot be built)"
		}
		return "launchctl " + strings.Join(args, " ")
	}
	boot, _ := bootoutArgs(label)
	switch action {
	case ActionDisableDaemon:
		r.res.Steps = append(r.res.Steps, line(formDisable))
		if loaded {
			r.res.Steps = append(r.res.Steps, "launchctl "+strings.Join(boot, " ")+" (the daemon is loaded from this plist, so it is stopped now)")
		}
	default:
		r.res.Steps = append(r.res.Steps, line(formEnable))
		if !loaded {
			r.res.Steps = append(r.res.Steps, line(formBootstrap)+" (the daemon is not loaded, so it is loaded now)")
		}
	}
	r.res.Steps = append(r.res.Steps, "read the state of launchd again")
	r.res.State = StateWould
	return r.res, nil
}

// formText is an argument list written as one line.
func formText(args []string) string { return strings.Join(args, " ") }

// runChange runs one form that changes state and records it. It returns whether
// the form ended well: no error, not stopped, status 0.
func (r *run) runChange(ctx context.Context, f daemonForm, label string) bool {
	args, err := formArgs(f, label)
	if err != nil {
		r.runs = append(r.runs, records.StartupRun{Form: "(a form that cannot be built)", Exit: -1})
		return false
	}
	if ctx.Err() != nil {
		return false
	}
	out, err := launchctlForm(ctx, r.who, f, label)
	rec := records.StartupRun{Form: formText(args), Exit: out.Exit}
	bad := err != nil || out.TimedOut || out.Canceled || out.Incomplete || out.Cut
	if bad {
		rec.Exit = -1
	}
	r.runs = append(r.runs, rec)
	return !bad && out.Exit == 0
}

// runBootout stops the daemon and records the form.
func (r *run) runBootout(ctx context.Context, label string) bool {
	args, err := bootoutArgs(label)
	if err != nil {
		r.runs = append(r.runs, records.StartupRun{Form: "(a form that cannot be built)", Exit: -1})
		return false
	}
	if ctx.Err() != nil {
		return false
	}
	exit, _, err := launchctlBootout(ctx, r.who, label)
	rec := records.StartupRun{Form: formText(args), Exit: exit}
	if err != nil {
		rec.Exit = -1
	}
	r.runs = append(r.runs, rec)
	return err == nil && exit == 0
}

// daemonState is what a daemon reads as after the forms.
type daemonState struct {
	enabled string // on, off or unknown
	loaded  string // yes (from the plist that was checked), elsewhere, no or unknown
}

// readBack reads the state of the daemon again, from launchd: the override
// through the read form of the overrides of the system domain, and whether it is
// loaded through the existing check. A read that cannot be made says unknown.
func (r *run) readBack(ctx context.Context, cd *checkedDaemon) daemonState {
	st := daemonState{enabled: stateUnknown, loaded: stateUnknown}
	if ctx.Err() != nil {
		return st
	}
	out, err := launchctlForm(ctx, r.who, formPrintDisabled, "")
	if err == nil && out.Exit == 0 && !out.TimedOut && !out.Canceled && !out.Incomplete && !out.Cut {
		if m, ok := startup.ParseDisabledOverrides(out.Stdout); ok {
			switch off, has := m[cd.t.label]; {
			case has && off:
				st.enabled = stateOff
			case has:
				st.enabled = stateOn
			case cd.keys.DisabledBad:
			case cd.keys.Disabled != nil && *cd.keys.Disabled:
				st.enabled = stateOff
			default:
				st.enabled = stateOn
			}
		}
	}
	loaded, path, err := launchctlLoaded(ctx, r.who, cd.t.label)
	switch {
	case err != nil:
	case !loaded:
		st.loaded = stateNo
	case path == cd.t.physFolder+"/"+cd.t.name:
		st.loaded = stateYes
	default:
		st.loaded = stateElsewhere
	}
	r.res.Enabled, r.res.Loaded = st.enabled, st.loaded
	return st
}

// failRun ends the action as failed. A caller that stopped waiting is told so.
func (r *run) failRun(ctx context.Context, reason, detail string) (Result, error) {
	if ctx.Err() != nil && reason != ReasonChanged {
		return r.fail(ReasonCancelled, startup.Sentences("The caller stopped waiting", detail))
	}
	return r.fail(reason, detail)
}

func (r *run) unread(ctx context.Context, what string) (Result, error) {
	return r.failRun(ctx, ReasonUnverified, startup.Sentences(what, "The state of launchd could not be read, so it is not known what was changed"))
}

func (r *run) doDisable(ctx context.Context, cd *checkedDaemon, loaded bool) (Result, error) {
	label := cd.t.label
	if !r.runChange(ctx, formDisable, label) {
		switch st := r.readBack(ctx, cd); {
		case st.enabled == stateUnknown:
			return r.unread(ctx, "launchctl did not end well")
		case st.enabled != stateOff:
			return r.failRun(ctx, ReasonDisableFailed, "launchctl did not end well; "+st.describe())
		}
	}
	if loaded {
		took := r.runBootout(ctx, label)
		// After any answer of launchctl, status 0 or not, the daemon is read until
		// launchd no longer lists it: launchd may answer that it is busy stopping it.
		switch waitDaemonGone(ctx, r.who, label) {
		case launchd.WaitGone:
		case launchd.WaitCancelled:
			return r.failRun(ctx, ReasonUnverified, "launchd was asked to stop it, and it is not known whether it stopped")
		case launchd.WaitUnknown:
			r.readBack(ctx, cd)
			if took {
				return r.unread(ctx, "launchd took the request to stop the daemon")
			}
			return r.unread(ctx, "launchctl did not end well when it stopped the daemon")
		default:
			if took {
				return r.failRun(ctx, ReasonStopFailed, "launchd was asked to stop it and still lists it. It is switched off, and stays off after a restart")
			}
			return r.failRun(ctx, ReasonStopFailed, "launchctl did not stop it; "+r.readBack(ctx, cd).describe())
		}
	}
	st := r.readBack(ctx, cd)
	switch {
	case st.enabled == stateUnknown || st.loaded == stateUnknown:
		return r.failRun(ctx, ReasonUnverified, "the forms ended well, and the state of launchd could not be read to say so")
	case st.enabled != stateOff:
		return r.failRun(ctx, ReasonDisableFailed, st.describe())
	case st.loaded != stateNo:
		return r.failRun(ctx, ReasonStopFailed, st.describe())
	}
	r.res.Stopped = loaded
	detail := "switched off, and stopped now; it stays off after a restart until Enable"
	if !loaded {
		detail = "switched off; it was not loaded, and it stays off after a restart until Enable"
	}
	return r.end(StateDone, "", detail)
}

func (r *run) doEnable(ctx context.Context, cd *checkedDaemon, loaded bool) (Result, error) {
	label := cd.t.label
	if !r.runChange(ctx, formEnable, label) {
		switch st := r.readBack(ctx, cd); {
		case st.enabled == stateUnknown:
			return r.unread(ctx, "launchctl did not end well")
		case st.enabled != stateOn:
			return r.failRun(ctx, ReasonEnableFailed, "launchctl did not end well; "+st.describe())
		}
	}
	if !loaded {
		beforeLoad()
		if pr := recheckPlist(cd); pr != nil {
			return r.failRun(ctx, ReasonChanged, startup.Sentences(pr.detail, "The plist was not loaded"))
		}
		if pr := checkProgramSafe(cd); pr != nil {
			return r.failRun(ctx, ReasonProgramNotSafe, startup.Sentences(pr.detail, "The plist was not loaded"))
		}
		if !r.runChange(ctx, formBootstrap, label) {
			switch st := r.readBack(ctx, cd); {
			case st.loaded == stateUnknown:
				return r.unread(ctx, "launchctl did not end well when it loaded the daemon")
			case st.loaded != stateYes:
				return r.failRun(ctx, ReasonLoadFailed, "launchctl did not load it; "+st.describe())
			}
		}
	}
	st := r.readBack(ctx, cd)
	switch {
	case st.enabled == stateUnknown || st.loaded == stateUnknown:
		return r.failRun(ctx, ReasonUnverified, "the forms ended well, and the state of launchd could not be read to say so")
	case st.enabled != stateOn:
		return r.failRun(ctx, ReasonEnableFailed, st.describe())
	case st.loaded != stateYes:
		return r.failRun(ctx, ReasonLoadFailed, st.describe())
	}
	detail := "switched on, and loaded now"
	if loaded {
		detail = "switched on; it was already loaded"
	}
	return r.end(StateDone, "", detail)
}
