package firewall

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
)

// listsOff turns every built-in list off, for tests that want no list.
func listsOff() map[string]bool {
	out := map[string]bool{}
	for _, id := range ListIDs() {
		out[id] = false
	}
	return out
}

// listsService is a service with a lists folder and every built-in list off.
func listsService(t *testing.T) (*Service, *svcRunner, *liveSet) {
	t.Helper()
	s, r, live := namesService(t)
	s.ListsDir = filepath.Join(filepath.Dir(s.Path), "lists")
	saveState(t, s, State{Version: 1, Enabled: true, Lists: listsOff()})
	return s, r, live
}

func names(n int, prefix string) []string {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, fmt.Sprintf("%s%07d.example", prefix, i))
	}
	slices.Sort(out)
	return out
}

func TestCatalogueMatchesDataKinds(t *testing.T) {
	if !slices.Equal(DataListIDs(), datafile.BlocklistIDs()) {
		t.Fatalf("catalogue %v, data kinds %v", DataListIDs(), datafile.BlocklistIDs())
	}
	kinds := datafile.Kinds()
	for _, l := range Catalogue() {
		if l.Category != CategoryGeography && !slices.Contains(kinds, datafile.BlocklistKind(l.ID)) {
			t.Errorf("no data kind for %s", l.ID)
		}
		if !IsCategory(l.Category) || l.Category == CategoryCustom {
			t.Errorf("%s has category %q", l.ID, l.Category)
		}
		if IsUserListID(l.ID) {
			t.Errorf("%s looks like an own list", l.ID)
		}
	}
	if got := strings.Join(Categories(), ","); got != "security,ads,content,geography,custom" {
		t.Fatalf("categories %s", got)
	}
	if got := strings.Join(ListIDs(), ","); got != "malware,phishing,cryptomining,trackers,social,gambling,adult,fakenews,geo-kp,geo-ir" {
		t.Fatalf("order %s", got)
	}
	for id, want := range map[string]bool{"u-0123456789ab": true, "u-0123456789AB": false, "u-0123456789a": false,
		"u-0123456789abc": false, "x-0123456789ab": false, "malware": false, "": false} {
		if IsUserListID(id) != want {
			t.Errorf("IsUserListID(%q) = %v", id, !want)
		}
	}
}

func TestListOnDefaults(t *testing.T) {
	st := DefaultState()
	if !st.Enabled || len(st.Lists) != 0 {
		t.Fatalf("default %+v", st)
	}
	for _, l := range Catalogue() {
		if st.ListOn(l.ID) != l.Default {
			t.Errorf("%s on %v", l.ID, !l.Default)
		}
	}
	if !st.ListOn("malware") || !st.ListOn("phishing") || !st.ListOn("cryptomining") || st.ListOn("trackers") || st.ListOn("adult") ||
		!st.ListOn("geo-kp") || !st.ListOn("geo-ir") {
		t.Fatal("defaults are not those of the catalogue")
	}
	if !st.ListOn("u-0123456789ab") {
		t.Fatal("an own list is not on by default")
	}
	st.Lists = map[string]bool{"malware": false, "trackers": true, "u-0123456789ab": false}
	if st.ListOn("malware") || !st.ListOn("trackers") || st.ListOn("u-0123456789ab") || !st.ListOn("phishing") {
		t.Fatal("a choice is not kept")
	}
}

func TestOldStateFileKeepsChoices(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "firewall.json")
	writeFile(t, path, `{"version":1,"enabled":true,"rules":[],"lists":{"trackers":true,"malware":false}}`)
	st, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !st.ListOn("trackers") || st.ListOn("malware") || !st.ListOn("phishing") || st.ListOn("social") {
		t.Fatalf("lists %v", st.Lists)
	}
	writeFile(t, path, `{"version":1,"enabled":true,"rules":[],"lists":{"u-0123456789ab":false}}`)
	if _, err := Load(path); err != nil {
		t.Fatalf("own list id refused: %v", err)
	}
	for _, bad := range []string{"ads", "u-0123456789AB", "u-1", "../x"} {
		writeFile(t, path, `{"version":1,"enabled":true,"rules":[],"lists":{"`+bad+`":true}}`)
		if _, err := Load(path); err == nil {
			t.Errorf("list %q taken", bad)
		}
	}
}

