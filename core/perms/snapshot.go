package perms

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/startup"
)

// How a row is removed (design 5.4).
const (
	RemoveTccutil    = "tccutil"     // tccutil reset, for this app's own id
	RemoveWithApp    = "with-app"    // stopped and moved with the app
	RemoveSettings   = "settings"    // only in System Settings, see Pane
	RemoveNeedsAdmin = "needs-admin" // an administrator action of the uninstall
	RemoveNone       = "none"        // not by Preen, no page to point at
)

// Roles of a row inside Automation.
const (
	RoleHolds        = ""
	RoleControls     = "controls"
	RoleControlledBy = "controlled-by"
)

// Row is one permission or setting of one client.
type Row struct {
	// ID names the row inside one snapshot and means nothing outside it.
	ID     string
	Source string
	// Service is the raw name for a privacy decision (kTCCServiceCamera) and a
	// fixed word for the other sources.
	Service string
	Plain   string
	Group   string
	// Role is RoleControls for the app that sends Apple events, with Target
	// the id of the app it controls, and RoleControlledBy for the app that is
	// controlled, with Target the id of the app that controls it.
	Role   string
	Target string
	// State is allowed, denied, limited, has-settings or unknown.
	State string
	// Client is the id or path the source named; ClientKind says which.
	Client     string
	ClientKind string
	// Shown is Client with every control, format and invalid byte escaped, and
	// TargetShown the same for Target; show these, never the raw text. Odd is
	// true when Client is not what its kind says (an id that is not shaped like
	// a bundle id, or text with control or format characters): such a row is
	// never reset.
	Shown       string
	TargetShown string
	Odd         bool
	Tie
	Changed time.Time
	Remove  string
	Pane    string
	// RemoveWhy says in a fixed word why a row is not removable, for Remove
	// none.
	RemoveWhy string
	// Detail is a fixed word or the label of a startup item.
	Detail string
	// The fields of design 4.1: Tool is the state of the program of a path
	// client, DB the database or list that gave the row, ReadBy who read it, and
	// Bucket the group of design 4.6 the row is listed in besides its app.
	Tool   string
	DB     string
	ReadBy string
	Bucket string
}

// Snapshot is one reading of every source. Nothing in it is refreshed later: a
// later action names a row of a snapshot.
type Snapshot struct {
	ID      string
	Taken   time.Time
	Sources []Source
	Rows    []Row
	// Apps are the apps some row is tied to.
	Apps []AppRef
	// IndexIncomplete says why the app index is not complete, when it is not.
	IndexIncomplete []string
	// LeftoversWhy is "index-incomplete" when the group of leftover permissions
	// is held back because the app index may be missing an app; the group is
	// then empty and no row has the leftover bucket.
	LeftoversWhy string
	// Notes are fixed sentences about what is not read.
	Notes []string
	seq   uint64
}

// Inputs are the readers a snapshot is built from. A nil field uses the real
// reader; a test sets each to a stand-in.
type Inputs struct {
	Index         AppIndex
	Person        func(ctx context.Context) TCCResult
	System        func(ctx context.Context) TCCResult
	Location      func(ctx context.Context) ListResult
	Notifications func(ctx context.Context) ListResult
	SysExt        func(ctx context.Context) ListResult
	VPN           func(ctx context.Context) ListResult
	Profiles      func(ctx context.Context) ProfilesResult
	// Tool says whether the program of a path client is present, missing or
	// unknown. Nil uses the rule of the startup list on this Mac.
	Tool    func(path string) string
	Startup func(ctx context.Context) (*startup.Snapshot, error)
}

const (
	noteLocalNetwork = "Local Network permissions cannot be read by Preen. Open System Settings, Privacy and Security, Local Network to see them."
	noteOpenAtLogin  = "Open at Login entries are kept by macOS where only an administrator can read them, so they are not listed."
	noteKernel       = "Kernel extensions, content filters and DNS proxies are not read."
)

// Take reads every source and builds a snapshot. It needs no special rights
// and changes nothing. An error means no usable snapshot: the context ended or
// the app folders could not be named. Anything that cannot be read is said in
// the sources and shown as unknown, never as none.
func Take(ctx context.Context) (*Snapshot, error) { return TakeWith(ctx, Inputs{}) }

