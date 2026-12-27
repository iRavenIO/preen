package startup

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/iRavenIO/preen/core/apps"
	"github.com/iRavenIO/preen/core/launchd"
)

// appView is what the rows need of the app index of package apps.
type appView interface {
	Apps() []apps.App
	ByID(id string) []apps.App
	Installed(id string) bool
	Complete() bool
	Incomplete() []string
}

// svcAnswer is the answer of "launchctl print <domain>/<label>" for one label.
type svcAnswer struct {
	Status string // answerOK, answerAbsent or answerUnknown
	Parsed bool   // the text of an ok answer parsed
	Info   svcInfo
}

// domainService is a service of a domain that launchd reports as registered
// through macOS's service management.
type domainService struct {
	Domain string // gui or system
	Label  string
	Info   svcInfo
}

// launchdData is everything asked of launchctl for one snapshot.
type launchdData struct {
	// GUIState is "ok" when the person's domain answered, "none" when it is
	// not there (no login session) and "unknown" otherwise.
	GUIState     string
	ListPIDs     map[string]int
	ListOK       bool
	Disabled     map[string]map[string]bool // domain -> label -> disabled; a missing domain is unknown
	GUIServices  map[string]int
	SysServices  map[string]int
	AppServices  []domainService
	Svc          map[string]svcAnswer // "gui/<label>" and "system/<label>"
	CandidateCut bool
	// RunFromPrint says that whether a job of the person's domain runs is
	// read from the answer for its label, as it is for the system domain,
	// because the list of running jobs is not the person's.
	RunFromPrint bool
}

// input is everything the rows are built from.
type input struct {
	Items        []plistItem
	Helpers      []helperItem
	Records      loginRecords
	LD           launchdData
	Index        appView
	Protected    func(id string) bool
	ProgramState func(path string) string
	// Resolve gives the path a program leads to with its links followed; ok is
	// false when it cannot be told. It may be nil.
	Resolve func(path string) (string, bool)
	// FindHelper looks for the helper bundle of an installed app, in its
	// LoginItems folder, whose own bundle id is the given one. It says false
	// when there is none or it cannot be told. It may be nil.
	FindHelper func(app apps.App, id string) (path string, found bool)
	Self       selfInfo
	PreenID    string
}

// cand is a row on its way: the facts it is built from.
type cand struct {
	row        Row
	item       *plistItem
	keys       apps.LaunchKeys
	parsed     bool
	svc        *svcAnswer
	container  *apps.App
	recordVal  string
	hasRecord  bool
	regID      string // the app launchd or the record names, when it is an id
	registered bool   // launchd reports it through service management
	stem       string
	scriptSt   string
	helperPath string // the login helper of the same label that was merged into this service
	tie        tieResult
	namedGone  []string
}

type tieResult struct {
	app     *apps.App
	appID   string
	match   string
	several []string
}

type builder struct {
	in     input
	byPath map[string]int
	all    []apps.App
	nested map[string][]int
}

func newBuilder(in input) *builder {
	b := &builder{in: in, byPath: map[string]int{}, nested: map[string][]int{}}
	b.all = in.Index.Apps()
	for i, a := range b.all {
		b.byPath[strings.ToLower(normPath(a.Path))] = i
		for _, n := range a.NestedIDs {
			b.nested[strings.ToLower(n)] = append(b.nested[strings.ToLower(n)], i)
		}
	}
	return b
}

func (b *builder) appByPath(p string) *apps.App {
	if i, ok := b.byPath[strings.ToLower(normPath(p))]; ok {
		return &b.all[i]
	}
	return nil
}

// appByID finds an installed app by its own bundle id, ignoring case. When
// the id is carried by several installs, the first by path is taken.
func (b *builder) appByID(id string) *apps.App {
	found := b.in.Index.ByID(id)
	if len(found) == 0 {
		return nil
	}
	if i, ok := b.byPath[strings.ToLower(normPath(found[0].Path))]; ok {
		return &b.all[i]
	}
	a := found[0]
	return &a
}

