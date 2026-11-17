package memory

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gitlab.com/koushamad/preen/core/procs"
	"gitlab.com/koushamad/preen/core/records"
)

// The quit for an uninstall (design 4.1 and 4.3). It reuses the rules, the
// seams and the one request of Quit, and adds what an uninstall needs: the
// whole running set of an app, the menu bar apps, and the apps nested in the
// bundle. Nothing else is ever done to a process.

// Reasons of a refusal. They are the codes of the plan.
const (
	UninstallRefused     = "quit-refused"
	UninstallThisSession = "this-session"
)

// Policies of an application, as the system reports them.
const (
	policyRegular    = 0
	policyAccessory  = 1
	policyBackground = 2
	policyUnknown    = -1
)

// Exported names of the policies, for tests and callers that stub the seam.
const (
	PolicyRegular    = policyRegular
	PolicyAccessory  = policyAccessory
	PolicyBackground = policyBackground
	PolicyUnknown    = policyUnknown
)

// Kinds of a member of the running set.
const (
	// MemberApplication is an app of the system's own list that this flow
	// asks to quit: the app's own program, or a nested app.
	MemberApplication = "application"
	// MemberOther is any other process of the set. It is expected to end
	// with its app, and nothing is ever sent to it.
	MemberOther = "other"
)

// How a process came to belong to the set.
const (
	MatchBundle = "bundle" // it runs from inside the app's bundle
	MatchPart   = "part"   // it runs from inside one of the app's parts
	MatchOwner  = "owner"  // its bundle carries one of the app's ids
	// MatchProcs: only the system-wide list of processes saw it, so it may
	// belong to another user or could not be read in full.
	MatchProcs = "procs"
)

// recheckWait and recheckEvery are how long the re-check waits for an app to
// clear and how often it looks (design 4.3 step 7). Variables so that tests
// can shorten them.
var (
	recheckWait  = 5 * time.Second
	recheckEvery = 200 * time.Millisecond
)

// UninstallApp names the app an uninstall quits.
type UninstallApp struct {
	Name       string
	BundleID   string
	BundlePath string   // absolute and clean
	Parts      []string // absolute clean folders of the app's parts in the plan
	// Owners are the ids that mark a process as the app's: its bundle id and
	// the nested ids that no other bundle carries.
	Owners []string
	// Programs are the file names of the programs of the app, for the look at
	// processes whose path could not be read; ProgramsOf reads them from the
	// bundle. The app's name and the bundle's folder name are tried as well.
	// While it is empty nothing bounds an unreadable process of the person's,
	// and every one counts.
	Programs []string
	// Protected says whether an id belongs to an app of the protected-apps
	// catalogue. A nil function protects nothing, which is for tests only.
	Protected func(id string) bool
	// RootStops are the labels of the jobs of the system domain that the root
	// engine stops for this app, and RootJobs the running program of each job,
	// as launchd says now. Only for an app that goes to root (part 8, 6.5): a
	// process of the running set that is the program of one of these jobs does not
	// refuse the app and is left out of the set and of the re-check, because the
	// root engine stops the job and checks as root that nothing runs before the
	// bundle moves. A job whose label is not in RootStops is ignored. Both empty
	// leave every rule as it was.
	RootStops []string
	RootJobs  []RootJob
}

// RootJob is the running program of one job of the system domain: the label,
// the pid launchd gives for it and the program's path.
type RootJob struct {
	Label string
	PID   int
	Exe   string
}

// rootPass says whether a process whose path could be read is the running
// program of a job that the root engine stops for this app: its label is among
// RootStops, the pid is the job's and the path is the job's path. Neither path
// may be empty.
func (a UninstallApp) rootPass(pid int, exe string) bool {
	if pid <= 0 || exe == "" || len(a.RootStops) == 0 {
		return false
	}
	for _, j := range a.RootJobs {
		if j.PID != pid || j.Label == "" || j.Exe == "" || !containsExact(a.RootStops, j.Label) {
			continue
		}
		if filepath.Clean(exe) == filepath.Clean(j.Exe) {
			return true
		}
	}
	return false
}

