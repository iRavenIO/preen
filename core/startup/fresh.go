package startup

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"gitlab.com/koushamad/preen/core/apps"
	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/fsx"
)

// refusal is why an action is not done: one of the reasons below, and a
// sentence that holds nothing of the plist.
type refusal struct {
	reason, detail string
}

// held is what an action holds while it works: the row as it reads now, the
// handle of the plist's folder, and the facts the checks are made from.
type held struct {
	row    Row
	item   plistItem
	dir    *fsx.Dir
	folder string
	name   string
	source string
	ix     appView
	uid    uint32
	prot   func(string) bool
	// parent is the folder of the plist as the handle reports it, set by the
	// checks of an action that moves the plist.
	parent string
}

func (h *held) close() { h.dir.Close() }

// agentFolder gives the folder an agent of this scope lives in, as it is
// shown, and the source of its plists.
func agentFolder(scope string) (folder, source string, ok bool) {
	user, all, _, err := launchFolders()
	if err != nil {
		return "", "", false
	}
	switch scope {
	case ScopeUser:
		return user, srcUserAgents, true
	case ScopeAllUsers:
		return all, srcAllAgents, true
	}
	return "", "", false
}

// readLaunchd asks launchd what the engine needs to judge one agent of the
// person's domain: the running jobs, the domain, the overrides and the one
// service. The error is only that of the context.
func readLaunchd(ctx context.Context, uid uint32, label string) (launchdData, error) {
	a := &asker{ctx: ctx, uid: uid}
	ld := launchdData{GUIState: "unknown", Disabled: map[string]map[string]bool{}, Svc: map[string]svcAnswer{}}
	r, err := a.ask(formList, "")
	if err != nil {
		return ld, err
	}
	if r.Status == answerOK {
		if m, ok := parseList(r.Text); ok {
			ld.ListPIDs, ld.ListOK = m, true
		}
	}
	if r, err = a.ask(formPrintGUI, ""); err != nil {
		return ld, err
	}
	switch r.Status {
	case answerOK:
		ld.GUIState = "ok"
	case answerAbsent:
		ld.GUIState = "none"
		return ld, nil
	}
	if r, err = a.ask(formPrintDisabledGUI, ""); err != nil {
		return ld, err
	}
	if r.Status == answerOK {
		if m, ok := parseDisabled(r.Text); ok {
			ld.Disabled["gui"] = m
		}
	}
	if r, err = a.ask(formPrintGUIService, label); err != nil {
		return ld, err
	}
	ans := svcAnswer{Status: r.Status}
	if r.Status == answerOK {
		ans.Info, ans.Parsed = parseService(r.Text, guiDomain(uid), label)
	}
	ld.Svc["gui/"+label] = ans
	return ld, nil
}

// readRow reads the plist of h again through the handle of its folder, asks
// launchd again, and works the row out from scratch: the app tie, the state
// and every lock. It changes nothing. The error is only that of the context.
func readRow(ctx context.Context, h *held) (Row, plistItem, error) {
	it := readPlistItem(h.dir, h.folder, h.name, h.source, nil)
	if err := ctx.Err(); err != nil {
		return Row{}, it, err
	}
	if !it.Parsed || it.Keys.Label == "" {
		return Row{}, it, nil
	}
	ld, err := readLaunchd(ctx, h.uid, it.Keys.Label)
	if err != nil {
		return Row{}, it, err
	}
	rows := buildRows(input{
		Items: []plistItem{it}, LD: ld, Index: h.ix, Protected: h.prot,
		ProgramState: programStateOf, Resolve: programResolve, Self: selfIdentity(), PreenID: apps.PreenID,
	})
	if len(rows) != 1 {
		return Row{}, it, nil
	}
	return rows[0], it, nil
}

