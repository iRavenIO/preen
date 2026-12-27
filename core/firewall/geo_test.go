package firewall

import (
	"context"
	"errors"
	"math"
	"net/netip"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// geoInputs gives two countries and three cities. KP and SE have ranges, the
// city "SE/Stockholm" and "US/A/B" too; "SE/Nowhere" has none. Only
// Stockholm has a point.
func geoInputs() Inputs {
	return Inputs{
		Country: func(code string) []netip.Prefix {
			switch code {
			case "KP":
				return prefixes("175.45.176.0/22", "10.0.0.0/8")
			case "SE":
				return prefixes("81.224.0.0/12")
			}
			return nil
		},
		City: func(cc, name string) []netip.Prefix {
			switch cc + "/" + name {
			case "SE/Stockholm":
				return prefixes("81.224.0.0/16", "2001:2002::/32", "192.168.0.0/16")
			case "US/A/B":
				return prefixes("198.41.0.0/24")
			}
			return nil
		},
		CityPoint: func(cc, name string) (float64, float64, bool) {
			if cc == "SE" && name == "Stockholm" {
				return 18.07, 59.33, true
			}
			return 0, 0, false
		},
	}
}

// geoOff turns the geography lists off, which are on by default, for a test
// about something else.
func geoOff() map[string]bool {
	off := map[string]bool{}
	for _, l := range Catalogue() {
		if l.Category == CategoryGeography {
			off[l.ID] = false
		}
	}
	return off
}

func cityRule(id, v string, d Direction) Rule {
	return Rule{ID: id, Action: Block, Kind: KindCity, Value: v, Direction: d}
}

func TestCityRuleValue(t *testing.T) {
	name64 := strings.Repeat("ö", 32)
	for _, v := range []string{"SE/Stockholm", "US/Stockholm Falls", "US/A/B", "SE/Östersund", "SE/" + name64, "KP/P'yŏngyang"} {
		n, err := cityRule(idN(0), v, Out).Normalized()
		if err != nil || n.Value != v {
			t.Errorf("%q: %v %q", v, err, n.Value)
		}
	}
	for _, v := range []string{
		"", "SE", "SE/", "/Stockholm", "se/Stockholm", "SWE/Stockholm", "S/Stockholm", "1E/x", "SEStockholm",
		"SE/" + name64 + "x", "SE/a\x01b", "SE/a\nb", "SE/\xffx", "SE/a\u0085b", "SE/a b",
	} {
		if _, err := cityRule(idN(0), v, Out).Normalized(); err == nil {
			t.Errorf("%q: accepted", v)
		}
		if _, _, ok := ParseCityValue(v); ok {
			t.Errorf("%q: ParseCityValue accepted", v)
		}
	}
	if cc, name, ok := ParseCityValue("US/A/B"); !ok || cc != "US" || name != "A/B" {
		t.Errorf("split at the first slash: %q %q %v", cc, name, ok)
	}
}

func TestCityRuleBecomesPrefixes(t *testing.T) {
	st := State{Version: 1, Enabled: true, Lists: geoOff(), Rules: []Rule{cityRule(idN(0), "SE/Stockholm", Both), cityRule(idN(1), "US/A/B", In)}}
	out := Generate(st, geoInputs())
	// The local range of the city is left out, as for a country.
	if got := out.Tables[TableOut]; !reflect.DeepEqual(got, []string{"81.224.0.0/16", "2001:2002::/32"}) {
		t.Errorf("out %v", got)
	}
	if got := out.Tables[TableIn]; !reflect.DeepEqual(got, []string{"81.224.0.0/16", "198.41.0.0/24", "2001:2002::/32"}) {
		t.Errorf("in %v", got)
	}
	for i, want := range []string{"", reasonAnswersToo} {
		if s := out.Status[i]; !s.Enforced || s.Reason != want {
			t.Errorf("%+v", s)
		}
	}
	if by := out.Labels[TableIn][netip.MustParsePrefix("198.41.0.0/24")]; by.Text != "US/A/B" || by.Rule != idN(1) {
		t.Errorf("label %+v", by)
	}
	// An allow city rule cancels a country block.
	st = State{Version: 1, Enabled: true, Lists: geoOff(), Rules: []Rule{
		{ID: idN(0), Action: Block, Kind: KindCountry, Value: "SE", Direction: Out},
		{ID: idN(1), Action: Allow, Kind: KindCity, Value: "SE/Stockholm", Direction: Out},
	}}
	out = Generate(st, geoInputs())
	if got := out.Tables[TableOut]; !slices.Contains(got, "!81.224.0.0/16") || !slices.Contains(got, "81.224.0.0/12") {
		t.Errorf("allow %v", got)
	}
}

func TestCityRuleWithoutTableGivesReason(t *testing.T) {
	st := State{Version: 1, Enabled: true, Rules: []Rule{cityRule(idN(0), "SE/Stockholm", Out), cityRule(idN(1), "SE/Nowhere", Out)}}
	for name, in := range map[string]Inputs{"no table": {}, "table": geoInputs()} {
		out := Generate(st, in)
		last := out.Status[1]
		if last.Enforced || last.Reason != "No ranges known for this city." {
			t.Errorf("%s: %+v", name, last)
		}
		if name == "no table" && (out.Status[0].Enforced || out.Status[0].Reason != reasonNoCity || len(out.Tables[TableOut]) != 0) {
			t.Errorf("%s: %+v %v", name, out.Status[0], out.Tables)
		}
	}
}

func TestOffRuleEnforcesNothing(t *testing.T) {
	rules := []Rule{
		{ID: idN(0), Action: Block, Kind: KindIP, Value: "203.0.113.7", Direction: Both, Off: true},
		{ID: idN(1), Action: Block, Kind: KindPort, Value: "tcp 25", Direction: Out, Off: true},
		{ID: idN(2), Action: Block, Kind: KindCountry, Value: "SE", Direction: Out, Off: true},
		{ID: idN(3), Action: Block, Kind: KindCity, Value: "SE/Stockholm", Direction: Out, Off: true},
		{ID: idN(4), Action: Block, Kind: KindDomain, Value: "example.com", Direction: Out, Off: true},
	}
	in := geoInputs()
	in.Resolved = func(string, bool) []netip.Addr { return addrs("93.184.216.34") }
	for _, enabled := range []bool{true, false} {
		out := Generate(State{Version: 1, Enabled: enabled, Lists: geoOff(), Rules: rules}, in)
		if len(out.Tables[TableOut]) != 0 || len(out.Tables[TableIn]) != 0 || len(out.Places) != 0 {
			t.Errorf("enabled %v: %v %v", enabled, out.Tables, out.Places)
		}
		if enabled && out.Anchor != anchorHead {
			t.Errorf("port line %q", out.Anchor)
		}
		for _, s := range out.Status {
			if s.Enforced || s.Reason != "" {
				t.Errorf("enabled %v: %+v", enabled, s)
			}
		}
	}
	// An off allow rule cancels nothing.
	out := Generate(State{Version: 1, Enabled: true, Rules: []Rule{
		{ID: idN(0), Action: Block, Kind: KindPort, Value: "tcp 25", Direction: Out},
		{ID: idN(1), Action: Allow, Kind: KindPort, Value: "tcp 25", Direction: Out, Off: true},
		{ID: idN(2), Action: Block, Kind: KindIP, Value: "203.0.113.7", Direction: Out},
		{ID: idN(3), Action: Allow, Kind: KindIP, Value: "203.0.113.7", Direction: Out, Off: true},
	}}, Inputs{})
	if !strings.Contains(out.Anchor, "port 25") || !reflect.DeepEqual(out.Tables[TableOut], []string{"203.0.113.7"}) {
		t.Errorf("%q %v", out.Anchor, out.Tables)
	}
	// Through the service: an off rule never marks a request blocked.
	s, _ := newService(t)
	saveState(t, s, State{Version: 1, Enabled: true, Rules: rules[:1]})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := blockedBy(t, s, "203.0.113.7", "out"); ok {
		t.Error("an off rule blocked")
	}
}

func TestOffRuleKeptInState(t *testing.T) {
	s, _ := newService(t)
	r := blockIP("203.0.113.7")
	r.ID = idN(0)
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{r}})
	ctx := context.Background()
	v, err := s.SetRule(ctx, idN(0), false)
	if err != nil || len(v.State.Rules) != 1 || !v.State.Rules[0].Off || v.Status[0].Enforced || v.Status[0].Reason != "" {
		t.Fatalf("%v %+v %+v", err, v.State.Rules, v.Status)
	}
	b, _ := os.ReadFile(s.Path)
	if !strings.Contains(string(b), `"off": true`) {
		t.Errorf("file %s", b)
	}
	if v, _ := s.View(); !v.State.Rules[0].Off {
		t.Error("the view lost off")
	}
	if _, ok := blockedBy(t, s, "203.0.113.7", "out"); ok {
		t.Error("an off rule blocked")
	}
	v, err = s.SetRule(ctx, idN(0), true)
	if err != nil || v.State.Rules[0].Off || !v.Status[0].Enforced {
		t.Fatalf("%v %+v", err, v.Status)
	}
	if b, _ := os.ReadFile(s.Path); strings.Contains(string(b), "off") {
		t.Errorf("off kept when false: %s", b)
	}
	if _, ok := blockedBy(t, s, "203.0.113.7", "out"); !ok {
		t.Error("the rule is on again but does not block")
	}
	if _, err := s.SetRule(ctx, idN(9), false); !errors.Is(err, ErrNoRule) {
		t.Errorf("unknown id: %v", err)
	}
}

