package serve

// Newer versions of other apps. This is the one request
// that uses the internet, and it runs only when the window sends it. The feed,
// the archive, the signature and the key stay here, and no name, address or
// path goes into a log or the text of an error.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/updates"
)

const (
	codeUpdatesAsRoot = "updates-as-root"
	codeUpdatesBusy   = "updates-busy"
	codeUpdatesFailed = "updates-failed"
	codeUpdatesProxy  = "updates-proxy"
	updatesProxy      = "this Mac uses a proxy, so the check stopped"
	updatesAsRoot     = "updates are not checked as root"
	updatesBusy       = "updates are being checked"
	updatesFailed     = "the updates could not be checked"
)

const (
	// updatesProgressEvery keeps the progress to 10 events a second.
	updatesProgressEvery = 100 * time.Millisecond
	maxUpdateID          = 255
)

// updatePick is what is behind the id of a row, kept for the install.
type updatePick struct {
	path, bundleID, build string
	release               *updates.Release
	app                   updates.App
	state                 updates.State
	// offered is the new version as the window was shown it.
	offered string
}

type updateBody struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Path       string `json:"path"`
	BundleID   string `json:"bundle_id"`
	Version    string `json:"version"`
	Source     string `json:"source"`
	State      string `json:"state"`
	NewVersion string `json:"new_version,omitempty"`
	Size       int64  `json:"size,omitempty"`
	// Developer signed the installed app; Major says the update is a major
	// upgrade. Both are for the confirmation of a row in state newer.
	Developer string `json:"developer,omitempty"`
	Major     bool   `json:"major,omitempty"`
}

type updatesEvent struct {
	Type      string       `json:"type"`
	RequestID string       `json:"request_id"`
	Apps      []updateBody `json:"apps"`
	Cut       bool         `json:"cut"`
	CheckedAt string       `json:"checked_at"`
}

type updatesProgressEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Done      int    `json:"done"`
	Total     int    `json:"total"`
}

// updatesCheck answers updates_check. A new list replaces the ids of the one
// before; a check that does not finish leaves them.
func (s *server) updatesCheck(req request, raw map[string]json.RawMessage) {
	id := req.RequestID
	for k := range raw {
		if k != "type" && k != "request_id" {
			s.sendError(id, codeBadRequest, req.Type+" does not take the field "+fmt.Sprintf("%q", k))
			return
		}
	}
	if s.uid() == 0 {
		s.sendError(id, codeUpdatesAsRoot, updatesAsRoot)
		return
	}
	s.updMu.Lock()
	busy := s.updBusy
	s.updBusy = true
	s.updMu.Unlock()
	if busy {
		s.sendError(id, codeUpdatesBusy, updatesBusy)
		return
	}
	idle := func() {
		s.updMu.Lock()
		s.updBusy = false
		s.updMu.Unlock()
	}
	ctx, ok := s.start(id, "updates_check")
	if !ok {
		idle()
		return
	}
	go func() {
		defer s.wg.Done()
		// What an earlier update left is looked at first. A failure does not
		// stop the check.
		if home, herr := s.home(); herr == nil {
			if tools, terr := s.updateTools(home, nil, nil); terr == nil {
				s.sweepUpdates(ctx, id, tools)
			}
		}
		ev, picks, err := s.readUpdates(ctx, id)
		// finish ends ctx, so what was asked of it is read first.
		cancelled := ctx.Err() != nil
		s.finish(id)
		if err == nil {
			s.updMu.Lock()
			s.updLast = picks
			s.updMu.Unlock()
		}
		idle()
		switch {
		case err == nil:
			s.send(ev)
		case cancelled:
			s.sendError(id, codeCancelled, "the request was cancelled")
		case errors.Is(err, updates.ErrProxy):
			s.sendError(id, codeUpdatesProxy, updatesProxy)
		default:
			// The cause can name a folder of the person.
			s.diag("updates_check: the check failed")
			s.sendError(id, codeUpdatesFailed, updatesFailed)
		}
	}()
}

// updatePickOf gives what is behind an id of the newest list.
func (s *server) updatePickOf(id string) (updatePick, bool) {
	s.updMu.Lock()
	defer s.updMu.Unlock()
	p, ok := s.updLast[id]
	return p, ok
}

func (s *server) readUpdates(ctx context.Context, req string) (updatesEvent, map[string]updatePick, error) {
	ev := updatesEvent{Type: "updates", RequestID: req, Apps: []updateBody{}}
	// Random, so that an id of another session or list is never one of this.
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return ev, nil, err
	}
	home, err := s.home()
	if err != nil {
		return ev, nil, err
	}
	var sent time.Time
	list, err := s.checkUpdates(ctx, home, func(done, total int) {
		if ctx.Err() == nil && time.Since(sent) >= updatesProgressEvery {
			sent = time.Now()
			s.send(updatesProgressEvent{Type: "updates_progress", RequestID: req, Done: done, Total: total})
		}
	})
	if cerr := ctx.Err(); cerr != nil {
		return ev, nil, cerr
	}
	if err != nil {
		return ev, nil, err
	}
	updates.Sort(list.Apps)
	picks := map[string]updatePick{}
	for i, a := range list.Apps {
		b := updateBody{ID: fmt.Sprintf("u%s-%d", hex.EncodeToString(nonce[:]), i), Name: cutText(a.Name, maxExtensionText),
			BundleID: cutText(a.BundleID, maxUpdateID), Source: string(a.Source), State: string(a.State)}
		if b.Name == "" {
			b.Name = "No name"
		}
		// A path that had to be changed would name another place.
		if len(a.Path) <= maxExtensionPath && a.Path == scanner.ShownText(a.Path, maxExtensionPath) {
			b.Path = a.Path
		}
		installed, offered := a.Versions()
		b.Version, b.NewVersion = cutText(installed, len(installed)), cutText(offered, len(offered))
		p := updatePick{path: a.Path, bundleID: a.BundleID, build: a.Build,
			app: a.App, state: a.State, offered: b.NewVersion}
		if a.Release != nil {
			rel := *a.Release
			p.release, b.Size = &rel, max(rel.Length, 0)
			b.Major = rel.Major
		}
		b.Developer = cutText(a.Developer, maxExtensionText)
		picks[b.ID] = p
		ev.Apps = append(ev.Apps, b)
	}
	ev.Cut = list.Cut
	ev.CheckedAt = s.now().UTC().Format(time.RFC3339)
	return ev, picks, nil
}
