// Package serve is the line protocol behind `preen serve`: one JSON object per
// line in and out, so that the app can drive the engine from another
// process. It only calls the engine. It holds no safety rules of its own: no
// path checks and no selection rules, and no request takes a path to remove.
package serve

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/iRavenIO/preen/core/access"
	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/disk"
	"github.com/iRavenIO/preen/core/dupes"
	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/memory"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/plan"
	"github.com/iRavenIO/preen/core/protect/scan"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/runlock"
	"github.com/iRavenIO/preen/core/scanner"
	"github.com/iRavenIO/preen/core/sizes"
	"github.com/iRavenIO/preen/core/startup"
	"github.com/iRavenIO/preen/core/vitals"
)

// Engine is the part of *engine.Engine that serve uses. Tests can stand in
// a fake for it.
type Engine interface {
	Scan(ctx context.Context, modules []string, emit func(scanner.Item)) (*scanner.Session, error)
	Plan(req plan.Request) (*plan.Plan, error)
	ExecuteWith(ctx context.Context, planID string, dryRun bool, opts engine.ExecuteOptions, emit func(executor.Result)) (engine.Outcome, error)
	Records() *records.Store
	Catalogue() *catalogue.Catalogue
	MemorySnapshot(ctx context.Context) (*memory.Snapshot, error)
	MemoryQuit(ctx context.Context, snapshotID, row string, force bool) (memory.Result, error)
	MemoryFree(ctx context.Context) (memory.FreeResult, error)
	StartupSnapshot(ctx context.Context) (*startup.Snapshot, error)
	StartupChange(ctx context.Context, snapshotID, row, action string, dryRun bool) (startup.Result, error)
}

// stagedEngine is an Engine that can tell when a module reaches a stage of its
// scan. *engine.Engine is one; a stand-in that is not simply sends no stages.
type stagedEngine interface {
	ScanStaged(ctx context.Context, modules []string, emit func(scanner.Item), stage func(module, stage string)) (*scanner.Session, error)
}

// optionsEngine is an Engine that takes the options of a scan (the folder, the
// least size and the recent window of the files module). *engine.Engine is one;
// a stand-in that is not refuses a scan that carries options.
type optionsEngine interface {
	ScanWith(ctx context.Context, modules []string, opts scanner.ScanOptions, emit func(scanner.Item), stage func(module, stage string)) (*scanner.Session, error)
}

// progressEvery is the least time between two progress events of one scan.
const progressEvery = 200 * time.Millisecond

// Run reads requests from in until it ends and writes events to out. errw
// gets diagnostics only. When in ends, running scans are cancelled at once
// and a running plan finishes its current item, writes its log and reports
// the rest as skipped. Run returns when everything has stopped. It returns
// an error only if out could not be written.
//
// Run reads in on the calling goroutine and never starts a reader of its
// own, so it leaves nothing behind. A cancelled ctx stops the running work
// the same way, but Run itself returns only once in has delivered its next
// line or its end.
func Run(ctx context.Context, eng Engine, version string, in io.Reader, out io.Writer, errw io.Writer) error {
	s := newServer(eng, version, out, errw)
	return s.run(ctx, in)
}

// freeFunc reports free space on the volume that holds path.
type freeFunc func(path string) (raw, withPurgeable int64, err error)

type job struct {
	kind   string // "scan" or "execute"
	cancel context.CancelFunc
	// ctl skips steps of a running Overview. It is nil for every other job.
	ctl *engine.OverviewControl
}

type server struct {
	// extMu guards extBusy, set while an extension is changed, and extLast, the
	// rows of the last extensions_list the window got.
	extMu   sync.Mutex
	extBusy bool
	extLast map[string]extensionPick
	// browserExtensions lists the extensions of browsers. extSigner replaces
	// the reader of signatures when a test sets it.
	browserExtensions func(context.Context, scan.Options) (scan.ExtensionList, error)
	extSigner         scanner.BundleSigner

	// updMu guards updBusy, set while updates are checked, and updLast, the
	// rows of the last updates list the window got.
	updMu   sync.Mutex
	updBusy bool
	updLast map[string]updatePick
	updatesSeam
	// selfBusy is set while Preen looks for or downloads its own update (updMu).
	selfBusy bool

	// wifiMu guards wifiLast, the last Wi-Fi list the window got.
	wifiMu   sync.Mutex
	wifiLast *wifiSnapshot
	// maintMu guards maintBusy, set while a maintenance task runs, and
	// maintLast, the last list of snapshots the window got.
	maintMu   sync.Mutex
	maintBusy bool
	maintLast *snapshotList
	// fwMu guards fwIDs, the list ids of the last fw_state the window got.
	fwMu  sync.Mutex
	fwIDs map[string]bool
	// fwNamesCache keeps the names of the last list fw_list_search read.
	fwNamesCache fwNamesCache

	eng Engine
	// openedOwed is set once the owed reopens were looked at.
	openedOwed bool
	// kept are the checked updates whose apps still ran, oldest first (mu).
	kept    []*keptUpdate
	version string
	errw    io.Writer
	free    freeFunc
	// volume measures the volume of the folder of a scan with sizes.
	volume func(path string) (total, raw, withPurgeable int64, err error)
	home   func() (string, error)
	now    func() time.Time
	probe  access.Prober

	outMu  sync.Mutex
	out    io.Writer
	outErr error

	ctx    context.Context
	stop   context.CancelFunc
	wg     sync.WaitGroup
	mu     sync.Mutex
	jobs   map[string]*job
	errwMu sync.Mutex

	// Used by the loop goroutine only.
	helloDone bool
	mismatch  string

	// The relay to the root helper and what serve keeps for it.
	relay *relay
	uid   func() uint32
	root  rootState

	// vit reads the figures of the vitals request. It lives as long as the
	// server and is safe for one caller only: vitMu is held around each Read.
	vit   vitalsReader
	vitMu sync.Mutex

	// net answers net_snapshot and net_map (net.go).
	net netTaker

	// The Protection scan and the keep list (protect.go).
	protectState
	// The check of agent files and its keep list (agents.go).
	agentsState
	// The Protection requests that go to the root helper (protectroot.go).
	protectRootState
	// The network history (nethist.go).
	histState
	// The agents' log (agentlog.go).
	agentlogState
}

func newServer(eng Engine, version string, out, errw io.Writer) *server {
	if errw == nil {
		errw = io.Discard
	}
	return &server{
		eng: eng, version: version, out: out, errw: errw,
		free:              disk.Free,
		volume:            disk.Volume,
		browserExtensions: scan.ListExtensions,
		home:              func() (string, error) { return paths.Expand("~") },
		now:               time.Now,
		probe:             access.Real(),
		jobs:              map[string]*job{},
		relay:             newRelay(),
		uid:               func() uint32 { return uint32(os.Getuid()) },
		root:              newRootState(),
		vit:               vitals.NewReader(),
		net:               newRealNet(version),

		protectState:  protectState{protScan: scan.Scan, protFile: scan.ScanFile},
		agentlogState: newAgentlogState(),
	}
}

