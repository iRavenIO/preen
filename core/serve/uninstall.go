package serve

import (
	"errors"
	"time"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/executor"
	"github.com/iRavenIO/preen/core/plan"
)

// The quit to uninstall. The plan names the apps
// that will be asked to quit and what will be done about their permissions and
// settings; the run reports each app as it goes; an app that stays running is
// reported as quit_pending, and the person's answer comes as quit_decision.
//
// Nothing here carries the arguments or the environment of a job, a process id,
// a path from a privacy database or a command: the bodies hold names, labels,
// bundle ids, service names, pane keys and states.

// uninstallEngine is the part of *engine.Engine that a run which waits for a
// decision needs. A stand-in that has none does not offer the capability.
type uninstallEngine interface {
	AnswerQuit(planID, appKey string, seq int, d executor.Decision, acked func()) error
}

// jobBody is a launchd job of an app that a run stops.
type jobBody struct {
	Label string `json:"label"`
	Kind  string `json:"kind,omitempty"`
}

type refusedBody struct {
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

// quitBody is what the plan saw of one app the person agreed to quit: what runs
// of it (names), which applications will be asked to quit, which jobs will be
// stopped, and, when the app cannot be quit, why.
type quitBody struct {
	AppKey   string       `json:"app_key"`
	Name     string       `json:"name"`
	BundleID string       `json:"bundle_id,omitempty"`
	Running  []string     `json:"running"`
	Ask      []string     `json:"ask"`
	Jobs     []jobBody    `json:"jobs"`
	Refused  *refusedBody `json:"refused,omitempty"`
	// RootStops are the labels of the jobs of the system domain that the helper
	// stops for this app, and RootStopped the names of the running programs that
	// are such jobs: they do not refuse the app. Both are left out
	// when the app does not go to root.
	RootStops   []string `json:"root_stops,omitempty"`
	RootStopped []string `json:"root_stopped,omitempty"`
}

type resetBody struct {
	Key     string `json:"key"`
	Service string `json:"service,omitempty"`
	Plain   string `json:"plain"`
}

type leftBody struct {
	Plain string `json:"plain"`
	Pane  string `json:"pane"`
}

// settingsBody is what a run will do about the permissions and settings of one
// app: reset these, stop these jobs, and leave these to System Settings, with
// the pane to open. ResetAll is set when the permissions could not be read: the
// one reset for the app's own id is then everything macOS holds for it, which
// ResetAllText says in the words every part of Preen uses.
type settingsBody struct {
	AppKey       string      `json:"app_key"`
	Name         string      `json:"name"`
	BundleID     string      `json:"bundle_id,omitempty"`
	Reset        []resetBody `json:"reset"`
	ResetAll     bool        `json:"reset_all,omitempty"`
	ResetAllText string      `json:"reset_all_text,omitempty"`
	Why          string      `json:"why,omitempty"`
	Stop         []jobBody   `json:"stop"`
	Left         []leftBody  `json:"left"`
}

func jobsOf(in []plan.JobFact) []jobBody {
	out := []jobBody{}
	for _, j := range in {
		out = append(out, jobBody{Label: j.Label, Kind: j.Kind})
	}
	return out
}

// ownerQuitBody is a running owner that the run quits before the items that
// wait on it and opens again after them. It carries no path.
type ownerQuitBody struct {
	BundleID string `json:"bundle_id"`
	Name     string `json:"name"`
	Items    int    `json:"items"`
	Bytes    int64  `json:"bytes"`
}

// ownerQuitsOf lists the owner quits of a plan, nil when it has none.
func ownerQuitsOf(p *plan.Plan) []ownerQuitBody {
	var out []ownerQuitBody
	for _, q := range p.OwnerQuits {
		out = append(out, ownerQuitBody{BundleID: q.BundleID, Name: q.Name, Items: q.Items, Bytes: q.Bytes})
	}
	return out
}

// ownerRunEvent reports one step of an owner quit during an execute. Type is
// owner_quit or owner_reopen. State is quit, gone, still-open, not-sent or
// would-quit for a quit, and opened or failed for a reopen.
type ownerRunEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Plan      string `json:"plan"`
	BundleID  string `json:"bundle_id"`
	Name      string `json:"name"`
	State     string `json:"state"`
	Detail    string `json:"detail,omitempty"`
}

// ownerSender sends the owner_quit and owner_reopen events of a run.
func (s *server) ownerSender(req request, id string) func(executor.OwnerReport) {
	return func(o executor.OwnerReport) {
		typ := "owner_quit"
		if o.Phase == "reopen" {
			typ = "owner_reopen"
		}
		s.send(ownerRunEvent{Type: typ, RequestID: id, Plan: req.Plan, BundleID: o.BundleID, Name: o.Name, State: o.State, Detail: o.Detail})
	}
}