func TestGeographyListBlocksCountryBothWays(t *testing.T) {
	st := State{Version: 1, Enabled: true, Rules: []Rule{}, Lists: map[string]bool{"geo-kp": true}}
	out := Generate(st, geoInputs())
	for _, tbl := range []string{TableOut, TableIn} {
		if got := out.Tables[tbl]; !reflect.DeepEqual(got, []string{"175.45.176.0/22"}) {
			t.Errorf("%s %v", tbl, got)
		}
		if by := out.Labels[tbl][netip.MustParsePrefix("175.45.176.0/22")]; by.List != "geo-kp" || by.Rule != "" || by.Text != "North Korea (geo-kp)" {
			t.Errorf("%s label %+v", tbl, by)
		}
	}
	// A rule that blocks the same country keeps its label: rules come first.
	st.Rules = []Rule{{ID: idN(0), Action: Block, Kind: KindCountry, Value: "KP", Direction: Out}}
	out = Generate(st, geoInputs())
	if by := out.Labels[TableOut][netip.MustParsePrefix("175.45.176.0/22")]; by.Rule != idN(0) || by.List != "" {
		t.Errorf("rule first %+v", by)
	}
	if by := out.Labels[TableIn][netip.MustParsePrefix("175.45.176.0/22")]; by.List != "geo-kp" {
		t.Errorf("in %+v", by)
	}
	// Without the country table it blocks nothing.
	if out := Generate(State{Version: 1, Enabled: true, Lists: map[string]bool{"geo-kp": true}}, Inputs{}); len(out.Tables[TableOut]) != 0 {
		t.Errorf("no table %v", out.Tables)
	}
	// Through the service, the request carries the list.
	s, _ := newService(t)
	s.Inputs = geoInputs
	saveState(t, s, State{Version: 1, Enabled: true, Lists: map[string]bool{"geo-kp": true}})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"out", "in"} {
		by, ok := s.Blocked(netip.MustParseAddr("175.45.177.1"), 443, "tcp", d)
		if !ok || by.List != "geo-kp" {
			t.Errorf("%s: %+v %v", d, by, ok)
		}
	}
	// It needs no host names.
	off := map[string]bool{"geo-kp": true}
	for _, l := range Catalogue() {
		if l.ID != "geo-kp" {
			off[l.ID] = false
		}
	}
	if s.needsNames(State{Version: 1, Enabled: true, Lists: off}) {
		t.Error("a geography list asks for names")
	}
}