// rootPassUnseen is rootPass for a process whose path cannot be read: it passes
// by the pid that launchd names for the job when the process table knows its
// owner, and that owner is root or a service user (a user id below 500) that is
// not the person. Never another person's process, never the person's own.
func (a UninstallApp) rootPassUnseen(u procs.Unseen, me uint32) bool {
	if !u.OwnerKnown || u.UID == me || u.UID >= 500 || u.PID <= 0 || len(a.RootStops) == 0 {
		return false
	}
	for _, j := range a.RootJobs {
		if j.PID == u.PID && j.Label != "" && containsExact(a.RootStops, j.Label) {
			return true
		}
	}
	return false
}

func containsExact(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// rootProgramUnknown says whether launchd gave a job of RootStops with the pid
// no program (a job with ProgramArguments only, no absolute program line): the
// program is unknown, which is neither a mismatch nor a free pass.
func (a UninstallApp) rootProgramUnknown(pid int) bool {
	if pid <= 0 {
		return false
	}
	for _, j := range a.RootJobs {
		if j.PID == pid && j.Label != "" && j.Exe == "" && containsExact(a.RootStops, j.Label) {
			return true
		}
	}
	return false
}

// rootServiceUser says whether a user id is root or a service user: below 500
// and not the person's.
func rootServiceUser(uid, me uint32) bool { return uid != me && uid < 500 }

// splitRoot takes the members that the root engine stops out of a list: the
// first result holds the others, the second those that pass. A member passes
// when it is the program of a job of RootStops (rootPass), or, when launchd named
// no program for that job, by its pid alone and only when its user is root or a
// service user that is not the person (rootServiceUser). The user of a member
// that only the system-wide list saw is asked of the system now; when that cannot
// be told it does not pass.
func (a UninstallApp) splitRoot(in []SetMember, me uint32) (rest, passed []SetMember) {
	for _, m := range in {
		switch {
		case a.rootPass(m.PID, m.Exe):
			passed = append(passed, m)
		case a.rootProgramUnknown(m.PID) && a.rootUnknownPasses(m, me):
			passed = append(passed, m)
		default:
			rest = append(rest, m)
		}
	}
	return rest, passed
}

func (a UninstallApp) rootUnknownPasses(m SetMember, me uint32) bool {
	uid := m.UID
	if m.Matched == MatchProcs {
		cur, ok, err := inspectPID(m.PID)
		if err != nil || !ok {
			return false
		}
		uid = cur.UID
	}
	return rootServiceUser(uid, me)
}

// SetMember is one process of the running set.
type SetMember struct {
	PID   int       `json:"pid"`
	Start time.Time `json:"start"`
	Exe   string    `json:"exe"`
	UID   uint32    `json:"uid"`
	// Name is for people: the app's name, else the program's.
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Matched says how the process came into the set.
	Matched string `json:"matched"`
	// BundlePath and BundleID are the member's own app, for an application;
	// the outermost bundle of the program for the others.
	BundlePath string `json:"bundle_path,omitempty"`
	BundleID   string `json:"bundle_id,omitempty"`
	// Main is true for the app's own program: the lowest pid of the programs
	// in Contents/MacOS of the app's bundle, the same rule as the row of the
	// Memory module, so that the force key of the two match.
	Main bool `json:"main,omitempty"`
	// Policy is what the system says the application is (the Policy
	// constants), read for the applications of the set.
	Policy int `json:"policy"`
}

// Refusal says why an app may not be quit, in a code and in words. PID and Name
// name the process that decided it, when one did.
type Refusal struct {
	Reason string `json:"reason"`
	Detail string `json:"detail"`
	PID    int    `json:"pid,omitempty"`
	Name   string `json:"name,omitempty"`
}

// QuitSet is the running set of an app at one moment.
type QuitSet struct {
	// Members are the processes of the set, the app's own program first, then
	// the nested applications, then the others, each group by pid.
	Members []SetMember
	// Refusal is set when the app may not be quit; the members are still
	// listed, so that a caller can say what runs.
	Refusal *Refusal
	// Unread counts processes whose memory could not be read. They are
	// counted and never guessed.
	Unread int
	// RootStopped are the processes left out of the set because the root engine
	// stops their job (UninstallApp.RootJobs). They are listed for the person's
	// words only: nothing is ever asked of them.
	RootStopped []SetMember
}

// Applications returns the members that are asked to quit.
func (q QuitSet) Applications() []SetMember {
	var out []SetMember
	for _, m := range q.Members {
		if m.Kind == MemberApplication {
			out = append(out, m)
		}
	}
	return out
}

// ownBundle gives the app bundle whose own program exe is: the bundle path
// when exe is X.app/Contents/MacOS/<program>.
func ownBundle(exe string) (string, bool) {
	exe = filepath.Clean(exe)
	macos := filepath.Dir(exe)
	contents := filepath.Dir(macos)
	app := filepath.Dir(contents)
	if filepath.Base(macos) != "MacOS" || filepath.Base(contents) != "Contents" {
		return "", false
	}
	b := filepath.Base(app)
	if len(b) <= len(".app") || !strings.EqualFold(b[len(b)-len(".app"):], ".app") {
		return "", false
	}
	return app, true
}

func appleID(id string) bool { return strings.HasPrefix(strings.ToLower(id), "com.apple.") }

func nameOfExe(exe string) string {
	if _, n := outerBundle(exe); n != "" {
		return n
	}
	return filepath.Base(exe)
}

func (a UninstallApp) valid() error {
	if !filepath.IsAbs(a.BundlePath) || filepath.Clean(a.BundlePath) != a.BundlePath {
		return fmt.Errorf("memory: %q is not an absolute clean bundle path", a.BundlePath)
	}
	for _, p := range a.Parts {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p {
			return fmt.Errorf("memory: %q is not an absolute clean folder", p)
		}
	}
	return nil
}

func (a UninstallApp) protected(id string) bool {
	return a.Protected != nil && id != "" && a.Protected(id)
}

// neverReason says why the bundle id may never be quit by this flow, or "".
func (a UninstallApp) neverReason(id string) string {
	switch {
	case id == "":
		return ""
	case onNeverList(id):
		return "it is part of the system or of Preen"
	case appleID(id):
		return "it is an Apple app"
	case a.protected(id):
		return "it is a protected app: quit it yourself"
	}
	return ""
}

// members lists the processes of the set, with no rule applied but the three
// that put a process in it. Only the app's own program, the lowest pid in
// Contents/MacOS of the bundle, and the apps that live in
// Contents/Library/LoginItems or in a part are applications; every other
// process, helper apps under Contents/Frameworks and other programs of
// Contents/MacOS included, is "other" and ends with its app.
func (a UninstallApp) members(procs []Process) []SetMember {
	ids := map[string]string{}
	idOf := func(path string) string {
		v, ok := ids[path]
		if !ok {
			v = bundleID(path)
			ids[path] = v
		}
		return v
	}
	owners := map[string]bool{}
	for _, o := range a.Owners {
		owners[strings.ToLower(o)] = true
	}
	if a.BundleID != "" {
		owners[strings.ToLower(a.BundleID)] = true
	}
	var out []SetMember
	var mains []int // positions in out of the programs of Contents/MacOS
	for _, p := range procs {
		matched := ""
		switch {
		case insideBundle(p.Exe, a.BundlePath):
			matched = MatchBundle
		default:
			for _, part := range a.Parts {
				if insideBundle(p.Exe, part) {
					matched = MatchPart
					break
				}
			}
		}
		bp, name := outerBundle(p.Exe)
		if matched == "" && bp != "" {
			if id := idOf(bp); id != "" && owners[strings.ToLower(id)] {
				matched = MatchOwner
			}
		}
		if matched == "" {
			continue
		}
		m := SetMember{PID: p.PID, Start: p.Start, Exe: p.Exe, UID: p.UID, Matched: matched, Kind: MemberOther}
		if name == "" {
			name = filepath.Base(p.Exe)
		}
		m.Name = name
		m.BundlePath = bp
		if bp != "" {
			m.BundleID = idOf(bp)
		}
		if own, ok := ownBundle(p.Exe); ok {
			m.BundlePath, m.BundleID = own, idOf(own)
			m.Name = nameOfExe(p.Exe)
			switch {
			case strings.EqualFold(own, a.BundlePath):
				mains = append(mains, len(out))
			case insideBundle(own, a.BundlePath):
				// Inside the bundle only the apps of Contents/Library/LoginItems
				// are asked, and this is decided before the parts are looked
				// at: a part may be the bundle itself or a folder above it.
				if insideBundle(own, a.BundlePath+"/Contents/Library/LoginItems") {
					m.Kind = MemberApplication
				}
			case a.inParts(own):
				m.Kind = MemberApplication
			}
		}
		out = append(out, m)
	}
	if len(mains) > 0 {
		low := mains[0]
		for _, i := range mains[1:] {
			if out[i].PID < out[low].PID {
				low = i
			}
		}
		out[low].Main, out[low].Kind = true, MemberApplication
	}
	sort.SliceStable(out, func(i, j int) bool {
		rank := func(m SetMember) int {
			switch {
			case m.Main:
				return 0
			case m.Kind == MemberApplication:
				return 1
			}
			return 2
		}
		if rank(out[i]) != rank(out[j]) {
			return rank(out[i]) < rank(out[j])
		}
		return out[i].PID < out[j].PID
	})
	return out
}

func (a UninstallApp) inParts(p string) bool {
	for _, part := range a.Parts {
		if insideBundle(p, part) {
			return true
		}
	}
	return false
}

// askable says whether procs can be asked about the id: letters, digits, dots,
// hyphens and underscores, with at least one dot and none at an end.
func askable(id string) bool {
	if !strings.Contains(id, ".") || strings.HasPrefix(id, ".") || strings.HasSuffix(id, ".") {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// dirs and ownerIDs are what the system-wide list is asked about.
func (a UninstallApp) dirs() []string { return append([]string{a.BundlePath}, a.Parts...) }

// ownerIDs are the ids the system-wide list is asked about. The list matches
// bundle ids of the form of a reverse domain name; a nested id of another form
// (a framework's plain name) cannot be asked there, and is still matched by
// the process list of this package.
func (a UninstallApp) ownerIDs() []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range append([]string{a.BundleID}, a.Owners...) {
		if id != "" && askable(id) && !seen[strings.ToLower(id)] {
			seen[strings.ToLower(id)] = true
			out = append(out, id)
		}
	}
	return out
}

// seenBySystem asks the system-wide list of processes, which has every user's,
// for the set, by the same reads as the checks of the executor
// (procs.Snap.Members). It returns the members that the process list of this
// package did not have: another user's, or one that could not be read in full.
// An error, including that some process could not be read while nothing was
// seen, means that it is not known whether the app runs.
func (a UninstallApp) seenBySystem(me uint32, have []SetMember) ([]SetMember, error) {
	snap, err := procSnapshot()
	if err != nil {
		return nil, err
	}
	pm, err := snap.Seen(a.dirs(), a.ownerIDs())
	if err != nil {
		return nil, err
	}
	known := map[int]bool{}
	var seen []int
	for _, m := range have {
		known[m.PID] = true
		seen = append(seen, m.PID)
	}
	var extra []SetMember
	for _, m := range pm {
		seen = append(seen, m.PID)
		if !known[m.PID] {
			extra = append(extra, SetMember{PID: m.PID, Exe: m.Exe, Name: m.Name, Kind: MemberOther, Matched: MatchProcs})
		}
	}
	// A job's program whose path the person cannot read is still that job's
	// program when the process table knows its owner and launchd names its pid.
	for _, u := range snap.Unseen {
		if a.rootPassUnseen(u, me) {
			seen = append(seen, u.PID)
		}
	}
	// A process whose program could not be read counts only when it could be
	// the app (procs.Snap.CouldBelong): it is another person's, or the
	// process table does not answer for it, or it has the name of a program of
	// the bundle, or it is a child of something of the set.
	maybe := snap.CouldBelong(me, seen, a.programNames(), len(a.Programs) == 0)
	// The program of a job that the root engine stops is not unknown: launchd
	// names its pid and the process table its owner.
	kept := maybe[:0:0]
	for _, u := range maybe {
		if a.rootPassUnseen(u, me) {
			continue
		}
		kept = append(kept, u)
	}
	if maybe = kept; len(maybe) > 0 {
		return extra, fmt.Errorf("%w: %d process(es) could not be read and could belong to the app", procs.ErrIncomplete, len(maybe))
	}
	return extra, nil
}

// programNames are the names that a process whose path cannot be read is
// compared with: the programs of the bundle, the app's name and the name of the
// bundle's folder.
func (a UninstallApp) programNames() []string {
	out := append([]string(nil), a.Programs...)
	out = append(out, a.Name, strings.TrimSuffix(filepath.Base(a.BundlePath), ".app"))
	return out
}

// RunningSet works out, from one fresh process snapshot, what runs of the app
// and whether every part of it may be quit. It reads only. A refusal is not an
// error: it is in the result. An error means the set could not be worked out,
// or that it is not known whether the app runs (a process that could not be
// read, with nothing seen).
//
// Never quit, each a refusal: the system's own and Preen's apps, an Apple app,
// a protected app, an app whose id cannot be read, the engine, its ancestors
// and any bundle that holds one of their programs, a chain of ancestors that
// cannot be read in full, an engine that runs as root, a process of another
// user, the app's own program when it is background-only or unknown to the
// system, and a process that does not belong with a running app. A nested app
// or a program in Contents/MacOS that is not an application is listed as
// "other" while the app runs, and is looked for again by StillRunning.
func RunningSet(ctx context.Context, app UninstallApp) (QuitSet, error) {
	if err := app.valid(); err != nil {
		return QuitSet{}, err
	}
	if err := ctx.Err(); err != nil {
		return QuitSet{}, err
	}
	me, err := selfIdentity()
	if err != nil {
		return QuitSet{}, err
	}
	procs, unread, err := listProcesses()
	if err != nil {
		return QuitSet{}, err
	}
	mine := app.members(procs)
	extra, err := app.seenBySystem(me.UID, mine)
	if err != nil {
		return QuitSet{}, err
	}
	// The programs of the jobs that the root engine stops are not the person's to
	// quit and do not refuse the app.
	mine, passedMine := app.splitRoot(mine, me.UID)
	extra, passedExtra := app.splitRoot(extra, me.UID)
	members, ref := app.classify(me, mine)
	if ref == nil && len(extra) > 0 {
		ref = &Refusal{Reason: UninstallRefused, PID: extra[0].PID, Name: extra[0].Name,
			Detail: extra[0].Name + " runs as another user, or could not be read in full"}
	}
	members = append(members, extra...)
	return QuitSet{Members: members, Refusal: ref, Unread: unread, RootStopped: append(passedMine, passedExtra...)}, nil
}

// classify applies every never rule to the app and to the members, and decides
// which members are asked to quit. A nested app that is background-only or not
// known to the system is demoted to "other" while an application runs.
func (a UninstallApp) classify(me self, in []SetMember) ([]SetMember, *Refusal) {
	members := append([]SetMember(nil), in...)
	refuse := func(reason, detail string, m *SetMember) *Refusal {
		r := &Refusal{Reason: reason, Detail: detail}
		if m != nil {
			r.PID, r.Name = m.PID, m.Name
		}
		return r
	}
	if me.EUID == 0 || me.UID == 0 {
		return members, refuse(UninstallRefused, "Preen runs as root, and a quit is never made from root", nil)
	}
	if me.AncestorsUnreadable {
		return members, refuse(UninstallRefused, "unknown: the programs above Preen could not be read in full", nil)
	}
	if a.BundleID == "" {
		return members, refuse(UninstallRefused, "unknown: the id of the app could not be read, so it cannot be checked against the never rules", nil)
	}
	if why := a.neverReason(a.BundleID); why != "" {
		return members, refuse(UninstallRefused, why, nil)
	}
	for _, o := range a.Owners {
		if why := a.neverReason(o); why != "" {
			return members, refuse(UninstallRefused, why, nil)
		}
	}
	if me.holdsOwnExe(a.BundlePath) {
		return members, refuse(UninstallThisSession, "it holds the program that runs Preen: quit it yourself and run the uninstall from somewhere else", nil)
	}
	for i := range members {
		m := &members[i]
		if me.ownPID(m.PID) {
			return members, refuse(UninstallThisSession, m.Name+" is the program that runs Preen, or sits above it: quit it yourself and run the uninstall from somewhere else", m)
		}
		if m.BundlePath != "" && me.holdsOwnExe(m.BundlePath) {
			return members, refuse(UninstallThisSession, m.Name+" holds the program that runs Preen: quit it yourself and run the uninstall from somewhere else", m)
		}
		if m.UID != me.UID {
			return members, refuse(UninstallRefused, m.Name+" runs as another user", m)
		}
		if why := a.neverReason(m.BundleID); why != "" && !strings.EqualFold(m.BundleID, a.BundleID) {
			return members, refuse(UninstallRefused, m.Name+": "+why, m)
		}
		if m.Kind != MemberApplication {
			continue
		}
		m.Policy = appPolicy(m.PID)
		known := m.Policy == policyRegular || m.Policy == policyAccessory
		switch {
		case known && m.BundleID == "":
			return members, refuse(UninstallRefused, "unknown: the id of "+m.Name+" could not be read", m)
		case known:
		case m.Main && m.Policy == policyBackground:
			return members, refuse(UninstallRefused, m.Name+" is a background-only program: Preen sends it nothing", m)
		case m.Main:
			return members, refuse(UninstallRefused, "unknown: the system does not know "+m.Name+" as an application", m)
		default:
			// A nested app that is not an application of the system (a plug-in
			// host, say) ends with its app and is never asked.
			m.Kind = MemberOther
		}
	}
	appRuns := false
	for _, m := range members {
		if m.Kind == MemberApplication {
			appRuns = true
		}
	}
	for i := range members {
		m := &members[i]
		if m.Kind == MemberOther && (m.Matched == MatchOwner || !appRuns) {
			return members, refuse(UninstallRefused, m.Name+" is running and is not an application of this app: Preen sends no request to it", m)
		}
	}
	return members, nil
}

// StillRunning takes a fresh process snapshot, and a fresh system-wide one, and
// lists what of the app runs, whatever the rules say about quitting it. It is
// the re-check of design 4.3 step 7, for the executor to call. An error means it
// could not be told, including that some process could not be read while
// nothing was seen, and the caller must treat the app as running.
func StillRunning(ctx context.Context, app UninstallApp) ([]SetMember, error) {
	if err := app.valid(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	me, err := selfIdentity()
	if err != nil {
		return nil, err
	}
	procs, _, err := listProcesses()
	if err != nil {
		return nil, err
	}
	mine := app.members(procs)
	extra, err := app.seenBySystem(me.UID, mine)
	if err != nil {
		mine, _ = app.splitRoot(mine, me.UID)
		return mine, err
	}
	// Exactly the programs of the jobs that the root engine stops are left out.
	mine, _ = app.splitRoot(mine, me.UID)
	extra, _ = app.splitRoot(extra, me.UID)
	return append(mine, extra...), nil
}

// WaitClear looks every 200 milliseconds, for up to 5 seconds, until nothing
// of the app runs, and returns what still runs at the end. It stops early when
// the context ends.
func WaitClear(ctx context.Context, app UninstallApp) ([]SetMember, error) {
	deadline := time.Now().Add(recheckWait)
	for {
		left, err := StillRunning(ctx, app)
		if err != nil || len(left) == 0 {
			return left, err
		}
		rest := time.Until(deadline)
		if rest <= 0 {
			return left, nil
		}
		d := recheckEvery
		if rest < d {
			d = rest
		}
		t := time.NewTimer(d)
		select {
		case <-ctx.Done():
			t.Stop()
			return left, ctx.Err()
		case <-t.C:
		}
	}
}

// UninstallOptions tune one quit.
type UninstallOptions struct {
	// Accept is asked about each application of the fresh set before it is
	// asked to quit. A false answer skips the whole quit with the reason
	// "changed" and the words it gives. A nil Accept accepts every one.
	Accept func(m SetMember) (ok bool, why string)
}

// UninstallResult is what became of the quit of one app.
type UninstallResult struct {
	// State is gone (nothing ran), quit (every application asked ended),
	// still-running, refused or failed.
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
	Name   string `json:"name"`
	// Applications has one result per application asked, in the order asked.
	Applications []Result `json:"applications,omitempty"`
	// Remaining are the members of the set that run after the waits.
	Remaining []SetMember `json:"remaining,omitempty"`
	// MainRunning is true when the app's own program was asked and its own
	// result is still-running. ForceOK is true when a force can follow: the
	// program is a regular app, so the row of the Memory module accepts it, and
	// it has been marked in the force table of Quit.
	MainRunning bool `json:"main_running"`
	ForceOK     bool `json:"force_ok"`
	// NestedSkipped is true when nested apps were not asked because the app's
	// own program stayed running.
	NestedSkipped bool `json:"nested_skipped,omitempty"`
}

// QuitForUninstall asks every application of the app's running set to quit,
// the app's own program first, then each nested application, each with the
// request and the identity check of Quit and a line "asked" before and an
// outcome line after. The set is worked out afresh, every never rule is
// applied again, and nothing is asked of anything on a refusal. Nothing
// is ever sent to a process that is not an application. A main program that
// stays running is entered in the force table, so that Quit with force works
// on a row of the same process for the next two minutes.
//
// An error wrapping ErrLog means a line could not be written; nothing more is
// asked after it.
func QuitForUninstall(ctx context.Context, l Logger, app UninstallApp, opt UninstallOptions) (UninstallResult, error) {
	if l == nil {
		return UninstallResult{}, errors.New("memory: no log to write to")
	}
	res := UninstallResult{Name: app.Name}
	set, err := RunningSet(ctx, app)
	if err != nil {
		return res, err
	}
	if set.Refusal != nil {
		res.State, res.Reason, res.Detail = StateRefused, set.Refusal.Reason, set.Refusal.Detail
		return res, nil
	}
	if len(set.Members) == 0 {
		res.State, res.Detail = StateGone, "nothing of the app was running"
		return res, nil
	}
	apps := set.Applications()
	if opt.Accept != nil {
		for _, m := range apps {
			if ok, why := opt.Accept(m); !ok {
				res.State, res.Reason, res.Detail = StateRefused, ReasonChanged, why
				return res, nil
			}
		}
	}
	if len(apps) == 0 {
		// Only processes that end with their app, and no app: not reached,
		// since the rules refuse it; fail closed all the same.
		res.State, res.Reason, res.Detail = StateRefused, UninstallRefused, "no application of the app runs"
		return res, nil
	}

	var mainM *SetMember
	for i := range apps {
		if apps[i].Main {
			mainM = &apps[i]
		}
	}
	var mainRes *Result
	for _, m := range apps {
		if !m.Main && mainRes != nil && mainRes.State != StateQuit && mainRes.State != StateGone {
			// The app's own program is still open, perhaps asking to save:
			// nothing nested is asked to quit while it stays.
			res.NestedSkipped = true
			continue
		}
		r, lerr := askMember(ctx, l, m)
		res.Applications = append(res.Applications, r)
		if m.Main {
			rc := r
			mainRes = &rc
		}
		if lerr != nil {
			res.State, res.Reason, res.Detail = StateFailed, ReasonLogFailed, r.Detail
			return res, lerr
		}
		if err := ctx.Err(); err != nil {
			res.State, res.Reason = StateFailed, ReasonCancelled
			res.Detail = "the run was stopped while the apps were being asked"
			return res, nil
		}
	}

	left, err := StillRunning(context.WithoutCancel(ctx), app)
	if err != nil {
		res.State, res.Reason, res.Detail = StateFailed, ReasonUnverified, "what runs could not be read afterwards: "+err.Error()
		return res, nil
	}
	res.Remaining = left
	if mainM != nil && mainRes != nil {
		key := forceKey{row: lockOf(app.BundlePath), pid: mainM.PID, start: mainM.Start.UnixNano()}
		switch mainRes.State {
		case StateStillRunning:
			res.MainRunning = true
			res.ForceOK = mainM.Policy == policyRegular
			if res.ForceOK {
				markStayed(key)
			}
		case StateQuit, StateGone:
			clearStayed(key)
		}
	}
	if len(left) == 0 {
		res.State = StateQuit
		return res, nil
	}
	res.State = StateStillRunning
	res.Detail = "the app is still running; it may be asking to save"
	return res, nil
}

func lockOf(bundlePath string) string { return strings.ToLower(bundlePath) }

// askMember asks one application of the set to quit, the way Quit does. The
// error is set only when a log line could not be written.
func askMember(ctx context.Context, l Logger, m SetMember) (Result, error) {
	res := Result{Name: m.Name, BundleID: m.BundleID, PID: m.PID}
	fail := func(state, reason, detail string) (Result, error) {
		res.State, res.Reason, res.Detail = state, reason, detail
		return finishLine(l, res)
	}
	lk := lockOf(m.BundlePath)
	quitMu.Lock()
	if inflight[lk] {
		quitMu.Unlock()
		return fail(StateRefused, ReasonBusy, "another quit of this app is under way")
	}
	inflight[lk] = true
	quitMu.Unlock()
	defer func() {
		quitMu.Lock()
		delete(inflight, lk)
		quitMu.Unlock()
	}()

	cur, ok, err := inspectPID(m.PID)
	switch {
	case err != nil:
		return fail(StateRefused, ReasonChanged, fmt.Sprintf("process %d cannot be checked: %v", m.PID, err))
	case !ok:
		res.State, res.Reason, res.Detail = StateGone, ReasonAlreadyGone, "the app had ended before it was asked"
		return finishLine(l, res)
	case !cur.Start.Equal(m.Start):
		return fail(StateRefused, ReasonChanged, fmt.Sprintf("process %d started at another time", m.PID))
	case filepath.Clean(cur.Exe) != filepath.Clean(m.Exe):
		return fail(StateRefused, ReasonChanged, fmt.Sprintf("process %d runs another program", m.PID))
	case cur.UID != m.UID:
		return fail(StateRefused, ReasonChanged, fmt.Sprintf("process %d belongs to another user", m.PID))
	}
	if err := ctx.Err(); err != nil {
		return fail(StateFailed, ReasonCancelled, "stopped before the request")
	}

	asked := Record(Result{Name: m.Name, BundleID: m.BundleID, PID: m.PID, State: string(records.QuitAsked)})
	if err := l.AppendQuit(asked); err != nil {
		res.State, res.Reason = StateFailed, ReasonLogFailed
		res.Detail = "the operations log could not be written, so nothing was asked of the app: " + err.Error()
		return res, fmt.Errorf("%w: %v", ErrLog, err)
	}
	sent, err := requestQuit(QuitTarget{PID: m.PID, BundlePath: m.BundlePath, Exe: cur.Exe, Start: cur.Start}, false)
	switch {
	case errors.Is(err, ErrNotSame):
		res.State, res.Reason, res.Detail = StateRefused, ReasonChanged, "the system's application is not the process that was checked"
		return finishLine(l, res)
	case err != nil:
		res.State, res.Reason, res.Detail = StateFailed, ReasonRequestError, err.Error()
		return finishLine(l, res)
	case !sent:
		if c2, ok2, ierr := inspectPID(m.PID); ierr == nil && (!ok2 || !c2.Start.Equal(m.Start)) {
			res.State, res.Reason, res.Detail = StateGone, ReasonAlreadyGone, "the app had ended before it was asked"
			return finishLine(l, res)
		}
		res.State, res.Reason, res.Detail = StateFailed, ReasonNotSent, "the system did not take the request"
		return finishLine(l, res)
	}
	ref := ProcRef{PID: m.PID, Start: m.Start, Exe: m.Exe, UID: m.UID}
	gone, cancelled, lastErr := waitGone(ctx, ref, quitWait)
	if cancelled && !gone {
		gone = isGone(ref)
	}
	switch {
	case gone:
		res.State = StateQuit
	case cancelled:
		res.State, res.Reason = StateFailed, ReasonCancelled
		res.Detail = "the request was sent; the app may still be quitting"
	case lastErr != nil:
		res.State, res.Reason = StateFailed, ReasonUnverified
		res.Detail = "the request was sent, but the app could not be checked afterwards: " + lastErr.Error()
	default:
		res.State = StateStillRunning
		res.Detail = "the app is still running; it may be asking to save"
	}
	return finishLine(l, res)
}

// finishLine writes the outcome line of a result, as Quit does for every
// result it gives.
func finishLine(l Logger, r Result) (Result, error) {
	if err := WriteLog(l, r); err != nil {
		note := "the operations log could not be written: " + err.Error()
		if r.Detail != "" {
			r.Detail += "; " + note
		} else {
			r.Detail = note
		}
		return r, fmt.Errorf("%w: %v", ErrLog, err)
	}
	return r, nil
}
