package serve

// One update of one app, on the person's yes. The window
// names a row of the newest list and the version it showed; everything else
// comes from here. The events carry reason codes only, and no address or key.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/runlock"
	"github.com/iRavenIO/preen/core/trash"
	"github.com/iRavenIO/preen/core/updates"
)

const (
	kindUpdateInstall = "update_install"

	codeUpdateChanged = "update-changed"
	updateChanged     = "the list of updates has changed: check again"
	updateRunning     = "an app is being updated"
	updateMustWait    = "something else is running: update when it has ended"
)

// besideUpdate are the runs an update is never together with.
var besideUpdate = map[string]bool{
	"execute": true, "protect_execute": true, "protect_root_execute": true,
	"maintenance_run": true, "snapshots_delete": true, "updates_check": true,
}

// updateTools is what one update works with.
type updateTools struct {
	deps    updates.Deps
	trash   trash.Mover
	replace updates.ReplaceDeps
}

type updateInstallProgressEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	ID        string `json:"id"`
	Step      string `json:"step"`
	Done      int64  `json:"done"`
	Total     int64  `json:"total"`
}

type updateDoneEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	ID        string `json:"id"`
	State     string `json:"state"`
	Reason    string `json:"reason"`
	Version   string `json:"version"`
	InTrash   bool   `json:"in_trash"`
	Ran       bool   `json:"ran"`
	Reopened  bool   `json:"reopened"`
	NoKey     bool   `json:"no_key"`
	// Unnoted: the app was quit and its reopen could not be noted.
	Unnoted bool `json:"unnoted,omitempty"`
}

type updateLeftoverEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Path      string `json:"path"`
	Name      string `json:"name"`
}

// updateQuits marks the lines of the quit of an update in the log.
type updateQuits struct{ store *records.Store }

func (q updateQuits) AppendQuit(r records.QuitRecord) error {
	r.Via = records.ViaUpdate
	return q.store.AppendQuit(r)
}

// updateClash says why a run of kind cannot start now. s.mu is held.
func (s *server) updateClash(kind string) (string, string) {
	for _, j := range s.jobs {
		switch {
		case kind == kindUpdateInstall && j.kind == kindUpdateInstall:
			return codeUpdatesBusy, updateRunning
		case kind == kindUpdateInstall && besideUpdate[j.kind]:
			return codeBusy, updateMustWait
		case j.kind == kindUpdateInstall && kind == "updates_check":
			return codeUpdatesBusy, updateRunning
		case j.kind == kindUpdateInstall && besideUpdate[kind]:
			return codeBusy, updateRunning
		}
	}
	return "", ""
}

// updating says whether an update runs.
func (s *server) updating() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.kind == kindUpdateInstall {
			return true
		}
	}
	return false
}

// sweepUpdates settles what an earlier update left and names what stays.
func (s *server) sweepUpdates(ctx context.Context, req string, t updateTools) {
	left, err := updates.Sweep(ctx, t.deps, t.trash)
	if err != nil {
		// The cause can name a folder of the person.
		s.diag("updates: a work folder was not removed")
	}
	for _, l := range left {
		s.send(updateLeftoverEvent{Type: "leftover", RequestID: req, Path: l.Path, Name: cutText(l.Name, maxExtensionText)})
	}
}

// updateInstall answers update_install.
func (s *server) updateInstall(req request, raw map[string]json.RawMessage) {
	id := req.RequestID
	for k := range raw {
		if k != "type" && k != "request_id" && k != "id" && k != "new_version" {
			s.sendError(id, codeBadRequest, req.Type+" does not take the field "+fmt.Sprintf("%q", k))
			return
		}
	}
	var item, version string
	if json.Unmarshal(raw["id"], &item) != nil || json.Unmarshal(raw["new_version"], &version) != nil {
		s.sendError(id, codeBadRequest, "update_install takes an id and new_version")
		return
	}
	if s.uid() == 0 {
		s.sendError(id, codeUpdatesAsRoot, updatesAsRoot)
		return
	}
	pick, known := s.updatePickOf(item)
	if !known || pick.state != updates.StateNewer || pick.release == nil || version == "" || version != pick.offered {
		s.sendError(id, codeUpdateChanged, updateChanged)
		return
	}
	// The line of the history needs a place before anything happens.
	store := s.eng.Records()
	home, err := s.home()
	if store == nil || err != nil {
		s.sendError(id, codeUpdatesFailed, "the update cannot be started")
		return
	}
	cat := s.eng.Catalogue()
	tools, err := s.updateTools(home, updateQuits{store}, func(bundle string) bool {
		_, ok := cat.ProtectedApp(bundle)
		return ok
	})
	if err != nil {
		s.sendError(id, codeUpdatesFailed, "the update cannot be started")
		return
	}
	ctx, ok := s.start(id, kindUpdateInstall)
	if !ok {
		return
	}
	line := records.UpdateRecord{Name: pick.app.Name, BundleID: pick.app.BundleID,
		From: pick.app.Version, To: pick.release.Version, State: "asked"}
	if line.Name == "" {
		line.Name = "No name"
	}
	// The line that says the update was asked for comes first: what cannot be
	// recorded is not run.
	if err := store.AppendUpdate(line); err != nil {
		s.diag("update_install: the line of the log was not written")
		s.finish(id)
		s.wg.Done()
		s.sendError(id, codeUpdatesFailed, "the log cannot be written to, so the update was not started")
		return
	}
	go func() {
		defer s.wg.Done()
		done := s.runUpdate(ctx, id, item, pick, tools)
		line.State, line.Reason = done.State, done.Reason
		if err := store.AppendUpdate(line); err != nil {
			s.diag("update_install: the line of the log was not written")
		}
		if done.State == updates.StateInstalled {
			s.updMu.Lock()
			delete(s.updLast, item)
			s.updMu.Unlock()
		}
		s.finish(id)
		s.send(done)
	}()
}

