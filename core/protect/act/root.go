package act

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/fsx"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plistx"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/startup"
	"github.com/iRavenIO/preen/core/wallclock"
)

// The root plan: the helper acts on the findings the
// person's engine refuses needs-helper. Switching a job off comes in through
// RootOps, which the root engine implements with the Startup module's own
// switch. Root never deletes: the one choice is Quarantine, and an item goes
// to the helper's own quarantine (a folder only root can use) with the same
// function the person's findings use. A failed move to the quarantine never
// becomes a delete and never goes to the Trash.

// ErrUnknownFinding: a picked id is not a finding of the scan the plan is made
// from.
var ErrUnknownFinding = errors.New("A finding id is not in this scan.")

// keptAgentLine is what the person reads of an agent's plist that stays.
const keptAgentLine = "Its startup item stays and starts nothing. Remove it under Startup."

// isAgentPlist says whether a job's plist is an agent's, not a daemon's.
func isAgentPlist(plist string) bool {
	return strings.EqualFold(filepath.Base(filepath.Dir(plist)), "LaunchAgents")
}

// RootOps is the one root action of a run that is not a move. It takes nothing
// but what the plan holds.
type RootOps interface {
	// TurnOff switches off the system job with this label (an agent of
	// /Library/LaunchAgents is stopped instead, and stays), whose plist is
	// plist and whose identity in the plan is ident. It reads the system's
	// jobs again and refuses with ErrChangedSinceScan when the plist is not
	// the object of the plan. A dry run checks and changes nothing.
	TurnOff(ctx context.Context, label, plist string, ident Ident, dry bool) error
}

// ErrChangedSinceScan is what TurnOff answers for a job that is not the object
// the plan described. The run turns it into a refusal with ReasonChanged.
var ErrChangedSinceScan = errors.New("It changed after the scan, so nothing was changed.")

// RootOptions say for whom a root plan is made and which findings it takes.
type RootOptions struct {
	// Home is the person's home folder.
	Home string
	// PersonUID is the person's user id.
	PersonUID uint32
	// ClientPID is the program that asks, which is never stopped; 0 when
	// unknown.
	ClientPID int
	// Picks are the finding ids to act on. No path comes from a caller.
	Picks []string
}

// preenSupportPrefix is the beginning of the names of Preen's own folders
// under /Library/Application Support (as in package paths).
const preenSupportPrefix = "/Library/Application Support/dev.koushamad.preen"

const (
	notRootLine   = "Preen removes this without the helper."
	rootQuarLine  = "Moved to Preen's quarantine."
	stillOffLine  = "What was turned off stays off."
	rootDelLine   = "Preen never deletes permanently as root. The helper only moves items to its quarantine."
	preenSelfLine = "This is Preen itself."
	maxPlistBytes = 1 << 20
	maxNamedStops = 3
	// preenHelperPath is where the helper is installed.
	preenHelperPath = "/Library/PrivilegedHelperTools/dev.koushamad.preen.helper"
)

// BuildRootPlan makes a root plan from a scan that root made, for the picked
// ids only.
func BuildRootPlan(res scan.Result, o RootOptions) (*Plan, error) {
	home, err := filepath.EvalSymlinks(o.Home)
	if err != nil || !filepath.IsAbs(home) {
		return nil, errors.New("The home folder could not be resolved.")
	}
	byID := map[string]scan.Finding{}
	for _, f := range res.Findings {
		byID[f.ID] = f
	}
	seen := map[string]bool{}
	var picked []scan.Finding
	for _, id := range o.Picks {
		f, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("%w (%s)", ErrUnknownFinding, id)
		}
		if !seen[id] {
			seen[id] = true
			picked = append(picked, f)
		}
	}
	id, err := randomID()
	if err != nil {
		return nil, err
	}
	t := now()
	p := &Plan{ID: id, Home: home, Created: t, Expires: t.Add(PlanLife)}
	for _, f := range picked {
		it := baseItem(f, Quarantine)
		it.Offers = []Choice{Quarantine}
		if f.NoFile || f.Path == "" {
			it.Offers = []Choice{}
		}
		rootTarget(&it, f, home, o.PersonUID)
		// The program that asks is never stopped, whatever it runs from.
		if o.ClientPID > 0 && slices.Contains(f.PIDs, o.ClientPID) {
			refuse(&it, ReasonProtected, preenSelfLine)
		}
		p.Items = append(p.Items, it)
	}
	p.Digest = digestOf(p)
	return p, nil
}

