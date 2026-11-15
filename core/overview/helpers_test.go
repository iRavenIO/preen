package overview

import (
	"strconv"
	"time"

	"gitlab.com/koushamad/preen/core/catalogue"
	"gitlab.com/koushamad/preen/core/memory"
	"gitlab.com/koushamad/preen/core/scanner"
	"gitlab.com/koushamad/preen/core/startup"
)

var now = time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)

const mb = int64(1_000_000)

// item makes a storage item with the fields the split reads.
func item(module, group string, size int64, mod func(*scanner.Item)) scanner.Item {
	it := scanner.Item{ID: module + group + strconv.FormatInt(size, 10), Module: module, Group: group,
		Risk: catalogue.RiskSafe, Remove: catalogue.RemoveDelete, SizeOnDisk: size, Preselected: true}
	if mod != nil {
		mod(&it)
	}
	return it
}

var keyN int

// bundle makes an app bundle item. Its part items are made with part.
func bundle(name, id string, size int64, last time.Time, mod func(*scanner.Item)) scanner.Item {
	keyN++
	it := scanner.Item{ID: "b" + strconv.Itoa(keyN), Module: "applications", Group: scanner.GroupInstalledApps,
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash, SizeOnDisk: size, Part: catalogue.PartBundle,
		AppKey: "k" + strconv.Itoa(keyN), App: id, AppName: name, LastUsed: last, Unused: !last.IsZero() && last.Before(now.AddDate(0, -6, 0))}
	if mod != nil {
		mod(&it)
	}
	return it
}

func part(b scanner.Item, size int64, mod func(*scanner.Item)) scanner.Item {
	p := scanner.Item{ID: b.ID + "p" + strconv.FormatInt(size, 10), Module: "applications", Group: scanner.GroupInstalledApps,
		Risk: catalogue.RiskReview, Remove: catalogue.RemoveTrash, SizeOnDisk: size, Part: catalogue.PartSupport,
		AppKey: b.AppKey, App: b.App}
	if mod != nil {
		mod(&p)
	}
	return p
}

var old = now.AddDate(-1, 0, 0)

func row(key, name string, foot uint64, quit bool) memory.Row {
	return memory.Row{Key: key, Name: name, Footprint: foot, Quittable: quit}
}

func memSnap(installed uint64, pressure string, swap uint64, rows ...memory.Row) *memory.Snapshot {
	return &memory.Snapshot{ID: "m1", Stats: memory.Stats{Installed: installed, Pressure: pressure, SwapUsed: swap, Used: installed / 2, Cached: 5}, Rows: rows}
}

// srow makes a startup row; mod changes it.
func srow(id string, mod func(*startup.Row)) startup.Row {
	r := startup.Row{ID: id, Kind: startup.KindAgent, Scope: startup.ScopeUser, Label: "com.example." + id,
		Plist: "/Users/x/Library/LaunchAgents/" + id + ".plist", State: startup.StateOK, Enabled: startup.On,
		ProgramState: startup.ProgramMissing, Broken: true, BrokenWhy: "its program is missing", Change: startup.ChangeYou,
		Program: "/gone/" + id}
	if mod != nil {
		mod(&r)
	}
	return r
}

func snap(rows ...startup.Row) *startup.Snapshot { return &startup.Snapshot{ID: "s1", Rows: rows} }
