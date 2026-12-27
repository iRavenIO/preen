package serve

import (
	"errors"
	"regexp"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/protect/act"
)

// The requests for Protection's quarantine: the person's own list and restore,
// and the same two through the root helper. The record is an id the engine
// made; no path comes from the client.

const (
	protectQuarReadText    = "the quarantine could not be read"
	protectRestoreFailText = "the restore could not run"
	protectRecordText      = "needs a record: the id of a quarantine entry"

	// maxQuarEntries is the most entries of a quarantine list, and the most lines
	// of a restore result, that serve passes on.
	maxQuarEntries = 10000
)

// quarIDRE is the id of a quarantine entry, as package act makes it.
var quarIDRE = regexp.MustCompile(`^[0-9a-f]{16}$`)

type protectQuarEntryBody struct {
	ID      string `json:"id"`
	Time    string `json:"time,omitempty"`
	Family  string `json:"family,omitempty"`
	Group   string `json:"group,omitempty"`
	Path    string `json:"path,omitempty"`
	Size    int64  `json:"size"`
	Damaged string `json:"damaged,omitempty"`
	Note    string `json:"note,omitempty"`
	Root    bool   `json:"root"`
	// Origin is set for a file of a session of an agent.
	Origin *act.Origin `json:"origin,omitempty"`
}

type protectQuarantineEvent struct {
	Type      string                 `json:"type"`
	RequestID string                 `json:"request_id"`
	Entries   []protectQuarEntryBody `json:"entries"`
	// More is how many entries the helper left out.
	More int `json:"more,omitempty"`
}

type protectRestoreDoneEvent struct {
	Type      string   `json:"type"`
	RequestID string   `json:"request_id"`
	Record    string   `json:"record"`
	DryRun    bool     `json:"dry_run"`
	Done      bool     `json:"done"`
	Reason    string   `json:"reason,omitempty"`
	Line      string   `json:"line"`
	Restored  []string `json:"restored"`
	Left      []string `json:"left"`
}

func cleanList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, x := range in {
		out = append(out, datafile.CleanText(x))
	}
	return out
}

func quarBody(e act.ListEntry, root bool) protectQuarEntryBody {
	return protectQuarEntryBody{ID: e.ID, Time: datafile.CleanText(e.Time), Family: datafile.CleanText(e.Family),
		Group: datafile.CleanText(e.Group), Path: datafile.CleanText(e.Path), Size: e.Size,
		Damaged: datafile.CleanText(e.Damaged), Note: datafile.CleanText(e.Note), Root: root, Origin: e.Origin}
}

// restoreArgs checks the record and dry_run of a restore request.
func (s *server) restoreArgs(req request, name string) (dry bool, ok bool) {
	if !quarIDRE.MatchString(req.Record) {
		s.sendError(req.RequestID, codeBadRequest, name+" "+protectRecordText)
		return false, false
	}
	if req.DryRun == nil {
		s.sendError(req.RequestID, codeBadRequest, name+" needs dry_run")
		return false, false
	}
	return *req.DryRun, true
}

// protectHold refuses while a Protection scan or run goes on, and else takes the
// run's flag, so that none starts while files are put back. release gives it
// back; call it on every way out.
func (s *server) protectHold(id string) (release func(), ok bool) {
	s.protMu.Lock()
	defer s.protMu.Unlock()
	if s.protRunning {
		s.sendError(id, codeBusy, protectBusyText)
		return nil, false
	}
	if s.protExecuting || s.protRootBusy {
		s.sendError(id, codeBusy, protectRunBusyText)
		return nil, false
	}
	s.protExecuting = true
	return func() {
		s.protMu.Lock()
		s.protExecuting = false
		s.protMu.Unlock()
	}, true
}

// protectQuarantine lists the person's quarantine. It only reads.
func (s *server) protectQuarantine(req request) {
	id := req.RequestID
	if _, ok := s.start(id, "protect_quarantine"); !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		home, err := s.home()
		var list []act.ListEntry
		if err == nil {
			list, err = act.List(home)
		}
		s.finish(id)
		if err != nil {
			s.diag("protect_quarantine: %v", err)
			s.sendError(id, codeProtectFailed, protectQuarReadText)
			return
		}
		ev := protectQuarantineEvent{Type: "protect_quarantine", RequestID: id, Entries: []protectQuarEntryBody{}}
		for _, e := range list {
			ev.Entries = append(ev.Entries, quarBody(e, false))
		}
		s.send(ev)
	}()
}

// restoreOwn is the restore of the person's quarantine; a test holds it up.
var restoreOwn = act.Restore