func appName(a *apps.App) string {
	switch {
	case a.DisplayName != "":
		return a.DisplayName
	case a.BundleName != "":
		return a.BundleName
	}
	return a.Name
}

func stemOf(name string) string {
	if hasSuffixFold(name, ".plist") {
		return name[:len(name)-len(".plist")]
	}
	return name
}

// buildRows makes the rows of one snapshot. It reads nothing: every fact it
// needs is in in.
func buildRows(in input) []Row {
	b := newBuilder(in)
	var cs []*cand
	merged := map[string]bool{}
	svcByKey := map[string]domainService{}
	for _, s := range in.LD.AppServices {
		svcByKey[s.Domain+"/"+s.Label] = s
	}
	for i := range in.Items {
		it := &in.Items[i]
		c := &cand{item: it, container: it.App, stem: stemOf(it.Name)}
		c.parsed, c.keys = it.Parsed, it.Keys
		r := &c.row
		r.State, r.Detail, r.Plist = StateOK, "", it.Path
		r.Identity, r.Owner = it.Identity, it.Owner
		switch it.Source {
		case srcUserAgents:
			r.Kind, r.Scope, r.Domain = KindAgent, ScopeUser, "gui"
		case srcAllAgents:
			r.Kind, r.Scope, r.Domain = KindAgent, ScopeAllUsers, "gui"
		case srcDaemons:
			r.Kind, r.Scope, r.Domain = KindDaemon, ScopeSystem, "system"
		case srcBundleAgents:
			r.Kind, r.Scope, r.Domain = KindAppService, ScopeUser, "gui"
		case srcBundleDaemon:
			r.Kind, r.Scope, r.Domain = KindAppService, ScopeSystem, "system"
		}
		r.Label = c.stem
		if it.Parsed && it.Keys.Label != "" {
			r.Label = it.Keys.Label
		}
		if !it.Parsed {
			r.State, r.Detail = StateUnreadable, it.Problem
		} else if it.Keys.Label == "" {
			r.State, r.Detail = StateUnreadable, "the plist has no Label"
		}
		if r.Kind == KindAppService {
			if s, ok := svcByKey[r.Domain+"/"+r.Label]; ok {
				c.registered = true
				merged[r.Domain+"/"+r.Label] = true
				info := s.Info
				c.svc = &svcAnswer{Status: answerOK, Parsed: true, Info: info}
			}
		}
		cs = append(cs, c)
	}
	// A service that launchd reports through service management and that no
	// plist names stands by itself, unless a login helper in an app's bundle has
	// the same label: that is the same login item, and it is one row.
	svcOnly := map[string]*cand{}
	for _, s := range in.LD.AppServices {
		if merged[s.Domain+"/"+s.Label] {
			continue
		}
		c := &cand{registered: true, stem: s.Label}
		info := s.Info
		c.svc = &svcAnswer{Status: answerOK, Parsed: true, Info: info}
		c.row = Row{Kind: KindAppService, Label: s.Label, State: StateOK, Domain: s.Domain}
		if s.Domain == "gui" {
			c.row.Scope = ScopeUser
		} else {
			c.row.Scope = ScopeSystem
		}
		cs = append(cs, c)
		if s.Domain == "gui" {
			svcOnly[s.Label] = c
		}
	}
	usedRecord := map[string]bool{}
	for i := range in.Helpers {
		h := &in.Helpers[i]
		// Only when the helper lies in the app the service is registered for: with
		// two copies of an app, or another app's helper of the same label, the
		// row would be tied to the wrong one.
		if sc := svcOnly[h.ID]; sc != nil && sc.container == nil && h.App != nil &&
			sc.svc.Info.Parent != "" && strings.EqualFold(h.App.BundleID, sc.svc.Info.Parent) {
			// One row, with the facts of both: the service keeps its own, the helper
			// gives the app it lies in, its path and its record.
			sc.container, sc.helperPath = h.App, h.Path
			if v, ok := in.Records.Records[h.ID]; ok {
				sc.recordVal, sc.hasRecord = v, true
				usedRecord[h.ID] = true
			}
			continue
		}
		c := &cand{container: h.App, stem: h.ID}
		c.row = Row{Kind: KindLoginHelper, Scope: ScopeUser, Label: h.ID, State: StateOK, Domain: "gui", Program: h.Path}
		if v, ok := in.Records.Records[h.ID]; ok {
			c.recordVal, c.hasRecord = v, true
			usedRecord[h.ID] = true
		}
		cs = append(cs, c)
	}
	recKeys := make([]string, 0, len(in.Records.Records))
	for k := range in.Records.Records {
		if !usedRecord[k] {
			recKeys = append(recKeys, k)
		}
	}
	sort.Strings(recKeys)
	for _, k := range recKeys {
		c := &cand{recordVal: in.Records.Records[k], hasRecord: true, stem: k}
		c.row = Row{Kind: KindLoginHelper, Scope: ScopeUser, Label: k, State: StateOK, Domain: "gui"}
		cs = append(cs, c)
	}
	for _, c := range cs {
		b.first(c)
	}
	complete := in.Index.Complete()
	rows := make([]Row, 0, len(cs))
	for _, c := range cs {
		b.second(c, complete)
		rows = append(rows, c.row)
	}
	// A lookup of the second pass may have made the index incomplete; the
	// rows must then not claim more than they can know.
	if complete && !in.Index.Complete() {
		return buildRows(in)
	}
	sortRows(rows)
	for i := range rows {
		rows[i].ID = "r" + strconv.Itoa(i+1)
	}
	return rows
}

