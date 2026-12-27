package serve

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/iRavenIO/preen/core/maintain"
	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/root"
	"github.com/iRavenIO/preen/core/wallclock"
)

// The maintenance tasks that run as the person: the state (Spotlight and the
// local snapshots) and the rebuild of Launch Services. The flush of the DNS
// cache, the reindex of Spotlight and the deletion of snapshots belong to the
// root helper: serve relays them and never runs them. As for every root op, the
// window proves who the person is before it sends the request.

const (
	// snapshotLife is how long the ids of a list of snapshots can be used.
	snapshotLife = 15 * time.Minute
	// snapshotWait is what the helper may take for one deletion.
	snapshotWait = 2 * time.Minute

	codeMaintenanceAsRoot    = "maintenance-as-root"
	codeMaintenanceFailed    = "maintenance-failed"
	codeUnknownLocalSnapshot = "unknown-local-snapshot"
)

const (
	maintenanceAsRoot     = "maintenance is not done as root"
	maintenanceBusy       = "a maintenance task is running"
	maintenanceUnreadable = "The local snapshots could not be read."
	maintenanceOldHelper  = "The helper is older than this Preen and cannot run this task."
	snapshotsOldHelper    = "The helper is older than this Preen and cannot delete snapshots."
	spotlightOffMessage   = "Spotlight is turned off for this disk, so there is no index to build."

	// What the helper says of itself is not shown to the person.
	taskHelperBusy      = "The helper is busy with another job. Nothing was run."
	snapshotsHelperBusy = "The helper is busy with another job. Nothing was deleted."
	taskRefused         = "The helper could not run this task. Nothing was run."
	snapshotsRefused    = "The helper could not delete the snapshots. Nothing was deleted."
)

// snapshotList is one list the window got: the dates behind its ids.
type snapshotList struct {
	made  time.Time
	dates map[string]string
}

type snapshotBody struct {
	ID   string `json:"id"`
	Date string `json:"date"`
}

type maintenanceStateEvent struct {
	Type      string         `json:"type"`
	RequestID string         `json:"request_id"`
	Spotlight string         `json:"spotlight"`
	Snapshots []snapshotBody `json:"snapshots"`
	Note      string         `json:"note"`
}

type maintenanceDoneEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Task      string `json:"task"`
	State     string `json:"state"`
	Message   string `json:"message"`
}

// maintenanceRefused answers a request with a field it does not take, or one
// made as root.
func (s *server) maintenanceRefused(req request, raw map[string]json.RawMessage, fields ...string) bool {
	allowed := map[string]bool{"type": true, "request_id": true}
	for _, f := range fields {
		allowed[f] = true
	}
	for k := range raw {
		if !allowed[k] {
			s.sendError(req.RequestID, codeBadRequest, req.Type+" does not take the field "+fmt.Sprintf("%q", k))
			return true
		}
	}
	if s.uid() == 0 {
		s.sendError(req.RequestID, codeMaintenanceAsRoot, maintenanceAsRoot)
		return true
	}
	return false
}

// maintenanceState answers maintenance_state. The new list replaces the one
// before.
func (s *server) maintenanceState(req request, raw map[string]json.RawMessage) {
	if s.maintenanceRefused(req, raw) {
		return
	}
	id := req.RequestID
	ctx, ok := s.start(id, "maintenance_state")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		defer s.finish(id)
		ev, list := s.readMaintenance(ctx)
		if ctx.Err() != nil {
			s.sendError(id, codeCancelled, "the request was cancelled")
			return
		}
		ev.Type, ev.RequestID = "maintenance_state", id
		s.maintMu.Lock()
		s.maintLast = list
		s.maintMu.Unlock()
		s.send(ev)
	}()
}

// readMaintenance reads the state. What cannot be read is unknown or noted,
// never guessed.
func (s *server) readMaintenance(ctx context.Context) (maintenanceStateEvent, *snapshotList) {
	ev := maintenanceStateEvent{Spotlight: maintain.SpotlightUnknown, Snapshots: []snapshotBody{}}
	if err := maintenanceVet(maintain.Mdutil); err != nil {
		s.diag("maintenance_state: %v", err)
	} else if on, err := maintain.SpotlightState(ctx); err != nil {
		s.diag("maintenance_state: %v", err)
	} else {
		ev.Spotlight = on
	}
	var dates []string
	err := maintenanceVet(maintain.Tmutil)
	if err == nil {
		dates, err = maintain.Snapshots(ctx)
	}
	// Random, so that an id of another session or list is never one of this.
	var nonce [8]byte
	if err == nil {
		_, err = rand.Read(nonce[:])
	}
	if err != nil {
		s.diag("maintenance_state: %v", err)
		ev.Note = maintenanceUnreadable
		return ev, nil
	}
	list := &snapshotList{made: s.now(), dates: map[string]string{}}
	for i, d := range dates {
		b := snapshotBody{ID: fmt.Sprintf("s%s-%d", hex.EncodeToString(nonce[:]), i), Date: d}
		ev.Snapshots = append(ev.Snapshots, b)
		list.dates[b.ID] = d
	}
	return ev, list
}

