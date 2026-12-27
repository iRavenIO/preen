//go:build preentest

package root

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/unix"

	"github.com/iRavenIO/preen/core/codesig"
	"github.com/iRavenIO/preen/core/paths"
)

var (
	seamMu       sync.Mutex
	euidStub     = uint32(501)
	ruidStub     = uint32(501)
	sudoStub     *string
	personStub   func(uid uint32) (UserEntry, error)
	groupsStub   func(uid uint32) ([]uint32, error)
	volStub      func(role string, dev uint64) uint64
	giveStub     func(efd int, uid, gid uint32) (int, error)
	giveIDs      map[fileKey]stamp // the survey of the last giveToPerson
	beforeStub   func()
	bootStub     func(ctx context.Context, label string) (int, string, error)
	agentStub    func(ctx context.Context, uid uint32, label string) (int, string, error)
	signerStub   bundleSignerAPI
	fdaStub      bool
	loadedStub   func(ctx context.Context, label string) (bool, string, error)
	procStub     func() ([]string, int, error)
	rootProcStub func() []string
	formStub     func(args []string) (int, string, error)
	loadHook     func()
	ownerStub    *uint32
	folderStub   func(folder string) uint32
	flagStub     func(args []string) string
	progStub     func(path string) uint32
	treeSelf     = 4242
	treeParent   = map[int]int{4242: 4000, 4000: 1}
	exeStub      *string
	statHook     func(name string)
	openHook     func(name string)
	movedHook    func(name string)
	renameHook   func()
	stepHook     func(stage string)
	stageOwner   *uint32
	adminStub    func(uid uint32) (bool, error)
	homeStub     *string

	auditUserMode int
	auditUserStub uint32
	sudoUserMode  int
	sudoUserStub  string
)

// The modes of the stand-ins for the audit user id and SUDO_USER: follow what
// the rest of the test set, answer a value, or answer that there is none.
const (
	modeFollow = iota
	modeSet
	modeUnset
)

func beforeRename() {
	seamMu.Lock()
	f := renameHook
	seamMu.Unlock()
	if f != nil {
		f()
	}
}

func restoreStep(stage string) {
	seamMu.Lock()
	f := stepHook
	seamMu.Unlock()
	if f != nil {
		f(stage)
	}
}

// stagingOwner is the user the staging folders must belong to: the user that
// runs the test, unless a test sets another.
func stagingOwner() uint32 {
	seamMu.Lock()
	defer seamMu.Unlock()
	if stageOwner == nil {
		return uint32(os.Getuid())
	}
	return *stageOwner
}

// In a test build none of the real answers is ever asked for. With no stub
// set, the engine is not root, nobody is named by sudo, the user database
// knows nobody, nothing can be given away and launchctl cannot be reached, so
// every caller fails closed.

func effectiveUID() uint32 {
	seamMu.Lock()
	defer seamMu.Unlock()
	return euidStub
}

func realUID() uint32 {
	seamMu.Lock()
	defer seamMu.Unlock()
	return ruidStub
}

func sudoUID() (string, bool) {
	seamMu.Lock()
	defer seamMu.Unlock()
	if sudoStub == nil {
		return "", false
	}
	return *sudoStub, true
}

// sudoUser is SUDO_USER: the name the test set, or, when none was set, the
// account name asked about (so that a test that does not care passes).
func sudoUser(account string) (string, bool) {
	seamMu.Lock()
	defer seamMu.Unlock()
	switch sudoUserMode {
	case modeSet:
		return sudoUserStub, true
	case modeUnset:
		return "", false
	}
	return account, true
}

// auditUID is the audit user id: the one the test set, or, when none was set,
// the user id SUDO_UID names (so that a test that does not care passes).
func auditUID() (uint32, error) {
	seamMu.Lock()
	defer seamMu.Unlock()
	switch auditUserMode {
	case modeSet:
		return auditUserStub, nil
	case modeUnset:
		return 0, errors.New("the audit user id is not set")
	}
	if sudoStub == nil {
		return 0, errors.New("the audit user id is not set")
	}
	n, err := strconv.ParseUint(*sudoStub, 10, 32)
	if err != nil {
		return 0, errors.New("the audit user id is not set")
	}
	return uint32(n), nil
}