// TakeWith is Take with the readers of in.
func TakeWith(ctx context.Context, in Inputs) (*Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if in.Index == nil {
		ix, err := apps.Build(ctx)
		if err != nil {
			return nil, err
		}
		in.Index = ix
	}
	if in.Person == nil {
		in.Person = func(ctx context.Context) TCCResult { return ReadTCC(ctx, PersonDB) }
	}
	if in.System == nil {
		in.System = func(ctx context.Context) TCCResult { return ReadTCC(ctx, SystemDB) }
	}
	if in.Location == nil {
		in.Location = ReadLocation
	}
	if in.Notifications == nil {
		in.Notifications = ReadNotifications
	}
	if in.SysExt == nil {
		in.SysExt = ReadSystemExtensions
	}
	if in.VPN == nil {
		in.VPN = ReadVPN
	}
	if in.Profiles == nil {
		in.Profiles = ReadProfiles
	}
	if in.Tool == nil {
		in.Tool = defaultToolState
	}
	if in.Startup == nil {
		in.Startup = startup.Take
	}
	s := build(ctx, in)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.ID = newID()
	s.Taken = clockNow()
	keep(s)
	return s, nil
}

func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}

func build(ctx context.Context, in Inputs) *Snapshot {
	t := newTier(in.Index)
	s := &Snapshot{}
	var rows []*Row
	add := func(r Row) *Row {
		rows = append(rows, &r)
		return rows[len(rows)-1]
	}

	for _, res := range []TCCResult{in.Person(ctx), in.System(ctx)} {
		src := res.Source()
		s.Sources = append(s.Sources, src)
		for _, r := range res.Rows {
			tccRows(t, src.Name, r, in.Tool, add)
		}
	}

	list := func(r ListResult, plain, group, service, pane, remove string) {
		s.Sources = append(s.Sources, r.Source)
		for _, a := range r.Apps {
			g := GrantOfListed(r.Source.Name, a)
			g.Tie = t.byID(a.BundleID)
			add(withText(Row{Source: r.Source.Name, Service: service, Plain: plain, Group: group, State: g.State,
				Client: g.Client, ClientKind: g.ClientKind, Tie: g.Tie, Remove: remove, Pane: pane, Detail: a.Detail,
				DB: g.DB, ReadBy: g.ReadBy}))
		}
	}
	list(in.Location(ctx), "Location Services", "Location Services", "location", PaneLocation, RemoveSettings)
	list(in.Notifications(ctx), "Notifications", "Notifications", "notifications", PaneNotifications, RemoveSettings)
	list(in.SysExt(ctx), "System extension", "System extensions", "system-extension", PaneExtensions, RemoveSettings)
	list(in.VPN(ctx), "VPN or network extension", "VPN", "vpn", PaneVPN, RemoveSettings)

	prof := in.Profiles(ctx)
	s.Sources = append(s.Sources, prof.Source)
	if prof.Source.Note != "" {
		s.Notes = append(s.Notes, prof.Source.Note)
	}

	startupRows(ctx, in, t, s, add)

	// One look at completeness, after the last look-up.
	var ties []*Tie
	for _, r := range rows {
		ties = append(ties, &r.Tie)
	}
	t.settle(ties)
	for _, r := range rows {
		// A reset is for an installed app only, named by its own id, and is
		// decided after the last tie.
		if r.Remove == RemoveTccutil && !resetEligible(r) {
			r.Remove = RemoveSettings
		}
		// Every decision of a privacy database that is not reset by tccutil says
		// why, and so does every row with no removal.
		if r.RemoveWhy == "" {
			switch {
			case r.Source == SourcePersonTCC || r.Source == SourceSystemTCC:
				if r.Remove != RemoveTccutil {
					r.RemoveWhy = resetWhy(r)
				}
			case r.Remove == RemoveNone:
				r.RemoveWhy = "no-supported-removal"
			}
		}
	}

	// The group of leftover permissions needs a complete index: with a partial
	// one it shows nothing but the reason.
	if in.Index.Complete() {
		for _, r := range rows {
			r.Bucket = classify(r)
		}
	} else {
		s.LeftoversWhy = WhyIndexIncomplete
		for _, r := range rows {
			if b := classify(r); b == BucketTool {
				r.Bucket = b
			}
		}
	}

	sort.SliceStable(rows, func(i, j int) bool { return lessRow(rows[i], rows[j]) })
	for i, r := range rows {
		r.ID = "r" + strconv.Itoa(i+1)
		s.Rows = append(s.Rows, *r)
	}
	var final []Tie
	for _, r := range s.Rows {
		final = append(final, r.Tie)
	}
	s.Apps = t.appsOf(final)
	s.IndexIncomplete = append([]string(nil), in.Index.Incomplete()...)
	s.Notes = append(s.Notes, noteLocalNetwork, noteOpenAtLogin, noteKernel)
	return s
}

func lessRow(a, b *Row) bool {
	ka, kb := sortKey(a), sortKey(b)
	for i := range ka {
		if ka[i] != kb[i] {
			return ka[i] < kb[i]
		}
	}
	return false
}