var kindOrder = map[string]int{KindAppService: 0, KindLoginHelper: 1, KindAgent: 2, KindDaemon: 3}

func sortRows(rows []Row) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, c := rows[i], rows[j]
		if kindOrder[a.Kind] != kindOrder[c.Kind] {
			return kindOrder[a.Kind] < kindOrder[c.Kind]
		}
		if a.Scope != c.Scope {
			return a.Scope < c.Scope
		}
		if la, lc := strings.ToLower(a.Label), strings.ToLower(c.Label); la != lc {
			return la < lc
		}
		return a.Plist < c.Plist
	})
}

// first works out what a row runs and which app it belongs to.
func (b *builder) first(c *cand) {
	r := &c.row
	// The program.
	program, script := c.keys.Program, c.keys.Script
	switch {
	case c.item != nil && program == "" && c.keys.BundleProgram != "":
		program = c.keys.BundleProgram
		if c.container != nil {
			if p, ok := relInside(c.container.Path, program); ok {
				program = p
			}
		}
	case c.item == nil && c.svc != nil && r.Kind == KindAppService:
		info := c.svc.Info
		switch {
		case info.HasProgram:
			program = info.Program
		case info.ProgramID != "" && info.Parent != "":
			if a := b.appByID(info.Parent); a != nil {
				program = b.programOfIdentifier(*a, info.ProgramID)
			}
		}
	case r.Kind == KindLoginHelper:
		program = r.Program
		if program == "" && c.hasRecord && !strings.HasPrefix(c.recordVal, "/") {
			if a := b.appByID(c.recordVal); a != nil {
				program = b.helperPath(*a, r.Label)
			}
		}
	}
	if program == "" && c.helperPath != "" {
		program = c.helperPath
	}
	// A program that was joined from text, or read from a name in a folder, is
	// kept only when the shown-path rule holds for it, or when it is a path
	// with plain spaces that is found by handle. Otherwise the row has no
	// program, and what it runs is not known.
	hidden := c.keys.ProgramHidden
	if program != "" && !b.vetProgram(program) {
		program, hidden = "", true
	}
	// A program that is a link is judged by the path the link leads to, and the
	// row shows that path. An interpreter stays as it is written: it is told by
	// its name.
	r.ProgramAsWritten = program
	if !isInterpreter(program) {
		program = b.followed(program)
	}
	r.ScriptAsWritten = script
	script = b.followed(script)
	r.Program, r.Script = program, script
	r.ProgramHidden = hidden
	if c.parsed {
		r.Starts = startsOf(c.keys)
	}
	// Program state, by the rule of the root engine.
	var states []string
	if program != "" {
		states = append(states, b.state(program))
	}
	if script != "" {
		c.scriptSt = b.state(script)
		states = append(states, c.scriptSt)
	}
	if len(states) == 0 || hidden {
		r.ProgramState = Unknown
	} else {
		r.ProgramState = combineStates(states...)
	}
	b.tieApp(c)
}