// IsAppBundle says whether the item's target is an app bundle: a folder whose
// name ends in .app and that holds Contents/Info.plist, read without following
// a link.
func (it Item) IsAppBundle() bool {
	return it.Target != "" && it.ItemID.Type == unix.S_IFDIR && strings.HasSuffix(strings.ToLower(it.Name), ".app") &&
		hasInfoPlist(it.Target)
}

// rootPlace applies the place rules of the root plan that need nothing but
// the path.
func rootPlace(target, home string) (Reason, string) {
	q := quarantineRootOf(home)
	rq := rootQuarantineDir()
	switch {
	case hasDirPrefixFold(target, q) || hasDirPrefixFold(q, target) || hasDirPrefixFold(target, rq) || hasDirPrefixFold(rq, target):
		return ReasonProtected, "It is in Preen's own quarantine."
	case preenItself(target):
		return ReasonProtected, preenSelfLine
	case sealed(target):
		return ReasonProtected, "It is on the system's sealed volume."
	case preenOwn(target, home):
		return ReasonProtected, "It is one of Preen's own folders or programs."
	}
	return "", ""
}

// preenOwn says whether the target is, holds or lies in one of Preen's own
// folders, or holds the program that runs this engine.
func preenOwn(target, home string) bool {
	lt := strings.ToLower(target)
	if strings.HasPrefix(lt, strings.ToLower(preenSupportPrefix)) {
		return true
	}
	own := filepath.Join(home, "Library", "Application Support", "Preen")
	if hasDirPrefixFold(target, own) || hasDirPrefixFold(own, target) {
		return true
	}
	if exe, err := os.Executable(); err == nil {
		if r, err := filepath.EvalSymlinks(exe); err == nil {
			exe = r
		}
		if hasDirPrefix(exe, target) {
			return true
		}
	}
	return false
}

// preenItself says whether the path is, holds or lies in the installed helper,
// or lies in an app whose bundle id is Preen's own. It goes by the helper's
// installed path and by the bundle id read from Info.plist, never by a process
// name.
func preenItself(p string) bool {
	if hasDirPrefixFold(p, preenHelperPath) || hasDirPrefixFold(preenHelperPath, p) {
		return true
	}
	return inPreenBundle(p)
}

// inPreenBundle says whether an app bundle that holds p, or is p, has the bundle
// id of Preen's app or an id under it.
func inPreenBundle(p string) bool {
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	for i, c := range parts {
		if len(c) > 4 && strings.HasSuffix(strings.ToLower(c), ".app") {
			id := strings.ToLower(readBundleID("/" + strings.Join(parts[:i+1], "/")))
			if id == apps.PreenID || strings.HasPrefix(id, apps.PreenID+".") {
				return true
			}
		}
	}
	return false
}

// readBundleID reads CFBundleIdentifier of an app bundle by handle, or "".
func readBundleID(bundle string) string {
	fd, err := openAbs(bundle)
	if err != nil {
		return ""
	}
	defer unix.Close(fd)
	cfd, err := openChild(fd, "Contents")
	if err != nil {
		return ""
	}
	defer unix.Close(cfd)
	st, err := statAt(cfd, "Info.plist")
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		return ""
	}
	data, err := readAt(cfd, "Info.plist", identOf(&st))
	if err != nil {
		return ""
	}
	v, err := plistx.Parse(data)
	m, _ := v.(map[string]any)
	if err != nil || m == nil {
		return ""
	}
	id, _ := m["CFBundleIdentifier"].(string)
	return id
}