func lookupPerson(uid uint32) (UserEntry, error) {
	seamMu.Lock()
	f := personStub
	seamMu.Unlock()
	if f == nil {
		return UserEntry{}, errors.New("root: no user database in a test build")
	}
	return f(uid)
}

func lookupGroups(uid uint32) ([]uint32, error) {
	seamMu.Lock()
	f := groupsStub
	seamMu.Unlock()
	if f == nil {
		return nil, errors.New("root: no group database in a test build")
	}
	return f(uid)
}

// SetGroupsForTest sets the group database: the group ids of a user id.
func SetGroupsForTest(f func(uid uint32) ([]uint32, error)) (restore func()) {
	seamMu.Lock()
	prev := groupsStub
	groupsStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); groupsStub = prev; seamMu.Unlock() }
}

func volumeID(role string, st *unix.Stat_t) uint64 {
	seamMu.Lock()
	f := volStub
	seamMu.Unlock()
	dev := uint64(uint32(st.Dev))
	if f == nil {
		return dev
	}
	return f(role, dev)
}

func giveToPerson(efd int, uid, gid uint32, ids map[fileKey]stamp) (int, error) {
	seamMu.Lock()
	f := giveStub
	giveIDs = ids
	seamMu.Unlock()
	if f == nil {
		return 0, errors.New("root: nothing can be given away in a test build")
	}
	return f(efd, uid, gid)
}

func beforeMove() {
	seamMu.Lock()
	f := beforeStub
	seamMu.Unlock()
	if f != nil {
		f()
	}
}

func callHook(h *func(string), name string) {
	seamMu.Lock()
	f := *h
	seamMu.Unlock()
	if f != nil {
		f(name)
	}
}

func afterEntryStat(name string) { callHook(&statHook, name) }

func afterEntryOpen(name string) { callHook(&openHook, name) }

func afterItemMoved(name string) { callHook(&movedHook, name) }

func runningExes() ([]string, int, error) {
	seamMu.Lock()
	f := procStub
	seamMu.Unlock()
	if f == nil {
		return nil, 0, errors.New("root: no process list in a test build")
	}
	return f()
}

func rootRunningExes() []string {
	seamMu.Lock()
	f := rootProcStub
	seamMu.Unlock()
	if f == nil {
		return nil
	}
	return f()
}

// SetEntryUIDForTest makes the mover see an entry owned by the user `from` as
// owned by the user `to`, in every look at an owner: the owners an entry expects,
// the survey, the hand-over. A test in another package uses it to let a fixture
// file that the test user owns count as root's (to is 0). The returned function
// puts the previous reading back. It exists only in a test build.
func SetEntryUIDForTest(from, to uint32) (restore func()) {
	seamMu.Lock()
	prev := entryUID
	entryUID = func(st *unix.Stat_t) uint32 {
		if st.Uid == from {
			return to
		}
		return prev(st)
	}
	seamMu.Unlock()
	return func() { seamMu.Lock(); entryUID = prev; seamMu.Unlock() }
}

// SetChownForTest lets every change of owner that the mover makes, the one back
// to root when a Restore builds the item and the hand-over to the person, go to
// the owner that `as` names instead of the one asked for. A test that runs as an
// ordinary user maps root (0, 0) to its own user and group, and so completes a
// real Restore of a root record on the fake system root. It exists only in a test
// build. The returned function puts the previous functions back.
func SetChownForTest(as func(uid, gid uint32) (uint32, uint32)) (restore func()) {
	seamMu.Lock()
	prevFd, prevLink := chownFd, chownLinkAt
	chownFd = func(fd int, uid, gid uint32) error {
		u, g := as(uid, gid)
		return prevFd(fd, u, g)
	}
	chownLinkAt = func(dir int, name string, uid, gid uint32) error {
		u, g := as(uid, gid)
		return prevLink(dir, name, u, g)
	}
	seamMu.Unlock()
	return func() { seamMu.Lock(); chownFd, chownLinkAt = prevFd, prevLink; seamMu.Unlock() }
}

