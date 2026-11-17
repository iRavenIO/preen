package engine

import (
	"context"
	"sort"

	"gitlab.com/koushamad/preen/core/perms"
)

// The grants join of part 8 design 5.4: what each startup item may do, from the
// privacy grants of its program and of its app. It is made from a startup list
// and a permissions snapshot taken in the same request, by exact equality only:
//
//   - "program" grants: the grant's client is a path equal to the row's program,
//     or, for an interpreter job, to the row's script (and not to the interpreter);
//   - "app" grants: the grant's client is a bundle id equal to the row's app id.
//
// Nothing is matched by a name, a prefix or a folder. A grant is shown and never
// changed from the Startup screen.

// GrantQuery is what the join needs of one startup row. ID is the caller's own
// name for the row and comes back as the key of the answer.
type GrantQuery struct {
	ID      string
	Program string
	Script  string
	App     string
}

// RowGrant is one grant of a row: where it came from (program or app), the plain
// name of the permission and its state (allowed, denied, limited, has-settings).
type RowGrant struct {
	From  string `json:"from"`
	Name  string `json:"name"`
	State string `json:"state"`
}

// The states of a row's grants.
const (
	GrantsOK      = "ok"
	GrantsUnknown = "unknown"
)

// RowGrants is the answer for one row. When the permissions source is unknown,
// State is GrantsUnknown, Reason says why in a fixed word and there are no
// grants: "no grants" is never said when the source could not be read.
type RowGrants struct {
	Grants []RowGrant
	State  string
	Reason string
}

// interpreters are the programs whose first absolute argument is the script they
// run (the list of package startup).
var interpreters = map[string]bool{
	"/bin/sh": true, "/bin/bash": true, "/bin/zsh": true, "/bin/dash": true,
	"/bin/ksh": true, "/bin/csh": true, "/bin/tcsh": true,
	"/usr/bin/python3": true, "/usr/bin/perl": true, "/usr/bin/ruby": true,
	"/usr/bin/osascript": true, "/usr/bin/env": true,
}

func isInterpreter(program string) bool { return interpreters[program] }

// grantOrder is the order the design shows first: Full Disk Access,
// Accessibility, Input Monitoring, Screen Recording, App Management, Developer
// Tools, Camera, Microphone. The services of the table follow, by plain name.
var grantOrder = []string{
	perms.KeyPrefix + "SystemPolicyAllFiles",
	perms.KeyPrefix + "Accessibility",
	perms.KeyPrefix + "ListenEvent",
	perms.KeyPrefix + "ScreenCapture",
	perms.KeyPrefix + "SystemPolicyAppBundles",
	perms.KeyPrefix + "DeveloperTool",
	perms.KeyPrefix + "Camera",
	perms.KeyPrefix + "Microphone",
}

func grantRank(service string) int {
	for i, s := range grantOrder {
		if s == service {
			return i
		}
	}
	return len(grantOrder)
}

// JoinGrants makes the join. snap may be nil when err says why the permissions
// could not be taken; every row then gets GrantsUnknown. A privacy database that
// is not readable (the person's or the system's) makes every row unknown, with
// that source's reason.
func JoinGrants(q []GrantQuery, snap *perms.Snapshot, err error) map[string]RowGrants {
	out := make(map[string]RowGrants, len(q))
	unknown := func(reason string) {
		for _, r := range q {
			out[r.ID] = RowGrants{State: GrantsUnknown, Reason: reason}
		}
	}
	if err != nil || snap == nil {
		unknown("permissions-unavailable")
		return out
	}
	// A source that is not in the snapshot is not read: it counts as unknown, never
	// as readable.
	have := map[string]bool{}
	for _, s := range snap.Sources {
		if s.Name != perms.SourcePersonTCC && s.Name != perms.SourceSystemTCC {
			continue
		}
		have[s.Name] = true
		if s.State != perms.StateOK {
			unknown(s.Reason)
			return out
		}
	}
	if !have[perms.SourcePersonTCC] || !have[perms.SourceSystemTCC] {
		unknown("not-read")
		return out
	}
	byPath := map[string][]perms.Row{}
	byBundle := map[string][]perms.Row{}
	for _, r := range snap.Rows {
		if r.DB != perms.DBPerson && r.DB != perms.DBSystem {
			continue
		}
		switch r.ClientKind {
		case perms.KindPath:
			byPath[r.Client] = append(byPath[r.Client], r)
		case perms.KindBundle:
			byBundle[r.Client] = append(byBundle[r.Client], r)
		}
	}
	for _, r := range q {
		var rows []perms.Row
		var from []string
		add := func(list []perms.Row, f string) {
			for _, g := range list {
				if g.Odd {
					continue
				}
				rows = append(rows, g)
				from = append(from, f)
			}
		}
		// For an interpreter job the program grants are those of the script, not of
		// the interpreter: a grant to /bin/bash is not a grant of every job that bash
		// runs. An interpreter with no known script gets no program grants.
		switch {
		case isInterpreter(r.Program):
			if r.Script != "" {
				add(byPath[r.Script], "program")
			}
		case r.Program != "":
			add(byPath[r.Program], "program")
		}
		if r.App != "" {
			add(byBundle[r.App], "app")
		}
		idx := make([]int, len(rows))
		for i := range idx {
			idx[i] = i
		}
		sort.SliceStable(idx, func(a, b int) bool {
			x, y := rows[idx[a]], rows[idx[b]]
			if rx, ry := grantRank(x.Service), grantRank(y.Service); rx != ry {
				return rx < ry
			}
			if x.Plain != y.Plain {
				return x.Plain < y.Plain
			}
			return from[idx[a]] < from[idx[b]]
		})
		g := RowGrants{State: GrantsOK, Grants: []RowGrant{}}
		for _, i := range idx {
			g.Grants = append(g.Grants, RowGrant{From: from[i], Name: rows[i].Plain, State: rows[i].State})
		}
		out[r.ID] = g
	}
	return out
}

// StartupGrants takes a permissions snapshot and joins it with the queries. It
// only reads.
func (e *Engine) StartupGrants(ctx context.Context, q []GrantQuery) map[string]RowGrants {
	snap, err := e.perms.Take(ctx)
	return JoinGrants(q, snap, err)
}

// AppKnown asks the person's own Launch Services, through the lookup the
// leftover rules use (the id, a leading part of it, or the id as a leading part
// of an installed id), whether an app of this id is installed for this account.
// An error means the answer cannot be trusted: the caller treats the id as
// possibly installed.
func (e *Engine) AppKnown(ctx context.Context, id string) (bool, error) {
	return e.installedFunc(ctx)(id)
}