// geoInputsIR is geoInputs with ranges for Iran as well.
func geoInputsIR() Inputs {
	in := geoInputs()
	kp := in.Country
	in.Country = func(code string) []netip.Prefix {
		if code == "IR" {
			return prefixes("5.22.0.0/17")
		}
		return kp(code)
	}
	return in
}

// placeCodes gives the country codes of places, in order.
func placeCodes(ps []GeoPlace) []string {
	var out []string
	for _, p := range ps {
		if p.Kind == KindCountry {
			out = append(out, p.Code+"="+p.Name)
		}
	}
	return out
}

func TestGeographyListsAreOnByDefault(t *testing.T) {
	spec, ok := GeographyList("geo-kp")
	if !ok || spec.Name != "North Korea" || spec.Country != "KP" || !spec.Default || spec.Category != CategoryGeography || !IsBuiltinID("geo-kp") {
		t.Fatalf("%+v %v", spec, ok)
	}
	n := 0
	for _, l := range Catalogue() {
		if l.Category == CategoryGeography {
			n++
			if !l.Default || !DefaultState().ListOn(l.ID) {
				t.Errorf("%s is not on by default", l.ID)
			}
		}
	}
	if n != 2 {
		t.Errorf("%d geography lists", n)
	}
	if got := Categories(); !reflect.DeepEqual(got, []string{"security", "ads", "content", "geography", "custom"}) {
		t.Errorf("categories %v", got)
	}
	if slices.Contains(DataListIDs(), "geo-kp") || !slices.Contains(ListIDs(), "geo-kp") || CategoryOf("geo-kp") != CategoryGeography {
		t.Error("ids")
	}
	if _, ok := GeographyList("malware"); ok {
		t.Error("malware is a geography list")
	}
	// With no choice stored, both countries are in the rule set and in the
	// places, both ways.
	out := Generate(DefaultState(), geoInputsIR())
	for _, tbl := range []string{TableOut, TableIn} {
		if got := out.Tables[tbl]; !reflect.DeepEqual(got, []string{"5.22.0.0/17", "175.45.176.0/22"}) {
			t.Errorf("%s %v", tbl, got)
		}
	}
	if got := placeCodes(out.Places); !reflect.DeepEqual(got, []string{"IR=Iran", "KP=North Korea"}) {
		t.Errorf("places %v", got)
	}
	// Available when the country table is loaded, with no names.
	s, _ := newService(t)
	saveState(t, s, DefaultState())
	v, err := s.View()
	if err != nil || v.Lists["geo-kp"] != (ListInfo{}) {
		t.Fatalf("%v %+v", err, v.Lists["geo-kp"])
	}
	s.Inputs = geoInputsIR
	v, _ = s.View()
	if v.Lists["geo-kp"] != (ListInfo{Available: true, Name: "North Korea"}) || v.Lists["geo-ir"] != (ListInfo{Available: true, Name: "Iran"}) {
		t.Errorf("%+v %+v", v.Lists["geo-kp"], v.Lists["geo-ir"])
	}
	v, _ = s.Enable(context.Background(), false)
	if v.Lists["geo-kp"] != (ListInfo{Available: true, Name: "North Korea"}) {
		t.Errorf("off: %+v", v.Lists["geo-kp"])
	}
	// A firewall that is off blocks no country, though the lists are on.
	if len(v.GeoBlocked) != 0 {
		t.Errorf("off blocks %+v", v.GeoBlocked)
	}
	// A geography list has no names to export, and a data list of that id is
	// never taken.
	if _, _, err := s.ListNames("geo-kp"); !errors.Is(err, ErrGeographyNames) {
		t.Errorf("names: %v", err)
	}
	s.Lists = (&listSource{data: map[string]ListData{"geo-kp": {Domains: []string{"x.example"}, Version: 1}}}).get
	if v, _ := s.View(); v.Lists["geo-kp"].Domains != 0 {
		t.Errorf("data taken %+v", v.Lists["geo-kp"])
	}
	// The category turns them off, and the choice is stored.
	v, err = s.SetCategory(context.Background(), CategoryGeography, false)
	if err != nil || v.State.ListOn("geo-kp") || v.State.ListOn("geo-ir") || !v.State.ListOn("malware") {
		t.Errorf("%v %+v", err, v.State.Lists)
	}
	if st, err := Load(s.Path); err != nil || st.Lists["geo-kp"] || st.Lists["geo-ir"] {
		t.Errorf("stored %v %+v", err, st.Lists)
	} else if _, ok := st.Lists["geo-ir"]; !ok {
		t.Errorf("geo-ir off not stored %+v", st.Lists)
	}
}