// freshen is the second look of section 6: the plist is opened again through
// its folder's handle with no link, and must be the snapshot's file with its
// Label; the app tie, the state of launchd and every lock are worked out again
// from a fresh read. Anything that differs refuses. The handle is returned
// open and the caller closes it.
func freshen(ctx context.Context, old Row) (*held, *refusal, error) {
	changed := func(detail string) (*held, *refusal, error) {
		return nil, &refusal{ReasonChanged, detail}, nil
	}
	folder, source, ok := agentFolder(old.Scope)
	name := filepath.Base(old.Plist)
	if !ok || old.Kind != KindAgent || old.Plist != folder+"/"+name {
		return changed("the plist is not where the list found it")
	}
	ix, err := apps.Build(ctx)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, nil, cerr
		}
		return nil, &refusal{ReasonStateUnknown, "the list of installed apps could not be read"}, nil
	}
	cat, err := catalogue.Default()
	if err != nil {
		return nil, &refusal{ReasonStateUnknown, "the list of protected apps could not be read"}, nil
	}
	d, missing, err := openBelow(folder)
	if missing || err != nil {
		return changed("the folder of the plist cannot be opened as it was")
	}
	h := &held{
		dir: d, folder: folder, name: name, source: source, ix: ix, uid: ownUID(),
		prot: func(id string) bool { _, ok := cat.ProtectedApp(id); return ok },
	}
	fail := func(r *refusal) (*held, *refusal, error) {
		h.close()
		return nil, r, nil
	}
	if _, _, lerr := d.Lstat(name); lerr != nil {
		if errors.Is(lerr, os.ErrNotExist) {
			return fail(&refusal{ReasonChanged, "the plist is gone"})
		}
		return fail(&refusal{ReasonStateUnknown, "the plist cannot be looked at"})
	}
	row, it, err := readRow(ctx, h)
	if err != nil {
		h.close()
		return nil, nil, err
	}
	h.row, h.item = row, it
	switch {
	case it.Link:
		return fail(&refusal{ReasonLink, "the plist is a link now"})
	case !it.Parsed || it.Keys.Label == "":
		return fail(&refusal{ReasonStateUnknown, "the plist cannot be read or parsed now"})
	case !apps.SameIdentity(it.Identity, old.Identity):
		return fail(&refusal{ReasonChanged, "the plist is not the file the list saw"})
	case it.Keys.Label != old.Label:
		return fail(&refusal{ReasonChanged, "the Label of the plist is not the one the list saw"})
	case row.WhyNot != "":
		return fail(&refusal{row.WhyNot, "locked now: " + row.WhyNot})
	}
	if what := differs(old, row); what != "" {
		return fail(&refusal{ReasonChanged, what + " is not what the list saw"})
	}
	return h, nil, nil
}

// differs names the first fact that a fresh read gives differently from the
// snapshot's row, or "". What changes by itself, the pid, is not compared.
func differs(old, now Row) string {
	switch {
	case old.Kind != now.Kind || old.Scope != now.Scope || old.Domain != now.Domain:
		return "the kind of the item"
	case old.Label != now.Label:
		return "the label"
	case old.Plist != now.Plist:
		return "the plist's place"
	case old.App != now.App || old.Match != now.Match || !sameList(old.Apps, now.Apps):
		return "the app it belongs to"
	case old.Program != now.Program || old.Script != now.Script || old.ProgramHidden != now.ProgramHidden:
		return "the program it runs"
	case old.ProgramState != now.ProgramState || old.GoneApp != now.GoneApp:
		// A program that was missing and is there again, or the other way round,
		// is not what the list saw: a disk that was unplugged may be back.
		return "whether its program is there"
	case old.Broken != now.Broken:
		return "whether it is broken"
	case old.Enabled != now.Enabled:
		return "whether it is switched on"
	case old.Loaded != now.Loaded || old.LoadedFrom != now.LoadedFrom:
		return "whether launchd has it loaded"
	}
	return ""
}

func sameList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// plistUnchanged reads the plist of h once more, right before an act that
// follows a change of state, and says why not when it is not the file the list
// saw with the Label the list saw.
func (h *held) plistUnchanged(old Row) string {
	id, _, err := h.dir.Lstat(h.name)
	if err != nil {
		return "the plist is gone"
	}
	if !apps.SameIdentity(id, old.Identity) {
		return "the plist is not the file the list saw"
	}
	it := readPlistItem(h.dir, h.folder, h.name, h.source, nil)
	switch {
	case it.Link:
		return "the plist is a link now"
	case !it.Parsed:
		return "the plist cannot be read now"
	case !apps.SameIdentity(it.Identity, old.Identity):
		return "the plist is not the file the list saw"
	case it.Keys.Label != old.Label:
		return "the Label of the plist is not the one the list saw"
	}
	return ""
}

// plistStill is plistUnchanged and one more look: the folder is opened again
// from its written place with no link in any component, and must be the folder
// already held, with the plist in it as the list saw it. It says why not, or "".
func (h *held) plistStill(old Row) string {
	if why := h.plistUnchanged(old); why != "" {
		return why
	}
	d, missing, err := openBelow(h.folder)
	if missing || err != nil {
		return "the folder of the plist cannot be opened again"
	}
	defer d.Close()
	was, err1 := h.dir.Identity()
	now, err2 := d.Identity()
	if err1 != nil || err2 != nil || was.Dev != now.Dev || was.Ino != now.Ino {
		return "the folder of the plist is not the one that was checked"
	}
	if id, _, err := d.Lstat(h.name); err != nil || !apps.SameIdentity(id, old.Identity) {
		return "the plist is not the file the list saw"
	}
	return ""
}