// physicalDir maps the system's three fixed links (/tmp, /var, /etc) to their
// place under /private. No other link in a scanned path is accepted.
func physicalDir(dir string) string {
	for _, l := range []string{"/tmp", "/var", "/etc"} {
		if dir == l || strings.HasPrefix(dir, l+"/") {
			return "/private" + dir
		}
	}
	return dir
}

// rootTarget fills in the target of a root item, its identity, its processes
// and the system job that starts it, or refuses the item.
func rootTarget(it *Item, f scan.Finding, home string, person uint32) {
	if f.NoFile || f.Path == "" {
		refuse(it, ReasonNoFile, firefoxLine)
		return
	}
	if !filepath.IsAbs(f.Path) || filepath.Clean(f.Path) != f.Path || strings.ContainsRune(f.Path, 0) {
		refuse(it, ReasonProtected, "Its path is not one Preen can use safely.")
		return
	}
	rp, err := filepath.EvalSymlinks(filepath.Dir(f.Path))
	if err != nil {
		refuse(it, ReasonChanged, "Its folder is gone.")
		return
	}
	// The folder must be the one the scan named. A folder that was swapped for
	// a link after the scan would lead root to a file its scan never found.
	if rp != physicalDir(filepath.Dir(f.Path)) {
		refuse(it, ReasonLink, "A folder above it is a link now, so nothing was followed.")
		return
	}
	full := filepath.Join(rp, filepath.Base(f.Path))
	target := outermostBundle(full)
	it.Target, it.Parent, it.Name = target, filepath.Dir(target), filepath.Base(target)
	if r, line := rootPlace(target, home); r != "" {
		refuse(it, r, line)
		return
	}
	pfd, err := openAbs(it.Parent)
	if err != nil {
		if errors.Is(err, errLink) {
			refuse(it, ReasonLink, "A folder above it is a link, so nothing was followed.")
		} else {
			refuse(it, ReasonChanged, "Its folder cannot be opened.")
		}
		return
	}
	defer unix.Close(pfd)
	pst, err := fstat(pfd)
	if err != nil {
		refuse(it, ReasonChanged, "Its folder cannot be read.")
		return
	}
	st, err := statAt(pfd, it.Name)
	if err != nil {
		refuse(it, ReasonChanged, "It is gone.")
		return
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFLNK:
		refuse(it, ReasonLink, "It is a link, so Preen did not follow it.")
		return
	case unix.S_IFREG, unix.S_IFDIR:
	default:
		refuse(it, ReasonProtected, "It is neither a file nor a folder.")
		return
	}
	if hasDirPrefix(target, home) && target != home && st.Uid == person && pst.Uid == person {
		refuse(it, ReasonNotRoot, notRootLine)
		return
	}
	if v := rootCheck(target); !v.Allowed {
		if v.Reason == paths.RootReasonLink {
			refuse(it, ReasonLink, "A folder above it is a link, so the helper leaves it.")
		} else {
			refuse(it, ReasonProtected, "It is in a place the helper never touches.")
		}
		return
	}
	it.ParentID, it.ItemID = identOf(&pst), identOf(&st)
	// The quarantine is one rename away: an item on another volume stays.
	if qdev, ok := nearestDev(rootQuarantineDir()); !ok || !sameVolume(it.ItemID.Dev, qdev) {
		refuse(it, ReasonOtherVolume, "It is on another volume than the quarantine, so it stays.")
		return
	}
	if st.Mode&unix.S_IFMT == unix.S_IFREG {
		it.Size = st.Size
		if !hashTarget(pfd, it, f) {
			refuse(it, ReasonChanged, "It could not be read.")
			return
		}
	} else if d, err := fsx.OpenRoot(it.Parent); err == nil {
		if u, err := d.Measure(context.Background(), it.Name, nil); err == nil {
			it.Size = u.Nominal
		}
		d.Close()
	}
	if r, line := asScanned(it, f, full); r != "" {
		refuse(it, r, line)
		return
	}
	if r, line := targetSigned(it, &st); r != "" {
		refuse(it, r, line)
		return
	}
	for _, pid := range f.PIDs {
		if pid <= 1 || pid == os.Getpid() || pid == os.Getppid() {
			refuse(it, ReasonProtected, "It is run by a program Preen never stops.")
			return
		}
		info, err := lookup(pid, true)
		if err != nil {
			refuse(it, ReasonStopFailed, "A running program of it could not be read.")
			return
		}
		if !info.Exists || info.Zombie {
			continue
		}
		pr := Proc{PID: pid, Start: info.Start, Path: info.Path}
		if r, line := rootProcRefusal(pr, f.Path, target); r != "" {
			refuse(it, r, line)
			return
		}
		it.Procs = append(it.Procs, pr)
	}
	rootStarter(it, f)
}