func TestIranIsABuiltInGeographyList(t *testing.T) {
	spec, ok := GeographyList("geo-ir")
	want := ListSpec{ID: "geo-ir", Category: CategoryGeography, Name: "Iran", Country: "IR", Default: true}
	if !ok || spec != want || !IsBuiltinID("geo-ir") || CategoryOf("geo-ir") != CategoryGeography {
		t.Fatalf("%+v %v", spec, ok)
	}
	ids := ListIDs()
	if i := slices.Index(ids, "geo-ir"); i < 1 || ids[i-1] != "geo-kp" {
		t.Errorf("order %v", ids)
	}
	if slices.Contains(DataListIDs(), "geo-ir") {
		t.Error("geo-ir has a data file")
	}
	st := State{Version: 1, Enabled: true, Rules: []Rule{}, Lists: map[string]bool{"geo-kp": false}}
	out := Generate(st, geoInputsIR())
	for _, tbl := range []string{TableOut, TableIn} {
		if got := out.Tables[tbl]; !reflect.DeepEqual(got, []string{"5.22.0.0/17"}) {
			t.Errorf("%s %v", tbl, got)
		}
		if by := out.Labels[tbl][netip.MustParsePrefix("5.22.0.0/17")]; by.List != "geo-ir" || by.Text != "Iran (geo-ir)" {
			t.Errorf("%s label %+v", tbl, by)
		}
	}
}

