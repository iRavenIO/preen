package serve

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/iRavenIO/preen/core/firewall"
	"github.com/iRavenIO/preen/core/nethist"
	"github.com/iRavenIO/preen/core/netview"
)

// The firewall lists. The window's five list requests:
// fw_list_import and fw_list_export are the engine's own, as the person, and
// call the helper for the list; fw_list_remove, fw_category and fw_log are
// relayed. No path reaches the helper.

const (
	opFwListImport = "fw_list_import"
	opFwListRemove = "fw_list_remove"
	opFwListExport = "fw_list_export"
	opFwCategory   = "fw_category"
	opFwLog        = "fw_log"
	// opFwRuleSet turns one rule on or off by its id; the helper keeps an off
	// rule and enforces nothing of it.
	opFwRuleSet = "fw_rule_set"
	// The helper's ops and replies the engine uses for them.
	opFwListAdd       = "fw_list_add"
	opFwListNames     = "fw_list_names"
	hwFwListPartType  = "fw_list_part"
	hwFwListNamesType = "fw_list_names"
	fwExportedType    = "fw_exported"

	// maxExportNames is the most names an export writes.
	maxExportNames = 300_000
	// maxPartNames and maxPartBytes bound one part of fw_list_add, within the
	// helper's 64 KiB message and its 2,000 names.
	maxPartNames = 2000
	maxPartBytes = 56 << 10
	// maxFwLogCursor is the longest cursor of fw_log.
	maxFwLogCursor = 64
	// maxNamesParts bounds the parts of one fw_list_names read.
	maxNamesParts = maxExportNames/1500 + 2
)

// The sentences of the list requests.
const (
	fwFileText      = "This file could not be read."
	fwFileKindText  = "This is not a regular file."
	fwNoNamesText   = "This file holds no names Preen can use."
	fwExportText    = "The list could not be saved there."
	fwExportTooMany = "This list holds more than 300,000 names."
	fwListGoneText  = "The list changed while it was read. Try again."
	fwGeoExportText = "A geography list has no names to save."
	fwGeoSearchText = "A geography list has no names to show."
)

func init() {
	replyTypes[opFwListAdd] = []string{fwStateMsgType, hwFwListPartType}
	replyTypes[opFwListRemove] = []string{fwStateMsgType}
	replyTypes[opFwCategory] = []string{fwStateMsgType}
	replyTypes[opFwRuleSet] = []string{fwStateMsgType}
	replyTypes[opFwListNames] = []string{hwFwListNamesType}
	replyTypes[opFwLog] = []string{opFwLog}
}

// hwFwListPart says the helper took a part of fw_list_add.
type hwFwListPart struct {
	hwHead
	Part int `json:"part"`
}

func (m *hwFwListPart) check() error {
	if err := m.hwHead.check(); err != nil {
		return err
	}
	if m.Part < 0 {
		return errors.New("part is below 0")
	}
	return nil
}

// hwFwListNames is one part of the names of a list.
type hwFwListNames struct {
	hwHead
	List    string   `json:"list"`
	Name    string   `json:"name"`
	Source  string   `json:"source"`
	Licence string   `json:"licence"`
	Version int64    `json:"version"`
	Count   int      `json:"count"`
	Part    int      `json:"part"`
	Last    bool     `json:"last"`
	Domains []string `json:"domains"`
}

func (m *hwFwListNames) check() error {
	if err := m.hwHead.check(); err != nil {
		return err
	}
	if !firewall.IsBuiltinID(m.List) && !firewall.IsUserListID(m.List) {
		return errors.New("list is not a list id")
	}
	if m.Domains == nil {
		return errors.New("domains is missing")
	}
	if m.Count < 0 || m.Count > maxExportNames || len(m.Domains) > m.Count || m.Part < 0 || m.Version < 0 {
		return errors.New("count, part or version is out of range")
	}
	for _, t := range []struct{ name, s string }{{"name", m.Name}, {"source", m.Source}, {"licence", m.Licence}} {
		if err := netText(t.name, t.s, 4*maxFwListText); err != nil {
			return err
		}
	}
	prev := ""
	for i, d := range m.Domains {
		if c, ok := firewall.CanonicalName(d); !ok || c != d {
			return fmt.Errorf("name %d is not a host name in canonical form", i)
		}
		if i > 0 && d <= prev {
			return errors.New("the names are not sorted or one is there twice")
		}
		prev = d
	}
	return nil
}

