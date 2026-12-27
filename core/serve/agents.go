package serve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iRavenIO/preen/core/agentcheck"
	"github.com/iRavenIO/preen/core/agentcheck/act"
	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/paths"
	"github.com/iRavenIO/preen/core/protect/ignore"
	"github.com/iRavenIO/preen/core/trash"
)

// The check of agent files. The check reads only, and the only file written here
// is the keep list. The one change to an agent file is the move to the Trash of
// agents_execute, which package agentcheck/act does.

// MaxAgentProjects is the most project folders one check takes.
const MaxAgentProjects = 50

// The codes of these requests. agents_rules_missing has its own, so that the
// window can say that nothing was checked.
const (
	codeAgentsRulesMissing = "agents_rules_missing"
	codeAgentsFailed       = "agents-failed"
)

const (
	agentsRulesText  = "The rules of the agent check are missing or cannot be used, so nothing was checked."
	agentsBusyText   = "a check of agent files is already running"
	agentsFailedText = "the check of agent files could not run"
	agentsAgainText  = "This file is not in the last check with that content and a finding. Scan again."
	agentsCutText    = "The check of this file was cut short, so it cannot be kept. Scan again."
	agentsActionText = "action is add, remove or list"
	agentsLineText   = "This cron line is not in the last check with a finding. Scan again."

	// AgentsKeepUnreadNote says that nothing is hidden because the list failed.
	AgentsKeepUnreadNote = "The list of agent files you keep could not be read, so every file is shown."
)

// cronKey starts the key of a kept cron line; the hash of the line follows.
const cronKey = "cron:"

// Where jobs are read from; nil means /usr/bin/crontab and the launchd folders.
// The tests of this package replace both, so that none reads the real ones.
var (
	agentsCrontab agentcheck.CronRunner
	agentsFolders []string
)

// How a file is moved and what is protected; nil means the Trash of the system
// and paths.NewChecker. The tests of this package replace both.
var (
	agentsMover   trash.Mover
	agentsChecker func() (act.Checker, error)
)

// agentsState is what the server keeps for these requests: one check at a time
// and what the last finished one listed. agMu guards it.
type agentsState struct {
	// agLoad gives the rules; nil means the signed data file.
	agLoad    func(version string) (agentcheck.Data, int64, error)
	agMu      sync.Mutex
	agRunning bool
	agSeen    map[string]agentsSeen // by path: files and launchd jobs
	agKeys    map[string]bool       // cron lines with a finding, by key
	// agFiles are the files of the last finished check, the only ones a move
	// can be planned for. agPlan is the one plan there is.
	agFiles map[string]agentcheck.File
	agPlan  *act.Ticket
}

// agentsSeen is what a Keep is checked against.
type agentsSeen struct {
	sha        string
	found      bool
	incomplete bool
}

// LoadAgentRules reads the rules and places from the signed data file.
func LoadAgentRules(version string) (agentcheck.Data, int64, error) {
	return datafile.LoadAgentRules(datafile.DefaultPlaces(datafile.AgentRulesKind, false), version)
}

// AgentsFinding is one finding as a client sees it.
type AgentsFinding struct {
	RuleID   string `json:"rule_id"`
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Reason   string `json:"reason"`
	Line     int    `json:"line"`
	Excerpt  string `json:"excerpt"`
	JSONPath string `json:"json_path,omitempty"`
	// InFile is set on a finding of a job that its file already holds.
	InFile bool `json:"in_file,omitempty"`
}

// AgentsJob is one job that runs by itself, as a client sees it. Path is for
// acting on the job and is never shown; a cron line has Key in place of it.
type AgentsJob struct {
	Kind         string          `json:"kind"`
	Agent        string          `json:"agent,omitempty"`
	Path         string          `json:"path,omitempty"`
	DisplayPath  string          `json:"display_path,omitempty"`
	SHA256       string          `json:"sha256,omitempty"`
	Key          string          `json:"key,omitempty"`
	When         string          `json:"when,omitempty"`
	Command      string          `json:"command,omitempty"`
	StartsAgent  bool            `json:"starts_agent"`
	StartsScript bool            `json:"starts_script"`
	Kept         bool            `json:"kept"`
	Unreadable   bool            `json:"unreadable,omitempty"`
	ErrorKind    string          `json:"error_kind,omitempty"`
	Findings     []AgentsFinding `json:"findings"`
}