// programOfIdentifier gives the program that launchd's program identifier
// names inside an installed app. With a slash it is a path relative to the
// bundle. Without one and shaped like a bundle id it is the id of a helper
// bundle in the app's LoginItems folder. Anything else, or a helper that is not
// found, gives no program: what it runs is not known.
func (b *builder) programOfIdentifier(a apps.App, id string) string {
	if strings.Contains(id, "/") {
		if p, ok := relInside(a.Path, id); ok {
			return p
		}
		return ""
	}
	return b.helperPath(a, id)
}

// helperPath is the path of the helper bundle of app a that has the bundle id,
// or "" when the id has not the shape of one or no such helper is found.
func (b *builder) helperPath(a apps.App, id string) string {
	if !bundleIDShape(id) || b.in.FindHelper == nil {
		return ""
	}
	if p, ok := b.in.FindHelper(a, id); ok {
		return p
	}
	return ""
}

// bundleIDShape says whether id looks like a bundle id: at least two parts
// separated by dots, each of letters, digits, hyphens and underscores.
func bundleIDShape(id string) bool {
	parts := strings.Split(id, ".")
	if len(parts) < 2 || len(id) > 255 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
		for _, r := range p {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
				return false
			}
		}
	}
	return true
}

// followed gives the path a program or script leads to when it is a link, with
// every link on the way read and followed. The path as written stays when it is
// not a link, when the way cannot be followed, or when the end is not a path
// that may be shown. A link that leads nowhere stays as written: its state is
// then missing.
func (b *builder) followed(p string) string {
	if p == "" || b.in.Resolve == nil || !filepath.IsAbs(p) {
		return p
	}
	rp, ok := b.in.Resolve(p)
	if !ok || samePath(rp, logicalPath(p)) || !apps.ShownPath(rp) {
		return p
	}
	return rp
}

// vetProgram says whether a program path may be kept and shown.
func (b *builder) vetProgram(p string) bool {
	if apps.ShownPath(p) {
		return true
	}
	return spacedProgram(p) && b.in.ProgramState(p) == ProgramPresent
}

// spacedProgram says whether p is an absolute path that the shown-path rule
// refuses only because it holds plain spaces.
func spacedProgram(p string) bool {
	return strings.Contains(p, " ") && apps.ShownPath(strings.ReplaceAll(p, " ", "_"))
}

func (b *builder) state(p string) string {
	if !filepath.IsAbs(p) {
		return Unknown
	}
	return b.in.ProgramState(p)
}

func startsOf(k apps.LaunchKeys) []string {
	var s []string
	if k.RunAtLoad {
		s = append(s, "at load")
	}
	if k.KeepAlive {
		s = append(s, "kept alive")
	}
	if k.Interval > 0 {
		s = append(s, "every "+strconv.FormatInt(k.Interval, 10)+" seconds")
	}
	if k.Calendar {
		s = append(s, "at set times")
	}
	if k.WatchPaths {
		s = append(s, "on a path change")
	}
	if len(s) == 0 {
		s = []string{"on demand"}
	}
	return s
}