// hwFwLog is one page of blocked requests.
type hwFwLog struct {
	hwHead
	netview.LogPage
}

func (m *hwFwLog) check() error {
	if err := m.hwHead.check(); err != nil {
		return err
	}
	if m.Requests == nil {
		return errors.New("requests is missing")
	}
	if len(m.Requests) > maxHistoryPage {
		return fmt.Errorf("requests holds more than %d entries", maxHistoryPage)
	}
	if err := netText("next", m.Next, maxFwLogCursor); err != nil {
		return err
	}
	for i, r := range m.Requests {
		if !r.Blocked {
			return fmt.Errorf("request %d: blocked is not true", i)
		}
		if err := checkLiveRequest(withApp(r.LiveRequest, nethist.Request{AppKey: r.App, App: r.Name}), ^uint64(0)); err != nil {
			return fmt.Errorf("request %d: %w", i, err)
		}
	}
	return nil
}

// fwExportedEvent answers fw_list_export.
type fwExportedEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Count     int    `json:"count"`
}

// fwLogEvent answers fw_log.
type fwLogEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	netview.LogPage
}

// catalogueSpec gives the catalogue entry of a built-in list.
func catalogueSpec(id string) (firewall.ListSpec, bool) {
	for _, l := range firewall.Catalogue() {
		if l.ID == id {
			return l, true
		}
	}
	return firewall.ListSpec{}, false
}

// noteFwLists keeps the list ids of an fw_state the window gets.
func (s *server) noteFwLists(m *hwFwState) {
	ids := make(map[string]bool, len(m.Lists))
	for _, l := range m.Lists {
		ids[l.ID] = true
	}
	s.fwMu.Lock()
	s.fwIDs = ids
	s.fwMu.Unlock()
}

// fwLogFilterOK says whether f is a filter of fw_log: "", "rules",
// "cat:<category>" or "list:<id>".
func fwLogFilterOK(f string) bool {
	switch {
	case f == "" || f == "rules":
		return true
	case strings.HasPrefix(f, "cat:"):
		return firewall.IsCategory(strings.TrimPrefix(f, "cat:"))
	case strings.HasPrefix(f, "list:"):
		id := strings.TrimPrefix(f, "list:")
		return firewall.IsBuiltinID(id) || firewall.IsUserListID(id)
	}
	return false
}

// fwListCheck checks a list request before anything is read or relayed and
// gives the words of a bad request.
func fwListCheck(req request) string {
	has := map[string]bool{"change": req.Change != "", "rule": req.Rule != nil, "rule_id": req.RuleID != "",
		"list": req.List != "", "on": req.On != nil, "id": req.ID != "", "name": req.Name != "", "path": req.Path != "",
		"action": req.Action != "", "category": req.Category != "", "filter": req.Filter != nil,
		"before": req.Before != nil, "limit": req.Limit != nil, "codes": req.Codes != nil, "query": req.Query != nil,
		"offset": req.Offset != nil}
	allowed := map[string][]string{
		opFwListImport: {"path", "name", "action"},
		opFwListRemove: {"id"},
		opFwListExport: {"id", "path"},
		opFwCategory:   {"category", "on"},
		opFwLog:        {"before", "limit", "filter"},
		opFwRuleSet:    {"id", "on"},
		opFwListSearch: {"id", "query", "offset"},
	}[req.Type]
	for f, given := range has {
		if given && !containsString(allowed, f) {
			return fwNotHereText
		}
	}
	switch req.Type {
	case opFwListImport:
		if bad := pathCheck(req.Path); bad != "" {
			return bad
		}
		if err := firewall.CheckUserListName(req.Name); err != nil {
			return strings.TrimPrefix(err.Error(), "firewall: ")
		}
		if req.Action != firewall.ListBlock && req.Action != firewall.ListAllow {
			return "action is block or allow"
		}
	case opFwListRemove:
		if !firewall.IsUserListID(req.ID) {
			return "only your own lists can be removed"
		}
	case opFwListExport:
		if !firewall.IsBuiltinID(req.ID) && !firewall.IsUserListID(req.ID) {
			return "id is not a list"
		}
		if _, geo := firewall.GeographyList(req.ID); geo {
			return fwGeoExportText
		}
		return pathCheck(req.Path)
	case opFwListSearch:
		if !firewall.IsBuiltinID(req.ID) && !firewall.IsUserListID(req.ID) {
			return "id is not a list"
		}
		if _, geo := firewall.GeographyList(req.ID); geo {
			return fwGeoSearchText
		}
		if bad := searchQueryCheck(req.Query); bad != "" {
			return bad
		}
		if _, ok := searchOffset(req.Offset); !ok {
			return searchOffsetText
		}
	case opFwCategory:
		if !firewall.IsCategory(req.Category) {
			return "category is security, ads, content, geography or custom"
		}
		if req.On == nil {
			return "on is missing"
		}
	case opFwRuleSet:
		if !firewall.IsRuleID(req.ID) {
			return "id is not the id of a rule"
		}
		if req.On == nil {
			return "on is missing"
		}
	case opFwLog:
		if req.Before == nil || netText("before", *req.Before, maxFwLogCursor) != nil {
			return fmt.Sprintf("before is at most %d bytes of text", maxFwLogCursor)
		}
		if req.Limit == nil || *req.Limit < 1 || *req.Limit > maxHistoryPage {
			return fmt.Sprintf("limit is 1 to %d", maxHistoryPage)
		}
		if req.Filter == nil || !fwLogFilterOK(*req.Filter) {
			return `filter is "", rules, cat:<category> or list:<id>`
		}
	}
	return ""
}