func (s *server) run(ctx context.Context, in io.Reader) error {
	s.ctx, s.stop = context.WithCancel(ctx)
	defer s.stop()
	s.histDefaults()

	rd := bufio.NewReaderSize(in, 64<<10)
	for s.ctx.Err() == nil {
		line, tooLong, err := readLine(rd)
		switch {
		case tooLong:
			s.sendError("", codeBadRequest, "request line is longer than 5 MiB and was dropped")
		case len(bytes.TrimSpace(line)) > 0:
			s.handle(line)
		}
		if err != nil {
			if err != io.EOF {
				s.diag("read: %v", err)
			}
			break
		}
	}
	// The input is gone: cancel every scan, let a run finish its current item.
	// Nobody is left to answer an open call of the relay, so they end now.
	s.stop()
	s.relayEndAll(rcNoAnswer, "the app went away")
	s.wg.Wait()
	s.fwNamesCache.stop()
	s.dropKept()
	// The engine's own network history stores what is open as ended.
	s.closeOwn(false)
	s.outMu.Lock()
	defer s.outMu.Unlock()
	return s.outErr
}

// readLine reads one line without its newline. A line longer than maxLine is
// read to its end and dropped, and tooLong is set. At the end of input it
// returns what is left with io.EOF.
func readLine(rd *bufio.Reader) (line []byte, tooLong bool, err error) {
	for {
		chunk, e := rd.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > maxLine+2 {
				tooLong, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		if e == bufio.ErrBufferFull {
			continue
		}
		err = e
		break
	}
	if tooLong {
		return nil, true, err
	}
	line = bytes.TrimRight(line, "\r\n")
	if len(line) > maxLine {
		return nil, true, err
	}
	return line, false, err
}

func (s *server) diag(format string, args ...any) {
	s.errwMu.Lock()
	defer s.errwMu.Unlock()
	fmt.Fprintf(s.errw, "preen serve: "+format+"\n", args...)
}

// send writes one event as one line. The first failed write means the other
// side is gone: scans are cancelled, a run stops after its current item (the
// rest is logged as skipped), and no further write is attempted.
func (s *server) send(ev any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(ev); err != nil {
		s.diag("encode event: %v", err)
		return
	}
	s.outMu.Lock()
	if s.outErr == nil {
		if _, err := s.out.Write(buf.Bytes()); err != nil {
			s.outErr = err
			s.stop()
		}
	}
	s.outMu.Unlock()
}

func (s *server) sendError(id, code, msg string) {
	s.send(errorEvent{Type: "error", RequestID: id, Code: code, Message: msg})
}

// handle parses and answers one request line.
func (s *server) handle(line []byte) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(line, &raw); err != nil || raw == nil {
		s.sendError("", codeBadRequest, "the line is not a JSON object")
		return
	}
	var id string
	if r, ok := raw["request_id"]; ok {
		_ = json.Unmarshal(r, &id)
	}
	if id == "" {
		s.sendError("", codeBadRequest, "the request has no request_id")
		return
	}
	// Only a root_reply may be longer than 1 MiB: it can carry the helper's
	// startup_rows. Every other line is refused here, with its id.
	if len(line) > maxPlainLine {
		var typ string
		_ = json.Unmarshal(raw["type"], &typ)
		if typ != "root_reply" {
			s.sendError(id, codeBadRequest, "request line is longer than 1 MiB and was dropped")
			return
		}
	}
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		s.sendError(id, codeBadRequest, "the request has a field of the wrong type: "+err.Error())
		return
	}

	if s.mismatch != "" {
		s.sendError(id, codeProtocolMismatch, s.mismatch)
		return
	}
	if req.Type == "hello" {
		s.hello(req)
		return
	}
	if !s.helloDone {
		s.sendError(id, codeHelloRequired, "the first request must be hello")
		return
	}
	switch req.Type {
	case "reopen_owed":
		s.reopenOwed(req)
	case "status":
		s.status(req)
	case dataStateType:
		s.dataState(req, raw)
	case dataIndexType:
		s.dataIndex(req, raw)
	case dataClearType:
		s.dataClear(req, raw)
	case dataInstallType:
		s.dataInstall(req, raw)
	case "scan":
		s.scan(req)
	case "cancel":
		s.cancel(req)
	case "plan":
		s.plan(req)
	case "execute":
		s.execute(req)
	case "ignore":
		s.ignore(req)
	case "roots":
		s.roots(req)
	case "memory":
		s.memorySnapshot(req)
	case "vitals":
		s.vitals(req)
	case "net_snapshot":
		s.netSnapshot(req)
	case "net_map":
		s.netMap(req)
	case netShapesType:
		s.netShapes(req, raw)
	case geoSearchType:
		s.geoSearch(req, raw)
	case "agents_scan":
		s.agentsScan(req)
	case "agents_ignore":
		s.agentsIgnore(req)
	case "agents_plan":
		s.agentsPlan(req)
	case "agents_text":
		s.agentsText(req)
	case "agents_execute":
		s.agentsExecute(req)
	case "protect_scan":
		s.protectScan(req)
	case "protect_file":
		s.protectFile(req)
	case "protect_check":
		s.protectCheck(req)
	case "protect_ignore":
		s.protectIgnore(req)
	case "protect_plan":
		s.protectPlan(req)
	case "protect_execute":
		s.protectExecute(req)
	case "quit":
		s.memoryQuit(req)
	case "free":
		s.memoryFree(req)
	case "startup":
		s.startupSnapshot(req)
	case "extensions_list":
		s.extensionsList(req, raw)
	case "extension_set":
		s.extensionSet(req, raw)
	case "updates_check":
		s.updatesCheck(req, raw)
	case "self_check", "self_fetch":
		s.selfUpdate(req, raw)
	case "update_install":
		s.updateInstall(req, raw)
	case "wifi_list":
		s.wifiList(req)
	case "wifi_forget":
		s.wifiForget(req)
	case "maintenance_state":
		s.maintenanceState(req, raw)
	case "maintenance_run":
		s.maintenanceRun(req, raw)
	case "snapshots_delete":
		s.snapshotsDelete(req, raw)
	case "startup_reset":
		s.startupReset(req)
	case "startup_change":
		s.startupChange(req)
	case "quit_decision":
		s.quitDecision(req)
	case "permissions":
		s.permissionsSnapshot(req)
	case "permissions_reset":
		s.permissionsReset(req)
	case "helper_state":
		s.helperState(req)
	case "root_event":
		s.rootEvent(req)
	case "root_reply":
		s.rootReply(req)
	case "root_moves":
		s.rootMoves(req)
	case "root_restore":
		s.rootRestore(req)
	case "protect_quarantine":
		s.protectQuarantine(req)
	case "protect_restore":
		s.protectRestore(req)
	case "protect_root_quarantine":
		s.protectRootQuarantine(req)
	case "protect_root_restore":
		s.protectRootRestore(req)
	case "protect_root_plan":
		s.protectRootPlan(req)
	case "protect_root_execute":
		s.protectRootExecute(req)
	case opFwList, opFwChange, opFwEnable, opFwStrict, opFwLists:
		s.firewall(req)
	case opFwAsks, opFwAnswer:
		s.fwQuestions(req)
	case opFwListImport, opFwListRemove, opFwListExport, opFwCategory, opFwLog, opFwRuleSet, opFwListSearch:
		s.fwListRequest(req)
	case opNetLive:
		s.netLive(req)
	case opNetHistory:
		s.netHistory(req)
	case opNetHistoryClear:
		s.netHistoryClear(req)
	case opNetHistoryRecord:
		s.netHistoryRecord(req)
	case opAgentLogState, opAgentLogSet, opAgentLogList, opAgentLogEntries, opAgentLogUsage, opAgentLogSessions,
		opAgentLogActivity, opAgentLogWatch, opAgentLogClear, opAgentLogExport,
		opAgentLogSession, opAgentLogLanes, opAgentLogSteps, opAgentLogStep,
		opAgentLogFiles, opAgentLogContext, opAgentLogPrograms,
		opAgentLogPause, opAgentLogContinue, opAgentLogStop, opAgentLogHeld,
		opAgentLogCut, opAgentLogUncut, opAgentLogCuts, opAgentLogLooking,
		opAgentLogHoldList, opAgentLogHold:
		s.agentLogRequest(req, raw)
	default:
		s.sendError(id, codeUnknownRequest, fmt.Sprintf("unknown request type %q", req.Type))
	}
}

