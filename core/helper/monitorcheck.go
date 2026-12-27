package helper

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/protect/scan"
)

// This file holds the checks the monitor asks for: the rules, a waiting list
// for programs, a queue of changed files, and the verdicts, all in memory.

// FileChecker judges one file with the rules it was loaded with.
type FileChecker interface {
	Check(ctx context.Context, path string, want scan.FileID, program bool) scan.CheckResult
	RulesVersion() uint64
	Stale() bool
	Teams() map[string]string
	CDHashes() map[string]string
}

const (
	maxWaitingPrograms = 256
	programWorkers     = 4
	maxChangedFiles    = 2000
	maxVerdicts        = 20000

	rulesEvery = 10 * time.Minute

	// whyChanged is the reason of the scan for a file that is no longer the
	// version asked for.
	whyChanged = "the file changed"
	// maxTries is the most checks of one file that keeps changing.
	maxTries = 3
)

type programKey struct {
	path string
	id   scan.FileID
}

// programJob is one check that every request for the same version waits for.
// res and rules are set before done is closed.
type programJob struct {
	programKey
	done  chan struct{}
	res   scan.CheckResult
	rules uint64
}

// changedFile is what is known of a file in the queue.
type changedFile struct {
	id      *scan.FileID // nil when the monitor sent none
	program bool         // checked wherever it lies
}

type verdict struct {
	verdict scan.CheckVerdict
	family  string
	// program says the file was read whatever its head looked like.
	program bool
	// partOnly is CheckResult.PartOnly, of an unknown answer.
	partOnly bool
	// full is the whole answer for a harmful file, which the list needs.
	full *scan.CheckResult
}

type checks struct {
	load     func() (FileChecker, error)
	after    func(time.Duration) <-chan time.Time
	log      func(string)
	identity func(string) (scan.FileID, error)
	// hold puts a harmful finding on the list, before the answer goes out;
	// rulesChanged sends the monitor a new table. Both are called with no lock
	// held and set before the workers start.
	hold         func(scan.CheckResult)
	rulesChanged func()
	// relist takes a remembered harmful answer for a changed file, which may be
	// at a new path; clean tells that a changed file was found clean.
	relist func(scan.CheckResult)
	clean  func(scan.CheckResult)
	// recheckEntry checks one listed file again.
	recheckEntry func(string)
	// restoreOne checks a saved finding, lookOne a file the monitor told of.
	restoreOne func(*SavedFinding)
	lookOne    func(look)

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// mu guards what follows. It may be taken while the mutex of the hub is
	// held, never the other way round.
	mu      sync.Mutex
	cond    *sync.Cond
	started bool
	closed  bool

	tried   bool // the first load has ended
	checker FileChecker
	version uint64

	programs []*programJob // waiting
	pending  map[programKey]*programJob
	changed  []string // paths, oldest first
	entries  map[string]changedFile
	// rechecks are the ids of listed files to check again, one of each in wait.
	// They go ahead of the changed files and are no part of their limit.
	rechecks []string
	waiting  map[string]bool
	restores []*SavedFinding
	// looks are by path, oldest first in lookOrder.
	looks     map[string]*look
	lookOrder []string

	verdicts map[scan.FileID]verdict
	order    []scan.FileID
	missed   uint64
}

func newChecks(cfg MonitorConfig, log func(string)) *checks {
	k := &checks{load: cfg.Load, after: cfg.After, log: log, identity: scan.IdentityOf,
		pending: map[programKey]*programJob{}, entries: map[string]changedFile{}, waiting: map[string]bool{}, looks: map[string]*look{}, verdicts: map[scan.FileID]verdict{}}
	if k.after == nil {
		k.after = time.After
	}
	k.ctx, k.cancel = context.WithCancel(context.Background())
	k.cond = sync.NewCond(&k.mu)
	// With no loader there is nothing to wait for: every answer is unknown.
	k.tried = k.load == nil
	return k
}

// start loads the rules and starts the workers, once. A Mac with no monitor
// never pays for the rules.
func (k *checks) start() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.started || k.closed {
		return
	}
	k.started = true
	// Several for programs, so that one large file does not hold the others.
	for range programWorkers {
		k.wg.Add(1)
		go k.programWorker()
	}
	k.wg.Add(1)
	go k.changedWorker()
	if k.load != nil {
		k.wg.Add(1)
		go k.keepRules()
	}
}