// targetSigned refuses a target Apple signed. A plain folder holds no code of
// its own and is not read; a file or a bundle whose signature cannot be read
// is refused too.
func targetSigned(it *Item, st *unix.Stat_t) (Reason, string) {
	var sf codesig.Facts
	var err error
	switch {
	case st.Mode&unix.S_IFMT == unix.S_IFREG:
		sf, err = targetSig(it.Target, false)
	case it.IsAppBundle():
		sf, err = targetSig(it.Target, true)
	default:
		return "", ""
	}
	if err != nil {
		return ReasonProtected, "Preen could not check who signed it, so the helper leaves it."
	}
	if sf.Kind == codesig.Apple {
		return ReasonApple, "Apple's own programs are never removed."
	}
	return "", ""
}

// rootProcRefusal says whether the helper may stop a running program: any
// user's, but never pid 1, never this process, never Apple's or one on the
// sealed volume, and only one whose program is the target.
func rootProcRefusal(pr Proc, findingPath, target string) (Reason, string) {
	if pr.PID <= 1 || pr.PID == os.Getpid() || pr.PID == os.Getppid() {
		return ReasonProtected, "Preen never stops this program."
	}
	if pr.Path == "" {
		return ReasonStopFailed, "The path of a running program could not be read."
	}
	// Preen's own programs: the helper, the engine and the window. They are known
	// by the helper's installed path and by the bundle id of the app they run
	// from, never by a process name.
	if exe, err := os.Executable(); err == nil && pr.Path == exe {
		return ReasonProtected, preenSelfLine
	}
	if preenItself(pr.Path) {
		return ReasonProtected, preenSelfLine
	}
	if sealed(pr.Path) {
		return ReasonApple, "Apple's own programs are never stopped."
	}
	if pr.Path != findingPath && !hasDirPrefix(pr.Path, target) {
		return ReasonChanged, "A running program is not the one that was scanned."
	}
	f, err := sigOf(pr.Path)
	if err != nil {
		return ReasonStopFailed, "Preen could not check who signed a running program, so it did not stop it."
	}
	if f.Kind == codesig.Apple {
		return ReasonApple, "Apple's own programs are never stopped."
	}
	return "", ""
}

// rootStarter finds the system job that starts the finding: a plist in one of
// the system's launch folders whose program is the target, read again by
// handle. Starters Preen does not switch off here are named in the note.
func rootStarter(it *Item, f scan.Finding) {
	dirs := systemStarterDirs()
	inDirs := func(p string) bool {
		for _, d := range dirs {
			if strings.EqualFold(filepath.Dir(p), d) {
				return true
			}
		}
		return false
	}
	var cands []string
	add := func(p string) {
		for _, c := range cands {
			if c == p {
				return
			}
		}
		cands = append(cands, p)
	}
	if inDirs(it.Target) && strings.HasSuffix(strings.ToLower(it.Name), ".plist") {
		add(it.Target)
	}
	for _, m := range plistInParens.FindAllStringSubmatch(f.StartedBy, -1) {
		if inDirs(m[1]) && filepath.Clean(m[1]) == m[1] {
			add(m[1])
		}
	}
	covered := 0
	for _, c := range cands {
		ok, pid, aid, r, line := starterOf(c, it, f.Path)
		if r != "" {
			refuse(it, r, line)
			return
		}
		if !ok {
			continue
		}
		if it.Agent != "" {
			refuse(it, ReasonTurnOffFailed, "More than one system job starts it. Switch them off in the Startup screen, then try again.")
			return
		}
		it.Agent, it.AgentParent, it.AgentID = c, pid, aid
		covered++
	}
	starters := 0
	for _, s := range strings.Split(f.StartedBy, "; ") {
		if strings.TrimSpace(s) != "" {
			starters++
		}
	}
	if starters > covered && it.Agent == "" || starters > covered+1 {
		it.Note = settingsLine
	}
}