// quitsOf lists the quits of a plan, nil when it has none.
func quitsOf(p *plan.Plan) []quitBody {
	var out []quitBody
	for _, q := range p.Quits {
		b := quitBody{AppKey: q.AppKey, Name: q.Name, BundleID: q.BundleID, Running: []string{}, Ask: append([]string{}, q.Ask...), Jobs: jobsOf(q.Jobs)}
		seen := map[string]bool{}
		for _, r := range q.Running {
			if !seen[r.Name] {
				seen[r.Name] = true
				b.Running = append(b.Running, r.Name)
			}
		}
		if q.Refused != nil {
			b.Refused = &refusedBody{Reason: string(q.Refused.Reason), Detail: q.Refused.Detail}
		}
		b.RootStops = append(b.RootStops, q.RootStops...)
		for _, r := range q.RootStopped {
			b.RootStopped = append(b.RootStopped, r.Name)
		}
		out = append(out, b)
	}
	return out
}

// settingsOf lists the settings of a plan, nil when it has none.
func settingsOf(p *plan.Plan) []settingsBody {
	var out []settingsBody
	for _, sp := range p.Settings {
		b := settingsBody{AppKey: sp.AppKey, Name: sp.Name, BundleID: sp.BundleID, Reset: []resetBody{}, Why: sp.Why,
			Stop: jobsOf(sp.Stop), Left: []leftBody{}}
		for _, r := range sp.Reset {
			b.Reset = append(b.Reset, resetBody{Key: r.Key, Service: r.Short, Plain: r.Plain})
		}
		if sp.ResetAll {
			b.ResetAll, b.ResetAllText = true, sp.ResetAllText()
		}
		for _, l := range sp.Left {
			b.Left = append(b.Left, leftBody{Plain: l.Plain, Pane: l.Pane})
		}
		out = append(out, b)
	}
	return out
}

// jobReportBody is what became of one job of an app.
type jobReportBody struct {
	Label  string `json:"label"`
	State  string `json:"state"`
	Ran    bool   `json:"ran,omitempty"`
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
}

func jobReports(in []executor.JobReport) []jobReportBody {
	out := []jobReportBody{}
	for _, j := range in {
		out = append(out, jobReportBody{Label: j.Label, State: j.State, Ran: j.Ran, Reason: j.Reason, Detail: j.Detail})
	}
	return out
}

// quitRunEvent reports what became of the quit of one app, during an execute.
// State is gone, quit, force-quit, skipped, refused or, for a dry run,
// would-quit or gone.
type quitRunEvent struct {
	Type      string          `json:"type"`
	RequestID string          `json:"request_id"`
	Plan      string          `json:"plan"`
	AppKey    string          `json:"app_key"`
	Name      string          `json:"name"`
	State     string          `json:"state"`
	Reason    string          `json:"reason,omitempty"`
	Detail    string          `json:"detail,omitempty"`
	Force     bool            `json:"force"`
	DryRun    bool            `json:"dry_run"`
	Asked     []string        `json:"asked"`
	Running   []string        `json:"running"`
	Jobs      []jobReportBody `json:"jobs"`
}

// quitPendingEvent says an app stayed running after the request to quit. The
// run waits for quit_decision until ExpiresIn seconds are over (what is left of
// the window, which a Try Again does not renew), and no answer is a skip.
// Pending numbers the question: the answer must carry it. ForceOK says a Force Quit may be answered, TryAgainLeft that Try
// Again may.
type quitPendingEvent struct {
	Type         string   `json:"type"`
	RequestID    string   `json:"request_id"`
	Plan         string   `json:"plan"`
	AppKey       string   `json:"app_key"`
	Name         string   `json:"name"`
	Running      []string `json:"running"`
	MainRunning  bool     `json:"main_running"`
	ForceOK      bool     `json:"force_ok"`
	TryAgainLeft bool     `json:"try_again_left"`
	ExpiresIn    int      `json:"expires_in_seconds"`
	Pending      int      `json:"pending"`
}