// SetRootProcessesForTest sets the executables of the processes that run as
// root.
func SetRootProcessesForTest(f func() []string) (restore func()) {
	seamMu.Lock()
	prev := rootProcStub
	rootProcStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); rootProcStub = prev; seamMu.Unlock() }
}

func launchctlBootout(ctx context.Context, _ caller, label string) (int, string, error) {
	seamMu.Lock()
	f := bootStub
	seamMu.Unlock()
	if f == nil {
		return -1, "", errors.New("root: launchctl cannot be run in a test build")
	}
	return f(ctx, label)
}

// launchctlBootoutAgent never starts a program in a test build; the argument
// list is built and vetted all the same, so a test sees the one form.
func launchctlBootoutAgent(ctx context.Context, c caller, p Person, label string) (int, string, error) {
	if !p.Valid() {
		return -1, "", ErrNoPerson
	}
	uid := p.UID()
	args, err := bootoutAgentArgs(uid, label)
	if err != nil {
		return -1, "", err
	}
	if err := vetAgentArgs(c, uid, args); err != nil {
		return -1, "", err
	}
	seamMu.Lock()
	f := agentStub
	seamMu.Unlock()
	if f == nil {
		return -1, "", errors.New("root: launchctl cannot be run in a test build")
	}
	return f(ctx, uid, label)
}

func launchctlLoaded(ctx context.Context, _ caller, label string) (bool, string, error) {
	seamMu.Lock()
	f := loadedStub
	seamMu.Unlock()
	if f == nil {
		return false, "", errors.New("root: launchctl cannot be asked in a test build")
	}
	return f(ctx, label)
}

// SetEffectiveUIDForTest sets the user the engine runs as; 0 is root. It
// exists only in test builds. The returned function puts the previous one
// back. The default is 501.
func SetEffectiveUIDForTest(uid uint32) (restore func()) {
	seamMu.Lock()
	prev := euidStub
	euidStub = uid
	seamMu.Unlock()
	return func() { seamMu.Lock(); euidStub = prev; seamMu.Unlock() }
}

// SetRealUIDForTest sets the user that started the engine, which a dry run
// without root acts for. The default is 501.
func SetRealUIDForTest(uid uint32) (restore func()) {
	seamMu.Lock()
	prev := ruidStub
	ruidStub = uid
	seamMu.Unlock()
	return func() { seamMu.Lock(); ruidStub = prev; seamMu.Unlock() }
}

// SetSudoUIDForTest sets the text of SUDO_UID. With set false the variable is
// absent.
func SetSudoUIDForTest(value string, set bool) (restore func()) {
	seamMu.Lock()
	prev := sudoStub
	if set {
		v := value
		sudoStub = &v
	} else {
		sudoStub = nil
	}
	seamMu.Unlock()
	return func() { seamMu.Lock(); sudoStub = prev; seamMu.Unlock() }
}

// SetAuditUIDForTest sets the audit user id of the process. With set false the
// id is not set (a refusal). Without a call the id is the one SUDO_UID names.
func SetAuditUIDForTest(uid uint32, set bool) (restore func()) {
	seamMu.Lock()
	pm, pv := auditUserMode, auditUserStub
	auditUserMode, auditUserStub = modeSet, uid
	if !set {
		auditUserMode = modeUnset
	}
	seamMu.Unlock()
	return func() { seamMu.Lock(); auditUserMode, auditUserStub = pm, pv; seamMu.Unlock() }
}

// SetSudoUserForTest sets the text of SUDO_USER. With set false the variable is
// absent. Without a call it is the account name of the user database.
func SetSudoUserForTest(name string, set bool) (restore func()) {
	seamMu.Lock()
	pm, pv := sudoUserMode, sudoUserStub
	sudoUserMode, sudoUserStub = modeSet, name
	if !set {
		sudoUserMode = modeUnset
	}
	seamMu.Unlock()
	return func() { seamMu.Lock(); sudoUserMode, sudoUserStub = pm, pv; seamMu.Unlock() }
}

// SetPersonLookupForTest sets the user database lookup.
func SetPersonLookupForTest(f func(uid uint32) (UserEntry, error)) (restore func()) {
	seamMu.Lock()
	prev := personStub
	personStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); personStub = prev; seamMu.Unlock() }
}