// starterOf reads one plist of a system launch folder by handle and says
// whether it starts the target: it is the target, or its program is the
// finding's file or lies inside the target. Its file name must be its label,
// the only name the switch takes.
func starterOf(plist string, it *Item, findingPath string) (ok bool, parent, item Ident, r Reason, line string) {
	dfd, err := openAbs(filepath.Dir(plist))
	if err != nil {
		if errors.Is(err, errLink) {
			return false, Ident{}, Ident{}, ReasonLink, "A launch folder is a link, so Preen left everything in place."
		}
		return false, Ident{}, Ident{}, "", ""
	}
	defer unix.Close(dfd)
	pst, err := fstat(dfd)
	if err != nil {
		return false, Ident{}, Ident{}, "", ""
	}
	name := filepath.Base(plist)
	st, err := statAt(dfd, name)
	if err != nil {
		return false, Ident{}, Ident{}, "", ""
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return false, Ident{}, Ident{}, ReasonLink, "A launch job that starts it is a link or not a file, so Preen left everything in place."
	}
	data, err := readAt(dfd, name, identOf(&st))
	if err != nil {
		return false, Ident{}, Ident{}, ReasonChanged, "A launch job that starts it could not be read."
	}
	keys, kerr := startup.ParseDaemonKeys(data, name)
	if kerr != nil {
		return false, Ident{}, Ident{}, ReasonTurnOffFailed, "A launch job that starts it could not be read, so it cannot be switched off."
	}
	starts := plist == it.Target
	progs := []string{keys.Program, keys.Script}
	raw, _ := apps.ParsePrograms(data, name)
	progs = append(progs, raw...)
	for _, p := range progs {
		if p != "" && (p == findingPath || hasDirPrefix(p, it.Target)) {
			starts = true
		}
	}
	if !starts {
		return false, Ident{}, Ident{}, "", ""
	}
	if keys.Label == "" || strings.TrimSuffix(name, ".plist") != keys.Label {
		return false, Ident{}, Ident{}, ReasonTurnOffFailed, "The job that starts it has a file name that is not its label, so Preen cannot switch it off."
	}
	return true, identOf(&pst), identOf(&st), "", ""
}

// SameJobFile says whether the file at path is still the regular file the plan
// described as ident: its folder is opened without following a link and the file
// is looked at by handle. The root engine asks it before it switches a job off.
func SameJobFile(path string, ident Ident) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	dfd, err := openAbs(filepath.Dir(path))
	if err != nil {
		return false
	}
	defer unix.Close(dfd)
	st, err := statAt(dfd, filepath.Base(path))
	return err == nil && st.Mode&unix.S_IFMT == unix.S_IFREG && sameFile(identOf(&st), ident)
}

// readAt reads a small regular file in fd without following a link, and only
// when it is the object that was described.
func readAt(fd int, name string, want Ident) ([]byte, error) {
	var ffd int
	err := eintr(func() (err error) {
		ffd, err = unix.Openat(fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
		return
	})
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(ffd), "plist")
	defer f.Close()
	st, err := fstat(ffd)
	if err != nil {
		return nil, err
	}
	if !sameFile(identOf(&st), want) {
		return nil, errChangedObj
	}
	if st.Size > maxPlistBytes {
		return nil, errors.New("too large")
	}
	return io.ReadAll(io.LimitReader(f, maxPlistBytes))
}

