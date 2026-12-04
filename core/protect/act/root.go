package act

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/codesig"
	"gitlab.com/koushamad/preen/core/fsx"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/protect/scan"
	"gitlab.com/koushamad/preen/core/records"
	"gitlab.com/koushamad/preen/core/startup"
)

// The root plan (design section 10): the helper acts on the findings the
// person's engine refuses needs-helper. The plan and the run are pure of root
// actions: switching a job off and moving an item come in through RootOps,
// which the root engine implements with the root mover and the Startup
// module's own switch. Root never deletes and never quarantines: the one
// choice is Quarantine, and its meaning here is "moved to the Trash" by the
// root mover.

// ErrUnknownFinding: a picked id is not a finding of the scan the plan is made
// from.
var ErrUnknownFinding = errors.New("A finding id is not in this scan.")

// RootOps are the root actions of a run. Neither takes anything but what the
// plan holds.
type RootOps interface {
	// TurnOff switches off the system job with this label, whose plist is
	// plist. A dry run checks and changes nothing.
	TurnOff(ctx context.Context, label, plist string, dry bool) error
	// Move moves one item into the person's Trash through the root mover. The
	// error's text is a plain sentence for the person.
	Move(ctx context.Context, m RootMove) (id string, err error)
}

// RootMove is one item for RootOps.Move.
type RootMove struct {
	Path   string
	Ident  Ident
	Bundle bool
	DryRun bool
}

// RootOptions say for whom a root plan is made and which findings it takes.
type RootOptions struct {
	// Home is the person's home folder.
	Home string
	// PersonUID is the person's user id.
	PersonUID uint32
	// Picks are the finding ids to act on. No path comes from a caller.
	Picks []string
}

// preenSupportPrefix is the beginning of the names of Preen's own folders
// under /Library/Application Support (as in package paths).
const preenSupportPrefix = "/Library/Application Support/dev.koushamad.preen"