func (s *server) hello(req request) {
	got, err := strconv.Atoi(req.Protocol.String())
	if err != nil || got != ProtocolVersion {
		want := req.Protocol.String()
		if want == "" {
			want = "none"
		}
		s.mismatch = fmt.Sprintf("the app speaks protocol %s, this engine speaks protocol %d; every request is refused", want, ProtocolVersion)
		s.sendError(req.RequestID, codeProtocolMismatch, s.mismatch)
		return
	}
	s.helloDone = true
	mods := []moduleBody{}
	for _, m := range s.eng.Catalogue().Modules() {
		b := moduleBody{ID: m.ID, Title: m.Title, Summary: m.Summary, Groups: []groupRef{}}
		for _, g := range m.Groups {
			b.Groups = append(b.Groups, groupRef{ID: g.ID, Title: g.Title})
		}
		mods = append(mods, b)
	}
	caps := []string{"memory", "startup", "delete-permanently", "root-helper", "startup-root", "uninstall-root", "vitals", "protect", "protect-file", "protect-root", "protect-root-file", "agents", "agents-access", "agentlog", "wifi-networks", "maintenance", "extensions-list", "updates-check", "update-install", "protect-check", "self-update"}
	if _, ok := s.overviewEngine(); ok {
		caps = append(caps, "overview")
		if _, ok := s.eng.(overviewOnlyEngine); ok {
			caps = append(caps, "overview-only")
		}
	}
	if _, ok := s.eng.(optionsEngine); ok {
		caps = append(caps, "similar-photos")
	}
	if _, ok := s.eng.(uninstallEngine); ok {
		caps = append(caps, "quit-to-uninstall")
	}
	if _, ok := s.eng.(permissionsEngine); ok {
		caps = append(caps, "permissions", "permissions-leftovers")
	}
	caps = append(caps, "firewall", "firewall-lists", "network", "network-history", "geo-places")
	s.send(helloEvent{Type: "hello", RequestID: req.RequestID, Protocol: ProtocolVersion, Version: s.version, Modules: mods, LogPath: s.logPath(), Capabilities: caps})
}

// reopenOwed answers reopen_owed. The opening goes on beside the other
// requests, and only the first one of the window's engine opens anything.
func (s *server) reopenOwed(req request) {
	o, ok := s.eng.(owedOpener)
	ok = ok && !s.openedOwed
	s.openedOwed = true
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		names := []string{}
		if ok {
			names = append(names, o.OpenOwed(context.Background())...)
		}
		s.send(reopenedEvent{Type: "reopened", RequestID: req.RequestID, Names: names})
	}()
}

// status answers with the Full Disk Access state and the state of each
// location that needs it. It is not a job: it may run during a scan and it
// cannot be cancelled.
func (s *server) status(req request) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		st := s.probe.Check()
		cat := s.eng.Catalogue()
		ev := statusEvent{Type: "status", RequestID: req.RequestID, Version: s.version,
			FullDiskAccess: st.FullDiskAccess, Locations: []locationBody{}, LogPath: s.logPath()}
		for _, l := range st.Locations {
			ev.Locations = append(ev.Locations, locationBody{ID: l.Location.ID, Title: cat.GroupTitle(l.Location.ID), State: l.State})
		}
		s.send(ev)
	}()
}

// logPath is the operations log of the engine, or "" if it has no records.
func (s *server) logPath() string {
	if st := s.eng.Records(); st != nil {
		return st.LogPath()
	}
	return ""
}

// start registers a job under id and returns its context. It reports false,
// and sends an error, if the id is already in use by a running job.
func (s *server) start(id, kind string) (context.Context, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		// The front end is gone or the server is stopping: no new work.
		return nil, false
	}
	if _, busy := s.jobs[id]; busy {
		s.sendError(id, codeBadRequest, "request_id is already in use by a running "+s.jobs[id].kind)
		return nil, false
	}
	if code, msg := s.updateClash(kind); code != "" {
		s.sendError(id, code, msg)
		return nil, false
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.jobs[id] = &job{kind: kind, cancel: cancel}
	s.wg.Add(1)
	return ctx, true
}

// finish unregisters a job. It runs before the job's last event, so a client
// that has seen that event can reuse the id and gets unknown-target if it
// cancels.
func (s *server) finish(id string) {
	s.mu.Lock()
	if j := s.jobs[id]; j != nil {
		j.cancel()
		delete(s.jobs, id)
	}
	s.mu.Unlock()
}

func (s *server) cancel(req request) {
	s.mu.Lock()
	j := s.jobs[req.Target]
	s.mu.Unlock()
	if req.Target == "" || j == nil {
		s.sendError(req.RequestID, codeUnknownTarget, fmt.Sprintf("no running scan or run has request_id %q", req.Target))
		return
	}
	if req.Step != "" {
		// Skip one step of a running Overview; the Overview itself goes on.
		if j.ctl == nil {
			s.sendError(req.RequestID, codeUnknownTarget, fmt.Sprintf("request %q is not a running Overview", req.Target))
			return
		}
		if err := j.ctl.Skip(req.Step); err != nil {
			s.sendError(req.RequestID, codeUnknownTarget, err.Error())
		}
		return
	}
	j.cancel()
}