// ExecuteRoot runs a root plan once, through ops. Per finding: its identity
// and hash again, then switch off the job that starts it, stop its programs,
// and move the target and a daemon's plist into the helper's quarantine. An
// agent's plist stays. A step that fails
// ends that finding there. A dry run asks ops with dry and changes nothing.
func ExecuteRoot(ctx context.Context, p *Plan, ops RootOps, o RunOptions) ([]Result, error) {
	if p == nil || digestOf(p) != p.Digest {
		return nil, ErrDigest
	}
	if wallclock.Age(now(), p.Expires) > 0 {
		return nil, ErrExpired
	}
	if ops == nil {
		return nil, errors.New("There is no root mover, so nothing was run.")
	}
	if o.Apply && o.Log == nil {
		return nil, errors.New("There is no run log, so nothing was run.")
	}
	usedMu.Lock()
	if used[p.ID] {
		usedMu.Unlock()
		return nil, ErrUsed
	}
	used[p.ID] = true
	usedMu.Unlock()

	var out []Result
	var nDone, nSkip, nFail int
	for i := range p.Items {
		it := &p.Items[i]
		if ctx.Err() != nil {
			out = append(out, Result{FindingID: it.FindingID, Path: it.Path, Choice: it.Choice, State: StateRefused, Line: "Stopped before this one."})
			continue
		}
		r := runRootOne(ctx, p, it, ops, o)
		switch r.State {
		case StateRefused:
			_ = logStep(o, p, it, records.Skipped, "refuse", "", string(r.Reason), r.Line, 0)
			nSkip++
		case StateDone:
			nDone++
		case StateFailed:
			nFail++
		}
		out = append(out, r)
	}
	if o.Apply {
		_ = o.Log.AppendRun(records.Run{Time: now().UTC(), Session: p.ID, Plan: p.ID, Quarantined: nDone, Skipped: nSkip, Failed: nFail})
	}
	return out, nil
}