// SetVolumeForTest changes the volume figure of the folder that holds an item
// (role "source") or of the person's Trash (role "trash"), so that a test can
// make them differ. It gets the real device number and returns the one to use.
func SetVolumeForTest(f func(role string, dev uint64) uint64) (restore func()) {
	seamMu.Lock()
	prev := volStub
	volStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); volStub = prev; seamMu.Unlock() }
}

// SetGiveForTest sets the step that hands a moved item over to the person. It
// gets the handle of the item, and returns how many entries it left.
func SetGiveForTest(f func(efd int, uid, gid uint32) (left int, err error)) (restore func()) {
	seamMu.Lock()
	prev := giveStub
	giveStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); giveStub = prev; seamMu.Unlock() }
}

// SetBeforeMoveForTest sets a function that runs after the checks of an item
// and before its identity is checked again for the move: the test changes the
// item there to see that the second check holds.
func SetBeforeMoveForTest(f func()) (restore func()) {
	seamMu.Lock()
	prev := beforeStub
	beforeStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); beforeStub = prev; seamMu.Unlock() }
}

// SetLaunchctlForTest sets the two launchctl steps: whether a service is
// loaded and the path of the plist it was loaded from, and stopping one (exit
// status, end of stderr, error). No test build ever runs launchctl.
func SetLaunchctlForTest(loaded func(ctx context.Context, label string) (bool, string, error),
	bootout func(ctx context.Context, label string) (exit int, tail string, err error)) (restore func()) {
	seamMu.Lock()
	pl, pb := loadedStub, bootStub
	loadedStub, bootStub = loaded, bootout
	seamMu.Unlock()
	return func() { seamMu.Lock(); loadedStub, bootStub = pl, pb; seamMu.Unlock() }
}

// SetAgentBootoutForTest sets what stopping an agent in the graphical domain
// does: it gets the user id and the label of the one form that was built.
func SetAgentBootoutForTest(f func(ctx context.Context, uid uint32, label string) (exit int, tail string, err error)) (restore func()) {
	seamMu.Lock()
	prev := agentStub
	agentStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); agentStub = prev; seamMu.Unlock() }
}

// SetProcessesForTest sets the list of the executables that every process of
// every user runs, and how many processes could not be inspected.
func SetProcessesForTest(f func() (exes []string, unreadable int, err error)) (restore func()) {
	seamMu.Lock()
	prev := procStub
	procStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); procStub = prev; seamMu.Unlock() }
}

// SetGiveHooksForTest sets the three moments of giving an item away: afterStat
// runs after a child's name was described and before it is opened, afterOpen
// after the child was opened and before it is given, and afterMoved after the
// item was renamed into the Trash (with its name there) and before it is
// given. A nil function is not called. The test changes names there, to see
// that what is given is what was opened.
func SetGiveHooksForTest(afterStat, afterOpen, afterMoved func(name string)) (restore func()) {
	seamMu.Lock()
	ps, po, pm := statHook, openHook, movedHook
	statHook, openHook, movedHook = afterStat, afterOpen, afterMoved
	seamMu.Unlock()
	return func() { seamMu.Lock(); statHook, openHook, movedHook = ps, po, pm; seamMu.Unlock() }
}

// launchctlForm never starts a program in a test build: the argument list is
// built and checked as in a release build and handed to the stub.
func launchctlForm(ctx context.Context, c caller, f daemonForm, label string) (runOutput, error) {
	return runForm(ctx, c, f, label, startStub)
}

func startStub(ctx context.Context, args []string) (runOutput, error) {
	seamMu.Lock()
	f := formStub
	seamMu.Unlock()
	if f == nil {
		return runOutput{}, errors.New("root: launchctl cannot be run in a test build")
	}
	exit, out, err := f(append([]string(nil), args...))
	if err != nil {
		return runOutput{}, err
	}
	o := runOutput{Exit: exit, Stdout: out, Stderr: "stderr text"}
	seamMu.Lock()
	fl := flagStub
	seamMu.Unlock()
	if fl != nil {
		flags := fl(args)
		o.TimedOut = strings.Contains(flags, "timeout")
		o.Canceled = strings.Contains(flags, "canceled")
		o.Incomplete = strings.Contains(flags, "incomplete")
		o.Cut = strings.Contains(flags, "cut")
	}
	return o, nil
}