func (s *server) scan(req request) {
	var oe overviewEngine
	if req.Overview {
		var ok bool
		switch oe, ok = s.overviewEngine(); {
		case len(req.Modules) > 0:
			s.sendError(req.RequestID, codeBadRequest, "an overview scan picks its own steps: modules must be empty")
			return
		case !ok:
			s.sendError(req.RequestID, codeBadRequest, "this engine has no overview")
			return
		}
	} else if len(req.Skip) > 0 {
		s.sendError(req.RequestID, codeBadRequest, "skip is for an overview scan")
		return
	} else if req.Only != nil || req.Base != "" {
		s.sendError(req.RequestID, codeBadRequest, "only and base are for an overview scan")
		return
	}
	if oe != nil && !s.checkOnly(req) {
		return
	}
	if req.hasFilesOptions() {
		_, can := s.eng.(optionsEngine)
		switch {
		case req.Overview || !containsString(req.Modules, scanner.FilesModule):
			s.sendError(req.RequestID, codeBadRequest, "folder, min_size, recent_days, duplicates, images and sizes are options of a scan of the files module")
			return
		case req.Duplicates && req.Images:
			s.sendError(req.RequestID, codeBadRequest, scanner.ImagesAlone)
			return
		case !can:
			s.sendError(req.RequestID, codeBadRequest, "this engine takes no scan options")
			return
		}
	}
	ctx, ok := s.start(req.RequestID, "scan")
	if !ok {
		return
	}
	if oe != nil {
		ctl := engine.NewOverviewControl()
		s.mu.Lock()
		s.jobs[req.RequestID].ctl = ctl
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			s.doOverview(ctx, req, oe, ctl)
		}()
		return
	}
	go func() {
		defer s.wg.Done()
		s.doScan(ctx, req)
	}()
}

func (s *server) doScan(ctx context.Context, req request) {
	id := req.RequestID
	var (
		mu       sync.Mutex
		items    int
		bytesSum int64
		lastProg time.Time
		lastDup  time.Time
		dupOver  bool // the last message of the duplicate scan said that nothing is left
	)
	// tick counts one item of either engine and sends the progress event when
	// it is due.
	tick := func(size int64) {
		mu.Lock()
		items++
		bytesSum += size
		n, b := items, bytesSum
		due := lastProg.IsZero() || s.now().Sub(lastProg) >= progressEvery
		if due {
			lastProg = s.now()
		}
		mu.Unlock()
		if due {
			s.send(progressEvent{Type: "progress", RequestID: id, Items: n, Bytes: b})
		}
	}
	var rs *rootScan
	var sawNeedsHelper atomic.Bool
	emit := func(it scanner.Item) {
		body := s.itemOf(it)
		if body.NeedsHelper {
			sawNeedsHelper.Store(true)
		}
		// The row of an app that only an administrator can move waits for the root
		// part, and so does a plug-in of /Library, which the root part lists too.
		if rs.personItem(it, body) || rs.heldPlugin(it, body) {
			return
		}
		s.send(itemEvent{Type: "item", RequestID: id, Item: body})
		tick(it.CountedSize())
	}
	// The root part of the scan goes to the helper at the same time, when the
	// helper is ready and a module of this scan has system entries.
	rootMods := s.rootModules(req.Modules)
	if len(rootMods) > 0 && s.relay.ready() {
		rs = s.startRootScan(id, rootMods, tick)
	}
	var sess *scanner.Session
	var err error
	stage := func(_, st string) {
		mu.Lock()
		n, b := items, bytesSum
		mu.Unlock()
		s.send(progressEvent{Type: "progress", RequestID: id, Items: n, Bytes: b, Stage: st})
	}
	if oe, ok := s.eng.(optionsEngine); ok && req.hasFilesOptions() {
		fo := scanner.FilesOptions{Folder: req.Folder, MinSize: req.MinSize, RecentDays: req.RecentDays,
			Duplicates: req.Duplicates, Images: req.Images}
		if req.Duplicates {
			// While the hasher reads, the progress says how much it has read and
			// how much it may still read. The word that nothing is left always goes out.
			fo.DupProgress = func(p dupes.Progress) {
				mu.Lock()
				n, b := items, bytesSum
				due := lastDup.IsZero() || s.now().Sub(lastDup) >= progressEvery || p.Left == 0 && !dupOver
				dupOver = p.Left == 0
				if due {
					lastDup = s.now()
				}
				mu.Unlock()
				if due {
					read, left := p.Read, p.Left
					s.send(progressEvent{Type: "progress", RequestID: id, Items: n, Bytes: b, Stage: "duplicates",
						ReadBytes: &read, ReadLeft: &left})
				}
			}
		}
		sess, err = oe.ScanWith(ctx, req.Modules, scanner.ScanOptions{Files: fo}, emit, stage)
	} else if se, ok := s.eng.(stagedEngine); ok {
		sess, err = se.ScanStaged(ctx, req.Modules, emit, stage)
	} else {
		sess, err = s.eng.Scan(ctx, req.Modules, emit)
	}
	cancelled := sess != nil && sess.State() == scanner.Cancelled
	if sess == nil && err != nil && ctx.Err() != nil {
		cancelled = true
	}
	// The scan is not done before the root part is: it ends, or fails into a
	// note. When the person's own scan failed, the root part is given up.
	var rootOut rootScanOutcome
	if rs != nil {
		if err != nil && !cancelled {
			s.abandonRootScan(rs)
			s.flushRootApps(ctx, rs, false)
		} else {
			rootOut = s.finishRootScan(ctx, rs)
			rootOut.notes = append(rootOut.notes, s.flushRootApps(ctx, rs, rootOut.ok)...)
		}
		// A cancel that came while the root part was awaited counts too: the
		// answer must not depend on whether it came before or after the
		// person's own scan ended.
		if ctx.Err() != nil && err == nil {
			cancelled = true
		}
	}
	// The tree of folder sizes comes after the items, while the scan can still
	// be cancelled.
	var sizeNotes []noteBody
	if req.Sizes && err == nil && !cancelled && sess != nil {
		prog := func(entries, b int64) {
			mu.Lock()
			due := lastProg.IsZero() || s.now().Sub(lastProg) >= progressEvery
			if due {
				lastProg = s.now()
			}
			mu.Unlock()
			if due {
				s.send(progressEvent{Type: "progress", RequestID: id, Items: int(entries), Bytes: b, Stage: "sizes"})
			}
		}
		var stoppedSizes bool
		sizeNotes, stoppedSizes = s.sendSizes(ctx, id, req.Folder, sess, prog)
		if stoppedSizes {
			cancelled = true
		}
	}
	stopped := cancelled || ctx.Err() != nil
	s.finish(id)
	switch {
	case cancelled:
	case errors.Is(err, scanner.ErrUnknownModule):
		s.sendError(id, codeUnknownModule, err.Error())
		return
	case errors.Is(err, scanner.ErrFilesOption):
		s.sendError(id, codeBadRequest, err.Error())
		return
	case errors.Is(err, engine.ErrBusy):
		s.sendError(id, codeBusy, err.Error())
		return
	case err != nil:
		s.sendError(id, codeScanFailed, err.Error())
		return
	}

	done := scanDoneEvent{Type: "scan_done", RequestID: id, State: "finished", Notes: []noteBody{}, Groups: []groupBody{}}
	if cancelled {
		done.State = "cancelled"
	}
	if sess != nil {
		done.Session = sess.ID()
		for _, n := range sess.Notes() {
			done.Notes = append(done.Notes, noteBody{Rule: n.RuleID, Path: n.Path, Reason: n.Reason, Detail: n.Detail, Bytes: n.Bytes})
		}
		done.Notes = append(done.Notes, sizeNotes...)
		for _, g := range sess.Groups() {
			done.Groups = append(done.Groups, groupBodyOf(g, s.eng.Catalogue().GroupTitle(g.ID)))
		}
	}
	s.flushRootPlugins(id, &done, rs)
	dropDoubleOthers(&done, rs, rootOut.ok)
	if len(rootMods) > 0 {
		s.mergeRoot(&done, rootMods, rs, rootOut, stopped, sawNeedsHelper.Load())
	}
	if home, herr := s.home(); herr != nil {
		s.diag("free space: %v", herr)
	} else if raw, withP, ferr := s.free(home); ferr != nil {
		s.diag("free space: %v", ferr)
	} else {
		done.Free = freeBody{Raw: raw, WithPurgeable: withP}
	}
	if req.Sizes && !cancelled {
		done.Volume = s.volumeOf(req.Folder)
	}
	s.send(done)
}

