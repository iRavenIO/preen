package serve

// A newer version of Preen itself. self_check asks the source, self_fetch
// downloads and checks the package. The engine installs nothing: the helper
// does, or the person with Apple's installer.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/iRavenIO/preen/core/selfupdate"
	"github.com/iRavenIO/preen/core/updates"
)

const (
	codeSelfFailed  = "self-update-failed"
	selfFailed      = "the newer version of Preen could not be read"
	codeSelfChanged = "self-update-changed"
	selfChanged     = "another version of Preen is offered now: check again"
)

// selfTools is what the two requests work with.
type selfTools struct {
	web   selfupdate.Web
	tools selfupdate.Tools
	// team gives the developer who signed the running engine.
	team func() (string, error)
}

type selfUpdateEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	// State is newer, current or unversioned: a build without a version is
	// never updated.
	State      string `json:"state"`
	Version    string `json:"version"`
	NewVersion string `json:"new_version,omitempty"`
	Size       int64  `json:"size,omitempty"`
}

type selfProgressEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Done      int64  `json:"done"`
	Total     int64  `json:"total"`
}

// selfReadyEvent ends self_fetch. State is ready or refused; Reason is a word
// of package selfupdate.
type selfReadyEvent struct {
	Type       string `json:"type"`
	RequestID  string `json:"request_id"`
	State      string `json:"state"`
	Reason     string `json:"reason,omitempty"`
	NewVersion string `json:"new_version"`
	Path       string `json:"path,omitempty"`
}

// selfUpdate answers self_check and self_fetch.
func (s *server) selfUpdate(req request, raw map[string]json.RawMessage) {
	id, fetch := req.RequestID, req.Type == "self_fetch"
	for k := range raw {
		if k != "type" && k != "request_id" && !(fetch && k == "new_version") {
			s.sendError(id, codeBadRequest, req.Type+" does not take the field "+fmt.Sprintf("%q", k))
			return
		}
	}
	var wanted string
	if fetch && (json.Unmarshal(raw["new_version"], &wanted) != nil || wanted == "") {
		s.sendError(id, codeBadRequest, "self_fetch takes new_version")
		return
	}
	if s.uid() == 0 {
		s.sendError(id, codeUpdatesAsRoot, updatesAsRoot)
		return
	}
	if !selfupdate.Newer(s.version, "0.0.0") {
		s.send(selfUpdateEvent{Type: "self_update", RequestID: id, State: "unversioned", Version: s.version})
		return
	}
	// One at a time: both use the one folder.
	s.updMu.Lock()
	busy := s.selfBusy
	s.selfBusy = true
	s.updMu.Unlock()
	if busy {
		s.sendError(id, codeUpdatesBusy, updatesBusy)
		return
	}
	idle := func() {
		s.updMu.Lock()
		s.selfBusy = false
		s.updMu.Unlock()
	}
	ctx, ok := s.start(id, req.Type)
	if !ok {
		idle()
		return
	}
	go func() {
		defer s.wg.Done()
		ev, err := s.selfWork(ctx, id, wanted)
		cancelled := ctx.Err() != nil
		s.finish(id)
		idle()
		switch {
		case err == nil:
			s.send(ev)
		case cancelled:
			s.sendError(id, codeCancelled, "the request was cancelled")
		case errors.Is(err, updates.ErrProxy):
			s.sendError(id, codeUpdatesProxy, updatesProxy)
		case errors.Is(err, errSelfChanged):
			s.sendError(id, codeSelfChanged, selfChanged)
		default:
			s.diag(req.Type + ": " + err.Error())
			s.sendError(id, codeSelfFailed, selfFailed)
		}
	}()
}

var errSelfChanged = errors.New(selfChanged)

// selfWork asks the source, and with a wanted version also downloads it. The
// answer of the source is read anew for the download, so the window hands over
// no address and no sum.
func (s *server) selfWork(ctx context.Context, id, wanted string) (any, error) {
	t, err := s.selfTools()
	if err != nil {
		return nil, err
	}
	r, err := selfupdate.Latest(ctx, t.web)
	if err != nil {
		return nil, err
	}
	if wanted == "" {
		ev := selfUpdateEvent{Type: "self_update", RequestID: id, State: "current", Version: s.version}
		if selfupdate.Newer(r.Version, s.version) {
			ev.State, ev.NewVersion, ev.Size = "newer", r.Version, r.Size
		}
		return ev, nil
	}
	if r.Version != wanted {
		return nil, errSelfChanged
	}
	team, err := t.team()
	if err != nil {
		return nil, err
	}
	home, err := s.home()
	if err != nil {
		return nil, err
	}
	dir, err := selfupdate.Folder(home)
	if err != nil {
		return nil, err
	}
	var last time.Time
	path, err := selfupdate.Fetch(ctx, t.tools, t.web, dir, r, team, s.version, func(done int64) {
		if now := time.Now(); now.Sub(last) >= 200*time.Millisecond || done == r.Size {
			last = now
			s.send(selfProgressEvent{Type: "self_progress", RequestID: id, Done: done, Total: r.Size})
		}
	})
	if reason, ok := selfupdate.ReasonOf(err); ok {
		return selfReadyEvent{Type: "self_ready", RequestID: id, State: "refused", Reason: string(reason), NewVersion: r.Version}, nil
	}
	if err != nil {
		return nil, err
	}
	return selfReadyEvent{Type: "self_ready", RequestID: id, State: "ready", NewVersion: r.Version, Path: path}, nil
}