func runRootOne(ctx context.Context, p *Plan, it *Item, ops RootOps, o RunOptions) Result {
	res := Result{FindingID: it.FindingID, Path: it.Path, Choice: it.Choice}
	if it.Refused != "" {
		res.State, res.Reason, res.Line = StateRefused, it.Refused, it.Line
		return res
	}
	if it.Choice != Quarantine {
		return refused(it, ReasonRoot, rootDelLine)
	}
	// Nothing is turned off, stopped or moved before the target, and the flagged
	// file inside a bundle, are the objects of the plan with the scan's hash.
	pfd, r, line := verifyTarget(it)
	if r != "" {
		return refused(it, r, line)
	}
	unix.Close(pfd)
	label := ""
	if it.Agent != "" {
		if r, line := recheckAgent(it); r != "" {
			return refused(it, r, line)
		}
		label = strings.TrimSuffix(filepath.Base(it.Agent), ".plist")
	}
	agent := it.Agent != "" && isAgentPlist(it.Agent)
	// An agent's plist stays: with its program in the quarantine it starts
	// nothing, and Startup lists it as broken.
	kept := agent && it.Agent != it.Target
	plistMove := it.Agent != "" && it.Agent != it.Target && !agent
	offWould, offDone, offFailed, offStays := "Would switch off the job that starts it.", "Switched off the job that starts it.",
		"The job that starts it could not be switched off: ", stillOffLine
	if agent {
		offWould, offDone, offFailed, offStays = "Would stop its startup item if it is loaded.", "Its startup item is not running now.",
			"The job that starts it could not be stopped: ", "Its startup item stays stopped until you next log in."
	}
	// The job is switched off first, so a changed job refuses the item before
	// anything is stopped.
	changed := func(err error) (Result, bool) {
		if errors.Is(err, ErrChangedSinceScan) {
			return refused(it, ReasonChanged, ErrChangedSinceScan.Error()), true
		}
		return Result{}, false
	}

	if !o.Apply {
		res.State = StateDryRun
		if it.Agent != "" {
			if err := ops.TurnOff(ctx, label, it.Agent, it.AgentID, true); err != nil {
				if r, ok := changed(err); ok {
					return r
				}
				return refused(it, ReasonTurnOffFailed, offFailed+err.Error())
			}
			res.Steps = append(res.Steps, offWould)
		}
		for _, pr := range it.Procs {
			info, err := lookup(pr.PID, true)
			if err != nil {
				return refused(it, ReasonStopFailed, "A running program could not be read.")
			}
			if gone(info, pr) {
				continue
			}
			if r, line := rootSameProc(info, pr, it); r != "" {
				return refused(it, r, line)
			}
		}
		if len(it.Procs) > 0 {
			res.Steps = append(res.Steps, fmt.Sprintf("Would stop %d running program(s).", len(it.Procs)))
		}
		if r, line := checkRootQuarantine(); r != "" {
			return refused(it, r, line)
		}
		if plistMove {
			res.Steps = append(res.Steps, "Would move the job's file to Preen's quarantine.")
		}
		res.Steps = append(res.Steps, "Would move it to Preen's quarantine.")
		if kept {
			res.Steps = append(res.Steps, keptAgentLine)
		}
		if it.Note != "" {
			res.Steps = append(res.Steps, it.Note)
		}
		res.Line = "Dry run. Nothing was changed."
		return res
	}

	turnedOff := false
	var stopped []Proc
	moving := false
	fail := func(reason Reason, line string) Result {
		why := line
		steps := res.Steps
		if moving && reason != ReasonStranded && len(stopped) > 0 {
			// This line names what was stopped, so the step lines are left out.
			line = fmt.Sprintf("Could not move %s. Preen had stopped: %s.", it.Name, stoppedNames(stopped))
			steps = nil
		}
		if turnedOff {
			line = joinLine([]string{line}, offStays)
		}
		res.State, res.Reason = StateFailed, reason
		res.Line = joinLine(steps, line)
		detail := res.Line
		if why != line {
			detail += " (" + why + ")"
		}
		_ = logStep(o, p, it, records.Failed, "move", "", string(reason), detail, it.Size)
		return res
	}
	if it.Agent != "" {
		if err := ops.TurnOff(ctx, label, it.Agent, it.AgentID, false); err != nil {
			if r, ok := changed(err); ok {
				return r
			}
			return fail(ReasonTurnOffFailed, offFailed+err.Error()+" Nothing was moved.")
		}
		turnedOff = true
		res.Steps = append(res.Steps, offDone)
		state := "turned-off"
		if agent {
			state = "stopped"
		}
		_ = logStep(o, p, it, records.Skipped, "turn-off", it.Agent, state, "label "+label, 0)
	}
	if len(it.Procs) > 0 {
		var reason Reason
		var line string
		stopped, reason, line = rootStopProcs(ctx, it)
		if reason != "" {
			if len(stopped) > 0 {
				line = joinLine([]string{line}, "Preen had stopped: "+stoppedNames(stopped)+".")
			}
			return fail(reason, line)
		}
		if len(stopped) > 0 {
			res.Steps = append(res.Steps, "Stopped the running program.")
		}
		for _, pr := range stopped {
			_ = logStep(o, p, it, records.Skipped, "stop", pr.Path, "stopped", fmt.Sprintf("pid %d", pr.PID), 0)
		}
	}
	// One entry of the helper's quarantine holds the item and the job's file. A
	// failure here leaves everything where it is: nothing is deleted and nothing
	// goes to the Trash.
	moving = true
	id, warns, reason, line, plistLeft := moveToQuarantineIn(func() (int, error) { return openRootQuarantine(true) }, p, it, o, true, plistMove)
	if reason == ReasonStranded && !plistLeft {
		res.Quarantine = id
		return fail(ReasonStranded, line)
	}
	if reason != "" && id == "" {
		return fail(reason, line)
	}
	res.Quarantine = id
	execLeft, others := splitExecWarn(warns)
	if plistMove && !plistLeft {
		res.Steps = append(res.Steps, "Moved the job's file to Preen's quarantine.")
	}
	res.Steps = append(res.Steps, movedLine(rootQuarLine, execLeft))
	res.Steps = append(res.Steps, others...)
	if it.Note != "" {
		res.Steps = append(res.Steps, it.Note)
	}
	_ = logStep(o, p, it, records.Quarantined, string(Quarantine), "", "quarantined", "entry "+id, it.Size)
	res.State, res.Line, res.Bytes = StateDone, movedLine(rootQuarLine, execLeft), it.Size
	if execLeft {
		res.Reason = reason
	}
	if plistLeft {
		res.Reason = reason
		note := plistLeftLine(it.Agent, line)
		res.Steps = append(res.Steps, note)
		res.Line = joinLine([]string{res.Line}, note)
	}
	if kept {
		res.Steps = append(res.Steps, keptAgentLine)
		res.Line = joinLine([]string{res.Line}, keptAgentLine)
	}
	return res
}