func TestUserListStoreRoundTrip(t *testing.T) {
	s, _, _ := listsService(t)
	ctx := context.Background()
	v, id, err := s.AddList(ctx, "Work blocks", ListBlock, []string{"a.example", "b.example"})
	if err != nil {
		t.Fatal(err)
	}
	if !IsUserListID(id) || len(v.UserLists) != 1 || v.UserLists[0].ID != id || v.UserLists[0].Name != "Work blocks" ||
		v.UserLists[0].Action != ListBlock || v.UserLists[0].Domains != 2 || v.UserLists[0].Added <= 0 {
		t.Fatalf("view %+v %s", v.UserLists, id)
	}
	if !v.State.ListOn(id) {
		t.Fatal("a new list is not on")
	}
	fi, err := os.Lstat(filepath.Join(s.ListsDir, id+".json"))
	if err != nil || fi.Mode().Perm() != 0o600 || !fi.Mode().IsRegular() {
		t.Fatalf("file %v %v", fi, err)
	}
	later := time.Now().Unix() + 5
	defer setClock(func() int64 { return later }, nil)()
	_, id2, err := s.AddList(ctx, "Allowed", ListAllow, []string{"c.example"})
	if err != nil {
		t.Fatal(err)
	}
	got, info, err := s.ListNames(id)
	if err != nil || !slices.Equal(got, []string{"a.example", "b.example"}) || info.Name != "Work blocks" || info.Domains != 2 {
		t.Fatalf("names %v %+v %v", got, info, err)
	}
	s.Close()
	// A new service reads both back, oldest first.
	s2 := &Service{Path: s.Path, PF: s.PF, ListsDir: s.ListsDir}
	v2, err := s2.View()
	if err != nil || len(v2.UserLists) != 2 || v2.UserLists[0].ID != id || v2.UserLists[1].ID != id2 || v2.ApplyError != "" {
		t.Fatalf("view %+v %v", v2, err)
	}
	// A damaged file is skipped as a whole and said; the others still load.
	bad := filepath.Join(s.ListsDir, "u-00000000000a.json")
	writeFile(t, bad, `{"id":"u-00000000000a","name":"x","action":"block","added":1,"domains":["b.example","a.example"]}`)
	os.Chmod(bad, 0o600)
	v3, err := s2.View()
	if err != nil || len(v3.UserLists) != 2 || !strings.Contains(v3.ApplyError, "u-00000000000a.json is skipped") {
		t.Fatalf("view %+v %v", v3, err)
	}
	if _, _, err := s2.ListNames("u-00000000000a"); !errors.Is(err, ErrNoList) {
		t.Fatalf("skipped list gives names: %v", err)
	}
}

func TestUserListStoreRefusesLinkAndWrongOwner(t *testing.T) {
	s, _, _ := listsService(t)
	_, id, err := s.AddList(context.Background(), "Mine", ListBlock, []string{"a.example"})
	if err != nil {
		t.Fatal(err)
	}
	// A link at a list's name is never followed, even to a good list.
	elsewhere := filepath.Join(t.TempDir(), "list.json")
	b, _ := os.ReadFile(filepath.Join(s.ListsDir, id+".json"))
	linked := strings.Replace(string(b), id, "u-0000000000bb", 1)
	writeFile(t, elsewhere, linked)
	if err := os.Symlink(elsewhere, filepath.Join(s.ListsDir, "u-0000000000bb.json")); err != nil {
		t.Fatal(err)
	}
	v, err := s.View()
	if err != nil || len(v.UserLists) != 1 || !strings.Contains(v.ApplyError, "u-0000000000bb.json is skipped") {
		t.Fatalf("link followed: %+v %v", v.UserLists, err)
	}
	// A link in place of the folder is refused too.
	s2 := &Service{Path: s.Path, PF: s.PF, ListsDir: filepath.Join(t.TempDir(), "lists")}
	if err := os.Symlink(s.ListsDir, s2.ListsDir); err != nil {
		t.Fatal(err)
	}
	if v, err := s2.View(); err != nil || len(v.UserLists) != 0 || !strings.Contains(v.ApplyError, "lists folder is skipped") {
		t.Fatalf("folder link followed: %+v %v", v.UserLists, err)
	}
	// As root, a file not owned by root is refused, and so is a folder.
	old := isRoot
	isRoot = func() bool { return true }
	defer func() { isRoot = old }()
	u := &userStore{dir: s.ListsDir}
	if _, err := u.read(id); err == nil || !strings.Contains(err.Error(), "not owned by root") {
		t.Fatalf("wrong owner taken: %v", err)
	}
	if own, problems := u.load(); len(own) != 0 || len(problems) != 1 || !strings.Contains(problems[0], "not owned by root") {
		t.Fatalf("folder of another owner taken: %v %v", own, problems)
	}
}

