//go:build preentest

package root

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/paths"
	"gitlab.com/koushamad/preen/core/records"
)

// world is a fake machine: a fake system root with the four folders of
// /Library, a fake home with a Trash, the person the engine acts for, and
// launchctl behind stubs. Nothing here reaches the real machine.
type world struct {
	t    *testing.T
	sys  string
	eng  string // the engine's own home: where its log lives
	home string // the person's home folder, below the fake system root
	uid  uint32
	gid  uint32
	log  *testLog

	mu       sync.Mutex
	boots    []string
	loaded   map[string]bool
	bootExit int
	// linger is how many reads of the state, after a stop that launchd took,
	// still list the job: 0 drops it at once, -1 never drops it. lingerSeen
	// counts the reads of each job that is still listed.
	linger int
	// lingerOnFail also lets a stop that ended with a status take effect.
	lingerOnFail bool
	lingerSeen   map[string]int
	bootErr      error
	loadErr      error
	// printPath, when set, is the plist path the loaded check reports.
	printPath func(label string) string
	given     []string
	onBoot    func()
	// exes, unreadable and procErr are the process list of every user.
	exes       []string
	unreadable int
	procErr    error
}

// testLog keeps every line, and can refuse the lines of one state.
type testLog struct {
	mu      sync.Mutex
	lines   []records.RootRecord
	frees   []records.FreeRecord
	failOn  records.RootState
	failAny bool
}

func (l *testLog) AppendRoot(r records.RootRecord) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failAny || (l.failOn != "" && r.State == l.failOn) {
		return errors.New("disk full")
	}
	l.lines = append(l.lines, r)
	return nil
}

func (l *testLog) AppendFree(f records.FreeRecord) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.frees = append(l.frees, f)
	return nil
}

// states lists "action:state" of every root line.
func (l *testLog) states() string {
	var out []string
	for _, r := range l.lines {
		out = append(out, r.Action+":"+string(r.State))
	}
	return strings.Join(out, ",")
}