// protectRestore puts one entry of the person's quarantine back.
func (s *server) protectRestore(req request) {
	id := req.RequestID
	dry, ok := s.restoreArgs(req, "protect_restore")
	if !ok {
		return
	}
	release, ok := s.protectHold(id)
	if !ok {
		return
	}
	if _, ok := s.start(id, "protect_restore"); !ok {
		release()
		return
	}
	go func() {
		defer s.wg.Done()
		home, err := s.home()
		var res act.RestoreResult
		if err == nil {
			res, err = restoreOwn(home, req.Record, !dry)
		}
		release()
		s.finish(id)
		if err != nil {
			s.diag("protect_restore: %v", err)
			s.sendError(id, codeProtectFailed, protectRestoreFailText)
			return
		}
		if res.ID != req.Record || res.DryRun != dry {
			s.diag("protect_restore: the result is not for this restore")
			s.sendError(id, codeProtectFailed, protectRestoreFailText)
			return
		}
		s.send(protectRestoreDoneEvent{Type: "protect_restore_done", RequestID: id, Record: req.Record, DryRun: dry, Done: res.Done,
			Reason: datafile.CleanText(res.Reason), Line: datafile.CleanText(res.Line), Restored: cleanList(res.Restored), Left: cleanList(res.Left)})
	}()
}

// protectRootQuarantine lists the helper's quarantine.
func (s *server) protectRootQuarantine(req request) {
	id := req.RequestID
	ctx, ok := s.start(id, "protect_root_quarantine")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		call := s.relayBegin(opProtectQuarantine, id, rootCallEvent{}, s.relay.shortWait, nil, nil)
		end := s.relayAwait(ctx, call)
		s.finish(id)
		if end.failed() {
			s.rootFailure(id, end)
			return
		}
		m := end.reply.v.(*hwProtectQuarantine)
		ev := protectQuarantineEvent{Type: "protect_root_quarantine", RequestID: id, Entries: []protectQuarEntryBody{}, More: m.More}
		for _, v := range m.Entries {
			ev.Entries = append(ev.Entries, quarBody(act.ListEntry{ID: v.ID, Time: v.Time, Family: v.Family, Group: v.Group,
				Path: v.Path, Size: v.Size, Damaged: v.Damaged, Note: v.Note}, true))
		}
		s.send(ev)
	}()
}

// protectRootRestore asks the helper to put one entry of its quarantine back.
// The helper's op takes the record and dry_run only.
func (s *server) protectRootRestore(req request) {
	id := req.RequestID
	dry, ok := s.restoreArgs(req, "protect_root_restore")
	if !ok {
		return
	}
	release, ok := s.protectHold(id)
	if !ok {
		return
	}
	ctx, ok := s.start(id, "protect_root_restore")
	if !ok {
		release()
		return
	}
	go func() {
		defer s.wg.Done()
		call := s.relayBegin(opProtectRestore, id, rootCallEvent{Record: req.Record, DryRun: &dry}, s.relay.runWait, nil, nil)
		end := s.relayAwait(ctx, call)
		release()
		s.finish(id)
		if end.failed() {
			s.rootFailure(id, end)
			return
		}
		m := end.reply.v.(*hwProtectRestoreDone)
		if m.Record != req.Record || m.DryRun != dry {
			s.sendError(id, codeBadReply, "the helper's reply is not for this restore")
			return
		}
		s.send(protectRestoreDoneEvent{Type: "protect_root_restore_done", RequestID: id, Record: m.Record, DryRun: m.DryRun, Done: m.Done,
			Reason: datafile.CleanText(m.Reason), Line: datafile.CleanText(m.Line), Restored: cleanList(m.Restored), Left: cleanList(m.Left)})
	}()
}

// The helper's replies, decoded strictly.

type hwQuarEntry struct {
	ID      string `json:"id"`
	Time    string `json:"time"`
	Family  string `json:"family"`
	Group   string `json:"group"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Damaged string `json:"damaged"`
	Note    string `json:"note"`
	Root    bool   `json:"root"`
}

type hwProtectQuarantine struct {
	hwHead
	Entries []hwQuarEntry `json:"entries"`
	More    int           `json:"more"`
}

func quarID(name, s string) error {
	if !quarIDRE.MatchString(s) {
		return errors.New(name + " is not the id of a quarantine entry")
	}
	return nil
}

func (m *hwProtectQuarantine) check() error {
	if len(m.Entries) > maxQuarEntries {
		return errors.New("too many quarantine entries")
	}
	for _, e := range m.Entries {
		if err := firstErr(quarID("id", e.ID), nonNeg("size", e.Size), plainStr("time", e.Time, 64), plainStr("family", e.Family, 256),
			plainStr("group", e.Group, 256), cleanAbs("path", e.Path, true), plainStr("damaged", e.Damaged, maxHelperStr),
			plainStr("note", e.Note, maxHelperStr)); err != nil {
			return err
		}
	}
	return firstErr(m.hwHead.check(), nonNeg("more", int64(m.More)))
}

type hwProtectRestoreDone struct {
	hwHead
	Record   string   `json:"record"`
	DryRun   bool     `json:"dry_run"`
	Done     bool     `json:"done"`
	Reason   string   `json:"reason"`
	Line     string   `json:"line"`
	Restored []string `json:"restored"`
	Left     []string `json:"left"`
}

func (m *hwProtectRestoreDone) check() error {
	return firstErr(m.hwHead.check(), quarID("record", m.Record), plainStr("reason", m.Reason, 256), plainStr("line", m.Line, maxHelperStr),
		strList("restored", m.Restored, maxQuarEntries, maxHelperStr), strList("left", m.Left, maxQuarEntries, maxHelperStr))
}