func TestStoredOffWinsOverGeographyDefault(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lists map[string]bool
		want  []string
	}{
		{"none stored", map[string]bool{}, []string{"5.22.0.0/17", "175.45.176.0/22"}},
		{"kp off", map[string]bool{"geo-kp": false}, []string{"5.22.0.0/17"}},
		{"ir off", map[string]bool{"geo-ir": false}, []string{"175.45.176.0/22"}},
		{"both off", map[string]bool{"geo-kp": false, "geo-ir": false}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := State{Version: 1, Enabled: true, Rules: []Rule{}, Lists: tc.lists}
			for id, on := range tc.lists {
				if st.ListOn(id) != on {
					t.Errorf("%s on %v", id, !on)
				}
			}
			out := Generate(st, geoInputsIR())
			if got := out.Tables[TableOut]; !slices.Equal(got, tc.want) {
				t.Errorf("out %v", got)
			}
			if len(out.Places) != len(tc.want) {
				t.Errorf("places %+v", out.Places)
			}
		})
	}
	// Through the service: a stored off survives a start, and a firewall the
	// person turned off blocks no country.
	ctx := context.Background()
	s, _ := newService(t)
	s.Inputs = geoInputsIR
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{}, Lists: map[string]bool{"geo-kp": false}})
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if by, ok := s.Blocked(netip.MustParseAddr("175.45.177.1"), 443, "tcp", "out"); ok {
		t.Errorf("KP blocked though stored off: %+v", by)
	}
	if by, ok := s.Blocked(netip.MustParseAddr("5.22.0.1"), 443, "tcp", "out"); !ok || by.List != "geo-ir" {
		t.Errorf("IR: %+v %v", by, ok)
	}
	v, err := s.View()
	if err != nil || v.State.ListOn("geo-kp") || !v.State.ListOn("geo-ir") {
		t.Fatalf("%v %+v", err, v.State.Lists)
	}
	off := newServiceOff(t)
	if err := off.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := off.View(); v.State.Enabled || len(v.GeoBlocked) != 0 {
		t.Errorf("off firewall %v %+v", v.State.Enabled, v.GeoBlocked)
	}
	if _, ok := off.Blocked(netip.MustParseAddr("5.22.0.1"), 443, "tcp", "out"); ok {
		t.Error("an off firewall blocks IR")
	}
	if created, err := off.EnsureDefault(); created || err != nil {
		t.Errorf("an off firewall was rewritten: %v %v", created, err)
	}
}

// newServiceOff gives a service whose rule file says the person turned the
// firewall off.
func newServiceOff(t *testing.T) *Service {
	s, _ := newService(t)
	s.Inputs = geoInputsIR
	saveState(t, s, State{Version: 1, Enabled: false, Rules: []Rule{}, Lists: map[string]bool{}})
	return s
}

func TestCustomCategorySetsListsAndRules(t *testing.T) {
	s, _ := newService(t)
	s.ListsDir = t.TempDir() + "/lists"
	ctx := context.Background()
	r1, r2 := blockIP("203.0.113.7"), blockIP("203.0.113.8")
	r1.ID, r2.ID, r2.Off = idN(0), idN(1), true
	saveState(t, s, State{Version: 1, Enabled: true, Rules: []Rule{r1, r2}, Lists: map[string]bool{"trackers": true}})
	if _, _, err := s.AddList(ctx, "Work", ListBlock, []string{"a.example"}); err != nil {
		t.Fatal(err)
	}
	v, err := s.SetCategory(ctx, CategoryCustom, false)
	if err != nil {
		t.Fatal(err)
	}
	if !v.State.Rules[0].Off || !v.State.Rules[1].Off || v.State.ListOn(v.UserLists[0].ID) || !v.State.ListOn("trackers") {
		t.Fatalf("off: %+v %v", v.State.Rules, v.State.Lists)
	}
	v, _ = s.SetCategory(ctx, CategoryCustom, true)
	if v.State.Rules[0].Off || v.State.Rules[1].Off || !v.State.ListOn(v.UserLists[0].ID) {
		t.Fatalf("on: %+v %v", v.State.Rules, v.State.Lists)
	}
	// Another category leaves the rules alone.
	_, _ = s.SetRule(ctx, idN(1), false)
	v, _ = s.SetCategory(ctx, CategorySecurity, true)
	if v.State.Rules[0].Off || !v.State.Rules[1].Off {
		t.Fatalf("security: %+v", v.State.Rules)
	}
}