func newWorld(t *testing.T) *world {
	t.Helper()
	res := func() string {
		d, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	return newWorldAt(t, res(), res())
}

// newWorldAt is newWorld on folders that are given: a child process of a test
// works on the world of its parent.
func newWorldAt(t *testing.T, sys, eng string) *world {
	t.Helper()
	if os.Getuid() < minPersonUID {
		t.Skip("the tests need a user id of at least 501, as the person must have")
	}
	w := &world{t: t, sys: sys, eng: eng, uid: uint32(os.Getuid()), gid: uint32(os.Getgid()),
		log: &testLog{}, loaded: map[string]bool{}, lingerSeen: map[string]int{}}
	w.home = filepath.Join(w.sys, "Users", "person")
	// Tests may set the stubs of package apps; each world starts and ends
	// with the defaults.
	apps.SetLaunchServicesForTest(nil)
	apps.SetRunningIDsForTest(nil)
	apps.SetRunningIDsForUsersForTest(nil)
	apps.SetRunningIDsForEveryoneForTest(nil)
	t.Cleanup(func() {
		apps.SetLaunchServicesForTest(nil)
		apps.SetRunningIDsForTest(nil)
		apps.SetRunningIDsForUsersForTest(nil)
		apps.SetRunningIDsForEveryoneForTest(nil)
	})
	t.Cleanup(paths.SetSystemRootForTest(w.sys))
	t.Cleanup(paths.SetRootForTest(w.eng))
	for _, d := range []string{"Applications", "System/Applications", "Library/LaunchDaemons",
		"Library/LaunchAgents", "Library/PrivilegedHelperTools", "Library/Application Support", "Users/person"} {
		w.mkdir(filepath.Join(w.sys, d))
	}
	if err := os.Mkdir(filepath.Join(w.home, ".Trash"), 0o700); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	t.Cleanup(SetProcessesForTest(func() ([]string, int, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		return append([]string(nil), w.exes...), w.unreadable, w.procErr
	}))
	t.Cleanup(SetEffectiveUIDForTest(0))
	t.Cleanup(SetRealUIDForTest(w.uid))
	t.Cleanup(SetSudoUIDForTest(strconv.Itoa(int(w.uid)), true))
	t.Cleanup(SetPersonLookupForTest(func(uid uint32) (UserEntry, error) {
		return UserEntry{UID: uid, GID: w.gid, Home: personHome}, nil
	}))
	t.Cleanup(SetGiveForTest(func(efd int, uid, gid uint32) (int, error) {
		w.mu.Lock()
		w.given = append(w.given, fmt.Sprintf("%d %d", uid, gid))
		w.mu.Unlock()
		return 0, nil
	}))
	t.Cleanup(SetLaunchctlForTest(
		func(ctx context.Context, label string) (bool, string, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			path := w.lib("LaunchDaemons", label+".plist")
			if w.printPath != nil {
				path = w.printPath(label)
			}
			if n, ok := w.lingerSeen[label]; ok {
				n++
				w.lingerSeen[label] = n
				if w.linger > 0 && n >= w.linger {
					w.loaded[label] = false
					delete(w.lingerSeen, label)
				}
			}
			return w.loaded[label], path, w.loadErr
		},
		func(ctx context.Context, label string) (int, string, error) {
			w.mu.Lock()
			w.boots = append(w.boots, label)
			f, ex, er := w.onBoot, w.bootExit, w.bootErr
			w.mu.Unlock()
			if f != nil {
				f()
			}
			if (ex == 0 || w.lingerOnFail) && er == nil {
				// launchd took the request: the job goes now, or after some reads.
				w.mu.Lock()
				if w.linger == 0 {
					w.loaded[label] = false
				} else {
					w.lingerSeen[label] = 0
				}
				w.mu.Unlock()
			}
			return ex, "stderr text", er
		}))
	return w
}

// personHome is the person's home folder as the user database gives it.
const personHome = "/Users/person"

// trashed is where a moved item is reported, in the person's Trash.
func trashed(name string) string { return personHome + "/.Trash/" + name }

// ageSupport makes everything in the support folder old, so that the rule
// about recent changes does not get in the way of a test that is not about it.
func (w *world) ageSupport() {
	w.t.Helper()
	old := time.Now().Add(-90 * 24 * time.Hour)
	var all []string
	filepath.WalkDir(w.lib("Application Support"), func(p string, d os.DirEntry, err error) error {
		if err == nil {
			all = append(all, p)
		}
		return nil
	})
	for i := len(all) - 1; i >= 0; i-- {
		os.Chtimes(all[i], old, old)
	}
}

func (w *world) mkdir(p string) {
	w.t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) write(p, content string) {
	w.t.Helper()
	w.mkdir(filepath.Dir(p))
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) lib(parts ...string) string {
	return filepath.Join(append([]string{w.sys, "Library"}, parts...)...)
}

func plistXML(key, val string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict><key>` +
		key + `</key><string>` + val + `</string></dict></plist>`
}

// daemon makes a launch daemon plist with the given Label.
func (w *world) daemon(file, label string) string {
	p := w.lib("LaunchDaemons", file)
	w.write(p, plistXML("Label", label))
	return p
}

// install makes an app of the given id in /Applications.
func (w *world) install(name, id string) {
	w.write(filepath.Join(w.sys, "Applications", name+".app", "Contents", "Info.plist"), plistXML("CFBundleIdentifier", id))
}

func (w *world) trashNames() []string {
	es, err := os.ReadDir(filepath.Join(w.home, ".Trash"))
	if err != nil {
		w.t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// snapshot lists every path below the roots with its kind, size and inode.
func (w *world) snapshot() []string {
	var out []string
	for _, root := range []string{w.sys, w.eng} {
		filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			fi, err := os.Lstat(p)
			if err != nil {
				return nil
			}
			out = append(out, fmt.Sprintf("%s %s %d", p, fi.Mode(), fi.Size()))
			return nil
		})
	}
	sort.Strings(out)
	return out
}

func (w *world) bootCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.boots)
}

// remove runs RemoveSystemFile with the test log.
func (w *world) remove(id, path string) Result {
	w.t.Helper()
	w.ageSupport()
	res, err := RemoveSystemFile(context.Background(), w.log, id, path, Options{})
	if err != nil {
		w.t.Fatalf("unexpected error: %v", err)
	}
	return res
}

func (w *world) wantRefused(res Result, reason string) {
	w.t.Helper()
	if res.State != StateRefused || res.Reason != reason {
		w.t.Fatalf("state %s reason %s (%s), want refused %s", res.State, res.Reason, res.Detail, reason)
	}
}

func (w *world) wantFailed(res Result, reason string) {
	w.t.Helper()
	if res.State != StateFailed || res.Reason != reason {
		w.t.Fatalf("state %s reason %s (%s), want failed %s", res.State, res.Reason, res.Detail, reason)
	}
}

// Stand-ins so the helpers compile whichever tests use them.
var _ = apps.SetLaunchServicesForTest
var _ = memory.SetSelfForTest

// volumeIDOf is the volume figure of the folder at p.
func volumeIDOf(t *testing.T, p string) uint64 {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Stat(p, &st); err != nil {
		t.Fatal(err)
	}
	return volumeID("source", &st)
}
