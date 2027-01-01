package overview

import (
	"errors"
	"reflect"
	"testing"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/scanner"
)

func TestStorageSplit(t *testing.T) {
	items := []scanner.Item{
		item("cleanup", "user-caches", 100, nil),
		item("cleanup", "user-caches", 50, nil),
		item("developer", "simulators", 400, func(i *scanner.Item) { i.SizeFromTool = true }),
		// not preselected: worth a look
		item("cleanup", "trash", 70, func(i *scanner.Item) {
			i.Risk, i.Remove, i.Preselected = catalogue.RiskReview, catalogue.RemoveTrash, false
		}),
		item("virtual-machines", "vms", 900, func(i *scanner.Item) {
			i.Risk, i.Preselected = catalogue.RiskNeverAuto, false
		}),
		item("virtual-machines", "vms", 800, func(i *scanner.Item) {
			i.Risk, i.Preselected, i.Remove = catalogue.RiskReview, false, catalogue.RemoveTrash
		}),
		// blocked
		item("cleanup", "user-caches", 30, func(i *scanner.Item) {
			i.Preselected, i.Blocked, i.BlockedBy = false, scanner.BlockedOwnerRunning, "Slack"
		}),
		item("cleanup", "user-caches", 20, func(i *scanner.Item) {
			i.Preselected, i.Blocked, i.BlockedBy = false, scanner.BlockedOwnerRunning, "Slack"
		}),
		item("cleanup", "user-logs", 11, func(i *scanner.Item) { i.Preselected, i.Blocked = false, scanner.BlockedOwnerUnknown }),
		// unreadable, partial command item (counts as ready), refused, unknown command
		item("cleanup", "user-caches", 9, func(i *scanner.Item) { i.Preselected, i.Partial = false, true }),
		item("developer", "simulators", 5, func(i *scanner.Item) {
			i.Remove, i.Command, i.Partial, i.Preselected = catalogue.RemoveCommand, []string{"x"}, true, true
		}),
		item("developer", "simulators", 3, func(i *scanner.Item) { i.ToolRefuses, i.Preselected = true, false }),
		item("ai-models", "models", 2, func(i *scanner.Item) {
			i.Remove, i.Risk, i.Preselected = catalogue.RemoveCommand, catalogue.RiskNeverAuto, false
		}),
		// not a storage module
		bundle("A", "a.b", 99, old, nil),
	}
	groups := []scanner.GroupSummary{{ID: "mail-downloads", State: scanner.GroupNoAccess}, {ID: "installed-apps", State: scanner.GroupNoAccess}}
	s := summarizeStorage(Input{Items: items, Groups: groups, GroupModules: map[string]string{"mail-downloads": "cleanup", "installed-apps": "applications"}}, StorageModules)
	if s.Ready.Items != 4 || s.Ready.Size != 100+50+400+5 || !s.Ready.About {
		t.Errorf("ready %+v", s.Ready)
	}
	wantMods := []ModuleCount{{"cleanup", 2, 150}, {"developer", 2, 405}}
	if !reflect.DeepEqual(s.Ready.Modules, wantMods) {
		t.Errorf("ready modules %+v", s.Ready.Modules)
	}
	if s.Look.Items != 3 || s.Look.Size != 70+900+800 {
		t.Errorf("look %+v", s.Look)
	}
	if len(s.Look.Groups) != 2 || s.Look.Groups[0].Group != "vms" || s.Look.Groups[0].Risk != "never-auto" ||
		s.Look.Groups[0].Remove != "mixed" || s.Look.Groups[0].ToTrash {
		t.Errorf("look groups %+v", s.Look.Groups)
	}
	if g := s.Look.Groups[1]; g.Group != "trash" || !g.ToTrash || g.Risk != "review" {
		t.Errorf("trash group %+v", g)
	}
	b := s.Blocked
	if b.Items != 3 || b.Size != 61 || b.UnknownItems != 1 || b.UnknownSize != 11 ||
		!reflect.DeepEqual(b.By, []BlockedBy{{"Slack", 2, 50}}) {
		t.Errorf("blocked %+v", b)
	}
	if s.Unreadable != (Count{1, 9}) {
		t.Errorf("unreadable %+v", s.Unreadable)
	}
	if s.Unremovable != (Count{2, 5}) {
		t.Errorf("unremovable %+v", s.Unremovable)
	}
	if !reflect.DeepEqual(s.NoAccess, []string{"mail-downloads"}) {
		t.Errorf("no access %v", s.NoAccess)
	}
	// Every storage item lands in exactly one bucket.
	n := s.Ready.Items + s.Look.Items + s.Blocked.Items + s.Unreadable.Items + s.Unremovable.Items
	if n != 13 {
		t.Errorf("buckets hold %d of 13 storage items", n)
	}
}