// pathCheck refuses a path that is not absolute and clean.
func pathCheck(p string) string {
	if p == "" || !filepath.IsAbs(p) || filepath.Clean(p) != p || strings.IndexByte(p, 0) >= 0 || len(p) > 4096 {
		return "path is an absolute, clean path"
	}
	return ""
}

// fwListRequest answers the list requests and fw_rule_set.
func (s *server) fwListRequest(req request) {
	id := req.RequestID
	ctx, ok := s.start(id, req.Type)
	if !ok {
		return
	}
	if bad := fwListCheck(req); bad != "" {
		s.finish(id)
		s.sendError(id, codeBadRequest, bad)
		s.wg.Done()
		return
	}
	if !s.relay.ready() {
		s.finish(id)
		s.sendError(id, codeFwNoHelper, fwNoHelperText)
		s.wg.Done()
		return
	}
	go func() {
		defer s.wg.Done()
		o := &fwOut{id: id}
		switch req.Type {
		case opFwListImport:
			s.fwImport(o, req)
		case opFwListExport:
			s.fwExport(ctx, o, req)
		case opFwLog:
			s.fwLog(ctx, o, req)
		case opFwListSearch:
			s.fwSearch(ctx, o, req)
		default:
			ev := rootCallEvent{List: req.ID}
			switch req.Type {
			case opFwCategory:
				on := *req.On
				ev = rootCallEvent{Category: req.Category, On: &on}
			case opFwRuleSet:
				on := *req.On
				ev = rootCallEvent{RuleID: req.ID, On: &on}
			}
			s.fwStateCall(o, req.Type, ev, nil)
		}
		// The job ends before its last event, as every job does.
		s.finish(id)
		if o.ev != nil {
			s.send(o.ev)
		} else {
			s.sendError(id, o.code, o.msg)
		}
	}()
}

// fwOut is the one answer of a list request, sent once the job has ended.
type fwOut struct {
	id        string
	ev        any
	code, msg string
}

func (o *fwOut) fail(code, msg string) { o.code, o.msg = code, msg }

func (o *fwOut) failure(end callEnd, stopped bool) { o.code, o.msg = fwFailureOf(end, stopped) }