type snapshotResultBody struct {
	ID      string `json:"id"`
	Date    string `json:"date"`
	State   string `json:"state"`
	Message string `json:"message"`
}

type snapshotsDeleteDoneEvent struct {
	Type      string               `json:"type"`
	RequestID string               `json:"request_id"`
	Results   []snapshotResultBody `json:"results"`
}

// hwMaintenanceDone is the helper's maintenance_done.
type hwMaintenanceDone struct {
	hwHead
	State  string `json:"state"`
	Reason string `json:"reason"`
}

func (m *hwMaintenanceDone) check() error {
	switch m.State {
	case maintain.StateDone, maintain.StateFailed, maintain.StateRefused, maintain.StateUnknown:
	default:
		return fmt.Errorf("maintenance_run has a state that is not one")
	}
	if m.Reason != "" && (m.Reason != root.ReasonSpotlightOff || m.State != maintain.StateRefused) {
		return fmt.Errorf("maintenance_run has a reason that is not one")
	}
	return m.hwHead.check()
}

// hwSnapshotsDeleteDone is the helper's snapshots_delete_done.
type hwSnapshotsDeleteDone struct {
	hwHead
	States []string `json:"states"`
}

func (m *hwSnapshotsDeleteDone) check() error {
	if len(m.States) > maintain.MaxDelete {
		return fmt.Errorf("snapshots_delete has too many states")
	}
	for _, s := range m.States {
		switch s {
		case maintain.SnapshotGone, maintain.SnapshotStillHere, maintain.SnapshotNotListed, maintain.StateUnknown:
		default:
			return fmt.Errorf("snapshots_delete has a state that is not one")
		}
	}
	return m.hwHead.check()
}

// takeSnapshots gives the dates of the ids and uses the list up. A request that
// is refused leaves it.
func (s *server) takeSnapshots(ids []string) ([]string, string, string) {
	s.maintMu.Lock()
	defer s.maintMu.Unlock()
	l := s.maintLast
	if l == nil || wallclock.Stale(s.now(), l.made, snapshotLife-1) {
		return nil, codeUnknownLocalSnapshot, "there is no current list of snapshots: list them again"
	}
	if len(ids) == 0 || len(ids) > maintain.MaxDelete {
		return nil, codeBadRequest, fmt.Sprintf("a request takes 1 to %d snapshots", maintain.MaxDelete)
	}
	dates := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		d, ok := l.dates[id]
		switch {
		case !ok:
			return nil, codeUnknownLocalSnapshot, "a snapshot is not one of the last list"
		case seen[id]:
			return nil, codeBadRequest, "a snapshot is named twice"
		}
		seen[id] = true
		dates = append(dates, d)
	}
	s.maintLast = nil
	return dates, "", ""
}

// giveBackSnapshots makes a used list usable again, when nothing was run and no
// newer list has taken its place.
func (s *server) giveBackSnapshots(l *snapshotList) {
	s.maintMu.Lock()
	defer s.maintMu.Unlock()
	if s.maintLast == nil {
		s.maintLast = l
	}
}