func TestUserListLimits(t *testing.T) {
	s, _, _ := listsService(t)
	ctx := context.Background()
	refused := []struct {
		name, action string
		domains      []string
	}{
		{"", ListBlock, []string{"a.example"}},
		{strings.Repeat("x", 61), ListBlock, []string{"a.example"}},
		{"two\nlines", ListBlock, []string{"a.example"}},
		{"ok", "deny", []string{"a.example"}},
		{"ok", ListBlock, nil},
		{"ok", ListBlock, []string{"b.example", "a.example"}},
		{"ok", ListBlock, []string{"a.example", "a.example"}},
		{"ok", ListBlock, []string{"A.example"}},
		{"ok", ListBlock, []string{"1.2.3.4"}},
		{"ok", ListBlock, names(MaxUserListNames+1, "n")},
	}
	for i, c := range refused {
		if _, _, err := s.AddList(ctx, c.name, c.action, c.domains); err == nil {
			t.Errorf("case %d taken", i)
		}
	}
	if _, _, err := s.AddList(ctx, strings.Repeat("é", 60), ListBlock, names(MaxUserListNames, "n")); err != nil {
		t.Fatalf("100,000 names and 60 characters refused: %v", err)
	}
	for i := 1; i < MaxUserLists; i++ {
		if _, _, err := s.AddList(ctx, fmt.Sprint("l", i), ListBlock, []string{"a.example"}); err != nil {
			t.Fatalf("list %d: %v", i, err)
		}
	}
	if _, _, err := s.AddList(ctx, "one too many", ListBlock, []string{"a.example"}); err == nil || !strings.Contains(err.Error(), "50 lists") {
		t.Fatalf("list 51 taken: %v", err)
	}
	// A file larger than 4 MiB is skipped, never read.
	big := filepath.Join(s.ListsDir, "u-0000000000cc.json")
	writeFile(t, big, strings.Repeat(" ", maxUserListFile+1))
	if _, err := (&userStore{dir: s.ListsDir}).read("u-0000000000cc"); err == nil || !strings.Contains(err.Error(), "4 MiB") {
		t.Fatalf("big file: %v", err)
	}
}