func TestGeoBlockedPlacesOnceAndSorted(t *testing.T) {
	app := &App{BundleID: "com.example.a", Name: "A"}
	st := State{Version: 1, Enabled: true, Lists: map[string]bool{"geo-kp": true}, Rules: []Rule{
		cityRule(idN(0), "SE/Stockholm", Out),
		{ID: idN(1), Action: Block, Kind: KindCountry, Value: "SE", Direction: In},
		{ID: idN(2), Action: Block, Kind: KindCountry, Value: "KP", Direction: Both},
		cityRule(idN(3), "US/A/B", Both),
		{ID: idN(4), Action: Block, Kind: KindCountry, Value: "SE", Direction: Out},
		cityRule(idN(5), "SE/Stockholm", In),
		// Left out: an allow rule, an off rule, an app rule, a place with no
		// ranges.
		{ID: idN(6), Action: Allow, Kind: KindCountry, Value: "US", Direction: Out},
		{ID: idN(7), Action: Block, Kind: KindCountry, Value: "US", Direction: Out, Off: true},
		{ID: idN(8), Action: Block, Kind: KindCity, Value: "US/A/B", Direction: Out, App: app},
		{ID: idN(9), Action: Block, Kind: KindCountry, Value: "XX", Direction: Out},
		cityRule(idN(10), "SE/Nowhere", Out),
	}}
	got := Generate(st, geoInputs()).Places
	want := []GeoPlace{
		{Kind: KindCountry, Code: "KP", Name: "North Korea", Size: 1 << 10},
		{Kind: KindCountry, Code: "SE", Size: 1 << 20},
		{Kind: KindCity, Value: "SE/Stockholm", Name: "Stockholm", Country: "SE", Lon: 18.07, Lat: 59.33, HasPoint: true,
			Size: 1<<16 + math.Ldexp(1, 96)},
		{Kind: KindCity, Value: "US/A/B", Name: "A/B", Country: "US", Size: 1 << 8},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("places\n got %+v\nwant %+v", got, want)
	}
	// Without the point function a city has no point.
	in := geoInputs()
	in.CityPoint = nil
	if p := Generate(st, in).Places[2]; p.HasPoint || p.Lon != 0 {
		t.Errorf("%+v", p)
	}
	// The view carries them.
	s, _ := newService(t)
	s.Inputs = geoInputs
	saveState(t, s, st)
	if v, err := s.View(); err != nil || !reflect.DeepEqual(v.GeoBlocked, want) {
		t.Errorf("%v %+v", err, v.GeoBlocked)
	}
}

func TestGeoBlockedEmptyWhenOff(t *testing.T) {
	st := State{Version: 1, Enabled: false, Lists: map[string]bool{"geo-kp": true},
		Rules: []Rule{{ID: idN(0), Action: Block, Kind: KindCountry, Value: "SE", Direction: Out}}}
	if got := Generate(st, geoInputs()).Places; len(got) != 0 {
		t.Errorf("%+v", got)
	}
	s, _ := newService(t)
	s.Inputs = geoInputs
	saveState(t, s, st)
	if v, _ := s.View(); len(v.GeoBlocked) != 0 {
		t.Errorf("view %+v", v.GeoBlocked)
	}
	v, _ := s.Enable(context.Background(), true)
	if len(v.GeoBlocked) != 2 {
		t.Errorf("on %+v", v.GeoBlocked)
	}
	v, _ = s.Enable(context.Background(), false)
	if len(v.GeoBlocked) != 0 {
		t.Errorf("off again %+v", v.GeoBlocked)
	}
}

