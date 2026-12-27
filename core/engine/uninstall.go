package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/perms"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/startup"
)

// Quit to uninstall, the jobs and the permissions of an app.
// This file wires the plan and the run to the three controls of
// package executor, answers the person's decision about an app that stayed
// running, and offers the permissions list and the reset of an app that stays
// installed. Every action that changes the Mac goes through a control; none of
// them takes a path, a pid or a command from a caller.

// Errors of the decision and of the permissions requests.
var (
	// ErrNoPendingQuit means no run waits for a decision about that app: it was
	// answered already, the window ended, or the run is over.
	ErrNoPendingQuit = errors.New("engine: no run waits for a decision about this app")
	// ErrBadDecision means the answer is not force, try-again or skip.
	ErrBadDecision = errors.New("engine: the decision is not force, try-again or skip")
	// ErrForceNotAllowed means a Force Quit was answered where none is allowed:
	// the app's own program did not stay running after the request to quit. The
	// run still waits for another answer.
	ErrForceNotAllowed = errors.New("engine: a Force Quit is not allowed for this app")
	// ErrTryAgainUsed means Try Again was answered a second time. The run still
	// waits for another answer.
	ErrTryAgainUsed = errors.New("engine: Try Again was used already for this app")
	// ErrUnknownPermissions means the engine holds no permissions list with the
	// given id: it was never taken here, or it is too old.
	ErrUnknownPermissions = errors.New("engine: no such permissions list, look again")
	// ErrUnknownApp means the permissions list has no such app.
	ErrUnknownApp = errors.New("engine: the permissions list has no such app")
)

// planSeamLimit bounds each read the planner asks of the system for an app.
const planSeamLimit = 30 * time.Second

// PendingQuit is an app that stayed running after the request to quit, how long
// is left to wait for the person's decision about it, and the number of this
// question. The number grows with each question of the engine; an answer must
// carry it, so that a late or repeated answer to an earlier question is not
// taken for the answer to the next.
type PendingQuit struct {
	executor.Pending
	Window time.Duration
	Seq    int
}

// planRead is what one Plan call read once for all its apps.
type planRead struct {
	index    *apps.Index
	indexErr error
	indexOK  bool

	jobs     *startup.Snapshot
	jobsErr  error
	jobsDone bool
	perms    *perms.Snapshot
	permsErr error
	permsOK  bool
}

// protectedApp says whether an id belongs to a protected app of the catalogue.
func (e *Engine) protectedApp(id string) bool {
	_, ok := e.cat.ProtectedApp(id)
	return ok
}

func (e *Engine) planQuitSet(app memory.UninstallApp) (memory.QuitSet, error) {
	ctx, cancel := context.WithTimeout(context.Background(), planSeamLimit)
	defer cancel()
	return e.apps.RunningSet(ctx, app)
}

func (e *Engine) planPrograms(app memory.UninstallApp) ([]string, error) {
	return e.apps.Programs(app)
}

// planJobs lists the jobs of an app from one startup snapshot per plan.
func (e *Engine) planJobs(appID, appPath string) ([]startup.AppJob, error) {
	if !e.planRead.jobsDone {
		ctx, cancel := context.WithTimeout(context.Background(), planSeamLimit)
		defer cancel()
		e.planRead.jobs, e.planRead.jobsErr = e.jobs.Take(ctx)
		e.planRead.jobsDone = true
	}
	if e.planRead.jobsErr != nil {
		return nil, e.planRead.jobsErr
	}
	return startup.JobsOfApp(e.planRead.jobs, appID, appPath), nil
}

// planSettings works out what an uninstall does about the permissions of one
// app, from one permissions snapshot per plan.
func (e *Engine) planSettings(q plan.SettingsQuery) (plan.SettingsFacts, error) {
	if !e.planRead.permsOK {
		ctx, cancel := context.WithTimeout(context.Background(), planSeamLimit)
		defer cancel()
		e.planRead.perms, e.planRead.permsErr = e.perms.Take(ctx)
		e.planRead.permsOK = true
	}
	if e.planRead.permsErr != nil {
		return plan.SettingsFacts{}, e.planRead.permsErr
	}
	facts := plan.SettingsOf(e.planRead.perms, q)
	if !e.planRead.indexOK {
		ctx, cancel := context.WithTimeout(context.Background(), planSeamLimit)
		defer cancel()
		e.planRead.index, e.planRead.indexErr = apps.Build(ctx)
		e.planRead.indexOK = true
	}
	// Without the list of installed apps it cannot be told that the id is the
	// app's alone.
	facts.SharedID = e.planRead.indexErr != nil || sharedID(e.planRead.index.Apps(), q.BundlePath, q.BundleID)
	return facts, nil
}

// sharedID says whether a bundle other than the one at path carries id, as its
// own id or as the id of something inside it.
func sharedID(all []apps.App, path, id string) bool {
	if id == "" {
		return false
	}
	same := func(other string) bool { return strings.EqualFold(other, id) }
	for _, a := range all {
		if !strings.EqualFold(a.Path, path) && (same(a.BundleID) || slices.ContainsFunc(a.NestedIDs, same)) {
			return true
		}
	}
	return false
}

