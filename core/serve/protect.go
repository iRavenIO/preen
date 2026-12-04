package serve

import (
	"context"
	"strconv"
	"sync"
	"time"

	"gitlab.com/koushamad/preen/core/protect/ignore"
	"gitlab.com/koushamad/preen/core/protect/scan"
)

// protectState is what the server keeps for the Protection requests: one scan
// at a time, and the result of the last scan under its id. protMu guards it.
type protectState struct {
	// protScan runs the scan: scan.Scan, or a fake in tests.
	protScan    func(context.Context, scan.Options) (scan.Result, error)
	protMu      sync.Mutex
	protRunning bool
	protID      string
	protRes     scan.Result
	protSeq     int
}

// protectProgressEvent tells how far a Protection scan has come.
type protectProgressEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Place     string `json:"place"`
	Files     int    `json:"files"`
	Read      int    `json:"read"`
	Bytes     int64  `json:"bytes"`
	Findings  int    `json:"findings"`
}

// protectScanDoneEvent answers a protect_scan. The result is embedded, so its
// fields are top-level keys under the names of its json tags.
type protectScanDoneEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Scan      string `json:"scan"`
	scan.Result
}

// protectEntryBody is one entry of the keep list as the client sees it.
type protectEntryBody struct {
	SHA256 string `json:"sha256"`
	Path   string `json:"path"`
	Key    string `json:"key"`
}

// protectIgnoreDoneEvent answers a protect_ignore. Removed is sent only for
// the remove op.
type protectIgnoreDoneEvent struct {
	Type      string             `json:"type"`
	RequestID string             `json:"request_id"`
	Removed   *bool              `json:"removed,omitempty"`
	Entries   []protectEntryBody `json:"entries"`
}

// The fixed texts of the Protection requests. The raw error goes to the
// diagnostics only: it can hold a path.
const (
	protectFailedText     = "the Protection scan could not run"
	protectBusyText       = "a Protection scan is already running"
	protectKeepUnreadNote = "The list of findings you keep could not be read."
	protectListReadText   = "the list of findings you keep could not be read"
	protectListWriteText  = "the list of findings you keep could not be written"
	protectBadEntryText   = "the entry is not well formed"
	protectBadOpText      = "op is list or remove"
)

// protectScan runs one Protection scan of the person's home. It reads only;
// nothing is moved or changed. No path comes from the client.
func (s *server) protectScan(req request) {
	s.protMu.Lock()
	if s.protRunning {
		s.protMu.Unlock()
		s.sendError(req.RequestID, codeBusy, protectBusyText)
		return
	}
	s.protRunning = true
	s.protMu.Unlock()
	ctx, ok := s.start(req.RequestID, "protect_scan")
	if !ok {
		s.protMu.Lock()
		s.protRunning = false
		s.protMu.Unlock()
		return
	}
	go func() {
		defer s.wg.Done()
		id := req.RequestID
		done := func() {
			s.protMu.Lock()
			s.protRunning = false
			s.protMu.Unlock()
		}
		home, err := s.home()
		var res scan.Result
		var notes []string
		if err == nil {
			o := scan.Options{Home: home, Version: s.version}
			st, oerr := ignore.OpenAt(home)
			var m ignore.Matcher
			if oerr == nil {
				m, oerr = st.Matcher()
			}
			if oerr != nil {
				s.diag("protect_scan: keep list: %v", oerr)
				notes = append(notes, protectKeepUnreadNote)
			} else {
				o.Ignore = m
			}
			var progMu sync.Mutex
			var last time.Time
			o.Progress = func(p scan.Progress) {
				progMu.Lock()
				due := last.IsZero() || s.now().Sub(last) >= progressEvery
				if due {
					last = s.now()
				}
				progMu.Unlock()
				if !due {
					return
				}
				s.send(protectProgressEvent{Type: "protect_progress", RequestID: id,
					Place: plainNodeName(p.Place), Files: p.Counts.Files, Read: p.Counts.Read,
					Bytes: p.Counts.Bytes, Findings: p.Findings})
			}
			res, err = s.protScan(ctx, o)
		}
		stopped := ctx.Err() != nil
		switch {
		case stopped && (err != nil || res.Cancelled), err == nil && res.Cancelled:
			s.finish(id)
			done()
			s.sendError(id, codeCancelled, "the request was cancelled")
			return
		case err != nil:
			s.diag("protect_scan: %v", err)
			s.finish(id)
			done()
			s.sendError(id, codeProtectFailed, protectFailedText)
			return
		}
		if res.Findings == nil {
			res.Findings = []scan.Finding{}
		}
		res.Notes = append(res.Notes, notes...)
		s.protMu.Lock()
		s.protSeq++
		sid := "p" + strconv.Itoa(s.protSeq)
		s.protID, s.protRes = sid, res
		s.protRunning = false
		s.protMu.Unlock()
		s.finish(id)
		s.send(protectScanDoneEvent{Type: "protect_scan_done", RequestID: id, Scan: sid, Result: res})
	}()
}

// protectIgnore lists the keep list or takes one entry off it. It is short and
// runs inline. Adding is not offered here: Keep is a choice of a plan.
func (s *server) protectIgnore(req request) {
	id := req.RequestID
	if req.Op != "list" && req.Op != "remove" {
		s.sendError(id, codeBadRequest, protectBadOpText)
		return
	}
	var e ignore.Entry
	if req.Op == "remove" {
		if req.Entry == nil || ignore.Check(*req.Entry) != nil {
			s.sendError(id, codeBadRequest, protectBadEntryText)
			return
		}
		e = *req.Entry
	}
	s.protMu.Lock()
	defer s.protMu.Unlock()
	home, err := s.home()
	var st *ignore.Store
	if err == nil {
		st, err = ignore.OpenAt(home)
	}
	if err != nil {
		s.diag("protect_ignore: %v", err)
		s.sendError(id, codeProtectFailed, protectListReadText)
		return
	}
	ev := protectIgnoreDoneEvent{Type: "protect_ignore_done", RequestID: id}
	if req.Op == "remove" {
		removed, err := st.Remove(e)
		if err != nil {
			s.diag("protect_ignore: remove: %v", err)
			s.sendError(id, codeProtectFailed, protectListWriteText)
			return
		}
		ev.Removed = &removed
	}
	es, err := st.List()
	if err != nil {
		s.diag("protect_ignore: list: %v", err)
		s.sendError(id, codeProtectFailed, protectListReadText)
		return
	}
	ev.Entries = make([]protectEntryBody, 0, len(es))
	for _, x := range es {
		ev.Entries = append(ev.Entries, protectEntryBody{SHA256: x.SHA256, Path: x.Path, Key: x.Key})
	}
	s.send(ev)
}