// tieApp ties the row to an app by the exact tie rules, in their
// order; the first that answers wins. It also collects the apps that the
// record or launchd names (rule 2) or the plist declares (rule 3) and that are
// not installed.
func (b *builder) tieApp(c *cand) {
	r := &c.row
	// Rule 1: the program lies inside an installed app.
	if r.Program != "" && filepath.IsAbs(r.Program) {
		if ob := outerBundle(r.Program); ob != "" {
			if a := b.appByPath(ob); a != nil {
				c.tie = tieResult{app: a, appID: a.BundleID, match: MatchProgram}
			}
		}
	}
	// Rule 2: launchd's parent bundle id, or the app of a login helper record.
	var registered string
	if c.svc != nil && c.svc.Info.Parent != "" {
		registered = c.svc.Info.Parent
	}
	if c.hasRecord {
		registered = c.recordVal
	}
	if registered != "" {
		var a *apps.App
		if strings.HasPrefix(registered, "/") {
			a = b.appByPath(registered)
		} else {
			c.regID = registered
			a = b.appByID(registered)
		}
		switch {
		case a != nil && c.tie.match == "":
			c.tie = tieResult{app: a, appID: a.BundleID, match: MatchRegistered}
		case a == nil:
			if b.notInstalled(registered, c) {
				c.namedGone = append(c.namedGone, registered)
			}
		}
	}
	// Rule 3: the plist declares the apps it belongs to.
	if len(c.keys.Associated) > 0 {
		var inst []*apps.App
		seen := map[string]bool{}
		var missing []string
		for _, id := range c.keys.Associated {
			if a := b.appByID(id); a != nil {
				if k := strings.ToLower(a.BundleID); !seen[k] {
					seen[k] = true
					inst = append(inst, a)
				}
			} else if b.notInstalled(id, c) {
				missing = append(missing, id)
			}
		}
		switch {
		case len(inst) == 1 && c.tie.match == "":
			c.tie = tieResult{app: inst[0], appID: inst[0].BundleID, match: MatchDeclared}
		case len(inst) > 1 && c.tie.match == "":
			t := tieResult{match: MatchDeclaredSeveral}
			for _, a := range inst {
				t.several = append(t.several, a.BundleID)
			}
			c.tie = t
		case len(inst) == 0:
			c.namedGone = append(c.namedGone, missing...)
		}
	}
	// Rule 4: the label or the plist's name is an installed app's id or one
	// of its nested ids.
	if c.tie.match == "" {
		for _, name := range []string{r.Label, c.stem} {
			if name == "" {
				continue
			}
			if a := b.appByID(name); a != nil {
				c.tie = tieResult{app: a, appID: a.BundleID, match: MatchID}
				break
			}
			if idx := b.nested[strings.ToLower(name)]; len(idx) > 0 {
				uniq := map[string]bool{}
				for _, i := range idx {
					uniq[strings.ToLower(b.all[i].BundleID)] = true
				}
				if len(uniq) == 1 {
					c.tie = tieResult{app: &b.all[idx[0]], appID: b.all[idx[0]].BundleID, match: MatchID}
					break
				}
			}
		}
	}
}

// notInstalled says that an app named by launchd, a record or a plist is not
// there: an id that the index and Launch Services do not know, or an app path
// that leads to nothing. A path that cannot be told counts as there.
func (b *builder) notInstalled(named string, c *cand) bool {
	if strings.HasPrefix(named, "/") {
		return b.in.ProgramState(named) == ProgramMissing
	}
	return !b.in.Index.Installed(named)
}

// goneAppDetail is said of a row whose named app is not installed while its
// program is still there.
const goneAppDetail = "The app it names is not installed; its program is still there"