func TestRemoveListOnlyUserLists(t *testing.T) {
	s, _, _ := listsService(t)
	ctx := context.Background()
	for _, id := range []string{"malware", "trackers", "../firewall", ""} {
		if _, err := s.RemoveList(ctx, id); err == nil {
			t.Errorf("%q removed", id)
		}
	}
	if _, err := s.RemoveList(ctx, "u-0123456789ab"); !errors.Is(err, ErrNoList) {
		t.Fatalf("unknown list: %v", err)
	}
	_, a, err := s.AddList(ctx, "A", ListBlock, []string{"a.example"})
	if err != nil {
		t.Fatal(err)
	}
	_, b, err := s.AddList(ctx, "B", ListBlock, []string{"b.example"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetList(ctx, a, false); err != nil {
		t.Fatal(err)
	}
	v, err := s.RemoveList(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := v.State.Lists[a]; ok || len(v.UserLists) != 1 || v.UserLists[0].ID != b {
		t.Fatalf("after remove %+v %+v", v.State.Lists, v.UserLists)
	}
	if _, err := os.Lstat(filepath.Join(s.ListsDir, a+".json")); !os.IsNotExist(err) {
		t.Fatalf("file left: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(s.ListsDir, b+".json")); err != nil {
		t.Fatalf("other file gone: %v", err)
	}
	if _, err := s.SetList(ctx, a, true); !errors.Is(err, ErrNoList) {
		t.Fatalf("a removed list can be set: %v", err)
	}
}

// listInputs resolves each name to the addresses given.
func listInputs(byName map[string][]string) Inputs {
	return Inputs{Resolved: func(name string, sub bool) []netip.Addr {
		return addrs(byName[name]...)
	}}
}

func TestAllowListWinsOverBlockList(t *testing.T) {
	in := listInputs(map[string][]string{"ads.example": {"93.184.216.34", "93.184.216.35"}, "cdn.example": {"93.184.216.35"}})
	in.Lists = map[string][]string{"malware": {"ads.example"}}
	in.UserLists = []UserList{
		{ID: "u-00000000000b", Name: "Block", Action: ListBlock, Added: 1, Domains: []string{"ads.example"}},
		{ID: "u-00000000000a", Name: "Allow", Action: ListAllow, Added: 2, Domains: []string{"cdn.example"}},
	}
	rule := Rule{ID: idN(0), Action: Block, Kind: KindIP, Value: "93.184.216.35", Direction: Both}
	st := State{Version: 1, Enabled: true, Rules: []Rule{rule}, Lists: map[string]bool{"malware": true}}
	o := Generate(st, in)
	if got := strings.Join(o.Tables[TableOut], ","); got != "93.184.216.34,!93.184.216.35" {
		t.Fatalf("out %s", got)
	}
	if got := strings.Join(o.Tables[TableIn], ","); got != "!93.184.216.35" {
		t.Fatalf("in %s", got)
	}
	// Off, the allow list allows nothing.
	st.Lists["u-00000000000a"] = false
	o = Generate(st, in)
	if got := strings.Join(o.Tables[TableOut], ","); got != "93.184.216.34,93.184.216.35" {
		t.Fatalf("out with allow off %s", got)
	}
}

func TestAllowListKeepsGuards(t *testing.T) {
	keep := netip.MustParseAddr("9.9.9.9")
	in := listInputs(map[string][]string{"bad.example": append(append([]string{}, guardedAddrs...), "9.9.9.9", "93.184.216.34")})
	in.Keep = append(addrs("1.1.1.1", "2606:4700:4700::1111"), keep)
	in.UserLists = []UserList{
		{ID: "u-00000000000b", Name: "Block", Action: ListBlock, Added: 1, Domains: []string{"bad.example"}},
		{ID: "u-00000000000c", Name: "Allow", Action: ListAllow, Added: 2, Domains: []string{"good.example"}},
	}
	o := Generate(State{Version: 1, Enabled: true, Lists: listsOff()}, in)
	if got := strings.Join(o.Tables[TableOut], ","); got != "93.184.216.34" {
		t.Fatalf("a list blocked a guarded address: %s", got)
	}
	if len(o.Tables[TableIn]) != 0 {
		t.Fatalf("in %v", o.Tables[TableIn])
	}
	// An id that is not an own list's id is never used.
	in.UserLists[0].ID = "malware"
	o = Generate(State{Version: 1, Enabled: true, Lists: listsOff()}, in)
	if len(o.Tables[TableOut]) != 0 {
		t.Fatalf("bad id used: %v", o.Tables[TableOut])
	}
}

func TestSetCategoryOneChange(t *testing.T) {
	s, r, _ := listsService(t)
	ctx := context.Background()
	if _, _, err := s.AddList(ctx, "A", ListBlock, []string{"a.example"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddList(ctx, "B", ListAllow, []string{"b.example"}); err != nil {
		t.Fatal(err)
	}
	anchors := func() int {
		n := 0
		for _, k := range r.keys() {
			if strings.Contains(k, "-f") {
				n++
			}
		}
		return n
	}
	before := anchors()
	v, err := s.SetCategory(ctx, CategorySecurity, true)
	if err != nil {
		t.Fatal(err)
	}
	if anchors() != before+1 {
		t.Fatalf("%d applies", anchors()-before)
	}
	for _, l := range Catalogue() {
		if v.State.ListOn(l.ID) != (l.Category == CategorySecurity) {
			t.Errorf("%s on %v", l.ID, v.State.ListOn(l.ID))
		}
	}
	v, err = s.SetCategory(ctx, CategoryCustom, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range v.UserLists {
		if v.State.ListOn(u.ID) {
			t.Errorf("%s still on", u.ID)
		}
	}
	if !v.State.ListOn("malware") {
		t.Fatal("custom touched a built-in list")
	}
	if _, err := s.SetCategory(ctx, "nope", true); err == nil {
		t.Fatal("unknown category taken")
	}
}

func TestBlockedByNamesListOrRule(t *testing.T) {
	s, _, live := listsService(t)
	src := &listSource{data: map[string]ListData{"malware": {Name: "M", Source: "S", Licence: "L",
		Domains: []string{"bad.example"}, Version: 1}}}
	s.Lists = src.get
	ctx := context.Background()
	live.set("bad.example", "93.184.216.34", "mine.example", "93.184.216.35")
	st := State{Version: 1, Enabled: true, Lists: listsOff()}
	st.Lists["malware"] = true
	saveState(t, s, st)
	_, uid, err := s.AddList(ctx, "Work", ListBlock, []string{"mine.example"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Add(ctx, blockIP("93.184.216.50"))
	if err != nil {
		t.Fatal(err)
	}
	rid := v.State.Rules[0].ID
	cases := map[string]BlockedBy{
		"93.184.216.34": {Text: "bad.example (malware)", List: "malware"},
		"93.184.216.35": {Text: "mine.example (Work)", List: uid},
		"93.184.216.50": {Text: "93.184.216.50", Rule: rid},
	}
	for addr, want := range cases {
		got, ok := s.Blocked(netip.MustParseAddr(addr), 443, "tcp", "out")
		if !ok || got != want {
			t.Errorf("%s: %+v %v, want %+v", addr, got, ok, want)
		}
		if got.List != "" && got.Rule != "" {
			t.Errorf("%s names both", addr)
		}
	}
}

func TestParseListFileForms(t *testing.T) {
	cases := []struct {
		name, in string
		want     []string
		skipped  int
	}{
		{"hosts", "0.0.0.0 a.example\n127.0.0.1 b.example c.example\n", []string{"a.example", "b.example", "c.example"}, 0},
		{"hosts skips local names", "127.0.0.1 localhost\n255.255.255.255 broadcasthost\n::1 ip6-localhost ip6-loopback\n0.0.0.0 0.0.0.0\n", nil, 4},
		{"hosts inline comment", "0.0.0.0 a.example # ads\n", []string{"a.example"}, 0},
		{"bare names", "A.Example.\nb.example\r\n\n", []string{"a.example", "b.example"}, 0},
		{"bare ip", "1.2.3.4\n2001:db8::1\n", nil, 2},
		{"adblock", "||a.example^\n||b.example^$third-party\n|c.example^\n", []string{"a.example"}, 2},
		{"comments", "# hosts\n! adblock\n[Adblock Plus 2.0]\n", nil, 1},
		{"no dot and bad", "localhost\nnot a name\nexa mple.com\n-x-.ex@ample\n", nil, 4},
		{"bom", "\xef\xbb\xbf0.0.0.0 a.example\nb.example\n", []string{"a.example", "b.example"}, 0},
		{"dupes", "a.example\n0.0.0.0 a.example\n||a.example^\n", []string{"a.example"}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, skipped, err := ParseListFile(strings.NewReader(c.in))
			if err != nil || !slices.Equal(got, append([]string{}, c.want...)) || skipped != c.skipped {
				t.Fatalf("got %v %d %v, want %v %d", got, skipped, err, c.want, c.skipped)
			}
		})
	}
}

func TestParseListFileTooMany(t *testing.T) {
	var b bytes.Buffer
	for _, n := range names(MaxUserListNames, "n") {
		b.WriteString(n + "\n")
	}
	got, _, err := ParseListFile(bytes.NewReader(b.Bytes()))
	if err != nil || len(got) != MaxUserListNames {
		t.Fatalf("100,000: %d %v", len(got), err)
	}
	b.WriteString("one.more.example\n")
	if _, _, err := ParseListFile(bytes.NewReader(b.Bytes())); !errors.Is(err, ErrListFileTooMany) ||
		err.Error() != "This file holds more than 100,000 names." {
		t.Fatalf("100,001: %v", err)
	}
	huge := bytes.Repeat([]byte("#"), MaxListFile+1)
	if _, _, err := ParseListFile(bytes.NewReader(huge)); !errors.Is(err, ErrListFileTooLarge) {
		t.Fatalf("over 32 MiB: %v", err)
	}
}

func TestWriteHostsRoundTrip(t *testing.T) {
	in := []string{"a.example", "b.example", "c.d.example"}
	var b bytes.Buffer
	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	if err := WriteHosts(&b, ListInfo{Name: "Mine\nevil", Source: "S", Licence: "MIT"}, in, at); err != nil {
		t.Fatal(err)
	}
	want := "# Name: Mineevil\n# Source: S\n# Licence: MIT\n# Names: 3\n# Exported: 2026-12-05\n\n" +
		"0.0.0.0 a.example\n0.0.0.0 b.example\n0.0.0.0 c.d.example\n"
	if b.String() != want {
		t.Fatalf("got\n%s", b.String())
	}
	got, skipped, err := ParseListFile(&b)
	if err != nil || !slices.Equal(got, in) || skipped != 0 {
		t.Fatalf("read back %v %d %v", got, skipped, err)
	}
	if err := WriteHosts(&b, ListInfo{}, []string{"a.example\n0.0.0.0 evil.example"}, at); err == nil {
		t.Fatal("a name with a line break written")
	}
}

// A list whose file is skipped for a while keeps the person's choice: it is
// not on again when the file reads again.
func TestPruneKeepsChoiceOfASkippedList(t *testing.T) {
	s, _, _ := listsService(t)
	ctx := context.Background()
	_, a, err := s.AddList(ctx, "A", ListBlock, []string{"a.example"})
	if err != nil {
		t.Fatal(err)
	}
	_, b, err := s.AddList(ctx, "B", ListBlock, []string{"b.example"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetList(ctx, b, false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.ListsDir, b+".json")
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not a list\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetList(ctx, a, false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(good, ' '), 0o600); err != nil {
		t.Fatal(err)
	}
	v, err := s.SetList(ctx, a, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.UserLists) != 2 {
		t.Fatalf("lists %+v", v.UserLists)
	}
	if v.State.ListOn(b) {
		t.Fatal("the list that was skipped is on again")
	}
}

func TestCleanTextDropsBidiAndSeparators(t *testing.T) {
	for _, r := range []rune{0x2028, 0x2029, 0x061C, 0x200E, 0x200F, 0x202A, 0x202B, 0x202C, 0x202D, 0x202E,
		0x2066, 0x2067, 0x2068, 0x2069, 0x200B, 0x200C, 0x200D, 0xFEFF, 0x85, 0x07, 0x0A} {
		in := "a" + string(r) + "b"
		if got := datafile.CleanText(in); got != "ab" {
			t.Errorf("U+%04X survived: %q", r, got)
		}
		if datafile.IsCleanText(in) {
			t.Errorf("U+%04X counted as clean", r)
		}
	}
	if got := datafile.CleanText("b\u00fccher \u65e5\u672c"); got != "b\u00fccher \u65e5\u672c" {
		t.Errorf("plain text changed: %q", got)
	}
}

func TestCleanTextDropsFormatAndPrivateUseRunes(t *testing.T) {
	for _, r := range []rune{0x00AD, 0x2060, 0xE000, 0xF8FF, 0xF0000, 0xE0001} {
		if got := datafile.CleanText("a" + string(r) + "b"); got != "ab" {
			t.Errorf("U+%04X survived: %q", r, got)
		}
	}
}

func TestCleanTextReplacesBadUTF8Once(t *testing.T) {
	if got := datafile.CleanText("a\xff\xfe\xfdb\xffc"); got != "a\uFFFDb\uFFFDc" {
		t.Fatalf("got %q", got)
	}
}

func TestHostsLineNeedsOneOfTheTwoAddresses(t *testing.T) {
	for _, in := range []string{"1.2.3.4 evil.example\n", "::1 evil.example\n", "10.0.0.1 evil.example\n", "127.0.0.2 evil.example\n",
		"0.0.0.1 evil.example\n", "0:0:0:0:0:0:0:0 evil.example\n"} {
		got, skipped, err := ParseListFile(strings.NewReader(in))
		if err != nil || len(got) != 0 || skipped != 1 {
			t.Errorf("%q: got %v %d %v", in, got, skipped, err)
		}
	}
	got, _, _ := ParseListFile(strings.NewReader("127.0.0.1 a.example\n0.0.0.0 b.example\n"))
	if !slices.Equal(got, []string{"a.example", "b.example"}) {
		t.Errorf("the two addresses: %v", got)
	}
}

func TestHostsLineWithOtherAddressIsCountedSkipped(t *testing.T) {
	got, skipped, err := ParseListFile(strings.NewReader("8.8.8.8 a.example b.example\n0.0.0.0 c.example\n"))
	if err != nil || !slices.Equal(got, []string{"c.example"}) || skipped != 1 {
		t.Fatalf("got %v %d %v", got, skipped, err)
	}
}

func TestHostsLineWithSeveralNamesGivesAll(t *testing.T) {
	got, skipped, err := ParseListFile(strings.NewReader("0.0.0.0 a.example b.example c.example\n"))
	if err != nil || !slices.Equal(got, []string{"a.example", "b.example", "c.example"}) || skipped != 0 {
		t.Fatalf("got %v %d %v", got, skipped, err)
	}
}

// A name with a letter outside ASCII is stored in its ASCII form; one that has
// none is skipped, counted and never stored as it came.
func TestInternationalNameIsStoredAsASCIIOrCounted(t *testing.T) {
	in := "0.0.0.0 b\u00fccher.example ok.example\n||\u00e4.example^\n\u00f6.example\na\u202eb.example\n"
	r, err := ParseListFileDetail(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(r.Names)
	want := []string{"ok.example", "xn--4ca.example", "xn--bcher-kva.example", "xn--nda.example"}
	if !slices.Equal(r.Names, want) || r.Unreadable != 1 {
		t.Fatalf("got %v unreadable %d", r.Names, r.Unreadable)
	}
	for _, e := range r.Examples {
		if !datafile.IsCleanText(e) {
			t.Errorf("example %q is not clean", e)
		}
		if e == "a\u202eb.example" {
			t.Errorf("a raw name kept as an example")
		}
	}
	if len(r.Examples) != 1 || !slices.Contains(r.Examples, "ab.example") {
		t.Errorf("examples %v", r.Examples)
	}
	var b strings.Builder
	for i := 0; i < 9; i++ {
		fmt.Fprintf(&b, "\u202ea%d.example\n", i)
	}
	r, _ = ParseListFileDetail(strings.NewReader(b.String()))
	if r.Unreadable != 9 || len(r.Examples) != MaxSkippedExamples {
		t.Errorf("unreadable %d, examples %v", r.Unreadable, r.Examples)
	}
}

func TestParseListFileDoesNotCountComments(t *testing.T) {
	r, err := ParseListFileDetail(strings.NewReader("# a\n! b\n  # indented\n\n0.0.0.0 a.example\n"))
	if err != nil || r.Skipped != 0 || !slices.Equal(r.Names, []string{"a.example"}) {
		t.Fatalf("got %v %d %v", r.Names, r.Skipped, err)
	}
	if len(r.Examples) != 0 {
		t.Fatalf("a comment is an example: %v", r.Examples)
	}
}

func TestParseListFileStillCountsABadLine(t *testing.T) {
	got, skipped, err := ParseListFile(strings.NewReader("# note\nnot a name\n8.8.8.8 x.example\n1.2.3.4\n! more\n0.0.0.0 ok.example\n"))
	if err != nil || !slices.Equal(got, []string{"ok.example"}) || skipped != 3 {
		t.Fatalf("got %v %d %v", got, skipped, err)
	}
}

func TestParseListFileALineWithANameAndATrailingCommentIsRead(t *testing.T) {
	got, skipped, err := ParseListFile(strings.NewReader("0.0.0.0 a.example # ads\nb.example # more\n"))
	if err != nil || !slices.Equal(got, []string{"a.example", "b.example"}) || skipped != 0 {
		t.Fatalf("got %v %d %v", got, skipped, err)
	}
}

// A list the command line removed leaves the rule file as it was; the next
// refresh still loads pf anew.
func TestRefreshAppliesAfterAnOwnListIsRemoved(t *testing.T) {
	s, r := newService(t)
	s.ListsDir = filepath.Join(filepath.Dir(s.Path), "own")
	ctx := context.Background()
	if _, err := s.EnsureDefault(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetList(ctx, "trackers", false); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"malware", "phishing", "cryptomining"} {
		if _, err := s.SetList(ctx, id, false); err != nil {
			t.Fatal(err)
		}
	}
	id, err := AddListFile(s.Path, s.ListsDir, "mine", string(Block), []string{"ads.example"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := RemoveListFile(s.Path, s.ListsDir, id); err != nil {
		t.Fatal(err)
	}
	before := len(r.keys())
	if applied, err := s.Refresh(ctx); err != nil || !applied || len(r.keys()) == before {
		t.Errorf("applied %v, calls %d then %d, %v", applied, before, len(r.keys()), err)
	}
}