// maintenanceRun answers maintenance_run. One task runs at a time, and each run
// leaves one line in the log.
func (s *server) maintenanceRun(req request, raw map[string]json.RawMessage) {
	if s.maintenanceRefused(req, raw, "task") {
		return
	}
	id, task := req.RequestID, req.Task
	switch task {
	case maintain.TaskLaunchServices:
	case maintain.TaskDNS, maintain.TaskSpotlight:
		s.maintenanceRelay(req)
		return
	default:
		s.sendError(id, codeBadRequest, fmt.Sprintf("%q is not a maintenance task", task))
		return
	}
	st := s.eng.Records()
	if st == nil {
		s.sendError(id, codeMaintenanceFailed, "there is no log to write to, so nothing was run")
		return
	}
	if !s.maintenanceBegin() {
		s.sendError(id, codeBusy, maintenanceBusy)
		return
	}
	idle := s.maintenanceEnd
	ctx, ok := s.start(id, "maintenance_run")
	if !ok {
		idle()
		return
	}
	go func() {
		defer s.wg.Done()
		// The line that says the tool was asked for comes first: what cannot be
		// recorded is not run.
		if err := st.AppendMaintenance(records.MaintenanceRecord{Task: task, State: maintenanceAsked}); err != nil {
			s.diag("maintenance_run: log: %v", err)
			idle()
			s.finish(id)
			s.send(maintenanceDoneEvent{Type: "maintenance_done", RequestID: id, Task: task, State: maintain.StateRefused, Message: maintenanceUnlogged})
			return
		}
		state, err := maintain.StateRefused, maintenanceVet(maintain.Lsregister)
		if err == nil {
			state, err = maintain.RebuildLaunchServices(ctx)
		}
		if err != nil {
			s.diag("maintenance_run: %v", err)
		}
		if err := st.AppendMaintenance(records.MaintenanceRecord{Task: task, State: state}); err != nil {
			s.diag("maintenance_run: log: %v", err)
		}
		idle()
		s.finish(id)
		s.send(maintenanceDoneEvent{Type: "maintenance_done", RequestID: id, Task: task, State: state, Message: launchMessage(state)})
	}()
}

// maintenanceAsked is the state of the line written before a tool runs. A line
// with no outcome after it says the engine stopped while the tool ran.
const maintenanceAsked = "asked"

const maintenanceUnlogged = "The log cannot be written to, so nothing was run."

// maintenanceBegin takes the one place of a maintenance task.
func (s *server) maintenanceBegin() bool {
	s.maintMu.Lock()
	defer s.maintMu.Unlock()
	if s.maintBusy {
		return false
	}
	s.maintBusy = true
	return true
}

func (s *server) maintenanceEnd() {
	s.maintMu.Lock()
	s.maintBusy = false
	s.maintMu.Unlock()
}

// maintenanceRelay relays dns or spotlight to the helper, which writes the
// lines of the log.
func (s *server) maintenanceRelay(req request) {
	id, task := req.RequestID, req.Task
	ctx, ok := s.start(id, "maintenance_run")
	if !ok {
		return
	}
	fail := func(code, msg string) {
		defer s.wg.Done()
		s.finish(id)
		s.sendError(id, code, msg)
	}
	if !s.relay.ready() {
		fail(rcNoHelper, "the helper is not available")
		return
	}
	if !s.maintenanceBegin() {
		fail(codeBusy, maintenanceBusy)
		return
	}
	go func() {
		defer s.wg.Done()
		call := s.relayBegin(opMaintenanceRun, id, rootCallEvent{Task: task}, s.relay.changeWait, nil, nil)
		end := s.relayAwait(ctx, call)
		s.maintenanceEnd()
		s.finish(id)
		var state, reason string
		switch {
		case !end.failed():
			m := end.reply.v.(*hwMaintenanceDone)
			state, reason = m.State, m.Reason
		// A helper that does not know the op says bad-request.
		case end.code == codeBadRequest:
			s.sendError(id, codeMaintenanceFailed, maintenanceOldHelper)
			return
		case call.id != "" && resetMayHaveRun(end.code):
			state = maintain.StateUnknown
		case end.code == codeBusy:
			s.sendError(id, codeBusy, taskHelperBusy)
			return
		case call.id == "":
			s.sendError(id, rcNoHelper, "the helper is not available")
			return
		default:
			s.diag("maintenance_run: helper: %s %s", end.code, end.msg)
			s.sendError(id, codeMaintenanceFailed, taskRefused)
			return
		}
		s.send(maintenanceDoneEvent{Type: "maintenance_done", RequestID: id, Task: task, State: state, Message: rootTaskMessage(task, state, reason)})
	}()
}

