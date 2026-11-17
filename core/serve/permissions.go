package serve

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gitlab.com/koushamad/preen/core/engine"
	"gitlab.com/koushamad/preen/core/perms"
)

// The permissions of every app (uninstall design 5 and 6.8). A snapshot lists
// what each privacy database, list and startup item says; a row of it is named
// by the snapshot and its app key and service when a reset is asked for. The
// bodies hold service names, bundle ids, states and pane keys. Nothing of a
// privacy database beyond that is read into them (no signature, no reason code,
// no process id), and a program path is cut to its file name. The engine never
// sends a URL: the pane keys are words, and the window maps them to its own.

// permissionsEngine is the part of *engine.Engine that the permissions need.
type permissionsEngine interface {
	PermissionsSnapshot(ctx context.Context) (*perms.Snapshot, error)
	PermissionsReset(ctx context.Context, snapshotID, appKey string, services []string, dryRun bool) (perms.ResetResult, error)
}

// sourceBody says what became of one source: ok, or unknown with the reason.
type sourceBody struct {
	Name    string `json:"name"`
	State   string `json:"state"`
	Reason  string `json:"reason,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Version int64  `json:"version,omitempty"`
	// Place says where the person's privacy database was read: legacy or
	// container. Only that source has one.
	Place       string `json:"place,omitempty"`
	MayBeBehind bool   `json:"may_be_behind,omitempty"`
	Skipped     int    `json:"skipped,omitempty"`
	Note        string `json:"note,omitempty"`
}

// permAppBody is an installed app some row is tied to.
type permAppBody struct {
	Key  string `json:"app_key"`
	Name string `json:"name"`
	ID   string `json:"id,omitempty"`
	Path string `json:"path,omitempty"`
}

// permRowBody is one permission or setting of one client. Client is the bundle
// id the source named (a program path is cut to its file name). Section says
// where the row is listed: app (tied to an installed app), gone (an app that is
// no longer installed) or untied, with Why in a fixed word. Remove says how it
// is removed: tccutil, with-app, settings (only in System Settings, see Pane),
// needs-admin or none.
type permRowBody struct {
	ID         string `json:"id"`
	Source     string `json:"source"`
	Service    string `json:"service"`
	Plain      string `json:"plain"`
	Group      string `json:"group"`
	Role       string `json:"role,omitempty"`
	Target     string `json:"target,omitempty"`
	State      string `json:"state"`
	Client     string `json:"client"`
	ClientKind string `json:"client_kind"`
	Section    string `json:"section"`
	AppKey     string `json:"app_key,omitempty"`
	App        string `json:"app,omitempty"`
	AppID      string `json:"app_id,omitempty"`
	Match      string `json:"match,omitempty"`
	Why        string `json:"why,omitempty"`
	Changed    string `json:"changed,omitempty"`
	Remove     string `json:"remove"`
	Pane       string `json:"pane,omitempty"`
	Detail     string `json:"detail,omitempty"`
	// The fields of part 8, design 4.1. ServiceKey is Apple's short name when
	// the service is on Apple's tccutil list. Tool is, for a path client,
	// present, missing or unknown. DB says which database or list gave the row
	// and ReadBy who read it. RemoveWhy says in a fixed word why a row has no
	// removal.
	ServiceKey string `json:"service_key,omitempty"`
	Tool       string `json:"tool,omitempty"`
	DB         string `json:"db,omitempty"`
	ReadBy     string `json:"read_by,omitempty"`
	RemoveWhy  string `json:"remove_why,omitempty"`
}

// serviceGroupBody is the data of the view by permission: one group, its
// services and the rows of it, in the order of the list.
type serviceGroupBody struct {
	Group    string   `json:"group"`
	Services []string `json:"services"`
	Rows     []string `json:"rows"`
}

type permissionsEvent struct {
	Type      string        `json:"type"`
	RequestID string        `json:"request_id"`
	Snapshot  string        `json:"snapshot"`
	Taken     string        `json:"taken"`
	Sources   []sourceBody  `json:"sources"`
	Apps      []permAppBody `json:"apps"`
	Rows      []permRowBody `json:"rows"`
	// ByService lists the rows by permission, Gone the rows of apps that are no
	// longer installed and Untied the rows tied to no app, each by row id.
	ByService []serviceGroupBody `json:"by_service"`
	Gone      []string           `json:"gone"`
	Untied    []string           `json:"untied"`
	// Leftovers lists the rows of grants whose app or tool is no longer on this
	// Mac, and CommandLineTools the rows of programs that are there but belong
	// to no app, each by row id. LeftoversReason is set when the group is held
	// back (index-incomplete). LeftoversUnknown names the privacy sources that
	// could not be read: the group is then not the whole list.
	Leftovers        []string `json:"leftovers"`
	CommandLineTools []string `json:"tools"`
	LeftoversReason  string   `json:"leftovers_reason,omitempty"`
	LeftoversUnknown []string `json:"leftovers_unknown,omitempty"`
	// FullDiskAccessNeeded is set when a privacy database could not be read for
	// want of Full Disk Access: those permissions are unknown, never none.
	FullDiskAccessNeeded bool     `json:"full_disk_access_needed"`
	IndexIncomplete      []string `json:"index_incomplete,omitempty"`
	Notes                []string `json:"notes"`
}

func permRowOf(r perms.Row) permRowBody {
	client := r.Shown
	if r.ClientKind == perms.KindPath {
		// A program path of a privacy database is shown by its file name only.
		client = filepath.Base(r.Shown)
	}
	b := permRowBody{ID: r.ID, Source: r.Source, Service: r.Service, Plain: r.Plain, Group: r.Group, Role: r.Role,
		Target: shownTarget(r.TargetShown), State: r.State, Client: client, ClientKind: r.ClientKind, Section: r.Section,
		AppKey: r.AppKey, App: r.App, AppID: r.AppID, Match: r.Match, Why: r.Why, Remove: r.Remove, Pane: r.Pane, Detail: r.Detail,
		ServiceKey: r.Grant().ServiceKey, Tool: r.Tool, DB: r.DB, ReadBy: r.ReadBy, RemoveWhy: r.RemoveWhy}
	if !r.Changed.IsZero() {
		b.Changed = r.Changed.UTC().Format(time.RFC3339)
	}
	return b
}

// permissionsOf turns a snapshot into its event.
func permissionsOf(id string, snap *perms.Snapshot) permissionsEvent {
	ev := permissionsEvent{Type: "permissions", RequestID: id, Snapshot: snap.ID, Taken: snap.Taken.UTC().Format(time.RFC3339),
		Sources: []sourceBody{}, Apps: []permAppBody{}, Rows: []permRowBody{}, ByService: []serviceGroupBody{},
		Gone: []string{}, Untied: []string{}, Leftovers: []string{}, CommandLineTools: []string{},
		LeftoversReason: snap.LeftoversWhy, IndexIncomplete: snap.IndexIncomplete, Notes: append([]string{}, snap.Notes...)}
	for _, src := range snap.Sources {
		ev.Sources = append(ev.Sources, sourceBody{Name: src.Name, State: src.State, Reason: src.Reason, Detail: src.Detail,
			Version: src.Version, Place: src.Place, MayBeBehind: src.MayBeBehind, Skipped: src.Skipped, Note: src.Note})
		if (src.Name == perms.SourcePersonTCC || src.Name == perms.SourceSystemTCC) && src.State != perms.StateOK && src.Reason == perms.ReasonNoAccess {
			ev.FullDiskAccessNeeded = true
		}
		if src.State != perms.StateOK && perms.FeedsLeftovers(src.Name) {
			ev.LeftoversUnknown = append(ev.LeftoversUnknown, src.Name)
		}
	}
	for _, a := range snap.Apps {
		ev.Apps = append(ev.Apps, permAppBody{Key: a.Key, Name: a.Name, ID: a.ID, Path: a.Path})
	}
	groups := map[string]*serviceGroupBody{}
	var order []string
	for _, r := range snap.Rows {
		ev.Rows = append(ev.Rows, permRowOf(r))
		switch r.Bucket {
		case perms.BucketLeftover:
			ev.Leftovers = append(ev.Leftovers, r.ID)
		case perms.BucketTool:
			ev.CommandLineTools = append(ev.CommandLineTools, r.ID)
		}
		switch r.Section {
		case perms.SectionGone:
			ev.Gone = append(ev.Gone, r.ID)
		case perms.SectionUntie:
			ev.Untied = append(ev.Untied, r.ID)
		}
		g := groups[r.Group]
		if g == nil {
			g = &serviceGroupBody{Group: r.Group, Services: []string{}, Rows: []string{}}
			groups[r.Group] = g
			order = append(order, r.Group)
		}
		g.Rows = append(g.Rows, r.ID)
		have := false
		for _, s := range g.Services {
			have = have || s == r.Service
		}
		if !have {
			g.Services = append(g.Services, r.Service)
		}
	}
	sort.Strings(order)
	for _, name := range order {
		ev.ByService = append(ev.ByService, *groups[name])
	}
	return ev
}

// permissionsSnapshot answers with one reading of every permission and setting.
func (s *server) permissionsSnapshot(req request) {
	id := req.RequestID
	pe, ok := s.eng.(permissionsEngine)
	if !ok {
		s.sendError(id, codeBadRequest, "this engine cannot read permissions")
		return
	}
	ctx, ok := s.start(id, "permissions")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		snap, err := pe.PermissionsSnapshot(ctx)
		stopped := ctx.Err() != nil
		s.finish(id)
		switch {
		case err != nil && (stopped || errors.Is(err, context.Canceled)):
			s.sendError(id, codeCancelled, "the request was cancelled")
			return
		case err != nil:
			s.sendError(id, codePermissionsFail, err.Error())
			return
		}
		s.send(permissionsOf(id, snap))
	}()
}

// resetItemBody is what became of one permission of one reset.
type resetItemBody struct {
	Key      string `json:"key"`
	Service  string `json:"service,omitempty"`
	BundleID string `json:"bundle_id,omitempty"`
	State    string `json:"state"`
	Reason   string `json:"reason,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Would    string `json:"would,omitempty"`
	Ran      bool   `json:"ran"`
	// Exit is the exit status of tccutil, only when it was run.
	Exit     *int   `json:"exit,omitempty"`
	Verified string `json:"verified,omitempty"`
	Pane     string `json:"pane,omitempty"`
}