// AgentsFile is one agent file as a client sees it. Path is for acting on the
// file and is never shown; DisplayPath is the one to show.
type AgentsFile struct {
	Agent       string `json:"agent"`
	Kind        string `json:"kind"`
	Path        string `json:"path,omitempty"`
	DisplayPath string `json:"display_path"`
	// DisplayRealPath is set for a file read behind a link, ImportedBy for one
	// that only an @ line of that file names. Both are only shown.
	DisplayRealPath string          `json:"display_real_path,omitempty"`
	ImportedBy      string          `json:"imported_by,omitempty"`
	Size            int64           `json:"size"`
	Modified        time.Time       `json:"modified"`
	SHA256          string          `json:"sha256,omitempty"`
	Kept            bool            `json:"kept"`
	TooLarge        bool            `json:"too_large,omitempty"`
	Unreadable      bool            `json:"unreadable,omitempty"`
	ErrorKind       string          `json:"error_kind,omitempty"`
	Incomplete      bool            `json:"incomplete,omitempty"`
	Findings        []AgentsFinding `json:"findings"`
	MoreFindings    int             `json:"more_findings,omitempty"`
	// DisplayAlsoAt names the marketplace copies of this plugin file with the
	// same content. Only shown.
	DisplayAlsoAt []string `json:"display_also_at,omitempty"`
	High          int      `json:"high"`
	Medium        int      `json:"medium"`
	Low           int      `json:"low"`
}

// AgentsNotChecked counts the files that were listed but not fully checked.
type AgentsNotChecked struct {
	TooLarge   int `json:"too_large"`
	Unreadable int `json:"unreadable"`
	Incomplete int `json:"incomplete"`
}

// AgentsCounts is the summary of one check.
type AgentsCounts struct {
	Files        int              `json:"files"`
	Kept         int              `json:"kept"`
	High         int              `json:"high"`
	Medium       int              `json:"medium"`
	Low          int              `json:"low"`
	NotChecked   AgentsNotChecked `json:"not_checked"`
	Truncated    bool             `json:"truncated"`
	Cancelled    bool             `json:"cancelled"`
	RulesVersion int64            `json:"rules_version"`
	Notes        []string         `json:"notes,omitempty"`

	Jobs           int `json:"jobs"`
	JobsNotChecked int `json:"jobs_not_checked"`
}

// Complete says whether every file and job was checked and nothing was cut. Only then
// may an empty result be called clean.
func (c AgentsCounts) Complete() bool {
	return c.NotChecked == AgentsNotChecked{} && c.JobsNotChecked == 0 && !c.Truncated && !c.Cancelled
}

// AgentsResult turns a result into what a client gets.
func AgentsResult(res agentcheck.Result) ([]AgentsFile, []AgentsJob, AgentsCounts) {
	c := AgentsCounts{Files: len(res.Files), Truncated: res.Truncated}
	files := make([]AgentsFile, 0, len(res.Files))
	for _, f := range res.Files {
		b := AgentsFile{Agent: f.Agent, Kind: f.Kind, Path: f.Path, DisplayPath: f.DisplayPath, Size: f.Size,
			DisplayRealPath: f.RealPath, ImportedBy: f.ImportedBy,
			Modified: f.Modified, SHA256: f.SHA256, Kept: f.Ignored, TooLarge: f.TooLarge, Unreadable: f.Unreadable,
			ErrorKind: f.ErrorKind, Incomplete: f.Incomplete, Findings: []AgentsFinding{},
			MoreFindings: f.MoreFindings, High: f.High, Medium: f.Medium, Low: f.Low, DisplayAlsoAt: f.AlsoAt}
		for _, x := range f.Findings {
			b.Findings = append(b.Findings, agentsFinding(x))
		}
		files = append(files, b)
		c.High += f.High
		c.Medium += f.Medium
		c.Low += f.Low
		if f.Ignored {
			c.Kept++
		}
		switch {
		case f.TooLarge:
			c.NotChecked.TooLarge++
		case f.Unreadable:
			c.NotChecked.Unreadable++
		case f.Incomplete:
			c.NotChecked.Incomplete++
		}
	}
	jobs := make([]AgentsJob, 0, len(res.Jobs))
	for _, j := range res.Jobs {
		b := AgentsJob{Kind: j.Kind, Agent: j.Agent, Path: j.Path, DisplayPath: j.DisplayPath, SHA256: j.SHA256,
			Key: j.Key, When: j.When, Command: j.Command, StartsAgent: j.StartsAgent, StartsScript: j.StartsScript,
			Kept: j.Kept, Unreadable: j.Unreadable, ErrorKind: j.ErrorKind, Findings: []AgentsFinding{}}
		for _, x := range j.Findings {
			b.Findings = append(b.Findings, agentsFinding(x))
			// A finding that the file of the job holds was counted there.
			if x.InFile {
				continue
			}
			switch x.Severity {
			case "high":
				c.High++
			case "medium":
				c.Medium++
			case "low":
				c.Low++
			}
		}
		jobs = append(jobs, b)
		c.Jobs++
		if j.Unreadable {
			c.JobsNotChecked++
		}
	}
	return files, jobs, c
}

