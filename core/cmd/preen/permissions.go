package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iRavenIO/preen/core/engine"
	"github.com/iRavenIO/preen/core/perms"
	"github.com/iRavenIO/preen/core/records"
)

func init() {
	commands = append(commands, func(a *app) *cobra.Command { return a.newPermissionsCmd() })
}

// preen permissions: which app holds which
// permission, read from the privacy databases and the lists of macOS, and the
// reset of one app's permissions that stays installed. Reading changes nothing.
// What cannot be read is unknown, never none. Nothing here prints more of a
// privacy database than a service, a bundle id (a program path is cut to its
// file name) and a state.

// jsonPermSource says what became of one source.
type jsonPermSource struct {
	Name        string `json:"name"`
	State       string `json:"state"`
	Reason      string `json:"reason,omitempty"`
	Detail      string `json:"detail,omitempty"`
	Version     int64  `json:"version,omitempty"`
	Place       string `json:"place,omitempty"`
	MayBeBehind bool   `json:"may_be_behind,omitempty"`
	Note        string `json:"note,omitempty"`
}

// jsonPermRow is one permission or setting of one client.
type jsonPermRow struct {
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
	App        string `json:"app,omitempty"`
	AppID      string `json:"app_id,omitempty"`
	Match      string `json:"match,omitempty"`
	Why        string `json:"why,omitempty"`
	Remove     string `json:"remove"`
	Pane       string `json:"pane,omitempty"`
	Detail     string `json:"detail,omitempty"`
	ServiceKey string `json:"service_key,omitempty"`
	Tool       string `json:"tool,omitempty"`
	DB         string `json:"db,omitempty"`
	ReadBy     string `json:"read_by,omitempty"`
	RemoveWhy  string `json:"remove_why,omitempty"`
	// Bucket is leftover or command-line-tool for a row of those groups.
	Bucket string `json:"bucket,omitempty"`
}

type jsonPermissions struct {
	Taken                string           `json:"taken"`
	Sources              []jsonPermSource `json:"sources"`
	FullDiskAccessNeeded bool             `json:"full_disk_access_needed"`
	Rows                 []jsonPermRow    `json:"rows"`
	Notes                []string         `json:"notes"`
	// LeftoversReason is set when the group of leftover permissions is held
	// back (index-incomplete).
	LeftoversReason string `json:"leftovers_reason,omitempty"`
}

func permRowOf(r perms.Row) jsonPermRow {
	client := r.Shown
	if r.ClientKind == perms.KindPath {
		client = filepath.Base(r.Shown)
	}
	return jsonPermRow{Source: r.Source, Service: r.Service, Plain: r.Plain, Group: r.Group, Role: r.Role, Target: r.TargetShown,
		State: r.State, Client: client, ClientKind: r.ClientKind, Section: r.Section, App: r.App, AppID: r.AppID, Match: r.Match,
		Why: r.Why, Remove: r.Remove, Pane: r.Pane, Detail: r.Detail, ServiceKey: r.Grant().ServiceKey, Tool: r.Tool,
		DB: r.DB, ReadBy: r.ReadBy, RemoveWhy: r.RemoveWhy, Bucket: r.Bucket}
}

// permFilter picks the rows of --app and --service.
type permFilter struct{ app, service string }