func sectionRank(s string) string {
	switch s {
	case SectionApp:
		return "0"
	case SectionGone:
		return "1"
	}
	return "2"
}

func sortKey(r *Row) [7]string {
	return [7]string{sectionRank(r.Section), strings.ToLower(r.App), r.AppKey, r.Source, r.Service, r.Role, r.Client + "\x00" + r.Target}
}

// tccRows turns one decision of a privacy database into rows. An Automation
// decision gives a row for the app that sends and, when the target is an app,
// one for the app that is controlled.
func tccRows(t *tier, source string, r TCCRow, toolState func(string) string, add func(Row) *Row) {
	g := GrantOfTCC(source, r, toolState)
	plain, described := PlainKey(r.Service)
	svc, known := ServiceByKey(r.Service)
	group := plain
	pane := PanePrivacy
	if known {
		group = svc.Group
		pane = svc.PaneKey()
	}
	var tie Tie
	switch {
	case !cleanText(r.Client) || !cleanText(r.Target):
		tie = untied(WhyNotAnID)
	case r.Kind == KindBundle:
		tie = t.byID(r.Client)
	case r.Kind == KindPath:
		tie = t.byClientPath(r.Client)
	default:
		tie = untied(WhyUnknownKind)
	}
	// A path client, a service that is not described and a service that is not
	// on Apple's list are never reset: only System Settings can remove them.
	remove := RemoveSettings
	if r.Kind == KindBundle && known && svc.Resettable() {
		remove = RemoveTccutil
	}
	detail := ""
	if !described {
		detail = "not-described"
	}
	role := RoleHolds
	if r.Target != "" {
		role = RoleControls
	}
	add(withText(Row{Source: source, Service: r.Service, Plain: plain, Group: group, Role: role, Target: r.Target,
		State: r.State, Client: r.Client, ClientKind: r.Kind, Tie: tie, Changed: r.Changed,
		Remove: remove, Pane: pane, Detail: detail, Tool: g.Tool, DB: g.DB, ReadBy: g.ReadBy}))
	if r.Target != "" && r.Kind == KindBundle {
		// The app that is controlled holds a permission it did not choose:
		// it is the other app's, so Preen offers no reset here.
		add(withText(Row{Source: source, Service: r.Service, Plain: plain, Group: group, Role: RoleControlledBy, Target: r.Client,
			State: r.State, Client: r.Target, ClientKind: KindBundle, Tie: t.byID(r.Target), Changed: r.Changed,
			Remove: RemoveNone, RemoveWhy: "controlled-by-another-app", Pane: pane, DB: g.DB, ReadBy: g.ReadBy}))
	}
}

// startupRows adds the startup items that belong to an app.
func startupRows(ctx context.Context, in Inputs, t *tier, s *Snapshot, add func(Row) *Row) {
	snap, err := in.Startup(ctx)
	if err != nil || snap == nil {
		reason := ReasonReadFailed
		if ctx.Err() != nil {
			reason = ReasonCancelled
		}
		s.Sources = append(s.Sources, unknownSource(SourceStartup, reason))
		return
	}
	s.Sources = append(s.Sources, okSource(SourceStartup))
	for _, r := range snap.Rows {
		if r.App == "" && len(r.Apps) == 0 && r.GoneApp == "" {
			continue
		}
		tie := t.byStartup(r.App, r.AppPath, len(r.Apps) > 0, r.GoneApp)
		plain, remove, pane := startupKind(r)
		add(withText(Row{Source: SourceStartup, Service: "startup-" + r.Kind, Plain: plain, Group: "Login items", State: StateHasSettings,
			Client: r.App, ClientKind: KindBundle, Tie: tie, Remove: remove, Pane: pane, Detail: escapeText(r.Label), DB: DBStartup, ReadBy: ReadByPerson}))
	}
}

// startupKind says how a startup row is called and removed. A launch agent of
// this person goes with the app; an app service or a login helper has no
// supported removal and points at Login Items; a daemon is an administrator's
// job.
func startupKind(r startup.Row) (plain, remove, pane string) {
	switch r.Kind {
	case startup.KindAgent:
		if r.Scope == startup.ScopeUser && (r.Change == startup.ChangeYou || r.Change == startup.ChangeWithApp) {
			return "Login item: launch agent", RemoveWithApp, ""
		}
		return "Login item: launch agent", RemoveSettings, PaneLoginItems
	case startup.KindDaemon:
		return "Launch daemon", RemoveNeedsAdmin, ""
	case startup.KindAppService:
		return "Login item: app service", RemoveSettings, PaneLoginItems
	case startup.KindLoginHelper:
		return "Login item: login helper", RemoveSettings, PaneLoginItems
	}
	return "Login item", RemoveNone, ""
}

