package startup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/launchd"
	"gitlab.com/koushamad/preen/core/progpath"
)

// maxCandidates bounds how many services of one domain, that no plist names,
// are asked about to find the app services among them.
const maxCandidates = 150

// smManager is what launchd reports as the manager of a service registered
// through macOS's service management.
const smManager = "com.apple.xpc.ServiceManagement"

var anonymousLabel = regexp.MustCompile(`^0x[0-9a-fA-F]+\.`)

// Take reads the list of startup items. It needs no special rights and
// changes nothing. An error means no usable snapshot: the context ended, or
// the folders or the app index could not be named at all. Anything that cannot
// be read in part is said in the notes and shown as unknown.
func Take(ctx context.Context) (*Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ix, err := apps.Build(ctx)
	if err != nil {
		return nil, err
	}
	cat, err := catalogue.Default()
	if err != nil {
		return nil, err
	}
	protected := func(id string) bool { _, ok := cat.ProtectedApp(id); return ok }
	return takeWith(ctx, ownUID(), selfIdentity(), ix, protected)
}

// programStateOf is the look-up of a program by the rule of the root engine,
// with every link on the way read and followed by handle. A link that leads
// nowhere is a program that is missing.
func programStateOf(p string) string {
	if !filepath.IsAbs(p) {
		return Unknown
	}
	_, f := progpath.LookUp(logicalPath(p), true, progpath.PlainVolume)
	switch f {
	case progpath.FoundNot:
		return ProgramMissing
	case progpath.FoundYes:
		return ProgramPresent
	}
	return Unknown
}

// programFound says whether the look-up by handle finds something at exactly
// this path. A program or script whose path holds spaces is shown only then.
func programFound(p string) bool { return programStateOf(p) == ProgramPresent }

// programResolve gives the path a program leads to when every link on the way
// is read and followed by handle, at most a bounded number of times. ok is
// false when it cannot be told.
func programResolve(p string) (string, bool) {
	if !filepath.IsAbs(p) {
		return "", false
	}
	_, got, f := progpath.LookUpPath(logicalPath(p), true, progpath.PlainVolume)
	if f != progpath.FoundYes {
		return "", false
	}
	return got, true
}