// volumeOf measures the volume of a scanned folder, "" for the home; nil when
// it cannot be read.
func (s *server) volumeOf(folder string) *volumeBody {
	if folder == "" {
		home, err := s.home()
		if err != nil {
			return nil
		}
		folder = home
	}
	total, raw, withP, err := s.volume(folder)
	if err != nil || total <= 0 {
		s.diag("volume of the folder: %v", err)
		return nil
	}
	return &volumeBody{Total: total, Free: raw, FreePurgeable: withP}
}

func (s *server) itemOf(it scanner.Item) itemBody {
	b := itemBody{
		ID: it.ID, Path: it.Path, Rule: it.RuleID, Module: it.Module, Group: it.Group, Title: it.Title,
		Risk: string(it.Risk), Remove: string(it.Remove), Preselected: it.Preselected,
		SizeOnDisk: it.SizeOnDisk, NominalSize: it.NominalSize, Partial: it.Partial,
		Blocked: it.Blocked, BlockedBy: it.BlockedBy, ViaFinder: it.ViaFinder, Note: it.Note, NeedsHelper: it.NeedsHelper,
		Label: it.Label, SizeFromTool: it.SizeFromTool, ToolRefuses: it.ToolRefuses, Members: it.MemberNames(),
		AppKey: it.AppKey, App: it.App, AppName: it.AppName, Part: it.Part, Match: it.Match,
		Holds: it.Holds, AppDefault: it.AppDefault, Unused: it.Unused,
		CanDeletePermanently: s.canDeletePermanently(it),
	}
	if it.Blocked == scanner.BlockedOwnerRunning {
		b.OwnerID, b.OwnerQuittable, b.OwnerKind = it.BlockedOwner, it.OwnerQuittable, it.OwnerKind
	}
	if len(it.AppKeys) > 0 {
		b.AppKeys = append([]string{}, it.AppKeys...)
	}
	if it.Remove == catalogue.RemoveCommand && len(it.Command) > 0 {
		b.Command = append([]string{}, it.Command...)
	}
	if it.Remove == catalogue.RemoveCommand {
		if en, ok := s.eng.Catalogue().Entry(it.RuleID); ok {
			b.Tool = en.Tool
		}
	}
	if !it.LastUsed.IsZero() {
		t := it.LastUsed.UTC().Format(time.RFC3339)
		b.LastUsed = &t
	}
	if scanner.IsFiles(it) {
		s.filesFields(&b, it)
	}
	if it.Module == scanner.ExtensionsModule {
		b.Kind, b.Version, b.Identifier, b.Developer = it.Kind, it.Version, it.Identifier, it.Developer
	}
	return b
}

// filesFields sets the fields of an item of the files module.
func (s *server) filesFields(b *itemBody, it scanner.Item) {
	b.Kind, b.Package, b.LastOpenedSource = it.Kind, it.Package, it.LastUsedSource
	b.SharesBlocks, b.HardLinks, b.Synced = it.SharesBlocks, it.HardLinks, it.Synced
	b.Recent, b.OpenBy, b.OpenUnknown, b.Elsewhere = it.Recent, it.OpenBy, it.OpenUnknown, it.Elsewhere
	b.Locked, b.ElsewhereInside = it.Locked, it.ElsewhereInside
	b.Source, b.Folder = it.Source, it.Folder
	b.DupGroup, b.DupKeep = it.DupGroup, it.DupKeep
	b.FileID, b.Shot, b.Live = it.FileID, it.Shot, it.Live
	if len(it.AlsoIn) > 0 {
		b.AlsoIn = append([]string{}, it.AlsoIn...)
	}
	if it.Recent {
		b.RecentDays = it.RecentDays
	}
	if !it.Added.IsZero() {
		t := it.Added.UTC().Format(time.RFC3339)
		b.Added = &t
	}
	if !it.Modified.IsZero() {
		t := it.Modified.UTC().Format(time.RFC3339)
		b.Modified = &t
	}
	if it.FreesKnown {
		n := it.Frees
		b.Frees = &n
	} else {
		b.FreesUnknown = true
	}
}

// hasFilesOptions says whether the request carries an option of the files scan.
func (r request) hasFilesOptions() bool {
	return r.Folder != "" || r.MinSize != 0 || r.RecentDays != 0 || r.Duplicates || r.Images || r.Sizes
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// canDeletePermanently is the display flag: the item is of a kind the design may
// delete for good. For a bundle it is false when only the Finder can move it or
// something blocks it. The plan decides again.
func (s *server) canDeletePermanently(it scanner.Item) bool {
	if !plan.PermanentAllowed(it, s.eng.Catalogue().Entry) {
		return false
	}
	return !plan.IsBundle(it) || !it.ViaFinder && it.Blocked == ""
}

func (s *server) plan(req request) {
	if req.Similar != nil {
		s.planSimilar(req)
		return
	}
	if (len(req.QuitApps) > 0 || len(req.SettingsApps) > 0) && (req.Scope != "" || req.Startup != nil) {
		s.sendError(req.RequestID, codeBadRequest, "quit_apps and settings_apps are not part of an overview plan")
		return
	}
	if (req.DupGroup != "" || req.Keep != "") && (req.Scope != "" || req.Startup != nil) {
		s.sendError(req.RequestID, codeBadRequest, "dup_group and keep are not part of an overview plan")
		return
	}
	if len(req.QuitApps) > 0 {
		if _, ok := s.eng.(uninstallEngine); !ok {
			s.sendError(req.RequestID, codeBadRequest, "this engine cannot quit apps")
			return
		}
	}
	if req.Scope != "" || req.Startup != nil {
		oe, ok := s.overviewEngine()
		switch {
		case req.Scope == "":
			s.sendError(req.RequestID, codeBadRequest, fmt.Sprintf("startup rows belong to a plan with scope %q", scopeOverview))
		case req.Scope != scopeOverview:
			s.sendError(req.RequestID, codeBadRequest, fmt.Sprintf("plan scope %q is not %q", req.Scope, scopeOverview))
		case !ok:
			s.sendError(req.RequestID, codeBadRequest, "this engine has no overview")
		default:
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				s.planOverview(req, oe)
			}()
		}
		return
	}
	if req.DupGroup != "" || req.Keep != "" {
		ids, ok := s.dupSelection(req)
		if !ok {
			return
		}
		req.Items = ids
	}
	// Items of the root helper are planned there; the rest is the person's own.
	if rs, root, own, apps, refusedRows := s.splitPlan(req); len(root) > 0 || len(refusedRows) > 0 {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.planCombined(req, rs, root, own, &plainPlanner{s: s, req: req}, apps, refusedRows)
		}()
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		id := req.RequestID
		p, err := s.eng.Plan(s.personRequest(req, req.Items, req.Confirmed))
		if s.planFailure(id, err) {
			return
		}
		s.send(s.planEvent(id, p))
	}()
}