func TestOldStoreLoadsWithoutOff(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/firewall.json"
	old := `{
  "version": 1,
  "enabled": true,
  "rules": [
    {"id": "0000000000000001", "action": "block", "kind": "country", "value": "SE", "direction": "out", "note": "x"}
  ],
  "lists": {"trackers": true}
}
`
	writeFile(t, path, old)
	st, err := Load(path)
	if err != nil || len(st.Rules) != 1 || st.Rules[0].Off || !st.ListOn("trackers") {
		t.Fatalf("%v %+v", err, st)
	}
	// Saved again, it has no off field.
	if err := Save(path, st); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "off") {
		t.Errorf("%s", b)
	}
}

// A place that an allow rule of the same place opens again in every blocked
// direction is not blocked, so it is not listed; one direction left blocked
// keeps it listed.
func TestGeoBlockedLeavesOutAllowedPlace(t *testing.T) {
	allowCity := cityRule(idN(3), "SE/Stockholm", Both)
	allowCity.Action = Allow
	st := State{Version: 1, Enabled: true, Lists: map[string]bool{"geo-kp": true}, Rules: []Rule{
		{ID: idN(0), Action: Block, Kind: KindCountry, Value: "SE", Direction: Out},
		{ID: idN(1), Action: Allow, Kind: KindCountry, Value: "SE", Direction: Both},
		cityRule(idN(2), "SE/Stockholm", Out),
		allowCity,
		{ID: idN(4), Action: Allow, Kind: KindCountry, Value: "KP", Direction: Out},
	}}
	got := Generate(st, geoInputs()).Places
	if len(got) != 1 || got[0].Code != "KP" {
		t.Errorf("places = %+v, want only KP (still blocked inwards)", got)
	}
	st.Rules[4].Direction = Both
	if got := Generate(st, geoInputs()).Places; len(got) != 0 {
		t.Errorf("places = %+v, want none", got)
	}
}

// geo_blocked follows pf: a place is listed when pf still drops some of its
// addresses. A country allow with a shorter prefix than the city does not
// open the city, as pf matches the longest entry; one with the same prefix
// does, as an entry both blocked and allowed is kept only as the negated one.
func TestGeoBlockedFollowsCountryAllowAsPF(t *testing.T) {
	cityOf := func(t *testing.T, got []GeoPlace) bool {
		t.Helper()
		for _, p := range got {
			if p.Kind == KindCity && p.Value == "SE/Stockholm" {
				return true
			}
		}
		return false
	}
	st := State{Version: 1, Enabled: true, Lists: geoOff(), Rules: []Rule{
		cityRule(idN(0), "SE/Stockholm", Both),
		{ID: idN(1), Action: Allow, Kind: KindCountry, Value: "SE", Direction: Both},
	}}
	// The country range (/12) is wider than the city range (/16): pf blocks the
	// city, so geo_blocked lists it.
	out := Generate(st, geoInputs())
	if !tableBlocks(out.Tables[TableOut], "81.224.1.1") || !tableBlocks(out.Tables[TableIn], "81.224.1.1") {
		t.Fatalf("pf does not block the city: %v", out.Tables)
	}
	if !cityOf(t, out.Places) {
		t.Errorf("pf blocks the city, but geo_blocked leaves it out: %+v", out.Places)
	}
	// The country allow covers the same prefix as the city: pf passes it, so
	// the city is not listed, in the direction the allow covers.
	same := geoInputs()
	same.Country = func(code string) []netip.Prefix {
		if code == "SE" {
			return prefixes("81.224.0.0/16")
		}
		return nil
	}
	same.City = func(cc, name string) []netip.Prefix {
		if cc+"/"+name == "SE/Stockholm" {
			return prefixes("81.224.0.0/16")
		}
		return nil
	}
	for _, c := range []struct {
		allow       Direction
		out, in, up bool // blocked out, blocked in, listed
	}{
		{Both, false, false, false},
		{Out, false, true, true},
		{In, true, false, true},
	} {
		st.Rules[1].Direction = c.allow
		o := Generate(st, same)
		if got := tableBlocks(o.Tables[TableOut], "81.224.1.1"); got != c.out {
			t.Errorf("allow %s: pf blocks out = %v", c.allow, got)
		}
		if got := tableBlocks(o.Tables[TableIn], "81.224.1.1"); got != c.in {
			t.Errorf("allow %s: pf blocks in = %v", c.allow, got)
		}
		if got := cityOf(t, o.Places); got != c.up {
			t.Errorf("allow %s: listed = %v, want %v", c.allow, got, c.up)
		}
	}
}
