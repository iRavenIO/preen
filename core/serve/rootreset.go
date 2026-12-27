package serve

import (
	"context"
	"errors"
	"fmt"

	"github.com/iRavenIO/preen/core/records"
)

// opBTMReset is the helper op that resets macOS's background items list.
const opBTMReset = "btm_reset"

// startupResetAction is the action of the person's log line of a reset.
const startupResetAction = "startup-reset"

// startupResetDoneEvent answers startup_reset. Outcome is done, failed (the
// tool never started), refused (it ran and macOS did not allow it, so nothing
// changed), unknown (it started and did not end with status 0, or
// the helper's answer was lost: the list may be partly reset) or would_run (a
// dry run).
type startupResetDoneEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	DryRun    bool   `json:"dry_run"`
	Outcome   string `json:"outcome"`
	ExitCode  int    `json:"exit_code"`
	Message   string `json:"message"`
}

// hwBTMResetDone is the helper's btm_reset_done.
type hwBTMResetDone struct {
	hwHead
	DryRun   bool   `json:"dry_run"`
	Outcome  string `json:"outcome"`
	ExitCode int    `json:"exit_code"`
	Message  string `json:"message"`
}

func (m *hwBTMResetDone) check() error {
	switch m.Outcome {
	case "done", "failed", "unknown", "refused", "would_run":
	default:
		return fmt.Errorf("btm_reset outcome %q is not done, failed, unknown, refused or would_run", m.Outcome)
	}
	if m.ExitCode < -1 || m.ExitCode > 255 {
		return fmt.Errorf("btm_reset exit code %d is out of range", m.ExitCode)
	}
	if (m.Outcome == "would_run") != m.DryRun {
		return fmt.Errorf("btm_reset outcome %q does not go with dry_run %v", m.Outcome, m.DryRun)
	}
	// done is status 0; would_run and failed ran nothing; unknown is never a
	// clean 0.
	switch {
	case m.Outcome == "done" && m.ExitCode != 0,
		(m.Outcome == "would_run" || m.Outcome == "failed") && m.ExitCode != -1,
		(m.Outcome == "unknown" || m.Outcome == "refused") && m.ExitCode == 0:
		return fmt.Errorf("btm_reset exit code %d does not go with outcome %q", m.ExitCode, m.Outcome)
	}
	return firstErr(m.hwHead.check(), plainStr("message", m.Message, maxHelperStr))
}

// resetMayHaveRun says whether a real reset that left serve and ended with
// code may have run: the helper's answer was lost (the connection broke, no
// answer in time, or an answer that was refused). A refusal by the helper
// itself (busy, not an administrator, ...) comes before it runs anything.
func resetMayHaveRun(code string) bool {
	switch code {
	case rcNoHelper, rcNoAnswer, rcBadReply:
		return true
	}
	return false
}

// resetLostMessage is the answer of a real reset whose helper answer was lost.
const resetLostMessage = "The answer of the helper was lost, so the reset may be partly done"

// startupReset relays startup_reset to the helper as btm_reset. The engine
// never runs sfltool itself: with no helper the answer is the usual error. The
// request carries dry_run alone, and it is required.
//
// A real reset is not cancelled from here: once sent, serve waits for its end,
// as the helper runs it to its end. When the call was sent and its answer was
// lost, the outcome is unknown, and the person's log says so.
func (s *server) startupReset(req request) {
	id := req.RequestID
	if req.DryRun == nil {
		s.sendError(id, codeBadRequest, "startup_reset needs dry_run")
		return
	}
	dry := *req.DryRun
	ctx, ok := s.start(id, "startup_reset")
	if !ok {
		return
	}
	if !dry {
		ctx = context.WithoutCancel(ctx)
	}
	go func() {
		defer s.wg.Done()
		call := s.relayBegin(opBTMReset, id, rootCallEvent{DryRun: &dry}, s.relay.runWait, nil, nil)
		end := s.relayAwait(ctx, call)
		s.finish(id)
		sent := call.id != ""
		if end.failed() {
			if !dry && sent && resetMayHaveRun(end.code) {
				s.resetDone(id, false, "unknown", -1, fmt.Sprintf("%s (%s)", resetLostMessage, end.code))
				return
			}
			s.rootFailure(id, end)
			return
		}
		m := end.reply.v.(*hwBTMResetDone)
		if m.DryRun != dry {
			if !dry {
				s.resetDone(id, false, "unknown", -1, resetLostMessage+" (the helper's reply is not for this reset)")
				return
			}
			s.sendError(id, codeBadReply, "the helper's reply is not for this reset")
			return
		}
		s.resetDone(id, m.DryRun, m.Outcome, m.ExitCode, m.Message)
	}()
}

// resetDone writes the person's log line of a real reset and sends the answer.
// A log line that cannot be written is said in the message; the outcome stays.
func (s *server) resetDone(id string, dry bool, outcome string, exit int, msg string) {
	if !dry {
		state, reason := records.RootFailed, "outcome-"+outcome
		if outcome == "done" {
			state, reason = records.RootDone, ""
		}
		err := errors.New("no records store")
		if st := s.eng.Records(); st != nil {
			err = st.AppendRoot(records.RootRecord{Action: startupResetAction, State: state, Person: s.uid(),
				Reason: reason, Detail: msg})
		}
		if err != nil {
			note := "the record of this reset could not be written: " + err.Error()
			if msg != "" {
				msg += "; " + note
			} else {
				msg = note
			}
		}
	}
	s.send(startupResetDoneEvent{Type: "startup_reset_done", RequestID: id, DryRun: dry, Outcome: outcome,
		ExitCode: exit, Message: msg})
}