// stoppedNames names the programs Preen stopped for one item: up to three, then
// the count of the rest.
func stoppedNames(ps []Proc) string {
	var names []string
	for i, pr := range ps {
		if i == maxNamedStops {
			break
		}
		names = append(names, filepath.Base(pr.Path))
	}
	s := strings.Join(names, ", ")
	if len(ps) > maxNamedStops {
		s += fmt.Sprintf(" and %d more", len(ps)-maxNamedStops)
	}
	return s
}

// checkRootQuarantine looks at the helper's quarantine for a dry run: a folder
// that is not there yet is fine, a link or a folder of another owner is not.
func checkRootQuarantine() (Reason, string) {
	fd, err := openRootQuarantine(false)
	switch {
	case err == nil:
		unix.Close(fd)
	case errors.Is(err, unix.ENOENT):
	case errors.Is(err, errLink):
		return ReasonLink, "The quarantine folder is a link, so Preen would not use it. The file stays."
	default:
		return ReasonMoveFailed, "The quarantine folder cannot be used: " + err.Error() + ". The file stays."
	}
	return "", ""
}

// rootSameProc is sameProc for the helper: any user's program, with the root
// rules.
func rootSameProc(info ProcInfo, pr Proc, it *Item) (Reason, string) {
	if info.Start != pr.Start || info.Path != pr.Path {
		return ReasonChanged, "A running program is not the one that was scanned, so nothing was signalled."
	}
	return rootProcRefusal(pr, it.Path, it.Target)
}

// rootStopProcs is stopProcs with the root check: the pid, start time and path
// are read again right before each signal. SIGTERM first, SIGKILL only after
// the grace; a program still there ends the finding with stop-failed. It gives
// the programs it stopped, also when it ends with a reason. A program that was
// gone already is not one Preen stopped.
func rootStopProcs(ctx context.Context, it *Item) (stopped []Proc, _ Reason, _ string) {
	grace, afterKill, poll := waits()
	for _, pr := range it.Procs {
		if r, line := rootProcRefusal(pr, it.Path, it.Target); r != "" {
			return stopped, r, line
		}
		info, err := lookup(pr.PID, true)
		if err != nil {
			return stopped, ReasonStopFailed, "A running program could not be read."
		}
		if gone(info, pr) {
			continue
		}
		if r, line := rootSameProc(info, pr, it); r != "" {
			return stopped, r, line
		}
		if err := sendSignal(pr.PID, unix.SIGTERM); err != nil {
			if err == unix.ESRCH {
				continue
			}
			return stopped, ReasonStopFailed, "The running program could not be asked to end."
		}
		if waitGone(ctx, pr, grace, poll) {
			stopped = append(stopped, pr)
			continue
		}
		info, err = lookup(pr.PID, true)
		if err != nil {
			return stopped, ReasonStopFailed, "A running program could not be read."
		}
		if gone(info, pr) {
			stopped = append(stopped, pr)
			continue
		}
		if r, line := rootSameProc(info, pr, it); r != "" {
			return stopped, r, line
		}
		if err := sendSignal(pr.PID, unix.SIGKILL); err != nil && err != unix.ESRCH {
			return stopped, ReasonStopFailed, "The running program could not be forced to end."
		}
		if !waitGone(ctx, pr, afterKill, poll) {
			return stopped, ReasonStopFailed, "A running program did not end, so its file stays where it is."
		}
		stopped = append(stopped, pr)
	}
	return stopped, "", ""
}