// planSimilar is a plan of similar photos. It is the person's own and never goes
// to the root helper. The planner refuses any other selection; the fields it
// does not know are refused here.
func (s *server) planSimilar(req request) {
	if req.Scope != "" || req.Startup != nil || req.DupGroup != "" || req.Keep != "" {
		s.sendError(req.RequestID, codeBadRequest, "similar photos are planned alone, without any other selection")
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		pr := s.personRequest(req, req.Items, req.Confirmed)
		pr.Similar = req.Similar
		p, err := s.eng.Plan(pr)
		if s.planFailure(req.RequestID, err) {
			return
		}
		s.send(s.planEvent(req.RequestID, p))
	}()
}

// personRequest is the plan request for the person's own items.
func (s *server) personRequest(req request, items []string, confirmed map[string]bool) plan.Request {
	return plan.Request{Session: req.Session, Items: items, Confirmed: confirmed,
		Removal: plan.Removal(req.Removal), QuitApps: req.QuitApps, SettingsApps: req.SettingsApps, QuitOwners: req.QuitOwners,
		ConfirmedCount: req.ConfirmedCount}
}

// planFailure sends the error event of a plan that was refused whole and says
// whether it did.
func (s *server) planFailure(id string, err error) bool {
	switch {
	case err == nil:
		return false
	case plan.IsSimilarRefusal(err):
		s.sendError(id, codeBadRequest, err.Error())
	case errors.Is(err, plan.ErrFilesTooMany):
		s.sendError(id, codeTooMany, err.Error())
	case errors.Is(err, plan.ErrQuitNeedsBundle), errors.Is(err, plan.ErrSettingsNeedsBundle),
		errors.Is(err, plan.ErrQuitOwnerUnknown), errors.Is(err, plan.ErrQuitOwnersRoot):
		s.sendError(id, codeBadRequest, err.Error())
	case errors.Is(err, plan.ErrUnknownRemoval):
		s.sendError(id, codeBadRequest, err.Error())
	case errors.Is(err, plan.ErrPermanentAsRoot):
		s.sendError(id, codePermanentAsRoot, err.Error())
	case errors.Is(err, plan.ErrUnknownSession):
		s.sendError(id, codeUnknownSession, err.Error())
	case errors.Is(err, plan.ErrScanNotFinished):
		s.sendError(id, codeScanNotFinished, err.Error())
	case errors.Is(err, plan.ErrScanExpired):
		s.sendError(id, codeScanExpired, err.Error())
	case errors.Is(err, plan.ErrEmpty):
		s.sendError(id, codeEmpty, err.Error())
	default:
		s.sendError(id, codePlanFailed, err.Error())
	}
	return true
}

// planEvent is the plan_ready event of the person's own plan.
func (s *server) planEvent(id string, p *plan.Plan) planReadyEvent {
	ev := planReadyEvent{Type: "plan_ready", RequestID: id, Plan: p.ID, Accepted: []acceptedBody{}, Rejected: []rejectedBody{}}
	for _, a := range p.Accepted {
		b := acceptedBody{Item: a.Item.ID, Action: string(a.Action), NeedsQuit: a.NeedsQuit, Notes: a.Notes}
		if a.Item.Node {
			b.SizeOnDisk, b.Entries = a.Item.SizeOnDisk, a.Item.NodeEntries
			b.Synced = a.Item.Synced
			if !a.Item.Newest.IsZero() {
				b.Newest = a.Item.Newest.UnixNano()
			}
			if scanner.IsNodeFolder(a.Item) {
				b.Changed = scanner.ChangedWords(a.Item.Newest, s.now())
			}
		}
		ev.Accepted = append(ev.Accepted, b)
	}
	for _, r := range p.Rejected {
		ev.Rejected = append(ev.Rejected, rejectedBody{Item: r.ItemID, Reason: string(r.Reason), Detail: r.Detail})
	}
	if p.Removal.Permanent() {
		ev.Removal = string(p.Removal)
		ev.Totals = totalsOf(p)
		for _, t := range p.AppTotals() {
			ev.Apps = append(ev.Apps, appTotalBody{Key: t.Key, Name: t.Name, Shared: t.Shared,
				DeleteItems: t.DeleteItems, DeleteBytes: t.DeleteBytes, TrashItems: t.TrashItems, TrashBytes: t.TrashBytes})
		}
	}
	ev.Quits, ev.Settings = quitsOf(p), settingsOf(p)
	ev.OwnerQuits = ownerQuitsOf(p)
	if f := p.Files; f != nil {
		ev.Files = &filesBody{Items: f.Items, Files: f.Files, OnDisk: f.OnDisk, Frees: f.Frees,
			FreesAtLeast: f.FreesAtLeast, CountRequired: f.CountRequired, CountNeeded: f.CountNeeded, OpenNote: f.OpenNote, SpaceNote: f.SpaceNote}
	}
	return ev
}

// totalsOf lists the plan's totals per action, sorted by action.
func totalsOf(p *plan.Plan) []totalBody {
	m := p.Totals()
	out := make([]totalBody, 0, len(m))
	for a, t := range m {
		out = append(out, totalBody{Action: string(a), Items: t.Items, Bytes: t.Bytes})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Action < out[j].Action })
	return out
}

// runFree turns a measurement of the engine into its event form.
func runFree(n *int64) *runFreeBody {
	if n == nil {
		return nil
	}
	return &runFreeBody{Raw: *n}
}

func (s *server) execute(req request) {
	if req.DryRun == nil {
		// A missing field must never mean a real run.
		s.sendError(req.RequestID, codeBadRequest, "execute needs dry_run")
		return
	}
	dry := *req.DryRun
	ctx, ok := s.start(req.RequestID, "execute")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		id := req.RequestID
		oe, hasOv := s.overviewEngine()
		isOv := hasOv && (oe.IsOverviewPlan(req.Plan) || s.combinedIsOverview(req.Plan))
		if isOv && (len(req.QuitApps) > 0 || len(req.SettingsApps) > 0) {
			s.finish(id)
			s.sendError(id, codeQuitMismatch, "an overview plan has no apps to quit or whose settings are handled")
			return
		}
		// A plan that also holds items of the root helper is run across both
		// engines. It runs once: taking it spends it.
		if cp := s.takeCombined(req.Plan); cp != nil {
			s.executeCombined(ctx, req, id, dry, cp)
			return
		}
		if s.wasCombined(req.Plan) {
			// A plan that had a root part is spent for good, whatever became of it.
			s.finish(id)
			s.sendError(id, codePlanUsed, "plan: this plan was already taken")
			return
		}
		if isOv {
			s.runOverviewPlan(ctx, req, id, dry, oe)
			return
		}
		pr, code, msg := s.personPart(ctx, req, id, dry, nil)
		s.finish(id)
		if code != "" {
			s.sendError(id, code, msg)
			return
		}
		s.send(s.runDone(id, pr, nil, pr.out.FreeBefore, pr.out.FreeAfter))
	}()
}