// second fills in everything that depends on launchd and on the locks.
func (b *builder) second(c *cand, complete bool) {
	r := &c.row
	ld := b.in.LD
	// What the row is tied to.
	if t := c.tie; t.match != "" {
		r.Match = t.match
		r.Apps = t.several
		if t.app != nil {
			r.App, r.AppName, r.AppPath = t.appID, appName(t.app), t.app.Path
		}
	}
	// Broken.
	if r.ProgramState == ProgramMissing {
		r.Broken, r.BrokenWhy = true, "its program is missing"
	}
	if len(c.namedGone) > 0 {
		r.GoneApp = c.namedGone[0]
		// An app that is named and gone breaks only a row that no installed
		// app owns and whose program is not there.
		switch {
		case c.tie.match != "":
		case r.ProgramState == ProgramPresent:
			if r.Detail == "" {
				r.Detail = goneAppDetail
			}
		case complete:
			r.Broken = true
			if r.BrokenWhy == "" {
				r.BrokenWhy = "its app is gone"
			}
		default:
			if r.Detail == "" {
				r.Detail = "its app could not be checked, since the list of installed apps is not complete"
			}
		}
	}
	// What launchd says.
	r.Enabled, r.Loaded, r.Running = Unknown, Unknown, Unknown
	label := r.Label
	valid := launchd.ValidLabel(label) == nil && c.parsedLabel(r)
	var ans svcAnswer
	have := false
	if c.svc != nil {
		ans, have = *c.svc, true
	} else if valid {
		ans, have = ld.Svc[r.Domain+"/"+label]
	}
	noSession := r.Domain == "gui" && ld.GUIState == "none"
	if have && !noSession {
		switch {
		case ans.Status == answerOK && ans.Parsed:
			r.Loaded = Yes
			if strings.HasPrefix(ans.Info.Path, "/") {
				r.LoadedFrom = ans.Info.Path
			}
		case ans.Status == answerAbsent:
			r.Loaded = No
		}
	}
	// Enabled: the override in the row's domain wins, then the plist's
	// Disabled key, then on.
	if over, ok := ld.Disabled[r.Domain]; ok && !noSession {
		switch off, has := over[label]; {
		case has && off:
			r.Enabled = Off
		case has:
			r.Enabled = On
		case c.item != nil && !c.parsed:
		case c.keys.DisabledBad:
		case c.keys.Disabled != nil && *c.keys.Disabled:
			r.Enabled = Off
		default:
			r.Enabled = On
		}
	}
	// Running.
	switch {
	case r.Loaded == No:
		r.Running = No
	case r.Loaded != Yes:
	case r.Domain == "system" || ld.RunFromPrint:
		if ans.Info.HasPID {
			r.Running, r.PID = Yes, ans.Info.PID
		} else if ans.Info.State != "" && ans.Info.State != "running" {
			r.Running = No
		}
	case ld.ListOK:
		switch pid, ok := ld.ListPIDs[label]; {
		case ok && pid > 0:
			r.Running, r.PID = Yes, pid
		case ok && pid == 0:
			r.Running = No
		}
	}
	// What runs is in use and is never called broken.
	if r.Running == Yes {
		r.Broken, r.BrokenWhy = false, ""
	}
	// Who can change it.
	switch r.Kind {
	case KindAgent:
		r.Change = ChangeYou
	case KindDaemon:
		r.Change = ChangeAdministrator
	case KindAppService:
		r.Change = ChangeWithApp
		if c.registered {
			r.Change = ChangeSystemSettings
		}
	case KindLoginHelper:
		switch {
		case len(c.namedGone) > 0 && c.tie.match == "":
			r.Change = ChangeNobody
		case c.hasRecord:
			r.Change = ChangeSystemSettings
		default:
			r.Change = ChangeWithApp
		}
	}
	b.locks(c, complete, noSession)
}

// parsedLabel says whether the label of the row can be trusted to be the
// plist's Label: a row whose plist cannot be read has only the file's name.
func (c *cand) parsedLabel(r *Row) bool { return c.item == nil || r.State == StateOK }