// runUpdate does one update and gives its last event.
func (s *server) runUpdate(ctx context.Context, req, item string, pick updatePick, tools updateTools) updateDoneEvent {
	out := updateDoneEvent{Type: "update_done", RequestID: req, ID: item, State: updates.StateUnchanged,
		Version: cutText(pick.app.Version, len(pick.app.Version))}
	s.sweepUpdates(ctx, req, tools)
	// A clean that runs is waited for before anything is downloaded.
	if unlock, err := s.waitLock(ctx, req, item); err != nil {
		out.Reason = lockReason(ctx)
		s.diag("updates_install: %v", err)
		return out
	} else {
		unlock()
	}
	if why := updates.BlockedBy(ctx, tools.replace, pick.app); why != "" {
		out.Reason = string(why)
		return out
	}

	// At most 10 events a second: the bytes of the download are left out in
	// between, a new step waits for its turn.
	var sent time.Time
	step := ""
	tell := func(name string, done, total int64) {
		if name == step && time.Since(sent) < updatesProgressEvery {
			return
		}
		time.Sleep(time.Until(sent.Add(updatesProgressEvery)))
		step, sent = name, time.Now()
		s.send(updateInstallProgressEvent{Type: "update_progress", RequestID: req, ID: item, Step: name, Done: done, Total: total})
	}
	// What an app that did not quit left checked is used again; Replace checks
	// it once more.
	p := s.takeKept(item, pick.release.Version)
	var err error
	if p == nil {
		tell("download", 0, pick.release.Length)
		p, err = updates.Prepare(ctx, tools.deps, pick.app, *pick.release, func(done, total int64) {
			switch {
			case step != "download":
			case done >= total:
				tell("check", 0, 0)
			default:
				tell("download", done, total)
			}
		})
	}
	if err != nil {
		out.Reason = string(updates.ReasonFailed)
		var e *updates.Error
		if errors.As(err, &e) {
			out.Reason = string(e.Reason)
		}
		return out
	}
	if step != "check" {
		tell("check", 0, 0)
	}
	tools.replace.Step = func(name string) { tell(name, 0, 0) }
	if o, ok := s.eng.(owedNoter); ok {
		tools.replace.Owe, tools.replace.Settle = o.Owe, o.Settle
	}
	tools.replace.Keep = true
	unlock, err := s.waitLock(ctx, req, item)
	if err != nil {
		s.keep(item, pick.release.Version, p)
		out.Reason = lockReason(ctx)
		s.diag("updates_install: %v", err)
		return out
	}
	defer unlock()
	r := updates.Replace(ctx, tools.replace, p)
	if r.Kept {
		s.keep(item, pick.release.Version, p)
	}
	out.State, out.Reason, out.Version = r.State, string(r.Reason), cutText(r.Version, len(r.Version))
	out.InTrash, out.Ran, out.Reopened, out.NoKey = r.Trash != "", r.Ran, r.Reopened, r.NoKey
	out.Unnoted = r.Unnoted
	return out
}

// lockWait is how often a run that holds the lock is asked about again.
var lockWait = time.Second

// waitLock takes the update's lock, and waits while a clean holds it.
func (s *server) waitLock(ctx context.Context, req, item string) (func(), error) {
	told := false
	for {
		unlock, err := s.hold(true)
		if !errors.Is(err, runlock.ErrHeld) {
			return unlock, err
		}
		if !told {
			told = true
			s.send(updateInstallProgressEvent{Type: "update_progress", RequestID: req, ID: item, Step: "waiting"})
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(lockWait):
		}
	}
}

func lockReason(ctx context.Context) string {
	if ctx.Err() != nil {
		return string(updates.ReasonCancelled)
	}
	return string(updates.ReasonFailed)
}

// keptUpdate is a downloaded and checked update whose app did not quit.
type keptUpdate struct {
	item, version string
	p             *updates.Prepared
}

// keep holds one checked update until Preen ends; an older one is removed.
func (s *server) keep(item, version string, p *updates.Prepared) {
	s.mu.Lock()
	old := s.kept
	s.kept = &keptUpdate{item, version, p}
	s.mu.Unlock()
	if old != nil && old.p != p {
		_ = old.p.Close()
	}
}

// takeKept gives the kept update of this item and version, or nil.
func (s *server) takeKept(item, version string) *updates.Prepared {
	s.mu.Lock()
	k := s.kept
	if k == nil || k.item != item {
		s.mu.Unlock()
		return nil
	}
	s.kept = nil
	s.mu.Unlock()
	if k.version == version && k.p.Usable() {
		return k.p
	}
	_ = k.p.Close()
	return nil
}

// dropKept removes the kept update when the engine ends.
func (s *server) dropKept() {
	s.mu.Lock()
	k := s.kept
	s.kept = nil
	s.mu.Unlock()
	if k != nil {
		_ = k.p.Close()
	}
}