func beforeLoad() {
	seamMu.Lock()
	f := loadHook
	seamMu.Unlock()
	if f != nil {
		f()
	}
}

// plistOwner is the user a launch daemon's plist must belong to. A test build
// is not root, so the files of a test belong to the user that runs it, unless
// a test sets another one.
func plistOwner() uint32 {
	seamMu.Lock()
	defer seamMu.Unlock()
	if ownerStub == nil {
		return uint32(os.Getuid())
	}
	return *ownerStub
}

// bundleSigner is the stand-in of a test build: the signer a test set, else one
// that reads nothing (every bundle is "unknown").
func bundleSigner() bundleSignerAPI {
	seamMu.Lock()
	defer seamMu.Unlock()
	if signerStub == nil {
		return noSigner{}
	}
	return signerStub
}

type noSigner struct{}

func (noSigner) Bundle(string) (codesig.Facts, error) {
	return codesig.Facts{Kind: codesig.Unknown}, nil
}
func (noSigner) VerifyBundle(string) (codesig.Facts, error) {
	return codesig.Facts{Kind: codesig.Unknown}, nil
}

// fullDiskAccess is what a test set; without a setting Preen has none.
func fullDiskAccess() bool {
	seamMu.Lock()
	defer seamMu.Unlock()
	return fdaStub
}

// SetBundleSignerForTest sets the signer of bundles. No test build ever reads a
// real signature.
func SetBundleSignerForTest(s interface {
	Bundle(path string) (codesig.Facts, error)
	VerifyBundle(path string) (codesig.Facts, error)
}) (restore func()) {
	seamMu.Lock()
	prev := signerStub
	signerStub = s
	seamMu.Unlock()
	return func() { seamMu.Lock(); signerStub = prev; seamMu.Unlock() }
}

// SetFullDiskAccessForTest says whether Preen has Full Disk Access.
func SetFullDiskAccessForTest(on bool) (restore func()) {
	seamMu.Lock()
	prev := fdaStub
	fdaStub = on
	seamMu.Unlock()
	return func() { seamMu.Lock(); fdaStub = prev; seamMu.Unlock() }
}

func selfExe() string {
	seamMu.Lock()
	defer seamMu.Unlock()
	if exeStub == nil {
		return "/opt/preen-test/preen"
	}
	return *exeStub
}

// SetFormForTest sets the answer of every run of a form of launchctl of the
// switch actions: the exit status, the text of stdout and an error. It sees the
// argument list that passed the check of the forms. No test build ever runs the
// real program.
func SetFormForTest(f func(args []string) (exit int, stdout string, err error)) (restore func()) {
	seamMu.Lock()
	prev := formStub
	formStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); formStub = prev; seamMu.Unlock() }
}

// SetBeforeLoadForTest sets a function that runs right before the plist of an
// enabled daemon is looked at again for the last time before it is loaded: the
// test changes the plist there to see that the second look holds.
func SetBeforeLoadForTest(f func()) (restore func()) {
	seamMu.Lock()
	prev := loadHook
	loadHook = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); loadHook = prev; seamMu.Unlock() }
}

// SetPlistOwnerForTest sets the user a launch daemon's plist must belong to. The
// default is the user that runs the test.
func SetPlistOwnerForTest(uid uint32) (restore func()) {
	seamMu.Lock()
	prev := ownerStub
	ownerStub = &uid
	seamMu.Unlock()
	return func() { seamMu.Lock(); ownerStub = prev; seamMu.Unlock() }
}

// SetSelfExeForTest sets the path of the engine's own executable, "" for one
// that cannot be told.
func SetSelfExeForTest(path string) (restore func()) {
	seamMu.Lock()
	prev := exeStub
	exeStub = &path
	seamMu.Unlock()
	return func() { seamMu.Lock(); exeStub = prev; seamMu.Unlock() }
}