func takeWith(ctx context.Context, uid uint32, self selfInfo, ix appView, protected func(string) bool) (*Snapshot, error) {
	userF, allF, daemonF, err := launchFolders()
	if err != nil {
		return nil, err
	}
	var notes Notes
	notes.OpenAtLogin = openAtLoginNote
	addLine := func(s string) { notes.Lines = append(notes.Lines, s) }
	var items []plistItem
	for _, f := range []struct{ path, src string }{{userF, srcUserAgents}, {allF, srcAllAgents}, {daemonF, srcDaemons}} {
		fr := readLaunchFolder(f.path, f.src)
		items = append(items, fr.Items...)
		if fr.Note != "" {
			addLine(fr.Note)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var helpers []helperItem
	unreadBundles := 0
	for _, a := range ix.Apps() {
		its, hs, ns, unread := bundleSources(a)
		items = append(items, its...)
		helpers = append(helpers, hs...)
		for _, n := range ns {
			addLine(n)
		}
		if unread {
			unreadBundles++
		}
	}
	if unreadBundles > 0 {
		addLine(fmt.Sprintf("%d installed apps could not be read to the end, so their bundled items may be missing.", unreadBundles))
	}
	records := readLoginMap(uid)
	if records.Note != "" {
		addLine(records.Note)
	}
	if n := versionsWithoutHelper(records, helpers); n > 0 {
		addLine(fmt.Sprintf("%d version entries of launchd's list of login helpers name no helper, so they are not shown.", n))
	}
	notes.LoginRecordsUnread = records.Unread
	notes.AppleJobs, notes.AppleJobsKnown = countAppleJobs()
	if !notes.AppleJobsKnown {
		addLine("Apple's own jobs could not be counted.")
	}

	a := &asker{ctx: ctx, uid: uid}
	ld, lines, err := gather(a, items, helpers, records.Records, gatherOpts{})
	if err != nil {
		return nil, err
	}
	for _, l := range lines {
		addLine(l)
	}

	rows := buildRows(input{
		Items: items, Helpers: helpers, Records: records, LD: ld, Index: ix,
		Protected: protected, ProgramState: programStateOf, Resolve: programResolve, FindHelper: findLoginHelper, Self: self, PreenID: apps.PreenID,
	})
	notes.IndexIncomplete = ix.Incomplete()
	notes.StaleOverrides, notes.StaleKnown = staleOverrides(ld, rows, items)
	if !notes.StaleKnown {
		addLine("The launchd overrides could not be checked for entries that do nothing.")
	}
	if rows == nil {
		rows = []Row{}
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	snap := &Snapshot{ID: hex.EncodeToString(b[:]), Taken: keepClock(), Rows: rows, Notes: notes, seq: nextSeq()}
	keep(snap)
	return snap, nil
}

// isServiceManagement says whether a service is one that macOS's service
// management registered: launchd names it as the manager and shows the
// service as submitted by it.
func isServiceManagement(i svcInfo) bool {
	return i.ManagedBy == smManager && strings.HasPrefix(i.Path, "(submitted by")
}

// gatherOpts says what gather leaves out.
type gatherOpts struct {
	// PlistsOnly asks about the labels of the plists alone: no list of running
	// jobs, no listing of the system domain and no search for the services that
	// no plist names. The rows of the system folders are made this way.
	PlistsOnly bool
}

// gather asks launchctl everything the rows need. The error is only that of
// the context. lines say in sentences what could not be read.
func gather(a *asker, items []plistItem, helpers []helperItem, records map[string]string, opts gatherOpts) (launchdData, []string, error) {
	var lines []string
	ld := launchdData{GUIState: "unknown", Disabled: map[string]map[string]bool{}, Svc: map[string]svcAnswer{}, RunFromPrint: opts.PlistsOnly}

	// The running jobs of the person. An engine that is not the person asks
	// nothing here: the list is that of its own domain, not the person's.
	if !opts.PlistsOnly {
		if r, err := a.ask(formList, ""); err != nil {
			return ld, nil, err
		} else if r.Status == answerOK {
			if m, ok := parseList(r.Text); ok {
				ld.ListPIDs, ld.ListOK = m, true
			}
		}
		if !ld.ListOK {
			lines = append(lines, "The list of running jobs could not be read, so whether a user item runs is unknown.")
		}
	}
	// The two domains.
	if r, err := a.ask(formPrintGUI, ""); err != nil {
		return ld, nil, err
	} else {
		switch r.Status {
		case answerOK:
			ld.GUIState = "ok"
			if m, ok := parseDomain(r.Text, guiDomain(a.uid)); ok {
				ld.GUIServices = m
			} else {
				lines = append(lines, "The services of your login session could not be listed, so login items registered by apps may be missing.")
			}
		case answerAbsent:
			ld.GUIState = "none"
			lines = append(lines, "There is no login session for this user, so what is loaded for you is unknown.")
		default:
			lines = append(lines, "Your login session could not be read, so what is loaded for you is unknown.")
		}
	}
	if !opts.PlistsOnly {
		if r, err := a.ask(formPrintSystem, ""); err != nil {
			return ld, nil, err
		} else if r.Status == answerOK {
			if m, ok := parseDomain(r.Text, domainSystem); ok {
				ld.SysServices = m
			}
		}
		if ld.SysServices == nil {
			lines = append(lines, "The services of the system could not be listed, so login items registered by apps may be missing.")
		}
	}
	// The overrides.
	for _, d := range []struct {
		f    form
		name string
	}{{formPrintDisabledGUI, "gui"}, {formPrintDisabledSystem, "system"}} {
		if d.name == "gui" && ld.GUIState == "none" {
			continue
		}
		r, err := a.ask(d.f, "")
		if err != nil {
			return ld, nil, err
		}
		if r.Status == answerOK {
			if m, ok := parseDisabled(r.Text); ok {
				ld.Disabled[d.name] = m
				continue
			}
		}
		lines = append(lines, "The launchd overrides for "+d.name+" could not be read, so whether items are switched off is unknown.")
	}

	// The labels of the rows, then the services nobody's plist names.
	type key struct{ domain, label string }
	var order []key
	asked := map[key]bool{}
	folderLabel := map[key]bool{}
	want := func(domain, label string) {
		k := key{domain, label}
		if !asked[k] {
			asked[k] = true
			order = append(order, k)
		}
	}
	for _, it := range items {
		if !it.Parsed || it.Keys.Label == "" {
			continue
		}
		var domain string
		switch it.Source {
		case srcUserAgents, srcAllAgents, srcBundleAgents:
			domain = "gui"
		default:
			domain = "system"
		}
		if it.Source == srcUserAgents || it.Source == srcAllAgents || it.Source == srcDaemons {
			folderLabel[key{domain, it.Keys.Label}] = true
		}
		want(domain, it.Keys.Label)
	}
	for _, h := range helpers {
		want("gui", h.ID)
	}
	for k := range records {
		want("gui", k)
	}
	cut := false
	for _, d := range []struct {
		name     string
		services map[string]int
	}{{"gui", ld.GUIServices}, {"system", ld.SysServices}} {
		if opts.PlistsOnly {
			break
		}
		var cands []string
		for l := range d.services {
			lower := strings.ToLower(l)
			if strings.HasPrefix(lower, "com.apple.") || strings.HasPrefix(lower, "application.") || anonymousLabel.MatchString(l) {
				continue
			}
			if asked[key{d.name, l}] || launchd.ValidLabel(l) != nil {
				continue
			}
			cands = append(cands, l)
		}
		sort.Strings(cands)
		if len(cands) > maxCandidates {
			cands, cut = cands[:maxCandidates], true
		}
		for _, l := range cands {
			want(d.name, l)
		}
	}
	if cut {
		ld.CandidateCut = true
		lines = append(lines, fmt.Sprintf("More than %d services of a domain are not named by a plist, so only the first %d were checked for login items registered by apps.", maxCandidates, maxCandidates))
	}
	notAsked := 0
	for _, k := range order {
		if k.domain == "gui" && ld.GUIState == "none" {
			continue
		}
		f := formPrintGUIService
		if k.domain == "system" {
			f = formPrintSystemService
		}
		r, err := a.ask(f, k.label)
		if err != nil {
			return ld, nil, err
		}
		if r.Capped {
			notAsked++
		}
		ans := svcAnswer{Status: r.Status}
		if r.Status == answerOK {
			dom := domainSystem
			if k.domain == "gui" {
				dom = guiDomain(a.uid)
			}
			ans.Info, ans.Parsed = parseService(r.Text, dom, k.label)
		}
		ld.Svc[k.domain+"/"+k.label] = ans
		if ans.Parsed && isServiceManagement(ans.Info) && !folderLabel[k] {
			l := strings.ToLower(k.label)
			if !strings.HasPrefix(l, "com.apple.") && !strings.HasPrefix(l, "application.") {
				ld.AppServices = append(ld.AppServices, domainService{Domain: k.domain, Label: k.label, Info: ans.Info})
			}
		}
	}
	if notAsked > 0 {
		lines = append(lines, fmt.Sprintf("launchd was asked about only the first %d labels, so %d labels were not asked about and their state is unknown.", maxCalls, notAsked))
	}
	return ld, lines, nil
}

// staleOverrides counts the overrides, other than Apple's, whose label has no
// plist, no service and no row. known is false when the overrides or the
// services of a domain could not be read.
func staleOverrides(ld launchdData, rows []Row, items []plistItem) (int, bool) {
	has := map[string]bool{}
	for _, r := range rows {
		has[r.Domain+"/"+r.Label] = true
	}
	for _, it := range items {
		if it.Parsed && it.Keys.Label != "" {
			d := "gui"
			if it.Source == srcDaemons || it.Source == srcBundleDaemon {
				d = "system"
			}
			has[d+"/"+it.Keys.Label] = true
		}
	}
	n := 0
	for _, d := range []struct {
		name     string
		services map[string]int
	}{{"gui", ld.GUIServices}, {"system", ld.SysServices}} {
		if ld.GUIState == "none" && d.name == "gui" {
			continue
		}
		over, ok := ld.Disabled[d.name]
		if !ok || d.services == nil {
			return 0, false
		}
		for l := range over {
			if strings.HasPrefix(strings.ToLower(l), "com.apple.") || has[d.name+"/"+l] {
				continue
			}
			if _, running := d.services[l]; running {
				continue
			}
			n++
		}
	}
	return n, true
}