// personRun is what the person's own part of a run left.
type personRun struct {
	out     engine.Outcome
	err     error
	results int
}

// personPart runs the person's own plan and sends its results. A code that is
// not empty means the run was refused or failed before it reported anything:
// the caller sends that error, after it has finished the job.
func (s *server) personPart(ctx context.Context, req request, id string, dry bool, step executor.RootStep) (personRun, string, string) {
	pr := personRun{}
	opts := s.executeOptions(req, id)
	opts.RootStep = step
	out, err := s.eng.ExecuteWith(ctx, req.Plan, dry,
		opts,
		func(r executor.Result) {
			pr.results++
			ev := resultEvent{
				Type: "result", RequestID: id, Item: r.ItemID, Path: r.Path, State: string(r.State),
				Reason: r.Reason, Bytes: r.Bytes, DryRun: r.DryRun, TrashedTo: r.TrashedTo, Detail: r.Detail,
				StoppedJobs: r.StoppedJobs, StoppedText: r.StoppedText,
			}
			if r.Action == plan.ActionDeletePermanently {
				ev.Action = string(r.Action)
			}
			s.send(ev)
		})
	pr.out, pr.err = out, err
	switch {
	case errors.Is(err, plan.ErrUnknownPlan):
		return pr, codeUnknownPlan, err.Error()
	case errors.Is(err, plan.ErrPlanUsed):
		return pr, codePlanUsed, err.Error()
	case errors.Is(err, plan.ErrPlanExpired):
		return pr, codePlanExpired, err.Error()
	case errors.Is(err, engine.ErrBusy), errors.Is(err, runlock.ErrHeld):
		return pr, codeBusy, err.Error()
	case errors.Is(err, engine.ErrRemovalMismatch):
		return pr, codeRemovalMismatch, err.Error()
	case errors.Is(err, engine.ErrConfirmMismatch):
		return pr, codeConfirmMismatch, err.Error()
	case errors.Is(err, engine.ErrCountMismatch):
		return pr, codeCountMismatch, err.Error()
	case errors.Is(err, engine.ErrQuitMismatch):
		return pr, codeQuitMismatch, err.Error()
	case errors.Is(err, engine.ErrSettingsMismatch):
		return pr, codeSettingsMismatch, err.Error()
	case err != nil && pr.results == 0:
		return pr, codeRunFailed, err.Error()
	}
	return pr, "", ""
}

// runDone is the event that ends a run. The run ends with one event. When it
// failed after items were reported, run_done carries the error so the totals
// are not lost. admin is the root part of the run, when there was one: its
// counts are added to the summary and also given on their own.
func (s *server) runDone(id string, pr personRun, admin *adminRunBody, before, after *int64) runDoneEvent {
	sum := pr.out.Summary
	done := runDoneEvent{Type: "run_done", RequestID: id, Summary: summaryBody{
		Deleted: sum.Deleted, Trashed: sum.Trashed, Skipped: sum.Skipped, Failed: sum.Failed,
		FreedBytes: sum.FreedBytes, TrashedBytes: sum.TrashedBytes, DryRun: sum.DryRun,
		DeletedPermanently: sum.DeletedPermanently, DeletedPermanentlyBytes: sum.DeletedPermanentlyBytes,
		Quits: sum.Quits, Settings: sum.Settings, Note: sum.Note,
	}}
	if pr.err != nil {
		done.Error = &errorBody{Code: codeRunFailed, Message: pr.err.Error()}
	}
	if admin != nil {
		done.Summary.Trashed += admin.Trashed
		done.Summary.Skipped += admin.Skipped
		done.Summary.Failed += admin.Failed
		done.Summary.TrashedBytes += admin.TrashedBytes
		done.Administrator = admin
		if done.Error == nil && admin.Error != nil {
			done.Error = admin.Error
		}
	}
	// The engine measured these for the log line of the run; they are
	// passed on as they are.
	done.FreeBefore, done.FreeAfter = runFree(before), runFree(after)
	return done
}

func (s *server) ignore(req request) {
	id := req.RequestID
	if req.Module == "" {
		s.sendError(id, codeBadRequest, "ignore needs a module")
		return
	}
	st := s.eng.Records()
	var err error
	switch req.Op {
	case "add", "remove":
		if !filepath.IsAbs(req.Path) {
			s.sendError(id, codeBadRequest, fmt.Sprintf("ignore path %q is not absolute", req.Path))
			return
		}
		if req.Op == "add" {
			_, err = st.AddIgnore(req.Module, req.Path)
		} else {
			_, err = st.RemoveIgnore(req.Module, req.Path)
		}
	case "list":
	default:
		s.sendError(id, codeBadRequest, fmt.Sprintf("ignore op %q is not add, remove or list", req.Op))
		return
	}
	var list []string
	if err == nil {
		list, err = st.Ignored(req.Module)
	}
	if err != nil {
		s.sendError(id, codeIgnoreFailed, strings.TrimPrefix(err.Error(), "records: "))
		return
	}
	if list == nil {
		list = []string{}
	}
	s.send(ignoreEvent{Type: "ignore", RequestID: id, Module: req.Module, Paths: list})
}

// roots keeps the folders searched for a module's build folders. It answers
// like ignore: the list as it stands after the request. A folder that is
// refused is the sender's mistake, so it is a bad request, not a failure.
func (s *server) roots(req request) {
	id := req.RequestID
	if req.Module == "" {
		s.sendError(id, codeBadRequest, "roots needs a module")
		return
	}
	st := s.eng.Records()
	var err error
	switch req.Op {
	case "add", "remove":
		if !filepath.IsAbs(req.Path) {
			s.sendError(id, codeBadRequest, fmt.Sprintf("roots path %q is not absolute", req.Path))
			return
		}
		if req.Op == "add" {
			_, err = st.AddRoot(req.Module, req.Path)
		} else {
			_, err = st.RemoveRoot(req.Module, req.Path)
		}
	case "list":
	default:
		s.sendError(id, codeBadRequest, fmt.Sprintf("roots op %q is not add, remove or list", req.Op))
		return
	}
	var list []string
	if err == nil {
		list, err = st.Roots(req.Module)
	}
	if err != nil {
		code := codeRootsFailed
		if errors.Is(err, records.ErrRoot) {
			code = codeBadRequest
		}
		s.sendError(id, code, strings.TrimPrefix(err.Error(), "records: "))
		return
	}
	if list == nil {
		list = []string{}
	}
	s.send(rootsEvent{Type: "roots", RequestID: id, Module: req.Module, Paths: list})
}

// sessionEngine is an Engine that can give back a session of its own. *engine.Engine
// is one.
type sessionEngine interface {
	Session(id string) (*scanner.Session, bool)
}