// locks works out the locks for one row.
func (b *builder) locks(c *cand, complete, noSession bool) {
	r := &c.row
	in := b.in
	actionable := r.Change == ChangeYou || r.Change == ChangeAdministrator
	held := map[string]bool{}
	// apple
	judged := r.Program
	if isInterpreter(r.Program) {
		judged = r.Script
	}
	appleApp := c.tie.app != nil && (apps.IsAppleID(c.tie.appID) || c.tie.app.System)
	for _, id := range c.tie.several {
		appleApp = appleApp || apps.IsAppleID(id)
	}
	if strings.HasPrefix(strings.ToLower(r.Label), "com.apple.") || (judged != "" && systemProgram(judged)) || appleApp {
		held[ReasonApple] = true
	}
	// preen
	pid := in.PreenID
	lowLabel := strings.ToLower(r.Label)
	if pid != "" && (lowLabel == strings.ToLower(pid) || strings.HasPrefix(lowLabel, strings.ToLower(pid)+".")) {
		held[ReasonPreen] = true
	}
	// Every id the row names is looked at, not only the app it was tied to:
	// an app that is not installed, or that the index missed, may still be
	// one that is protected or Apple's.
	ids := []string{c.tie.appID, r.Label, c.stem, c.regID}
	ids = append(ids, c.tie.several...)
	ids = append(ids, c.keys.Associated...)
	for _, g := range c.namedGone {
		if !strings.HasPrefix(g, "/") {
			ids = append(ids, g)
		}
	}
	for _, id := range ids {
		if id == "" {
			continue
		}
		if pid != "" && strings.EqualFold(id, pid) {
			held[ReasonPreen] = true
		}
		if apps.IsAppleID(id) {
			held[ReasonApple] = true
		}
		if in.Protected != nil && in.Protected(id) {
			held[ReasonProtected] = true
		}
	}
	// preen: the program or the script is the engine or lies in its bundle,
	// as written or with its links followed.
	exeKnown := in.Self.Exe != ""
	if exeKnown {
		engine := []string{in.Self.Exe}
		bundles := []string{outerBundle(in.Self.Exe)}
		if in.Resolve != nil {
			if rp, ok := in.Resolve(in.Self.Exe); ok {
				engine = append(engine, rp)
				bundles = append(bundles, outerBundle(rp))
			}
		}
		for _, p := range []string{r.Program, r.Script} {
			if p == "" || !filepath.IsAbs(p) {
				continue
			}
			forms := []string{p}
			if in.Resolve != nil {
				if rp, ok := in.Resolve(p); ok {
					forms = append(forms, rp)
				}
			}
			for _, f := range forms {
				for _, e := range engine {
					if samePath(f, e) {
						held[ReasonPreen] = true
					}
				}
				for _, ob := range bundles {
					if ob != "" && under(f, ob) {
						held[ReasonPreen] = true
					}
				}
			}
		}
	}
	// this-session: the job runs as the engine or one of its ancestors, or it
	// is loaded and whether it runs is not known.
	if r.Running == Yes && r.PID > 0 {
		if r.PID == in.Self.PID || !in.Self.ChainReadable {
			held[ReasonThisSession] = true
		}
		for _, a := range in.Self.Ancestors {
			if a == r.PID {
				held[ReasonThisSession] = true
			}
		}
	}
	if r.Loaded == Yes && r.Running == Unknown {
		held[ReasonThisSession] = true
	}
	if actionable {
		if r.Plist != "" && r.Loaded == Yes && r.LoadedFrom != "" && !samePath(r.LoadedFrom, r.Plist) {
			held[ReasonLoadedElsewhere] = true
		}
		if c.item != nil && c.item.Link {
			held[ReasonLink] = true
		}
		unknown := r.Enabled == Unknown || r.Loaded == Unknown || r.State == StateUnreadable ||
			(r.Plist != "" && r.Loaded == Yes && r.LoadedFrom == "")
		// An interpreter that runs a script is judged by the script: a row
		// whose script is missing or cannot be found is not acted on.
		if isInterpreter(r.Program) && (r.Script == "" || c.scriptSt != ProgramPresent) {
			unknown = true
		}
		// Without the path of the engine's own executable nothing can be said
		// to be or not to be the engine.
		if !exeKnown && (r.Program != "" || r.ProgramHidden) {
			unknown = true
		}
		if unknown {
			held[ReasonStateUnknown] = true
		}
		if !complete && r.App == "" && len(r.Apps) == 0 {
			held[ReasonIndexUnsure] = true
		}
		if noSession && r.Domain == "gui" {
			held[ReasonNoSession] = true
		}
	}
	for _, reason := range lockOrder {
		if held[reason] {
			r.Locks = append(r.Locks, reason)
		}
	}
	if len(r.Locks) > 0 {
		r.WhyNot = r.Locks[0]
	}
}