func (f permFilter) rows(snap *perms.Snapshot) []perms.Row {
	var out []perms.Row
	for _, r := range snap.Rows {
		if f.app != "" && !rowIsOfApp(r, f.app) {
			continue
		}
		if f.service != "" && !rowIsOfService(r, f.service) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// rowIsOfApp says whether the row's app, or the id of an app that is gone, is
// the one named by its name, bundle id or folder, whole and without regard to case.
func rowIsOfApp(r perms.Row, name string) bool {
	for _, c := range []string{r.App, r.AppID, r.AppPath, r.Client} {
		if c != "" && strings.EqualFold(c, name) {
			return true
		}
	}
	return false
}

// rowIsOfService says whether the row's service is the one named by its key,
// Apple's short name, its plain name or its group, whole and without regard to
// case.
func rowIsOfService(r perms.Row, name string) bool {
	short := strings.TrimPrefix(r.Service, perms.KeyPrefix)
	for _, c := range []string{r.Service, short, r.Plain, r.Group} {
		if c != "" && strings.EqualFold(c, name) {
			return true
		}
	}
	return false
}

func permStateText(s string) string {
	switch s {
	case perms.StateHasSettings:
		return "has settings"
	case "":
		return "unknown"
	}
	return s
}

// permRemoveText says in words how a row is removed.
func permRemoveText(r perms.Row) string {
	switch r.Remove {
	case perms.RemoveTccutil:
		return "Preen can reset it"
	case perms.RemoveWithApp:
		return "stopped and removed with the app"
	case perms.RemoveNeedsAdmin:
		return "needs an administrator"
	case perms.RemoveSettings:
		pane := r.Pane
		if pane == "" {
			pane = perms.PanePrivacy
		}
		return "only in System Settings (" + pane + ")"
	}
	return "not removed by Preen"
}

// clientText is the client of a row for a person: the bundle id, or "a program"
// with its file name.
func clientText(r perms.Row) string {
	if r.ClientKind == perms.KindPath {
		return "a program, " + visible(filepath.Base(r.Shown))
	}
	return visible(r.Shown)
}

func (a *app) newPermissionsCmd() *cobra.Command {
	var (
		asJSON, byService, leftovers bool
		appName, service             string
	)
	cmd := &cobra.Command{
		Use:   "permissions",
		Short: "Show which app holds which permission",
		Long: "Show the permissions and settings that apps hold, read from the privacy databases and the lists of macOS.\n" +
			"Nothing is changed. What cannot be read is shown as unknown, never as none: without Full Disk Access\n" +
			"the privacy databases are unknown.\n\n" +
			"  preen permissions                 per app: each permission, its state and how it is removed\n" +
			"  preen permissions --by-service    per permission: which apps hold it\n" +
			"  --app NAME                        one app, by name, bundle id or folder\n" +
			"  --service NAME                    one permission, by its name (Camera, ScreenCapture, ...)\n" +
			"  --leftovers                       the grants of apps and tools that are no longer on this Mac, and the\n" +
			"                                    command line tools that hold grants (read only)\n" +
			"  --json                            one JSON object\n\n" +
			"  preen permissions reset NAME      reset the permissions of one app that stays installed (a dry run\n" +
			"                                    unless --apply)",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := a.engine()
			if err != nil {
				return err
			}
			snap, err := e.PermissionsSnapshot(a.context())
			if err != nil {
				return fmt.Errorf("cannot read the permissions: %w", err)
			}
			f := permFilter{app: appName, service: service}
			rows := f.rows(snap)
			if leftovers {
				rows = leftoverRows(rows)
			}
			if (appName != "" || service != "") && len(rows) == 0 {
				return usageErr("no permission matches%s; preen permissions lists them", filterText(f))
			}
			if asJSON {
				return writeJSON(a.stdout, permissionsJSON(snap, rows))
			}
			if leftovers {
				a.printLeftovers(snap, rows)
				return nil
			}
			a.printPermissions(snap, rows, byService, f)
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print one JSON object")
	cmd.Flags().BoolVar(&byService, "by-service", false, "list by permission instead of by app")
	cmd.Flags().BoolVar(&leftovers, "leftovers", false, "only the leftover permissions and the command line tools")
	cmd.Flags().StringVar(&appName, "app", "", "only this app, by name, bundle id or folder")
	cmd.Flags().StringVar(&service, "service", "", "only this permission, by name")
	cmd.AddCommand(a.newPermissionsResetCmd())
	return cmd
}

func filterText(f permFilter) string {
	var parts []string
	if f.app != "" {
		parts = append(parts, fmt.Sprintf(" --app %q", f.app))
	}
	if f.service != "" {
		parts = append(parts, fmt.Sprintf(" --service %q", f.service))
	}
	return strings.Join(parts, " and")
}

func permissionsJSON(snap *perms.Snapshot, rows []perms.Row) jsonPermissions {
	out := jsonPermissions{Taken: snap.Taken.UTC().Format("2006-01-02T15:04:05Z"), Sources: []jsonPermSource{}, Rows: []jsonPermRow{},
		Notes: append([]string{}, snap.Notes...), LeftoversReason: snap.LeftoversWhy}
	for _, s := range snap.Sources {
		out.Sources = append(out.Sources, jsonPermSource{Name: s.Name, State: s.State, Reason: s.Reason, Detail: s.Detail,
			Version: s.Version, Place: s.Place, MayBeBehind: s.MayBeBehind, Note: s.Note})
		if (s.Name == perms.SourcePersonTCC || s.Name == perms.SourceSystemTCC) && s.State != perms.StateOK && s.Reason == perms.ReasonNoAccess {
			out.FullDiskAccessNeeded = true
		}
	}
	for _, r := range rows {
		out.Rows = append(out.Rows, permRowOf(r))
	}
	return out
}

// leftoverRows keeps the rows of the leftover permissions and the command line tools.
func leftoverRows(rows []perms.Row) []perms.Row {
	var out []perms.Row
	for _, r := range rows {
		if r.Bucket == perms.BucketLeftover || r.Bucket == perms.BucketTool {
			out = append(out, r)
		}
	}
	return out
}

// printLeftovers lists the leftover permissions and the command line tools. It
// reads and prints only. A source that could not be read is named, so that a
// short list is never taken for "nothing found".
func (a *app) printLeftovers(snap *perms.Snapshot, rows []perms.Row) {
	w := a.stdout
	var left, tools []perms.Row
	for _, r := range rows {
		if r.Bucket == perms.BucketTool {
			tools = append(tools, r)
		} else {
			left = append(left, r)
		}
	}
	fmt.Fprintln(w, "Leftover permissions: grants of apps and tools that are no longer on this Mac")
	switch {
	case snap.LeftoversWhy == perms.WhyIndexIncomplete:
		fmt.Fprintln(w, "  Not shown: Preen could not list every installed app, so it cannot tell which apps are gone.")
	case len(left) == 0:
		fmt.Fprintln(w, "  None found in what Preen could read.")
	}
	for _, r := range left {
		who := clientText(r)
		fmt.Fprintf(w, "  %-32s %-13s %s (%s)\n", visible(r.Plain), permStateText(r.State), permRemoveText(r), who)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Command line tools: programs that hold grants and belong to no app")
	if len(tools) == 0 {
		fmt.Fprintln(w, "  None found in what Preen could read.")
	}
	for _, r := range tools {
		fmt.Fprintf(w, "  %-32s %-13s %s (%s)\n", visible(r.Plain), permStateText(r.State), permRemoveText(r), clientText(r))
	}
	var unread []string
	for _, s := range snap.Sources {
		if s.State != perms.StateOK && perms.FeedsLeftovers(s.Name) {
			unread = append(unread, fmt.Sprintf("  %s: unknown (%s)", s.Name, visible(s.Detail)))
		}
	}
	if len(unread) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Not read in full, so these lists may be short")
		for _, l := range unread {
			fmt.Fprintln(w, l)
		}
	}
}

// printPermissions lists the rows by app, or by permission.
func (a *app) printPermissions(snap *perms.Snapshot, rows []perms.Row, byService bool, f permFilter) {
	w := a.stdout
	filtered := f.app != "" || f.service != ""
	if byService {
		a.printByService(w, rows)
	} else {
		a.printByApp(w, rows)
	}
	if len(rows) == 0 && !filtered {
		fmt.Fprintln(w, "No permission was found.")
	}
	var unread []string
	for _, s := range snap.Sources {
		if s.State != perms.StateOK {
			unread = append(unread, fmt.Sprintf("  %s: unknown (%s)", s.Name, visible(s.Detail)))
		} else if s.MayBeBehind {
			unread = append(unread, fmt.Sprintf("  %s: may be a few minutes behind", s.Name))
		}
	}
	if len(unread) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Not read in full")
		for _, l := range unread {
			fmt.Fprintln(w, l)
		}
	}
	if len(snap.Notes) > 0 && !filtered {
		fmt.Fprintln(w)
		for _, n := range snap.Notes {
			fmt.Fprintln(w, visible(n))
		}
	}
}

// sectionRows splits rows into those tied to an installed app, those of apps
// that are gone, and those tied to no app.
func sectionRows(rows []perms.Row) (apps map[string][]perms.Row, order []string, gone, untied []perms.Row) {
	apps = map[string][]perms.Row{}
	for _, r := range rows {
		switch r.Section {
		case perms.SectionGone:
			gone = append(gone, r)
		case perms.SectionUntie:
			untied = append(untied, r)
		default:
			k := r.AppKey
			if _, ok := apps[k]; !ok {
				order = append(order, k)
			}
			apps[k] = append(apps[k], r)
		}
	}
	return apps, order, gone, untied
}

func (a *app) printByApp(w io.Writer, rows []perms.Row) {
	apps, order, gone, untied := sectionRows(rows)
	first := true
	head := func(s string) {
		if !first {
			fmt.Fprintln(w)
		}
		first = false
		fmt.Fprintln(w, visible(s))
	}
	for _, k := range order {
		rs := apps[k]
		head(fmt.Sprintf("%s (%s)", visible(rs[0].App), visible(rs[0].AppID)))
		for _, r := range rs {
			a.printRow(w, r, false, "  ")
		}
	}
	if len(gone) > 0 {
		head("Apps no longer installed")
		byID := map[string][]perms.Row{}
		var ids []string
		for _, r := range gone {
			if _, ok := byID[r.AppID]; !ok {
				ids = append(ids, r.AppID)
			}
			byID[r.AppID] = append(byID[r.AppID], r)
		}
		for _, id := range ids {
			fmt.Fprintf(w, "  %s\n", visible(id))
			for _, r := range byID[id] {
				a.printRow(w, r, false, "    ")
			}
		}
	}
	if len(untied) > 0 {
		head("Not tied to an app")
		for _, r := range untied {
			a.printRow(w, r, true, "  ")
		}
	}
}

// printRow prints one row, indented under its app. For a row that is not tied
// to an app the client is named.
func (a *app) printRow(w io.Writer, r perms.Row, withClient bool, indent string) {
	plain := visible(r.Plain)
	switch r.Role {
	case perms.RoleControls:
		plain += " (controls " + visible(r.TargetShown) + ")"
	case perms.RoleControlledBy:
		plain += " (can be controlled by " + visible(r.TargetShown) + ")"
	}
	line := fmt.Sprintf("%s%-32s %-13s %s", indent, plain, permStateText(r.State), permRemoveText(r))
	if r.ClientKind == perms.KindPath {
		line = fmt.Sprintf("%s%-32s %-13s %s (%s)", indent, plain, permStateText(r.State), permRemoveText(r), clientText(r))
	} else if withClient {
		line += " (" + clientText(r) + ")"
	}
	fmt.Fprintln(w, line)
}

// printByService lists, per permission, the apps that hold it.
func (a *app) printByService(w io.Writer, rows []perms.Row) {
	groups := map[string][]perms.Row{}
	var names []string
	for _, r := range rows {
		if _, ok := groups[r.Group]; !ok {
			names = append(names, r.Group)
		}
		groups[r.Group] = append(groups[r.Group], r)
	}
	sort.Strings(names)
	for i, g := range names {
		if i > 0 {
			fmt.Fprintln(w)
		}
		rs := groups[g]
		apps := map[string]bool{}
		for _, r := range rs {
			apps[r.AppKey+"\x00"+r.AppID+"\x00"+r.Client] = true
		}
		fmt.Fprintf(w, "%s: %s\n", visible(g), plural(len(apps), "app"))
		for _, r := range rs {
			who := visible(r.App)
			switch r.Section {
			case perms.SectionGone:
				who = visible(r.AppID) + " (no longer installed)"
			case perms.SectionUntie:
				who = clientText(r) + " (not tied to an app)"
			}
			label := who
			if r.Plain != g {
				label += "  " + visible(r.Plain)
			}
			fmt.Fprintf(w, "  %-44s %s\n", label, permStateText(r.State))
		}
	}
}

// jsonPermReset is what `preen permissions reset --json` prints.
type jsonPermReset struct {
	App    string          `json:"app"`
	DryRun bool            `json:"dry_run"`
	State  string          `json:"state"`
	Reason string          `json:"reason,omitempty"`
	Detail string          `json:"detail,omitempty"`
	Items  []jsonResetItem `json:"items"`
	// Left are the permissions of the app that only System Settings can remove.
	Left []jsonLeft `json:"left"`
}

type jsonResetItem struct {
	Service  string `json:"service"`
	Plain    string `json:"plain"`
	State    string `json:"state"`
	Reason   string `json:"reason,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Command  string `json:"command,omitempty"`
	Verified string `json:"verified,omitempty"`
	Pane     string `json:"pane,omitempty"`
}

func (a *app) newPermissionsResetCmd() *cobra.Command {
	var (
		apply, yes, asJSON bool
		services           []string
	)
	cmd := &cobra.Command{
		Use:   "reset NAME",
		Short: "Reset the permissions of one app that stays installed",
		Long: "Reset the permissions of one app, by its name, bundle id or folder, with tccutil, which asks macOS to forget\n" +
			"what the app was allowed. The app asks again the next time it needs them, and may not work fully until you\n" +
			"allow them again. Nothing is deleted. The app need not be quit.\n\n" +
			"Without --apply this is a dry run that prints each tccutil line and changes nothing. With --apply a yes is\n" +
			"asked at a terminal; --yes stands for it. One app at a time. --service limits it to some of its permissions.\n" +
			"It is never done as root, and a permission only System Settings can remove is listed, not reset.",
		Args: exactlyOne,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.permissionsReset(args[0], services, apply, yes, asJSON)
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "reset for real, after a yes (without it nothing is changed)")
	cmd.Flags().BoolVar(&yes, "yes", false, "stand for the yes that --apply asks on the terminal")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print one JSON object")
	cmd.Flags().StringArrayVar(&services, "service", nil, "only this permission, by name (repeatable)")
	return cmd
}

// resetTargets finds the one app a reset is for and the services of it that
// Preen may reset. It returns the app's key and name, the keys of the services,
// their plain names by key, and the rows that stay for System Settings.
func resetTargets(snap *perms.Snapshot, name string, only []string) (key, appName string, svcs []string, plain map[string]string, left []jsonLeft, err error) {
	var cands []perms.AppRef
	for _, ap := range snap.Apps {
		for _, c := range []string{ap.Name, ap.ID, ap.Path} {
			if c != "" && strings.EqualFold(c, name) {
				cands = append(cands, ap)
				break
			}
		}
	}
	switch len(cands) {
	case 0:
		return "", "", nil, nil, nil, usageErr("no installed app with a permission is named %q (name, bundle id or folder); preen permissions lists them", name)
	case 1:
	default:
		var b strings.Builder
		fmt.Fprintf(&b, "%q fits %d apps, so nothing is selected; name one by its folder:", name, len(cands))
		for _, c := range cands {
			fmt.Fprintf(&b, "\n  %s (%s) at %s", visible(c.Name), visible(c.ID), visible(c.Path))
		}
		return "", "", nil, nil, nil, usageLines(b.String())
	}
	ap := cands[0]
	plain = map[string]string{}
	seen := map[string]bool{}
	leftSeen := map[string]bool{}
	for _, r := range snap.Rows {
		if r.AppKey != ap.Key {
			continue
		}
		if len(only) > 0 {
			hit := false
			for _, o := range only {
				hit = hit || rowIsOfService(r, o)
			}
			if !hit {
				continue
			}
		}
		if r.Remove == perms.RemoveTccutil && r.Role != perms.RoleControlledBy {
			if !seen[r.Service] {
				seen[r.Service] = true
				svcs = append(svcs, r.Service)
				plain[r.Service] = r.Plain
			}
			continue
		}
		if r.Remove == perms.RemoveWithApp {
			continue
		}
		if k := r.Plain + "\x00" + r.Pane; !leftSeen[k] {
			leftSeen[k] = true
			left = append(left, jsonLeft{Plain: r.Plain, Pane: r.Pane})
		}
	}
	return ap.Key, ap.Name, svcs, plain, left, nil
}

func (a *app) permissionsReset(name string, only []string, apply, yes, asJSON bool) error {
	switch {
	case strings.TrimSpace(name) == "":
		return usageErr("NAME is empty; give the name of an app, see preen permissions for the list")
	case a.isRoot():
		fmt.Fprintln(a.stderr, "preen: a reset is made as yourself, never as root; run preen as yourself; nothing was run")
		return &exitCode{exitUsage, nil}
	case yes && !apply:
		return usageErr("--yes goes with --apply; without --apply this is a dry run and asks nothing")
	case apply && !yes && !a.isTerminal(a.stdin):
		return usageErr("a reset asks for a yes, and stdin is not a terminal; add --yes to say it in advance; nothing was run")
	}
	e, err := a.engine()
	if err != nil {
		return err
	}
	ctx := a.context()
	snap, err := e.PermissionsSnapshot(ctx)
	if err != nil {
		return fmt.Errorf("cannot read the permissions: %w", err)
	}
	key, appName, svcs, plain, left, err := resetTargets(snap, name, only)
	if err != nil {
		return err
	}
	out := jsonPermReset{App: appName, DryRun: true, Items: []jsonResetItem{}, Left: left}
	if out.Left == nil {
		out.Left = []jsonLeft{}
	}
	if len(svcs) == 0 {
		out.State = "nothing"
		out.Detail = "nothing of it that Preen can reset"
		return a.finishReset(out, asJSON, apply)
	}
	// The dry run is made on the same list: it is what a yes is asked about.
	dry, err := e.PermissionsReset(ctx, snap.ID, key, svcs, true)
	if err := permissionsError(err, dry); err != nil {
		return err
	}
	out.State, out.Reason, out.Detail = dry.State, dry.Reason, dry.Detail
	out.Items = resetItemsOf(dry, plain)
	if !apply || dry.State != perms.ResetDone {
		return a.finishReset(out, asJSON, apply)
	}
	var would []string
	for _, it := range out.Items {
		if it.Command != "" {
			would = append(would, visible(it.Plain))
		}
	}
	if len(would) == 0 {
		return a.finishReset(out, asJSON, apply)
	}
	if !yes {
		fmt.Fprintf(a.stderr, "Reset %s of %s? It will ask again the next time it needs them, and may not work fully until you allow them again. [y/N] ",
			strings.Join(would, ", "), visible(appName))
		line, _ := a.answer()
		fmt.Fprintln(a.stderr)
		if got := strings.ToLower(strings.TrimSpace(line)); got != "y" && got != "yes" {
			a.declined(asJSON, "Nothing was reset.")
			return &exitCode{exitDeclined, nil}
		}
	}
	res, err := e.PermissionsReset(ctx, snap.ID, key, svcs, false)
	if err := permissionsError(err, res); err != nil {
		return err
	}
	out.DryRun = false
	out.State, out.Reason, out.Detail = res.State, res.Reason, res.Detail
	out.Items = resetItemsOf(res, plain)
	return a.finishReset(out, asJSON, apply)
}

// permissionsError turns an error of the engine into the error the command ends
// with. A log failure that comes with a result is not one: the outcome is printed.
func permissionsError(err error, res perms.ResetResult) error {
	switch {
	case err == nil, errors.Is(err, perms.ErrLog) && res.State != "":
		return nil
	case errors.Is(err, engine.ErrUnknownPermissions), errors.Is(err, engine.ErrUnknownApp):
		return fmt.Errorf("the list of permissions is out of date, nothing was reset: %w", err)
	}
	return err
}

func resetItemsOf(res perms.ResetResult, plain map[string]string) []jsonResetItem {
	items := []jsonResetItem{}
	for _, it := range res.Items {
		p := plain[it.Key]
		if p == "" {
			p = it.Service
		}
		if p == "" {
			p = it.Key
		}
		state := it.State
		switch {
		case res.DryRun && it.State == perms.ResetDone:
			state = "would-reset"
		case it.State == perms.ResetDone && it.Verified == records.VerifiedGone:
			state = "gone"
		case it.State == perms.ResetDone:
			state = "unknown"
		case it.Reason == perms.ReasonResetLeft || it.Verified == records.VerifiedStillThere:
			state = "still-there"
		}
		items = append(items, jsonResetItem{Service: it.Service, Plain: p, State: state, Reason: it.Reason, Detail: it.Detail,
			Command: it.Would, Verified: it.Verified, Pane: it.Pane})
	}
	return items
}

func (a *app) finishReset(out jsonPermReset, asJSON, apply bool) error {
	failed := 0
	for _, it := range out.Items {
		if it.State == "failed" || it.State == "still-there" {
			failed++
		}
	}
	if asJSON {
		if err := writeJSON(a.stdout, out); err != nil {
			return err
		}
	} else {
		a.printReset(out, apply)
	}
	refused := out.State == perms.ResetRefused
	for _, it := range out.Items {
		refused = refused || it.State == perms.ResetRefused
	}
	if apply && (failed > 0 || refused) {
		return &exitCode{exitFailed, nil}
	}
	return nil
}

func (a *app) printReset(o jsonPermReset, apply bool) {
	w := a.stdout
	name := visible(o.App)
	if apply && !o.DryRun {
		fmt.Fprintf(w, "Applying: the permissions of %s are reset.\n\n", name)
	} else if apply {
		fmt.Fprintf(w, "Nothing was reset for %s.\n\n", name)
	} else {
		fmt.Fprintf(w, "Dry run: nothing is reset. Add --apply to reset the permissions of %s.\n\n", name)
	}
	if o.State == "nothing" || (len(o.Items) == 0 && o.State != perms.ResetRefused) {
		fmt.Fprintf(w, "%s has nothing that Preen can reset.\n", name)
	}
	if o.State == perms.ResetRefused {
		fmt.Fprintf(w, "Not reset (%s): %s\n", visible(o.Reason), visible(o.Detail))
	}
	for _, it := range o.Items {
		switch it.State {
		case "would-reset":
			fmt.Fprintf(w, "  %-28s would reset: %s\n", visible(it.Plain), visible(it.Command))
		case "gone":
			fmt.Fprintf(w, "  %-28s reset and checked\n", visible(it.Plain))
		case "unknown":
			fmt.Fprintf(w, "  %-28s reset; Preen could not check it\n", visible(it.Plain))
		case "still-there":
			fmt.Fprintf(w, "  %-28s still listed; reset it in System Settings (%s)\n", visible(it.Plain), visible(it.Pane))
		case "failed":
			fmt.Fprintf(w, "  %-28s not reset: %s\n", visible(it.Plain), visible(firstNonEmpty(it.Detail, it.Reason)))
		default:
			fmt.Fprintf(w, "  %-28s not reset (%s): %s\n", visible(it.Plain), visible(it.Reason), visible(it.Detail))
		}
	}
	if len(o.Left) > 0 {
		var left []string
		for _, l := range o.Left {
			left = append(left, visible(l.Plain))
		}
		fmt.Fprintf(w, "\nLeft for you in System Settings: %s\n", strings.Join(left, ", "))
	}
	if o.DryRun && !apply {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Dry run: nothing was reset.")
	}
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}