// permissionsResetDoneEvent ends a reset. State is done, failed or refused. A
// refusal that is an answer (for example the app runs as root) is reported
// here; a list or an app that does not exist is an error event.
type permissionsResetDoneEvent struct {
	Type      string          `json:"type"`
	RequestID string          `json:"request_id"`
	State     string          `json:"state"`
	Reason    string          `json:"reason,omitempty"`
	Detail    string          `json:"detail,omitempty"`
	DryRun    bool            `json:"dry_run"`
	App       string          `json:"app,omitempty"`
	AppKey    string          `json:"app_key,omitempty"`
	Items     []resetItemBody `json:"items"`
}

// permissionsReset resets the named permissions of one app of a snapshot, as
// the person, one app at a time. A request without dry_run is refused, so that
// a missing field never means a real reset.
func (s *server) permissionsReset(req request) {
	id := req.RequestID
	pe, ok := s.eng.(permissionsEngine)
	switch {
	case !ok:
		s.sendError(id, codeBadRequest, "this engine cannot reset permissions")
		return
	case req.DryRun == nil:
		s.sendError(id, codeBadRequest, "permissions_reset needs dry_run")
		return
	case req.Snapshot == "" || req.App == "":
		s.sendError(id, codeBadRequest, "permissions_reset needs a snapshot and an app")
		return
	case len(req.Services) == 0:
		s.sendError(id, codeBadRequest, "permissions_reset needs at least one service")
		return
	}
	dry := *req.DryRun
	ctx, ok := s.start(id, "permissions_reset")
	if !ok {
		return
	}
	go func() {
		defer s.wg.Done()
		res, err := pe.PermissionsReset(ctx, req.Snapshot, req.App, req.Services, dry)
		stopped := ctx.Err() != nil
		s.finish(id)
		switch {
		case errors.Is(err, engine.ErrUnknownPermissions):
			s.sendError(id, codeUnknownSnapshot, err.Error())
			return
		case errors.Is(err, engine.ErrUnknownApp):
			s.sendError(id, codeUnknownRow, err.Error())
			return
		case err != nil && !errors.Is(err, perms.ErrLog):
			if stopped || errors.Is(err, context.Canceled) {
				s.sendError(id, codeCancelled, "the request was cancelled before anything was run")
				return
			}
			s.sendError(id, codeResetFailed, err.Error())
			return
		}
		ev := permissionsResetDoneEvent{Type: "permissions_reset_done", RequestID: id, State: res.State, Reason: res.Reason,
			Detail: res.Detail, DryRun: res.DryRun, App: res.App, AppKey: res.AppKey, Items: []resetItemBody{}}
		for _, it := range res.Items {
			b := resetItemBody{Key: it.Key, Service: it.Service, BundleID: it.BundleID, State: it.State,
				Reason: it.Reason, Detail: it.Detail, Would: it.Would, Ran: it.Ran, Verified: it.Verified, Pane: it.Pane}
			if it.Ran {
				exit := it.Exit
				b.Exit = &exit
			}
			ev.Items = append(ev.Items, b)
		}
		s.send(ev)
	}()
}

// shownTarget cuts a target that is a path (an Automation row names the file
// of the app it controls) to its file name, as a program path is.
func shownTarget(t string) string {
	if strings.HasPrefix(t, "/") {
		return filepath.Base(t)
	}
	return t
}