type resetReportBody struct {
	Key     string `json:"key"`
	Service string `json:"service,omitempty"`
	Plain   string `json:"plain"`
	State   string `json:"state"`
	Reason  string `json:"reason,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Pane    string `json:"pane,omitempty"`
}

// settingsDoneEvent reports what became of the permissions and settings of one
// app, during an execute. A reset is gone (reset and read back), still-there,
// unknown (reset, could not be read back), failed, refused, not-held or, for a
// dry run, would-reset.
type settingsDoneEvent struct {
	Type      string            `json:"type"`
	RequestID string            `json:"request_id"`
	Plan      string            `json:"plan"`
	AppKey    string            `json:"app_key"`
	Name      string            `json:"name"`
	DryRun    bool              `json:"dry_run"`
	Resets    []resetReportBody `json:"resets"`
	Stops     []jobReportBody   `json:"stops"`
	Left      []leftBody        `json:"left"`
	ResetAll  bool              `json:"reset_all,omitempty"`
	Detail    string            `json:"detail,omitempty"`
}

// quitDecisionEvent answers a quit_decision that was taken.
type quitDecisionEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Plan      string `json:"plan"`
	AppKey    string `json:"app_key"`
	Decision  string `json:"decision"`
	Pending   int    `json:"pending"`
}

// executeOptions builds what an execute asks of the engine: the restated lists
// and the events of the quit and the settings, which go out with the request id
// of the run.
func (s *server) executeOptions(req request, id string) engine.ExecuteOptions {
	opts := engine.ExecuteOptions{Removal: plan.Removal(req.Removal), ConfirmedPermanent: req.ConfirmedPermanent,
		QuitApps: req.QuitApps, SettingsApps: req.SettingsApps, QuitOwners: req.QuitOwners}
	opts.OnOwner = s.ownerSender(req, id)
	opts.OnQuit = func(r executor.QuitReport) {
		s.send(quitRunEvent{Type: "quit_done", RequestID: id, Plan: r.Plan, AppKey: r.AppKey, Name: r.Name, State: r.State,
			Reason: r.Reason, Detail: r.Detail, Force: r.Forced, DryRun: r.DryRun, Asked: nonNil(r.Asked), Running: nonNil(r.Running),
			Jobs: jobReports(r.Jobs)})
	}
	opts.OnPending = func(p engine.PendingQuit) {
		s.send(quitPendingEvent{Type: "quit_pending", RequestID: id, Plan: p.Plan, AppKey: p.AppKey, Name: p.Name,
			Running: nonNil(p.Running), MainRunning: p.MainRunning, ForceOK: p.ForceOK, TryAgainLeft: p.TryAgainLeft,
			ExpiresIn: int(p.Window.Round(time.Second) / time.Second), Pending: p.Seq})
	}
	opts.OnSettings = func(r executor.SettingsReport) {
		ev := settingsDoneEvent{Type: "settings_done", RequestID: id, Plan: r.Plan, AppKey: r.AppKey, Name: r.Name, DryRun: r.DryRun,
			Resets: []resetReportBody{}, Stops: jobReports(r.Stops), Left: []leftBody{}, ResetAll: r.ResetAll, Detail: r.Detail}
		for _, x := range r.Resets {
			ev.Resets = append(ev.Resets, resetReportBody{Key: x.Key, Service: x.Service, Plain: x.Plain, State: x.State,
				Reason: x.Reason, Detail: x.Detail, Pane: x.Pane})
		}
		for _, l := range r.Left {
			ev.Left = append(ev.Left, leftBody{Plain: l.Plain, Pane: l.Pane})
		}
		s.send(ev)
	}
	return opts
}

func nonNil(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// quitDecision gives a run that waits the person's answer about an app that
// stayed running. The app is named by the plan and the app key of the pending
// event and nothing else. The answer is reported before the run goes on, so
// that the stream reads in the order things happened.
func (s *server) quitDecision(req request) {
	id := req.RequestID
	ue, ok := s.eng.(uninstallEngine)
	switch {
	case !ok:
		s.sendError(id, codeBadRequest, "this engine cannot quit apps")
		return
	case req.Plan == "" || req.AppKey == "":
		s.sendError(id, codeBadRequest, "quit_decision needs a plan and an app_key")
		return
	}
	switch executor.Decision(req.Decision) {
	case executor.DecisionForce, executor.DecisionTryAgain, executor.DecisionSkip:
	default:
		s.sendError(id, codeBadRequest, "quit_decision needs a decision: force, try-again or skip")
		return
	}
	err := ue.AnswerQuit(req.Plan, req.AppKey, req.Pending, executor.Decision(req.Decision), func() {
		s.send(quitDecisionEvent{Type: "quit_decision", RequestID: id, Plan: req.Plan, AppKey: req.AppKey, Decision: req.Decision, Pending: req.Pending})
	})
	switch {
	case errors.Is(err, engine.ErrNoPendingQuit):
		s.sendError(id, codeNoPendingQuit, err.Error())
	case errors.Is(err, engine.ErrForceNotAllowed):
		s.sendError(id, codeForceNotAllowed, err.Error())
	case errors.Is(err, engine.ErrTryAgainUsed):
		s.sendError(id, codeTryAgainUsed, err.Error())
	case errors.Is(err, engine.ErrBadDecision):
		s.sendError(id, codeBadRequest, err.Error())
	case err != nil:
		s.sendError(id, codeRunFailed, err.Error())
	}
}