// The engine keeps the last few snapshots it took itself, so that a later
// request names one by its ID and nothing a caller built or decoded is ever
// acted on. They are held in memory only.
var (
	keepMu  sync.Mutex
	kept    []keptSnapshot
	keepMax = 8
	keepFor = 15 * time.Minute
	// keepClock gives the time snapshots are dated with.
	keepClock = time.Now
	keepSeq   uint64
)

func clockNow() time.Time {
	keepMu.Lock()
	f := keepClock
	keepMu.Unlock()
	return f()
}

type keptSnapshot struct {
	snap *Snapshot
	at   time.Time
}

// copySnapshot returns a copy that shares nothing with s.
func copySnapshot(s *Snapshot) *Snapshot {
	c := *s
	c.Sources = append([]Source(nil), s.Sources...)
	c.Rows = append([]Row(nil), s.Rows...)
	c.Apps = append([]AppRef(nil), s.Apps...)
	c.IndexIncomplete = append([]string(nil), s.IndexIncomplete...)
	c.Notes = append([]string(nil), s.Notes...)
	return &c
}

// pruneKept drops what is too old and what is beyond the newest keepMax. The
// caller holds keepMu.
func pruneKept(now time.Time) {
	live := kept[:0]
	for _, k := range kept {
		if now.Sub(k.at) <= keepFor {
			live = append(live, k)
		}
	}
	kept = live
	if len(kept) > keepMax {
		kept = append([]keptSnapshot(nil), kept[len(kept)-keepMax:]...)
	}
}

// keep remembers a copy of a snapshot the engine took. TakeWith does this
// itself, and nothing else keeps one. At most eight are held and each is
// dropped after 15 minutes. A snapshot without an ID is not kept.
func keep(s *Snapshot) {
	if s == nil || s.ID == "" {
		return
	}
	now := clockNow()
	keepMu.Lock()
	defer keepMu.Unlock()
	for i, k := range kept {
		if k.snap.ID == s.ID {
			kept = append(kept[:i], kept[i+1:]...)
			break
		}
	}
	keepSeq++
	c := copySnapshot(s)
	c.seq = keepSeq
	kept = append(kept, keptSnapshot{snap: c, at: now})
	pruneKept(now)
}

// Find returns a copy of the kept snapshot with this ID, or false when there
// is none or it has been dropped.
func Find(id string) (*Snapshot, bool) {
	if id == "" {
		return nil, false
	}
	keepMu.Lock()
	defer keepMu.Unlock()
	pruneKept(keepClock())
	for _, k := range kept {
		if k.snap.ID == id {
			return copySnapshot(k.snap), true
		}
	}
	return nil, false
}

// withText fills the shown forms of a row's client and target and marks a row
// whose client is not what its kind says.
func withText(r Row) Row {
	r.Shown = escapeText(r.Client)
	r.TargetShown = escapeText(r.Target)
	r.Odd = !cleanText(r.Client) || !cleanText(r.Target) || (r.ClientKind == KindBundle && !validBundleID(r.Client)) ||
		(r.Target != "" && !validBundleID(r.Target))
	return r
}

// resetWhy says why tccutil may not be asked to reset this row, in a fixed
// word, or "" when it may: a decision of the privacy databases for a service on
// Apple's page, held by an installed app that the row was tied to by its exact
// id or a nested id of its own, whose own id (the row's Client, not the app's
// spelling of it) is shaped like a bundle id, clean, and not in Apple's space or
// Preen's.
func resetWhy(r *Row) string {
	if r.Source != SourcePersonTCC && r.Source != SourceSystemTCC {
		return "not-a-privacy-decision"
	}
	svc, ok := ServiceByKey(r.Service)
	switch {
	case !ok:
		return "service-not-described"
	case !svc.Resettable():
		return "service-not-documented"
	case r.Role == RoleControlledBy:
		return "controlled-by-another-app"
	case r.ClientKind != KindBundle:
		return "not-a-bundle-id"
	case strings.HasPrefix(r.Client, "-"), r.Odd, !validBundleID(r.Client), !cleanText(r.Client):
		return "id-not-clean"
	case isAppleID(r.Client):
		return WhyApple
	case isPreenID(r.Client):
		return "preen"
	case r.Section != SectionApp, r.Match != MatchID && r.Match != MatchNested:
		return "app-not-tied"
	}
	return ""
}

// resetEligible says whether tccutil may be asked to reset this row.
func resetEligible(r *Row) bool { return resetWhy(r) == "" }

// isPreenID says whether an id is Preen's own or lies under it at a dot.
func isPreenID(id string) bool {
	low := strings.ToLower(id)
	return low == preenID || strings.HasPrefix(low, preenID+".")
}

const preenID = "dev.koushamad.preen"