func TestStoragePartAccessGroups(t *testing.T) {
	groups := []scanner.GroupSummary{
		{ID: "user-caches", State: scanner.GroupOK, Unread: true, Items: 2},
		{ID: "mail-downloads", State: scanner.GroupNoAccess, Unread: true},
		{ID: "installed-apps", State: scanner.GroupOK, Unread: true, Items: 1},
	}
	mods := map[string]string{"user-caches": "cleanup", "mail-downloads": "cleanup", "installed-apps": "applications"}
	s := summarizeStorage(Input{Groups: groups, GroupModules: mods}, StorageModules)
	if !reflect.DeepEqual(s.PartAccess, []string{"user-caches"}) {
		t.Errorf("part access %v", s.PartAccess)
	}
	if !reflect.DeepEqual(s.NoAccess, []string{"mail-downloads"}) {
		t.Errorf("no access %v", s.NoAccess)
	}
}

// The cases of the window's canSelect (ModuleModel.swift): partial and not a
// command, blocked, refused by the tool, a command item without a command.
func TestCanSelectAgreesWithWindow(t *testing.T) {
	cmd := func(i *scanner.Item) { i.Remove = catalogue.RemoveCommand }
	cases := []struct {
		name string
		mod  func(*scanner.Item)
		want bool
	}{
		{"plain", nil, true},
		{"partial file", func(i *scanner.Item) { i.Partial = true }, false},
		{"partial command", func(i *scanner.Item) { cmd(i); i.Command = []string{"a"}; i.Partial = true }, true},
		{"blocked running", func(i *scanner.Item) { i.Blocked = scanner.BlockedOwnerRunning }, false},
		{"blocked unknown", func(i *scanner.Item) { i.Blocked = scanner.BlockedOwnerUnknown }, false},
		{"tool refuses", func(i *scanner.Item) { i.ToolRefuses = true }, false},
		{"command unknown", cmd, false},
		{"command known", func(i *scanner.Item) { cmd(i); i.Command = []string{"a"} }, true},
	}
	for _, c := range cases {
		if got := CanSelect(item("cleanup", "g", 1, c.mod)); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// Ready needs the preselection too.
	if IsReady(item("cleanup", "g", 1, func(i *scanner.Item) { i.Preselected = false })) {
		t.Error("not preselected is not ready")
	}
}

func TestStorageModuleStates(t *testing.T) {
	in := Input{Items: []scanner.Item{item("cleanup", "g", 5, nil)}, Steps: []scanner.StepRecord{
		{ID: "cleanup", State: scanner.StepDone},
		{ID: "developer", State: scanner.StepFailed, Err: errors.New("boom")},
		{ID: "virtual-machines", State: scanner.StepTimedOut},
		{ID: "ai-models", State: scanner.StepSkipped},
	}}
	s := Summarize(in)
	got := s.Storage.Modules
	if got[1].State != scanner.StepFailed || got[1].Error != "boom" || got[2].State != scanner.StepTimedOut || got[3].State != scanner.StepSkipped {
		t.Errorf("states %+v", got)
	}
	if s.Steps[0].Figures.Storage.Ready.Items != 1 || s.Steps[1].State != scanner.StepFailed {
		t.Errorf("steps %+v", s.Steps[:2])
	}
}

func TestEmptySummaryHasNoNils(t *testing.T) {
	s := Summarize(Input{})
	if s.Storage.Ready.Modules == nil || s.Storage.Look.Groups == nil || s.Storage.Blocked.By == nil || s.Storage.NoAccess == nil ||
		s.Apps.Unused == nil || s.Memory.Apps == nil || s.Startup.Broken == nil || s.Steps == nil {
		t.Errorf("a list is nil: %+v", s)
	}
	if s.Rules != DefaultRules() || s.Rules.UnusedMinSize != 50_000_000 || s.Rules.UnusedMonths != 6 {
		t.Errorf("rules %+v", s.Rules)
	}
}

// Owners of 0 B are counted and not named, background processes of macOS are
// one amount and not named, and the totals still hold everything.
func TestBlockedSplitsAppsBackgroundAndEmpty(t *testing.T) {
	blocked := func(by string, size int64, bg bool) scanner.Item {
		return item("cleanup", "user-caches", size, func(i *scanner.Item) {
			i.Preselected, i.Blocked, i.BlockedBy, i.BlockedBackground = false, scanner.BlockedOwnerRunning, by, bg
		})
	}
	in := Input{Items: []scanner.Item{
		blocked("Firefox", 1000, false),
		blocked("amsaccountsd", 20, true),
		blocked("CategoriesService", 2, true),
		blocked("Safari", 0, false),
		blocked("Safari", 0, false),
		blocked("itunescloudd", 0, true),
	}}
	b := summarizeStorage(in, []string{"cleanup"}).Blocked
	if b.Items != 6 || b.Size != 1022 {
		t.Errorf("totals %+v", b)
	}
	if !reflect.DeepEqual(b.By, []BlockedBy{{"Firefox", 1, 1000}}) {
		t.Errorf("by %+v", b.By)
	}
	if b.Background != (Count{2, 22}) || b.EmptyOwners != 2 {
		t.Errorf("background %+v empty %d", b.Background, b.EmptyOwners)
	}
}

// Every reason has its place: a running app, an app nobody can tell about, or
// another reason. The three add up to all blocked items.
func TestEveryBlockedItemIsCountedOnce(t *testing.T) {
	others := []string{
		scanner.BlockedNeedsAdmin, scanner.BlockedSystemExtension, scanner.BlockedNoID, scanner.BlockedApple,
		scanner.BlockedOtherDevice, scanner.BlockedMacOS, scanner.BlockedUnreadable, scanner.BlockedStartupLocked,
		scanner.BlockedProtected, scanner.BlockedOwnerUnexpected, scanner.BlockedNotAllowed, scanner.BlockedServerCopy,
		scanner.BlockedKept, scanner.BlockedPathRule, scanner.BlockedPhotosBusy, scanner.BlockedHotJournal,
		scanner.BlockedFirefoxHistory,
	}
	var in Input
	var all, other int64
	add := func(reason, by string, size int64) {
		all += size
		in.Items = append(in.Items, item("cleanup", "g", size, func(i *scanner.Item) {
			i.Preselected, i.Blocked, i.BlockedBy = false, reason, by
		}))
	}
	add(scanner.BlockedOwnerRunning, "Firefox", 1)
	add(scanner.BlockedOwnerUnknown, "", 2)
	for i, reason := range others {
		size := int64(4) << i
		other += size
		add(reason, "", size)
	}
	b := summarizeStorage(in, []string{"cleanup"}).Blocked
	if !reflect.DeepEqual(b.By, []BlockedBy{{"Firefox", 1, 1}}) || b.UnknownItems != 1 || b.UnknownSize != 2 ||
		b.OtherItems != len(others) || b.OtherSize != other {
		t.Errorf("%+v", b)
	}
	if b.Items != 2+len(others) || b.Size != all || b.Size != 1+b.UnknownSize+b.OtherSize {
		t.Errorf("the pairs do not add up: %+v", b)
	}
}

// An old library of Photos is in no figure of the Overview.
func TestAnOldPhotoLibraryIsInNoFigure(t *testing.T) {
	old := item("cleanup", "g", 500, func(i *scanner.Item) { i.Blocked, i.Preselected = scanner.BlockedOldLibrary, false })
	st := summarizeStorage(Input{Items: []scanner.Item{old}}, []string{"cleanup"})
	if st.Ready.Size != 0 || st.Look.Size != 0 || st.Blocked.Size != 0 || st.Blocked.Items != 0 ||
		st.Blocked.UnknownItems != 0 || st.Unremovable.Size != 0 || st.Unreadable.Size != 0 {
		t.Errorf("%+v", st)
	}
}