// fwStateCall relays one change whose answer is fw_state and sends it, with
// kept and skipped when given. A change is not cancelled once relayed.
func (s *server) fwStateCall(o *fwOut, op string, ev rootCallEvent, imp *firewall.ListRead) {
	call := s.relayBegin(op, o.id, ev, s.relay.changeWait, nil, nil)
	end := s.relayAwait(context.Background(), call)
	if end.failed() {
		o.failure(end, false)
		return
	}
	m, good := end.reply.v.(*hwFwState)
	if !good {
		o.fail(codeFwFailed, fwFailedText+reasonText(rcBadReply, ""))
		return
	}
	s.noteFwLists(m)
	out := s.fwStateEvent(o.id, m)
	if imp != nil {
		kept, skipped := len(imp.Names), imp.Skipped
		out.Kept, out.Skipped = &kept, &skipped
		if imp.Unreadable > 0 {
			n := imp.Unreadable
			out.SkippedNames, out.SkippedExamples = &n, imp.Examples
		}
	}
	o.ev = out
}

// readListFile reads the file of an import as the person: a regular file,
// never through a link, at most firewall.MaxListFile bytes.
func readListFile(path string) (firewall.ListRead, string) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return firewall.ListRead{}, fwFileKindText
		}
		return firewall.ListRead{}, fwFileText
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return firewall.ListRead{}, fwFileText
	}
	if !fi.Mode().IsRegular() {
		return firewall.ListRead{}, fwFileKindText
	}
	if fi.Size() > firewall.MaxListFile {
		return firewall.ListRead{}, firewall.ErrListFileTooLarge.Error()
	}
	got, err := firewall.ParseListFileDetail(f)
	switch {
	case errors.Is(err, firewall.ErrListFileTooLarge), errors.Is(err, firewall.ErrListFileTooMany):
		return firewall.ListRead{}, err.Error()
	case err != nil:
		return firewall.ListRead{}, fwFileText
	case len(got.Names) == 0:
		return firewall.ListRead{}, fwNoNamesText
	}
	return got, ""
}

// listParts cuts names into the parts of fw_list_add.
func listParts(names []string) [][]string {
	var parts [][]string
	start, size := 0, 0
	for i, n := range names {
		if i-start == maxPartNames || size+len(n)+3 > maxPartBytes {
			parts = append(parts, names[start:i])
			start, size = i, 0
		}
		size += len(n) + 3
	}
	return append(parts, names[start:])
}

// fwImport reads the file, then sends its names to the helper part by part.
// The last part's answer is fw_state, with kept and skipped.
func (s *server) fwImport(o *fwOut, req request) {
	read, bad := readListFile(req.Path)
	names := read.Names
	if bad != "" {
		o.fail(codeBadRequest, bad)
		return
	}
	parts := listParts(names)
	for i, p := range parts {
		part, last := i, i == len(parts)-1
		ev := rootCallEvent{Name: req.Name, Action: req.Action, Domains: p, Part: &part, Last: &last}
		if last {
			s.fwStateCall(o, opFwListAdd, ev, &read)
			return
		}
		call := s.relayBegin(opFwListAdd, o.id, ev, s.relay.changeWait, nil, nil)
		end := s.relayAwait(context.Background(), call)
		if end.failed() {
			o.failure(end, false)
			return
		}
		if m, good := end.reply.v.(*hwFwListPart); !good || m.Part != part {
			o.fail(codeFwFailed, fwFailedText+reasonText(rcBadReply, ""))
			return
		}
	}
}

// fwExport reads the names of the list from the helper, part by part, and
// writes them as a hosts file.
func (s *server) fwExport(ctx context.Context, o *fwOut, req request) {
	names, first, ok := s.fwNames(ctx, o, req.ID)
	if !ok {
		return
	}
	info := firewall.ListInfo{Available: true, Name: first.Name, Source: first.Source, Licence: first.Licence}
	if bad := writeHostsFile(req.Path, info, names, s.now()); bad != "" {
		o.fail(codeFwFailed, bad)
		return
	}
	o.ev = fwExportedEvent{Type: fwExportedType, RequestID: o.id, Count: len(names)}
}

// fwNames reads all the names of list id from the helper, part by part. It
// gives the names and the first part; on false the failure is in o.
func (s *server) fwNames(ctx context.Context, o *fwOut, id string) ([]string, *hwFwListNames, bool) {
	first, ok := s.fwNamesPart(ctx, o, id, 0)
	if !ok {
		return nil, nil, false
	}
	names, ok := s.fwNamesAfter(ctx, o, id, first)
	return names, first, ok
}