func (k *checks) close() {
	k.mu.Lock()
	k.closed = true
	k.dropLocked()
	k.rechecks, k.restores, k.lookOrder = nil, nil, nil
	clear(k.looks)
	clear(k.waiting)
	k.cancel()
	k.cond.Broadcast()
	k.mu.Unlock()
	k.wg.Wait()
}

// drop forgets what waits, when no monitor is there to hear of it. A check
// that goes on is finished.
func (k *checks) drop() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.dropLocked()
}

func (k *checks) dropLocked() {
	for _, j := range k.programs {
		j.res = scan.CheckResult{Verdict: scan.CheckUnknown, ID: j.id, Path: j.path}
		delete(k.pending, j.programKey)
		close(j.done)
	}
	k.programs, k.changed = nil, nil
	clear(k.entries)
}

func (k *checks) resetMissed() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.missed = 0
}

func (k *checks) missedCount() uint64 {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.missed
}

func (k *checks) keepRules() {
	defer k.wg.Done()
	logged := false
	k.reload(&logged)
	for {
		select {
		case <-k.ctx.Done():
			return
		case <-k.after(rulesEvery):
		}
		k.mu.Lock()
		c := k.checker
		k.mu.Unlock()
		if c != nil && !c.Stale() {
			continue
		}
		k.reload(&logged)
	}
}

// reload puts new rules in the place of the old. A failure keeps what there is
// and is logged once until a load works again.
func (k *checks) reload(logged *bool) {
	c, err := k.load()
	if err != nil {
		if !*logged {
			*logged = true
			k.log("monitor: the rules could not be loaded: " + err.Error())
		}
	} else {
		*logged = false
	}
	changed := false
	k.mu.Lock()
	k.tried = true
	if err == nil {
		changed = k.checker == nil || c.RulesVersion() != k.version
		// A verdict never outlives the rules it was made with.
		if v := c.RulesVersion(); v != k.version {
			k.version = v
			clear(k.verdicts)
			k.order = nil
		}
		k.checker = c
	}
	k.cond.Broadcast()
	k.mu.Unlock()
	if changed && k.rulesChanged != nil {
		k.rulesChanged()
	}
}

// ruleSet gives the version of the loaded rules and the signers that are
// malware; noRules and nothing before a load.
func (k *checks) ruleSet() (uint64, map[string]string, map[string]string) {
	k.mu.Lock()
	c, v := k.checker, k.version
	k.mu.Unlock()
	if c == nil {
		return noRules, nil, nil
	}
	return v, c.Teams(), c.CDHashes()
}

// lookupLocked finds a remembered verdict. An answer for a changed file that is
// not harmful does not stand for a program: the changed file may not have been
// read.
func (k *checks) lookupLocked(id scan.FileID, program bool) (verdict, bool) {
	v, ok := k.verdicts[id]
	if !ok || program && !v.program && (v.verdict == scan.CheckClean || v.partOnly) {
		return verdict{}, false
	}
	return v, true
}

// rememberLocked keeps a verdict. Unknown is kept only for a file too large to
// check in full, so that a program is not read again at every start. No other
// answer replaces a harmful one.
func (k *checks) rememberLocked(res scan.CheckResult, program bool) {
	harmful := res.Verdict == scan.CheckMalware || res.Verdict == scan.CheckUnwanted
	if !harmful && res.Verdict != scan.CheckClean && !res.PartOnly {
		return
	}
	old, had := k.verdicts[res.ID]
	if had && old.verdict != scan.CheckClean && !old.partOnly {
		return
	}
	k.storeLocked(res, program || old.program)
}

func (k *checks) storeLocked(res scan.CheckResult, program bool) {
	if _, had := k.verdicts[res.ID]; !had {
		if len(k.order) >= maxVerdicts {
			delete(k.verdicts, k.order[0])
			k.order = k.order[1:]
		}
		k.order = append(k.order, res.ID)
	}
	v := verdict{verdict: res.Verdict, family: res.Family, program: program, partOnly: res.PartOnly}
	if res.Verdict == scan.CheckMalware || res.Verdict == scan.CheckUnwanted {
		v.full = &res
	}
	k.verdicts[res.ID] = v
}