const (
	notRootLine   = "Preen removes this without the helper."
	rootTrashLine = "Moved to the Trash."
	stillOffLine  = "What was turned off stays off."
	rootDelLine   = "Preen never deletes permanently as root. The helper only moves items to the Trash."
	maxPlistBytes = 1 << 20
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
	switch {
	case hasDirPrefixFold(target, q) || hasDirPrefixFold(q, target):
		return ReasonProtected, "It is in Preen's own quarantine."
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
	target := outermostBundle(filepath.Join(rp, filepath.Base(f.Path)))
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
	if st.Mode&unix.S_IFMT == unix.S_IFREG {
		it.Size = st.Size
		h, err := hashAt(pfd, it.Name, it.ItemID)
		if err != nil {
			refuse(it, ReasonChanged, "It could not be read.")
			return
		}
		it.SHA256 = h
		// A file target is the finding itself: it must still be what the scan hashed.
		if target == filepath.Join(rp, filepath.Base(f.Path)) && f.SHA256 != "" && h != f.SHA256 {
			refuse(it, ReasonChanged, "It changed after the scan, so nothing was planned.")
			return
		}
	} else if d, err := fsx.OpenRoot(it.Parent); err == nil {
		if u, err := d.Measure(context.Background(), it.Name, nil); err == nil {
			it.Size = u.Nominal
		}
		d.Close()
	}
	if r, line := targetSigned(it, &st); r != "" {
		refuse(it, r, line)
		return
	}
	for _, pid := range f.PIDs {
		if pid <= 1 || pid == os.Getpid() {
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
	if pr.PID <= 1 || pr.PID == os.Getpid() {
		return ReasonProtected, "Preen never stops this program."
	}
	if pr.Path == "" {
		return ReasonStopFailed, "The path of a running program could not be read."
	}
	if exe, err := os.Executable(); err == nil && pr.Path == exe {
		return ReasonProtected, "Preen never stops its own program."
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
// again, then switch off the job that starts it, stop its programs, move the
// job's plist and then the target to the person's Trash. A step that fails
// ends that finding there. A dry run asks ops with dry and changes nothing.
func ExecuteRoot(ctx context.Context, p *Plan, ops RootOps, o RunOptions) ([]Result, error) {
	if p == nil || digestOf(p) != p.Digest {
		return nil, ErrDigest
	}
	if now().After(p.Expires) {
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
	var moved int64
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
			moved += r.Bytes
		case StateFailed:
			nFail++
		}
		out = append(out, r)
	}
	if o.Apply {
		_ = o.Log.AppendRun(records.Run{Time: now().UTC(), Session: p.ID, Plan: p.ID, Trashed: nDone, Skipped: nSkip, Failed: nFail,
			TrashedBytes: moved})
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
	pfd, r, line := verifyTarget(it)
	if r != "" {
		return refused(it, r, line)
	}
	unix.Close(pfd)
	bundle := it.IsAppBundle()
	label := ""
	if it.Agent != "" {
		if r, line := recheckAgent(it); r != "" {
			return refused(it, r, line)
		}
		label = strings.TrimSuffix(filepath.Base(it.Agent), ".plist")
	}
	plistMove := it.Agent != "" && it.Agent != it.Target

	if !o.Apply {
		res.State = StateDryRun
		if it.Agent != "" {
			if err := ops.TurnOff(ctx, label, it.Agent, true); err != nil {
				return refused(it, ReasonTurnOffFailed, "The job that starts it could not be switched off: "+err.Error())
			}
			res.Steps = append(res.Steps, "Would switch off the job that starts it.")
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
		if plistMove {
			if _, err := ops.Move(ctx, RootMove{Path: it.Agent, Ident: it.AgentID, DryRun: true}); err != nil {
				return refused(it, ReasonMoveFailed, "The job's file could not be moved: "+err.Error())
			}
			res.Steps = append(res.Steps, "Would move the job's file to the Trash.")
		}
		if _, err := ops.Move(ctx, RootMove{Path: it.Target, Ident: it.ItemID, Bundle: bundle, DryRun: true}); err != nil {
			return refused(it, ReasonMoveFailed, err.Error())
		}
		res.Steps = append(res.Steps, "Would move it to the Trash.")
		if it.Note != "" {
			res.Steps = append(res.Steps, it.Note)
		}
		res.Line = "Dry run. Nothing was changed."
		return res
	}

	turnedOff := false
	fail := func(reason Reason, line string) Result {
		if turnedOff {
			line = joinLine([]string{line}, stillOffLine)
		}
		res.State, res.Reason = StateFailed, reason
		res.Line = joinLine(res.Steps, line)
		_ = logStep(o, p, it, records.Failed, "move", "", string(reason), res.Line, it.Size)
		return res
	}
	if it.Agent != "" {
		if err := ops.TurnOff(ctx, label, it.Agent, false); err != nil {
			return fail(ReasonTurnOffFailed, "The job that starts it could not be switched off: "+err.Error()+" Nothing was moved.")
		}
		turnedOff = true
		res.Steps = append(res.Steps, "Switched off the job that starts it.")
		_ = logStep(o, p, it, records.Skipped, "turn-off", it.Agent, "turned-off", "label "+label, 0)
	}
	if len(it.Procs) > 0 {
		if reason, line := rootStopProcs(ctx, it); reason != "" {
			return fail(reason, line)
		}
		res.Steps = append(res.Steps, "Stopped the running program.")
		for _, pr := range it.Procs {
			_ = logStep(o, p, it, records.Skipped, "stop", pr.Path, "stopped", fmt.Sprintf("pid %d", pr.PID), 0)
		}
	}
	if plistMove {
		id, err := ops.Move(ctx, RootMove{Path: it.Agent, Ident: it.AgentID})
		if err != nil {
			return fail(ReasonMoveFailed, "The job's file could not be moved: "+err.Error())
		}
		res.Steps = append(res.Steps, "Moved the job's file to the Trash.")
		_ = logStep(o, p, it, records.Trashed, "move", it.Agent, "", "move "+id, 0)
	}
	id, err := ops.Move(ctx, RootMove{Path: it.Target, Ident: it.ItemID, Bundle: bundle})
	if err != nil {
		return fail(ReasonMoveFailed, err.Error())
	}
	res.Steps = append(res.Steps, rootTrashLine)
	if it.Note != "" {
		res.Steps = append(res.Steps, it.Note)
	}
	_ = logStep(o, p, it, records.Trashed, "move", "", "", "move "+id, it.Size)
	res.State, res.Line, res.Bytes = StateDone, rootTrashLine, it.Size
	return res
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
// the grace; a program still there ends the finding with stop-failed.
func rootStopProcs(ctx context.Context, it *Item) (Reason, string) {
	grace, afterKill, poll := waits()
	for _, pr := range it.Procs {
		if r, line := rootProcRefusal(pr, it.Path, it.Target); r != "" {
			return r, line
		}
		info, err := lookup(pr.PID, true)
		if err != nil {
			return ReasonStopFailed, "A running program could not be read."
		}
		if gone(info, pr) {
			continue
		}
		if r, line := rootSameProc(info, pr, it); r != "" {
			return r, line
		}
		if err := sendSignal(pr.PID, unix.SIGTERM); err != nil {
			if err == unix.ESRCH {
				continue
			}
			return ReasonStopFailed, "The running program could not be asked to end."
		}
		if waitGone(ctx, pr, grace, poll) {
			continue
		}
		info, err = lookup(pr.PID, true)
		if err != nil {
			return ReasonStopFailed, "A running program could not be read."
		}
		if gone(info, pr) {
			continue
		}
		if r, line := rootSameProc(info, pr, it); r != "" {
			return r, line
		}
		if err := sendSignal(pr.PID, unix.SIGKILL); err != nil && err != unix.ESRCH {
			return ReasonStopFailed, "The running program could not be forced to end."
		}
		if !waitGone(ctx, pr, afterKill, poll) {
			return ReasonStopFailed, "A running program did not end, so its file stays where it is."
		}
	}
	return "", ""
}