// fwNamesPart reads one part of the names of list id and checks that it is
// that part of that list.
func (s *server) fwNamesPart(ctx context.Context, o *fwOut, id string, part int) (*hwFwListNames, bool) {
	p := part
	call := s.relayBegin(opFwListNames, o.id, rootCallEvent{List: id, Part: &p}, s.relay.shortWait, nil, nil)
	end := s.relayAwait(ctx, call)
	if end.failed() {
		o.failure(end, ctx.Err() != nil)
		return nil, false
	}
	m, good := end.reply.v.(*hwFwListNames)
	if !good || m.List != id || m.Part != part {
		o.fail(codeFwFailed, fwFailedText+reasonText(rcBadReply, ""))
		return nil, false
	}
	return m, true
}

// fwNamesAfter reads the parts after first, which is part 0, and checks them
// all: the same version and count, names strictly rising, at most
// maxExportNames, and as many names as the count says.
func (s *server) fwNamesAfter(ctx context.Context, o *fwOut, id string, first *hwFwListNames) ([]string, bool) {
	var names []string
	m := first
	for part := 0; ; part++ {
		if part == maxNamesParts {
			o.fail(codeBadRequest, fwExportTooMany)
			return nil, false
		}
		if part > 0 {
			var ok bool
			if m, ok = s.fwNamesPart(ctx, o, id, part); !ok {
				return nil, false
			}
			if m.Version != first.Version || m.Count != first.Count {
				o.fail(codeFwFailed, fwListGoneText)
				return nil, false
			}
		}
		if len(names) > 0 && len(m.Domains) > 0 && m.Domains[0] <= names[len(names)-1] {
			o.fail(codeFwFailed, fwFailedText+reasonText(rcBadReply, ""))
			return nil, false
		}
		names = append(names, m.Domains...)
		if len(names) > maxExportNames {
			o.fail(codeBadRequest, fwExportTooMany)
			return nil, false
		}
		if m.Last {
			break
		}
	}
	if len(names) != first.Count {
		o.fail(codeFwFailed, fwListGoneText)
		return nil, false
	}
	return names, true
}

// writeHostsFile writes the hosts file at path as the person: the folder must
// exist; the file is written to a new file next to it, never through a link,
// and renamed over path only when path is absent or a regular file.
func writeHostsFile(path string, info firewall.ListInfo, names []string, at time.Time) string {
	dir := filepath.Dir(path)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return fwExportText
	}
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return fwExportText
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fwExportText
	}
	tmp := filepath.Join(dir, "."+filepath.Base(path)+"."+firewall.NewID()+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return fwExportText
	}
	w := bufio.NewWriter(f)
	err = firewall.WriteHosts(w, info, names, at)
	if err == nil {
		err = w.Flush()
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		// The target is checked again just before the rename: a link put
		// there meanwhile is refused, not replaced.
		if fi, lerr := os.Lstat(path); lerr == nil && !fi.Mode().IsRegular() {
			err = errors.New("not a regular file")
		}
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return fwExportText
	}
	return ""
}

// fwLog relays fw_log and checks the page: at most limit requests, each a
// blocked request as a history page holds it, each list id well formed. A
// list that is gone since (removed, or its file skipped) keeps its requests.
func (s *server) fwLog(ctx context.Context, o *fwOut, req request) {
	before, limit, filter := *req.Before, *req.Limit, *req.Filter
	call := s.relayBegin(opFwLog, o.id, rootCallEvent{Before: &before, Limit: limit, Filter: &filter}, s.relay.shortWait, nil, nil)
	end := s.relayAwait(ctx, call)
	if end.failed() {
		o.failure(end, ctx.Err() != nil)
		return
	}
	m, good := end.reply.v.(*hwFwLog)
	if !good || len(m.Requests) > limit {
		o.fail(codeFwFailed, fwFailedText+reasonText(rcBadReply, ""))
		return
	}
	for _, r := range m.Requests {
		if id := r.BlockedList; id != "" && !firewall.IsBuiltinID(id) && !firewall.IsUserListID(id) {
			o.fail(codeFwFailed, fwFailedText+reasonText(rcBadReply, ""))
			return
		}
	}
	o.ev = fwLogEvent{Type: opFwLog, RequestID: o.id, LogPage: m.LogPage}
}