// remembered gives the whole answer of a version remembered as harmful.
func (k *checks) remembered(id scan.FileID) (scan.CheckResult, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if v, ok := k.verdicts[id]; ok && v.full != nil {
		return *v.full, true
	}
	return scan.CheckResult{}, false
}

// read is a check that neither takes from memory nor adds to it.
func (k *checks) read(path string, id scan.FileID) scan.CheckResult {
	k.mu.Lock()
	c := k.checker
	k.mu.Unlock()
	if c == nil {
		return scan.CheckResult{}
	}
	return c.Check(k.ctx, path, id, true)
}

// program answers a program that waits to start. It gives the answer at once,
// or a job to wait for.
func (k *checks) program(path string, id scan.FileID) (scan.CheckResult, uint64, *programJob) {
	k.mu.Lock()
	defer k.mu.Unlock()
	res := scan.CheckResult{Verdict: scan.CheckUnknown, ID: id, Path: path}
	if v, ok := k.lookupLocked(id, true); ok {
		res.Verdict, res.Family = v.verdict, v.family
		return res, k.version, nil
	}
	key := programKey{path, id}
	if j := k.pending[key]; j != nil {
		return res, 0, j
	}
	// Not counted: the monitor sends the file again as changed, and the end of
	// that check counts.
	if k.closed || len(k.programs) >= maxWaitingPrograms {
		return res, k.version, nil
	}
	j := &programJob{programKey: key, done: make(chan struct{})}
	k.pending[key] = j
	k.programs = append(k.programs, j)
	k.cond.Broadcast()
	return res, 0, j
}

// fileChanged puts a changed file in the queue. id is nil when the monitor
// sent no identity. A program is checked wherever it lies.
func (k *checks) fileChanged(path string, id *scan.FileID, program bool) {
	if !program && !scan.InPlace(path) {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed {
		return
	}
	old, ok := k.entries[path]
	if !ok {
		if len(k.changed) >= maxChangedFiles {
			k.missed++
			return
		}
		k.changed = append(k.changed, path)
	}
	k.entries[path] = changedFile{id: id, program: program || old.program}
	k.cond.Broadcast()
}

func (k *checks) programWorker() {
	defer k.wg.Done()
	for {
		k.mu.Lock()
		for !k.closed && (!k.tried || len(k.programs) == 0) {
			k.cond.Wait()
		}
		if k.closed {
			k.mu.Unlock()
			return
		}
		j := k.programs[0]
		k.programs = k.programs[1:]
		k.mu.Unlock()
		k.run(j.path, j.id, true, j)
	}
}

func (k *checks) changedWorker() {
	defer k.wg.Done()
	for {
		k.mu.Lock()
		for !k.closed && (!k.tried || len(k.changed)+len(k.rechecks)+len(k.restores)+len(k.lookOrder) == 0) {
			k.cond.Wait()
		}
		if k.closed {
			k.mu.Unlock()
			return
		}
		if len(k.rechecks) > 0 {
			entry := k.rechecks[0]
			k.rechecks = k.rechecks[1:]
			delete(k.waiting, entry)
			recheck := k.recheckEntry
			k.mu.Unlock()
			recheck(entry)
			continue
		}
		if len(k.restores) > 0 {
			f := k.restores[0]
			k.restores = k.restores[1:]
			k.mu.Unlock()
			k.restoreOne(f)
			continue
		}
		if len(k.lookOrder) > 0 {
			l := *k.looks[k.lookOrder[0]]
			delete(k.looks, l.path)
			k.lookOrder = k.lookOrder[1:]
			k.mu.Unlock()
			k.lookOne(l)
			continue
		}
		path := k.changed[0]
		k.changed = k.changed[1:]
		e := k.entries[path]
		delete(k.entries, path)
		k.mu.Unlock()

		if k.changedOne(path, e.id, e.program) && scan.InPlace(path) {
			k.folder(path)
		}
	}
}

// changedOne checks one changed file, and checks again with the new identity
// when it changed meanwhile. It says whether a folder is at the path. It is
// called with no lock held.
func (k *checks) changedOne(path string, id *scan.FileID, program bool) (folder bool) {
	var err error
	for try := 1; ; try++ {
		if id == nil {
			var now scan.FileID
			if now, err = k.identity(path); err != nil {
				break
			}
			id = &now
		}
		res := k.run(path, *id, program, nil)
		// A file too large to check in full is not counted as missed: the
		// person can do nothing about it, and many good programs are so large.
		if res.Verdict != scan.CheckUnknown || res.PartOnly {
			return false
		}
		if res.Why == whyChanged && try < maxTries {
			id = nil
			continue
		}
		// What is gone, or no plain file any more, hides nothing.
		_, err = k.identity(path)
		break
	}
	switch {
	case errors.Is(err, scan.ErrFolder):
		return true
	case errors.Is(err, scan.ErrGone), errors.Is(err, scan.ErrNotFile):
	default:
		k.miss()
	}
	return false
}

// folder checks the files of a folder that moved into a watched place.
func (k *checks) folder(path string) {
	files, short := scan.FolderFiles(k.ctx, path)
	if short {
		k.miss()
	}
	for _, f := range files {
		if k.ctx.Err() != nil {
			return
		}
		if scan.InPlace(f.Path) {
			k.changedOne(f.Path, &f.ID, false)
		}
	}
}

func (k *checks) miss() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.missed++
}