// snapshotsDelete relays snapshots_delete to the helper with the dates of the
// ids. serve never deletes a snapshot itself.
func (s *server) snapshotsDelete(req request, raw map[string]json.RawMessage) {
	if s.maintenanceRefused(req, raw, "items") {
		return
	}
	id := req.RequestID
	ctx, ok := s.start(id, "snapshots_delete")
	if !ok {
		return
	}
	fail := func(code, msg string) {
		defer s.wg.Done()
		s.finish(id)
		s.sendError(id, code, msg)
	}
	// Both asked before the list is used up, so that it can be tried again.
	if !s.relay.ready() {
		fail(rcNoHelper, "the helper is not available")
		return
	}
	if !s.maintenanceBegin() {
		fail(codeBusy, maintenanceBusy)
		return
	}
	s.maintMu.Lock()
	list := s.maintLast
	s.maintMu.Unlock()
	dates, code, msg := s.takeSnapshots(req.Items)
	if code != "" {
		s.maintenanceEnd()
		fail(code, msg)
		return
	}
	go func() {
		defer s.wg.Done()
		wait := time.Duration(len(dates))*snapshotWait + s.relay.changeWait
		// A state that was not heard is unknown.
		states := make([]string, len(dates))
		for i := range states {
			states[i] = maintain.StateUnknown
		}
		stopped := func() {
			for i := range states {
				states[i] = maintain.SnapshotStillHere
			}
		}
		var call *rcall
		var end callEnd
		// A cancel that came before anything was sent sends nothing.
		if ctx.Err() == nil {
			call = s.relayBegin(opSnapshotsDelete, id, rootCallEvent{Dates: dates}, wait, nil, nil)
			// The deletion that runs when a cancel comes is left to end.
			call.cancelWait = snapshotWait + s.relay.changeWait
			end = s.relayAwait(ctx, call)
		}
		// Read before finish, which cancels the context itself.
		cancelled := ctx.Err() != nil
		s.maintenanceEnd()
		s.finish(id)
		switch {
		case call == nil:
			stopped()
		case !end.failed():
			// An answer for another number of dates cannot be matched to them.
			if m := end.reply.v.(*hwSnapshotsDeleteDone); len(m.States) == len(dates) {
				states = m.States
			}
		case end.code == codeBadRequest:
			s.sendError(id, codeMaintenanceFailed, snapshotsOldHelper)
			return
		case call.id != "" && resetMayHaveRun(end.code):
		case end.code == codeBusy:
			s.giveBackSnapshots(list)
			s.sendError(id, codeBusy, snapshotsHelperBusy)
			return
		case call.id == "":
			s.giveBackSnapshots(list)
			s.sendError(id, rcNoHelper, "the helper is not available")
			return
		// The helper refused because of the cancel, before it ran anything.
		case cancelled:
			stopped()
		default:
			s.diag("snapshots_delete: helper: %s %s", end.code, end.msg)
			s.sendError(id, codeMaintenanceFailed, snapshotsRefused)
			return
		}
		ev := snapshotsDeleteDoneEvent{Type: "snapshots_delete_done", RequestID: id, Results: []snapshotResultBody{}}
		for i, d := range dates {
			ev.Results = append(ev.Results, snapshotResultBody{ID: req.Items[i], Date: d, State: states[i], Message: snapshotMessage(states[i])})
		}
		s.send(ev)
	}()
}

func snapshotMessage(state string) string {
	switch state {
	case maintain.SnapshotGone:
		return "The snapshot is deleted."
	case maintain.SnapshotStillHere:
		return "The snapshot is still there."
	case maintain.SnapshotNotListed:
		return "It was not in the list any more."
	}
	return "Preen does not know whether it was deleted. List the snapshots again."
}

func rootTaskMessage(task, state, reason string) string {
	if task == maintain.TaskDNS {
		switch state {
		case maintain.StateDone:
			return "The DNS cache is flushed."
		case maintain.StateFailed:
			return "The DNS cache could not be flushed."
		case maintain.StateRefused:
			return "The DNS cache was not flushed."
		}
		return "Preen does not know whether the DNS cache was flushed."
	}
	switch {
	case state == maintain.StateDone:
		return maintain.SpotlightStarted
	case reason == root.ReasonSpotlightOff:
		return spotlightOffMessage
	case state == maintain.StateFailed:
		return "Spotlight could not be told to build its index again."
	case state == maintain.StateRefused:
		return "Spotlight's index was not rebuilt."
	}
	return "Preen does not know whether Spotlight started to build its index again."
}

func launchMessage(state string) string {
	switch state {
	case maintain.StateDone:
		return "Launch Services is rebuilt."
	case maintain.StateFailed:
		return "Launch Services could not be rebuilt."
	case maintain.StateRefused:
		return "Launch Services was not rebuilt."
	case maintain.StatePartial:
		return "Launch Services is rebuilt, but macOS could not read some apps."
	}
	return "Preen does not know whether Launch Services was rebuilt."
}