func agentsFinding(x agentcheck.Finding) AgentsFinding {
	return AgentsFinding{RuleID: x.RuleID, Kind: x.Kind, Severity: x.Severity, Reason: x.Reason, Line: x.Line,
		Excerpt: x.Excerpt, JSONPath: x.JSONPath, InFile: x.InFile}
}

// CheckAgentProjects refuses the whole list of project folders when one of them
// must not be searched or cannot be. A folder that would be skipped without a
// word could otherwise end in "nothing found".
func CheckAgentProjects(home string, projects []string) error {
	if len(projects) > MaxAgentProjects {
		return fmt.Errorf("At most %d project folders can be checked at once.", MaxAgentProjects)
	}
	// The home and everything above it, also by the name the data volume has.
	// Compared as files, so that letter case and links do not matter.
	var above []os.FileInfo
	real, err := filepath.EvalSymlinks(home)
	if err != nil {
		return errors.New("Preen cannot find your home folder.")
	}
	for _, start := range []string{real, filepath.Join("/System/Volumes/Data", real)} {
		for d := start; ; d = filepath.Dir(d) {
			if st, err := os.Stat(d); err == nil {
				above = append(above, st)
			}
			if d == filepath.Dir(d) {
				break
			}
		}
	}
	for _, p := range projects {
		refuse := func(why string) error {
			return fmt.Errorf("The project folder %s %s.", strconv.QuoteToGraphic(p), why)
		}
		if !filepath.IsAbs(p) || filepath.Clean(p) != p {
			return refuse("is not a full, clean path")
		}
		if agentcheck.InSecretStore(p) {
			return refuse("is in a place for keys or passwords")
		}
		to, err := filepath.EvalSymlinks(p)
		if err != nil {
			return refuse("cannot be found")
		}
		if agentcheck.InSecretStore(to) {
			return refuse("leads to a place for keys or passwords")
		}
		st, err := os.Stat(to)
		if err != nil || !st.IsDir() {
			return refuse("is not a folder")
		}
		for _, a := range above {
			if os.SameFile(st, a) {
				return refuse("is your home folder or holds it")
			}
		}
		if l, err := os.Lstat(p); err != nil || l.Mode()&os.ModeSymlink != 0 {
			return refuse("is a link")
		}
		d, err := os.Open(to)
		if err != nil {
			return refuse("cannot be read")
		}
		_, err = d.Readdirnames(1)
		d.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			return refuse("cannot be read")
		}
	}
	return nil
}

// AgentsKept gives the keep list in the form the check takes. When it cannot be
// read nothing is hidden, and note says so.
func AgentsKept(home string) (kept map[string]string, note string, err error) {
	st, err := ignore.OpenAgentsAt(home)
	if err == nil {
		var es []ignore.Entry
		if es, err = st.List(); err == nil {
			kept = map[string]string{}
			for _, e := range es {
				if e.Path != "" {
					kept[e.Path] = e.SHA256
				} else if sum, ok := strings.CutPrefix(e.Key, cronKey); ok {
					kept[e.Key] = sum
				}
			}
			return kept, "", nil
		}
	}
	return nil, AgentsKeepUnreadNote, err
}

type agentsFileEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	AgentsFile
}

type agentsJobEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	AgentsJob
}

type agentsAccessEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	agentcheck.Access
}

type agentsScanDoneEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	AgentsCounts
	// What a client watches to see that an agent file may have changed, see
	// agentcheck.Watching.
	Watch      []string              `json:"watch"`
	WatchFiles []string              `json:"watch_files"`
	WatchCut   bool                  `json:"watch_cut"`
	WatchMatch agentcheck.WatchMatch `json:"watch_match"`
}

func (s *server) agentsScan(req request) {
	id := req.RequestID
	home, err := s.home()
	if err != nil {
		s.diag("agents_scan: %v", err)
		s.sendError(id, codeAgentsFailed, agentsFailedText)
		return
	}
	if err := CheckAgentProjects(home, req.Projects); err != nil {
		s.sendError(id, codeBadRequest, err.Error())
		return
	}
	s.agMu.Lock()
	if s.agRunning {
		s.agMu.Unlock()
		s.sendError(id, codeBusy, agentsBusyText)
		return
	}
	s.agRunning = true
	// A plan is made from what was last listed, so a new check ends it.
	s.agPlan = nil
	s.agMu.Unlock()
	done := func() {
		s.agMu.Lock()
		s.agRunning = false
		s.agMu.Unlock()
	}
	ctx, ok := s.start(id, "agents_scan")
	if !ok {
		done()
		return
	}
	go func() {
		defer s.wg.Done()
		s.runAgentsScan(ctx, id, home, req.Projects, req.Access, done)
	}()
}

func (s *server) runAgentsScan(ctx context.Context, id, home string, projects []string, access bool, done func()) {
	fail := func(code, msg string, err error) {
		s.diag("agents_scan: %v", err)
		s.finish(id)
		done()
		s.sendError(id, code, msg)
	}
	load := s.agLoad
	if load == nil {
		load = LoadAgentRules
	}
	data, version, err := load(s.version)
	if err != nil {
		fail(codeAgentsRulesMissing, agentsRulesText, err)
		return
	}
	kept, note, err := AgentsKept(home)
	if err != nil {
		s.diag("agents_scan: keep list: %v", err)
	}
	res, err := agentcheck.Scan(ctx, agentcheck.Options{Home: home, Projects: projects,
		Rules: data.Rules, Places: data.Places, Ignore: kept, Programs: data.Programs,
		Crontab: agentsCrontab, LaunchFolders: agentsFolders})
	stopped := ctx.Err() != nil
	switch {
	case errors.Is(err, agentcheck.ErrNoRules):
		fail(codeAgentsRulesMissing, agentsRulesText, err)
		return
	case err != nil && !stopped:
		fail(codeAgentsFailed, agentsFailedText, err)
		return
	}
	files, jobs, counts := AgentsResult(res)
	counts.Cancelled, counts.RulesVersion = stopped, version
	if note != "" {
		counts.Notes = []string{note}
	}
	s.agMu.Lock()
	// A stopped check is not a finished one: a Keep still needs the last full one.
	if !stopped {
		s.agSeen = make(map[string]agentsSeen, len(files))
		s.agFiles = make(map[string]agentcheck.File, len(res.Files))
		for _, f := range res.Files {
			s.agFiles[f.Path] = f
		}
		for _, f := range files {
			s.agSeen[f.Path] = agentsSeen{sha: f.SHA256, found: len(f.Findings) > 0, incomplete: f.Incomplete}
		}
		// A hook or a task is kept through its file, so only a launchd job
		// and a cron line are remembered as jobs.
		s.agKeys = map[string]bool{}
		for _, j := range jobs {
			switch {
			case j.Kind == agentcheck.JobLaunchd && !j.Unreadable:
				s.agSeen[j.Path] = agentsSeen{sha: j.SHA256, found: len(j.Findings) > 0}
			// A finding of a hook or task alone makes its file one to keep.
			case (j.Kind == agentcheck.JobHook || j.Kind == agentcheck.JobTask) && len(j.Findings) > 0:
				if seen, ok := s.agSeen[j.Path]; ok {
					seen.found = true
					s.agSeen[j.Path] = seen
				}
			case j.Kind == agentcheck.JobCron && len(j.Findings) > 0:
				s.agKeys[j.Key] = true
			}
		}
	}
	s.agMu.Unlock()
	for _, f := range files {
		s.send(agentsFileEvent{Type: "agents_file", RequestID: id, AgentsFile: f})
	}
	for _, j := range jobs {
		s.send(agentsJobEvent{Type: "agents_job", RequestID: id, AgentsJob: j})
	}
	if access {
		for _, a := range res.Access {
			s.send(agentsAccessEvent{Type: "agents_access", RequestID: id, Access: a})
		}
	}
	watch := agentcheck.Watch(home, projects, data.Places)
	s.finish(id)
	done()
	s.send(agentsScanDoneEvent{Type: "agents_scan_done", RequestID: id, AgentsCounts: counts,
		Watch: watch.Folders, WatchFiles: watch.Files, WatchCut: watch.Cut, WatchMatch: watch.Match})
}