// recheck puts a listed file in line to be checked again.
func (k *checks) recheck(entry string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed || k.waiting[entry] {
		return
	}
	k.waiting[entry] = true
	k.rechecks = append(k.rechecks, entry)
	k.cond.Broadcast()
}

// again reads a listed file as a program, whatever its head looks like, and
// never answers from memory: the list needs the hash. It decides nothing when
// the file cannot be judged or the rules changed during the check.
func (k *checks) again(path string, id scan.FileID) (scan.CheckResult, bool) {
	k.mu.Lock()
	c, version := k.checker, k.version
	k.mu.Unlock()
	if c == nil {
		return scan.CheckResult{}, false
	}
	res := c.Check(k.ctx, path, id, true)
	res.ID, res.Path = id, path
	switch res.Verdict {
	case scan.CheckClean, scan.CheckMalware, scan.CheckUnwanted:
	default:
		return res, false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if version != k.version {
		return res, false
	}
	// The present rules read this version: their answer replaces any before it.
	k.storeLocked(res, true)
	return res, true
}

// run checks one file, or takes the remembered verdict, and hands the answer
// to the job when one waits for it. A changed file that could not be judged is
// for the caller to count; a program is counted when it comes again as changed.
func (k *checks) run(path string, id scan.FileID, program bool, j *programJob) scan.CheckResult {
	k.mu.Lock()
	c, version := k.checker, k.version
	res := scan.CheckResult{Verdict: scan.CheckUnknown, ID: id, Path: path}
	v, hit := k.lookupLocked(id, program)
	k.mu.Unlock()

	switch {
	case hit:
		res.Verdict, res.Family, res.PartOnly = v.verdict, v.family, v.partOnly
	case c != nil:
		res = c.Check(k.ctx, path, id, program)
		res.ID, res.Path = id, path
	}

	// Listed before it is remembered or answered, so that no answer is given
	// for a kept file as if it were not.
	switch {
	case res.Verdict == scan.CheckClean:
		if j == nil && k.clean != nil {
			k.clean(res)
		}
	case res.Verdict != scan.CheckMalware && res.Verdict != scan.CheckUnwanted:
	case !hit:
		if k.hold != nil {
			k.hold(res)
		}
	case j == nil && k.relist != nil && v.full != nil:
		full := *v.full
		full.ID, full.Path = id, path
		k.relist(full)
	}

	k.mu.Lock()
	if !hit {
		switch res.Verdict {
		case scan.CheckClean, scan.CheckMalware, scan.CheckUnwanted:
			// Rules that changed during the check: the answer is given and
			// not kept.
			if version == k.version {
				k.rememberLocked(res, program)
			}
		default:
			res.Verdict = scan.CheckUnknown
			if res.PartOnly && version == k.version {
				k.rememberLocked(res, program)
			}
		}
	}
	if j != nil {
		j.res, j.rules = res, version
		delete(k.pending, j.programKey)
		close(j.done)
	}
	k.mu.Unlock()
	return res
}