func folderOwner(folder string) uint32 {
	seamMu.Lock()
	f := folderStub
	seamMu.Unlock()
	if f == nil {
		return uint32(os.Getuid())
	}
	return f(folder)
}

func programOwner(path string) uint32 {
	seamMu.Lock()
	f := progStub
	seamMu.Unlock()
	if f == nil {
		return uint32(os.Getuid())
	}
	return f(path)
}

func selfPID() int {
	seamMu.Lock()
	defer seamMu.Unlock()
	return treeSelf
}

func parentPID(pid int) (int, error) {
	seamMu.Lock()
	defer seamMu.Unlock()
	p, ok := treeParent[pid]
	if !ok {
		return 0, errors.New("root: no such process in the test tree")
	}
	return p, nil
}

// SetFolderOwnerForTest sets, for each of the folders /Library/LaunchDaemons and
// /Library, the user it must belong to. The default is the user that runs the
// test.
func SetFolderOwnerForTest(f func(folder string) uint32) (restore func()) {
	seamMu.Lock()
	prev := folderStub
	folderStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); folderStub = prev; seamMu.Unlock() }
}

// SetFormFlagsForTest sets, for each form that is run, the outcomes of the run
// besides its status: a text with any of the words timeout, canceled,
// incomplete and cut.
func SetFormFlagsForTest(f func(args []string) string) (restore func()) {
	seamMu.Lock()
	prev := flagStub
	flagStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); flagStub = prev; seamMu.Unlock() }
}

// SetProgramOwnerForTest sets, for the program of a daemon and for its folder
// (each by its path), the user it must belong to. The default is the user that
// runs the test.
func SetProgramOwnerForTest(f func(path string) uint32) (restore func()) {
	seamMu.Lock()
	prev := progStub
	progStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); progStub = prev; seamMu.Unlock() }
}

// SetProcessTreeForTest sets the engine's own process id and the parent of each
// process. A process that is not in the map has no readable parent.
func SetProcessTreeForTest(self int, parents map[int]int) (restore func()) {
	seamMu.Lock()
	ps, pp := treeSelf, treeParent
	treeSelf, treeParent = self, parents
	seamMu.Unlock()
	return func() { seamMu.Lock(); treeSelf, treeParent = ps, pp; seamMu.Unlock() }
}

// adminMember is the answer of the stand-in for the group database; with none
// set nobody is an administrator.
func adminMember(uid, _ uint32) (bool, error) {
	seamMu.Lock()
	f := adminStub
	seamMu.Unlock()
	if f == nil {
		return false, errors.New("root: no group database in a test build")
	}
	return f(uid)
}

// rootHome is root's home folder as the stand-in for the user database names
// it; with none set there is none.
func rootHome() (string, error) {
	seamMu.Lock()
	defer seamMu.Unlock()
	if homeStub == nil {
		return "", errors.New("root: no user database in a test build")
	}
	return *homeStub, nil
}

// SetAdminForTest sets the answer to "is this user in the admin group". With no
// function set nobody is, and the question is an error.
func SetAdminForTest(f func(uid uint32) (bool, error)) (restore func()) {
	seamMu.Lock()
	prev := adminStub
	adminStub = f
	seamMu.Unlock()
	return func() { seamMu.Lock(); adminStub = prev; seamMu.Unlock() }
}

// SetRootHomeForTest sets root's home folder as the user database gives it, as
// a logical path ("/var/root" in a release build); the folder is looked for
// below the fake system root.
func SetRootHomeForTest(home string) (restore func()) {
	seamMu.Lock()
	prev := homeStub
	homeStub = &home
	seamMu.Unlock()
	return func() { seamMu.Lock(); homeStub = prev; seamMu.Unlock() }
}

// NewPersonForTest makes a valid person without looking at the user database or
// at who owns the home folder, so that a test can have a second person (another
// user id) that the machine it runs on does not have. The home is a logical
// path; the folder is the one below the fake system root. It exists only in test
// builds.
func NewPersonForTest(uid, gid uint32, name, home string) (Person, error) {
	phys, err := paths.SystemPath(home)
	if err != nil {
		return Person{}, err
	}
	return Person{uid: uid, gid: gid, name: name, home: home, source: SourceSudo, phys: phys}, nil
}