type agentsEntry struct {
	Path        string `json:"path,omitempty"`
	DisplayPath string `json:"display_path,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	Key         string `json:"key,omitempty"`
}

type agentsIgnoreDoneEvent struct {
	Type      string        `json:"type"`
	RequestID string        `json:"request_id"`
	Removed   *bool         `json:"removed,omitempty"`
	Entries   []agentsEntry `json:"entries"`
}

// agentsIgnore keeps a file or a job, raises one again or lists what is kept. It is
// short and runs inline.
func (s *server) agentsIgnore(req request) {
	id := req.RequestID
	// An entry with a key and a path or a hash is refused by ignore.Check.
	e := ignore.Entry{Path: req.Path, SHA256: req.SHA256, Key: req.Key}
	switch req.Action {
	case "list":
	case "add", "remove":
		if ignore.Check(e) != nil {
			s.sendError(id, codeBadRequest, protectBadEntryText)
			return
		}
	default:
		s.sendError(id, codeBadRequest, agentsActionText)
		return
	}
	s.agMu.Lock()
	defer s.agMu.Unlock()
	if req.Action == "add" && e.Key != "" {
		if !s.agKeys[e.Key] {
			s.sendError(id, codeUnknownSession, agentsLineText)
			return
		}
	} else if req.Action == "add" {
		// Only what the engine itself read and flagged can be kept.
		seen, ok := s.agSeen[e.Path]
		if !ok || !seen.found || seen.sha != e.SHA256 {
			s.sendError(id, codeUnknownSession, agentsAgainText)
			return
		}
		if seen.incomplete {
			s.sendError(id, codeUnknownSession, agentsCutText)
			return
		}
	}
	fail := func(msg string, err error) {
		s.diag("agents_ignore: %v", err)
		s.sendError(id, codeAgentsFailed, msg)
	}
	home, err := s.home()
	var st *ignore.Store
	if err == nil {
		st, err = ignore.OpenAgentsAt(home)
	}
	if err != nil {
		fail(protectListReadText, err)
		return
	}
	ev := agentsIgnoreDoneEvent{Type: "agents_ignore_done", RequestID: id}
	switch req.Action {
	case "add":
		put := st.Replace
		if e.Key != "" {
			put = st.Add
		}
		if err := put(e); err != nil {
			fail(protectListWriteText, err)
			return
		}
		if s.agPlan != nil && s.agPlan.Path == e.Path {
			s.agPlan = nil
		}
	case "remove":
		removed, err := st.Remove(e)
		if errors.Is(err, ignore.ErrRead) {
			fail(protectListReadText, err)
			return
		}
		if err != nil {
			fail(protectListWriteText, err)
			return
		}
		ev.Removed = &removed
	}
	es, err := st.List()
	if err != nil {
		fail(protectListReadText, err)
		return
	}
	ev.Entries = make([]agentsEntry, 0, len(es))
	for _, x := range es {
		if x.Key != "" {
			ev.Entries = append(ev.Entries, agentsEntry{Key: x.Key})
			continue
		}
		ev.Entries = append(ev.Entries, agentsEntry{Path: x.Path, DisplayPath: agentcheck.Shown(plainNodeName(x.Path)), SHA256: x.SHA256})
	}
	s.send(ev)
}

type agentsPlanReadyEvent struct {
	Type        string    `json:"type"`
	RequestID   string    `json:"request_id"`
	PlanID      string    `json:"plan_id"`
	DisplayPath string    `json:"display_path"`
	Agent       string    `json:"agent"`
	Size        int64     `json:"size"`
	Modified    time.Time `json:"modified"`
}

type agentsPlanRefusedEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Reason    string `json:"reason"`
	Detail    string `json:"detail"`
}

type agentsExecuteDoneEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	State     string `json:"state"`
	Reason    string `json:"reason"`
	Detail    string `json:"detail"`
}

// The reasons that only serve knows.
const (
	agentsNotScanned   = "not-scanned"
	agentsUnknownPlan  = "unknown-plan"
	agentsNoPlanText   = "There is no such plan. Plan the move again."
	agentsDryRunText   = "dry_run must be true or false"
	agentsKeepList     = "keep-list"
	agentsKeepListText = "The list of agent files you keep could not be read, so nothing is moved."
)

func newAgentsChecker() (act.Checker, error) {
	if agentsChecker != nil {
		return agentsChecker()
	}
	c, err := paths.NewChecker()
	if err != nil {
		return nil, err
	}
	return c, nil
}

// agentsPlan plans the move of one file of the last check. It runs inline, so
// that one move request is handled at a time.
func (s *server) agentsPlan(req request) {
	id := req.RequestID
	s.agMu.Lock()
	defer s.agMu.Unlock()
	if s.agRunning {
		s.sendError(id, codeBusy, agentsBusyText)
		return
	}
	s.agPlan = nil
	refuse := func(reason, detail string) {
		s.send(agentsPlanRefusedEvent{Type: "agents_plan_refused", RequestID: id, Reason: reason, Detail: detail})
	}
	f, ok := s.agFiles[req.Path]
	if !ok || req.SHA256 == "" || f.SHA256 != req.SHA256 {
		// A file that could not be read has no hash; it is never planned.
		refuse(agentsNotScanned, agentsAgainText)
		return
	}
	home, err := s.home()
	var checker act.Checker
	if err == nil {
		checker, err = newAgentsChecker()
	}
	if err != nil {
		s.diag("agents_plan: %v", err)
		s.sendError(id, codeAgentsFailed, agentsFailedText)
		return
	}
	// Kept since the check counts as kept.
	kept, _, err := AgentsKept(home)
	if err != nil {
		// Without the list a kept file would be moved.
		s.diag("agents_plan: keep list: %v", err)
		refuse(agentsKeepList, agentsKeepListText)
		return
	}
	if kept[f.Path] == f.SHA256 {
		f.Ignored = true
	}
	p, err := act.Plan(f, home, checker, s.now())
	var no *act.Refusal
	switch {
	case errors.As(err, &no):
		refuse(no.Reason, no.Detail)
	case err != nil:
		s.diag("agents_plan: %v", err)
		s.sendError(id, codeAgentsFailed, agentsFailedText)
	default:
		s.agPlan = p
		s.send(agentsPlanReadyEvent{Type: "agents_plan_ready", RequestID: id, PlanID: p.ID,
			DisplayPath: p.DisplayPath, Agent: p.Agent, Size: p.Size, Modified: p.Modified})
	}
}

type agentsTextReadyEvent struct {
	Type        string `json:"type"`
	RequestID   string `json:"request_id"`
	DisplayPath string `json:"display_path"`
	Text        string `json:"text"`
	Lines       int    `json:"lines"`
}

type agentsTextRefusedEvent struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Reason    string `json:"reason"`
	Detail    string `json:"detail"`
}

// agentsTextRefusals are the reason and the words for each way the text of a
// file is not given.
var agentsTextRefusals = []struct {
	err            error
	reason, detail string
}{
	{agentcheck.ErrTextKind, "kind", "Only memory, instruction, prompt and task files are given as text."},
	{agentcheck.ErrTextLinked, "linked", "The text of a file behind a link or an @ line is not given."},
	{agentcheck.ErrTextChanged, "changed", "This file has changed since the check. Scan again."},
	{agentcheck.ErrTextTooLarge, "too-large", "This file is larger than 256 KiB."},
	{agentcheck.ErrTextUnreadable, "unreadable", "This file cannot be read."},
	{agentcheck.ErrTextCut, "partly-checked", "This file could not be read as a whole."},
}

const agentsTextKeptText = "You keep this file, so its text is not given."

// agentsText gives the masked text of one file of the last finished check, for
// the second opinion of the on-device model. The app reads no agent file
// itself. It runs inline, so no check starts while it reads. The text goes
// only into the answer, never into a log or a diagnostic line.
func (s *server) agentsText(req request) {
	id := req.RequestID
	s.agMu.Lock()
	defer s.agMu.Unlock()
	if s.agRunning {
		s.sendError(id, codeBusy, agentsBusyText)
		return
	}
	refuse := func(reason, detail string) {
		s.send(agentsTextRefusedEvent{Type: "agents_text_refused", RequestID: id, Reason: reason, Detail: detail})
	}
	f, ok := s.agFiles[req.Path]
	// A file that was not read whole has no hash, or one that says nothing, so
	// its own reason comes before the hash.
	whole := !f.TooLarge && !f.Unreadable && !f.Incomplete
	if !ok || whole && (req.SHA256 == "" || f.SHA256 != req.SHA256) {
		refuse(agentsNotScanned, "This file is not in the last check with that content. Scan again.")
		return
	}
	home, err := s.home()
	if err != nil {
		s.diag("agents_text: %v", err)
		s.sendError(id, codeAgentsFailed, agentsFailedText)
		return
	}
	// Kept since the check counts as kept.
	kept, _, err := AgentsKept(home)
	if err != nil {
		s.diag("agents_text: keep list: %v", err)
	}
	if agentcheck.TextKind(f.Kind) && (f.Ignored || f.SHA256 != "" && kept[f.Path] == f.SHA256) {
		refuse("kept", agentsTextKeptText)
		return
	}
	text, err := agentcheck.Text(s.ctx, f, home)
	for _, r := range agentsTextRefusals {
		if errors.Is(err, r.err) {
			refuse(r.reason, r.detail)
			return
		}
	}
	if err != nil {
		s.diag("agents_text: %v", err)
		s.sendError(id, codeAgentsFailed, agentsFailedText)
		return
	}
	lines := strings.Count(text, "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		lines++
	}
	s.send(agentsTextReadyEvent{Type: "agents_text_ready", RequestID: id, DisplayPath: f.DisplayPath, Text: text, Lines: lines})
}

// agentsExecute runs the plan. It runs inline, so no check and no second move
// can start while it does.
func (s *server) agentsExecute(req request) {
	id := req.RequestID
	// Never a real run because a field was left out.
	if req.DryRun == nil {
		s.sendError(id, codeBadRequest, agentsDryRunText)
		return
	}
	s.agMu.Lock()
	defer s.agMu.Unlock()
	if s.agRunning {
		s.sendError(id, codeBusy, agentsBusyText)
		return
	}
	// This runs on the loop, so no update can start while it does.
	if s.updating() {
		s.sendError(id, codeBusy, updateRunning)
		return
	}
	done := func(state, reason, detail string) {
		s.send(agentsExecuteDoneEvent{Type: "agents_execute_done", RequestID: id, State: state, Reason: reason, Detail: detail})
	}
	p := s.agPlan
	if p == nil || req.PlanID != p.ID {
		done(act.StateRefused, agentsUnknownPlan, agentsNoPlanText)
		return
	}
	st := s.eng.Records()
	if st == nil {
		no := act.Refuse(act.ReasonNoLog)
		done(act.StateRefused, no.Reason, no.Detail)
		return
	}
	mover := agentsMover
	if mover == nil {
		mover = trash.Default()
	}
	if !*req.DryRun {
		unlock, err := s.hold(false)
		if err != nil {
			done(act.StateRefused, "busy", err.Error())
			return
		}
		defer unlock()
	}
	res := act.Execute(s.ctx, p, act.Deps{Mover: mover, Now: s.now, Log: st.Append, Checker: newAgentsChecker}, *req.DryRun)
	if res.LogError != nil {
		s.diag("agents_execute: log: %v", res.LogError)
	}
	// What went to the Trash can no longer be planned or kept.
	if res.TrashedTo != "" || res.State == act.StateTrashed {
		delete(s.agFiles, p.Path)
		delete(s.agSeen, p.Path)
	}
	done(res.State, res.Reason, res.Detail)
}