// dupSelection adds to the items of a plan request the other copies of the group
// that dup_group names: every copy but the one keep names. Both are needed, and
// the group must belong to the session of the request. It sends the error and
// returns false when the request cannot be understood; the plan itself still
// refuses a selection that leaves no copy (last-copy).
func (s *server) dupSelection(req request) ([]string, bool) {
	id := req.RequestID
	switch {
	case req.DupGroup == "":
		s.sendError(id, codeBadRequest, "keep goes with dup_group: it names the copy of that group that stays")
		return nil, false
	case req.Keep == "":
		s.sendError(id, codeBadRequest, "dup_group needs keep: name the copy that stays")
		return nil, false
	}
	se, ok := s.eng.(sessionEngine)
	if !ok {
		s.sendError(id, codeBadRequest, "this engine cannot select the copies of a group")
		return nil, false
	}
	sess, found := se.Session(req.Session)
	if !found {
		s.sendError(id, codeUnknownSession, "no such scan session")
		return nil, false
	}
	res := plan.SelectResult(sess, plan.Selection{None: true, DupGroup: req.DupGroup, Keep: req.Keep})
	for _, u := range res.Unmatched {
		switch u.Kind {
		case "dup-group":
			s.sendError(id, codeBadRequest, "dup_group names no group of copies in this session")
		default:
			s.sendError(id, codeBadRequest, "keep is not a copy in that group")
		}
		return nil, false
	}
	out := append([]string{}, req.Items...)
	have := map[string]bool{}
	for _, x := range out {
		have[x] = true
	}
	for _, x := range res.IDs {
		if !have[x] {
			out = append(out, x)
		}
	}
	return out, true
}

// owedOpener is the part of the engine that opens again what an earlier run
// quit and did not open.
type owedOpener interface {
	OpenOwed(ctx context.Context) []string
}

var _ owedOpener = (*engine.Engine)(nil)

// uncheckedRows are the rows of a tree that could not be checked: no node has
// an item, and each says so.
func uncheckedRows(n int) []scanner.SizeRow {
	rows := make([]scanner.SizeRow, n)
	for i := range rows {
		rows[i].Why = scanner.NodeUnchecked
	}
	return rows
}

// owedNoter is the part of the engine that notes a reopen before a quit.
type owedNoter interface {
	Owe(name, bundlePath, bundleID string) error
	Settle(bundlePath, bundleID string) error
}

var _ owedNoter = (*engine.Engine)(nil)

// holder is the part of the engine that has the lock between updates and
// everything else.
type holder interface {
	Hold(alone bool) (func(), error)
}

var _ holder = (*engine.Engine)(nil)

// hold takes the lock, or gives a function that does nothing for an engine
// that has none.
func (s *server) hold(alone bool) (func(), error) {
	if h, ok := s.eng.(holder); ok {
		return h.Hold(alone)
	}
	return func() {}, nil
}

// sizeItems is the part of the engine that says which nodes of the tree of
// folder sizes may go to the Trash.
type sizeItems interface {
	SizeItems(ctx context.Context, sess *scanner.Session, folder string, nodes []sizes.Node) ([]scanner.SizeRow, error)
}

var _ sizeItems = (*engine.Engine)(nil)

// The notes of the tree of folder sizes.
const (
	ruleSizes         = "files.sizes"
	reasonSizeCap     = "size-cap"
	reasonSizeFailed  = "size-failed"
	maxSizeNoteDetail = 200
)

// sendSizes walks the folder of a files scan that asked for sizes and sends its
// tree as node events. The folder is the one the
// scan was given, already vetted by the engine (section 3.1), or the home; it
// is opened below the resolved home, as the scan opens it, and a link on the
// way is refused when the root is opened. A folder the scan itself refused is
// not walked. It returns the notes for scan_done, and true when the walk was
// cancelled. A walk that fails sends no node; the scan still ends.
func (s *server) sendSizes(ctx context.Context, id, folder string, sess *scanner.Session, progress func(entries, bytes int64)) ([]noteBody, bool) {
	failed := func(where, why string) ([]noteBody, bool) {
		if len(why) > maxSizeNoteDetail {
			why = why[:maxSizeNoteDetail] + "..."
		}
		return []noteBody{{Rule: ruleSizes, Path: where, Reason: reasonSizeFailed, Detail: why}}, false
	}
	home, err := s.home()
	if err != nil {
		return failed(folder, "the home folder is unknown")
	}
	if folder == "" {
		folder = home
	}
	for _, n := range sess.Notes() {
		if n.RuleID == scanner.RuleLargeOld && n.Reason == scanner.ReasonSkippedFolder && n.Path == folder {
			return failed(folder, "the scan did not enter the folder")
		}
	}
	rel := ""
	switch {
	case folder == home:
	case strings.HasPrefix(folder, home+"/"):
		rel = folder[len(home)+1:]
	default:
		return failed(folder, "the folder is not inside the home folder")
	}
	resolvedHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return failed(folder, "the home folder cannot be read")
	}
	root := resolvedHome
	if rel != "" {
		root = filepath.Join(resolvedHome, rel)
	}
	res, err := sizes.Walk(ctx, sizes.NewSource(root, s.eng.Catalogue()), sizes.Options{}, progress)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return nil, true
		}
		return failed(folder, strings.Join(strings.Fields(err.Error()), " "))
	}
	// An engine that cannot decide gives no node an item.
	rows, err := make([]scanner.SizeRow, len(res.Nodes)), error(nil)
	if z, ok := s.eng.(sizeItems); ok {
		rows, err = z.SizeItems(ctx, sess, folder, res.Nodes)
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, true
		}
		// The tree is still shown; nothing in it can be removed.
		rows = uncheckedRows(len(res.Nodes))
	}
	for i, n := range res.Nodes {
		s.send(nodeEvent{ItemID: rows[i].ID, Why: rows[i].Why, OfferedIn: rows[i].Module, Synced: rows[i].Synced,
			Type: "node", RequestID: id, ID: n.ID, Parent: n.Parent, Name: plainNodeName(n.Name), Kind: n.Kind,
			SizeOnDisk: n.OnDisk, Size: n.Logical, Cloud: n.Cloud, Entries: n.Entries, Partial: n.Partial})
	}
	if res.Capped {
		return []noteBody{{Rule: ruleSizes, Path: folder, Reason: reasonSizeCap,
			Detail: "the folder has more levels than Preen lists; deeper folders are one node each"}}, false
	}
	return nil, false
}

// plainNodeName makes a name read from disk safe to show: a control character,
// a format character (bidirectional overrides and isolates, a zero-width space)
// and a line or paragraph separator become a question mark. The marks of
// scanner.KeptMark stay.
func plainNodeName(n string) string {
	return strings.Map(func(r rune) rune {
		if !scanner.KeptMark(r) && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)) {
			return '?'
		}
		return r
	}, n)
}

// groupBodyOf is one group of a finished scan as it is sent.
func groupBodyOf(g scanner.GroupSummary, title string) groupBody {
	return groupBody{ID: g.ID, Title: title, Rules: g.Rules, Items: g.Items, Size: g.Size,
		Selected: g.Selected, SelectedSize: g.SelectedSize, State: g.State,
		Cannot: g.Cannot, CannotSize: g.CannotSize}
}