// pendingSet holds the apps that runs wait for a decision about, by plan and
// app key.
type pendingSet struct {
	mu   sync.Mutex
	m    map[string]*waiting
	last int
}

type waiting struct {
	p   executor.Pending
	seq int
	ch  chan executor.Decision
}

func pendingKey(plan, appKey string) string { return plan + "\x00" + appKey }

// add registers a waiting question under the next number.
func (s *pendingSet) add(key string, w *waiting) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]*waiting{}
	}
	s.last++
	w.seq = s.last
	s.m[key] = w
}

func (s *pendingSet) remove(key string, w *waiting) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m[key] == w {
		delete(s.m, key)
	}
}

// decider answers the executor's question about an app that stayed running.
// With a synchronous Decide in the options the caller asks the person itself;
// with OnPending the answer comes later through AnswerQuit; with neither the
// answer is skip.
type decider struct {
	e    *Engine
	opts ExecuteOptions
}

func (d decider) Decide(ctx context.Context, p executor.Pending) (executor.Decision, error) {
	switch {
	case d.opts.Decide != nil:
		return d.opts.Decide(ctx, p), nil
	case d.opts.OnPending == nil:
		return executor.DecisionSkip, nil
	}
	w := &waiting{p: p, ch: make(chan executor.Decision, 1)}
	key := pendingKey(p.Plan, p.AppKey)
	d.e.pend.add(key, w)
	defer d.e.pend.remove(key, w)
	// What is left of the window: a Try Again does not give a new one.
	window := d.e.decisionWait
	if window <= 0 {
		window = executor.DecisionWindow
	}
	if !p.Deadline.IsZero() {
		window = max(time.Until(p.Deadline), 0)
	}
	// Registered before it is published, so that an answer that comes at once
	// finds it.
	d.opts.OnPending(PendingQuit{Pending: p, Window: window, Seq: w.seq})
	select {
	case dec := <-w.ch:
		return dec, nil
	case <-ctx.Done():
		return executor.DecisionSkip, ctx.Err()
	}
}

// AnswerQuit gives the run that waits for a decision about an app the person's
// answer: force, try-again or skip. The question is named by the plan, the app
// key and the number of its pending event, nothing else; an answer with another
// number, such as a late one to an earlier question, is ErrNoPendingQuit. A force is accepted only when the pending
// event said it was allowed, and Try Again once; both are refused with the run
// still waiting. An answer to nothing that waits is ErrNoPendingQuit. No answer
// within the window is a skip, which the run decides itself. acked, when not
// nil, is called once the answer is accepted and just before the run is told, so
// that a caller can report the answer before anything the run does next.
func (e *Engine) AnswerQuit(planID, appKey string, seq int, d executor.Decision, acked func()) error {
	switch d {
	case executor.DecisionForce, executor.DecisionTryAgain, executor.DecisionSkip:
	default:
		return fmt.Errorf("%w: %q", ErrBadDecision, string(d))
	}
	key := pendingKey(planID, appKey)
	e.pend.mu.Lock()
	defer e.pend.mu.Unlock()
	w := e.pend.m[key]
	switch {
	case w == nil, w.seq != seq:
		return ErrNoPendingQuit
	case d == executor.DecisionForce && !w.p.ForceOK:
		return ErrForceNotAllowed
	case d == executor.DecisionTryAgain && !w.p.TryAgainLeft:
		return ErrTryAgainUsed
	}
	if len(w.ch) > 0 {
		return ErrNoPendingQuit
	}
	if acked != nil {
		acked()
	}
	w.ch <- d // the channel holds one answer and was empty
	delete(e.pend.m, key)
	return nil
}

// PermissionsSnapshot reads every source of permissions and settings. The
// snapshot is kept by package perms, a few at a time and for a short while, so
// that a reset can name it by its id. It needs no special rights and changes
// nothing. A source that cannot be read is unknown in the snapshot, never none.
func (e *Engine) PermissionsSnapshot(ctx context.Context) (*perms.Snapshot, error) {
	return e.perms.Take(ctx)
}

// PermissionsReset resets the permissions of one app of a snapshot this engine
// took, for the services named, as the person and with tccutil only. It never
// takes an id, a path or a command: the app is named by the key of the snapshot
// and each service by the key its rows have. Every check is made by package
// perms, which also writes the lines of the operations log. With dryRun it makes
// the checks and reads and runs nothing.
//
// ErrUnknownPermissions and ErrUnknownApp mean that nothing was asked and no
// line was written. An error that wraps perms.ErrLog comes with the result.
func (e *Engine) PermissionsReset(ctx context.Context, snapshotID, appKey string, services []string, dryRun bool) (perms.ResetResult, error) {
	res, err := e.perms.Reset(ctx, e.store, snapshotID, appKey, services, perms.ResetOptions{DryRun: dryRun})
	// A refusal before the app was found (res.App is still empty) says the list
	// or the app is not known: that is an error, since nothing was looked at.
	if err == nil && res.State == perms.ResetRefused && res.App == "" && len(res.Items) == 0 {
		switch res.Reason {
		case perms.ReasonStale:
			return perms.ResetResult{}, ErrUnknownPermissions
		case perms.ReasonNotInSnapshot:
			return perms.ResetResult{}, ErrUnknownApp
		}
	}
	return res, err
}
