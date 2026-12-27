//go:build preentest

package plan

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/catalogue"
	"github.com/iRavenIO/preen/core/scanner"
)

// picture adds a picture of Similar photos, as the scan lists it.
func (f *filesEnv) picture(id, rel, shot string) scanner.Item {
	return f.file(id, rel, func(it *scanner.Item) {
		it.Group, it.RuleID, it.Kind, it.Risk, it.Shot = scanner.GroupSimilarPhotos, scanner.RuleSimilarPhotos, catalogue.KindImage, catalogue.RiskNeverAuto, shot
		it.FileID = &scanner.FileID{Device: it.Identity.Dev, Inode: it.Identity.Ino, Size: it.NominalSize, CtimeNs: 42}
	})
}

func similarEnv(t *testing.T) *filesEnv {
	f := newFilesEnv(t)
	for _, n := range []string{"a", "b", "c", "d"} {
		f.picture(n, "Pictures/"+n+".jpg", "")
	}
	f.picture("raw", "Pictures/s.dng", "shot")
	f.picture("jpg", "Pictures/s.jpg", "shot")
	f.file("plain", "Movies/film.mov")
	return f
}

func groups(g ...SimilarGroup) Request { return Request{Similar: g} }

func group(keep, remove string) SimilarGroup {
	return SimilarGroup{Keep: strings.Fields(keep), Remove: strings.Fields(remove)}
}

func TestSimilarPlanRefusedWhole(t *testing.T) {
	many := make([]SimilarGroup, MaxSimilarGroups+1)
	ids := make([]string, MaxSimilarIDs)
	cases := map[string]Request{
		"no keep":                groups(group("", "a")),
		"no remove":              groups(group("a", "")),
		"one bad group of two":   groups(group("a", "b"), group("", "c")),
		"unknown keep":           groups(group("zz", "a")),
		"unknown remove":         groups(group("a", "zz")),
		"not a picture":          groups(group("a", "plain")),
		"not a picture to keep":  groups(group("plain", "a")),
		"twice in keep":          groups(group("a a", "b")),
		"twice in remove":        groups(group("a", "b b")),
		"in both lists":          groups(group("a", "a")),
		"in two groups, remove":  groups(group("a", "b"), group("c", "b")),
		"keep removed elsewhere": groups(group("a", "b"), group("c", "a")),
		"kept in two groups":     groups(group("a", "b"), group("a", "c")),
		"one shot":               groups(group("raw", "jpg")),
		"one shot and a third":   groups(group("jpg", "raw a")),
		"shot split, third":      groups(group("a raw", "jpg b")),
		"shot both kept":         groups(group("raw jpg", "a")),
		"shot both removed":      groups(group("a", "raw jpg")),
		"too many groups":        groups(many...),
		"too many ids":           groups(SimilarGroup{Keep: []string{"a"}, Remove: ids}),
		"with items":             {Similar: []SimilarGroup{group("a", "b")}, Items: []string{"plain"}},
		"with a scope":           {Similar: []SimilarGroup{group("a", "b")}, Scope: []string{"files"}},
		"with quit apps":         {Similar: []SimilarGroup{group("a", "b")}, QuitApps: []string{"x"}},
		"with settings apps":     {Similar: []SimilarGroup{group("a", "b")}, SettingsApps: []string{"x"}},
		"with quit owners":       {Similar: []SimilarGroup{group("a", "b")}, QuitOwners: []string{"x"}},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			pl, err := similarEnv(t).plan(req)
			if pl != nil || !IsSimilarRefusal(err) || err.Error() == "" {
				t.Fatalf("plan %+v, err %v", pl, err)
			}
		})
	}
}

func TestSimilarPlanCarriesTheKeptPictures(t *testing.T) {
	f := similarEnv(t)
	req := groups(group("a raw", "b"), group("c", "d jpg"))
	req.Confirmed = map[string]bool{"b": true, "jpg": true, "d": true}
	req.Removal = RemovalDeletePermanently
	pl, err := f.plan(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Accepted) != 3 || len(pl.Rejected) != 0 {
		t.Fatalf("%+v %+v", pl.Accepted, pl.Rejected)
	}
	for _, a := range pl.Accepted {
		if a.Action != ActionTrash {
			t.Errorf("%s is %s: a picture only goes to the Trash", a.Item.ID, a.Action)
		}
		want := map[string]string{"b": "1 a raw", "jpg": "2 c", "d": "2 c"}[a.Item.ID]
		got := fmt.Sprint(a.PictureGroup)
		for _, k := range a.Keeps {
			got += " " + k.ItemID
			if k.CtimeNs != 42 {
				t.Errorf("keep %s without change time", k.ItemID)
			}
		}
		if got != want {
			t.Errorf("%s carries %q, want %q", a.Item.ID, got, want)
		}
	}
}

// The rules of a file item hold: never-auto needs its yes, and an open file is
// refused.
func TestSimilarPlanKeepsTheFileRules(t *testing.T) {
	f := similarEnv(t)
	pl, err := f.plan(groups(group("a", "b")))
	if err != nil || len(pl.Accepted) != 0 || len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonNeedsConfirmation {
		t.Fatalf("%+v %v", pl, err)
	}
	f.open = func(ts []scanner.OpenTarget) []scanner.OpenState {
		return []scanner.OpenState{{By: "Preview"}}
	}
	req := groups(group("a", "b"))
	req.Confirmed = map[string]bool{"b": true}
	pl, err = f.plan(req)
	if err != nil || len(pl.Accepted) != 0 || len(pl.Rejected) != 1 || pl.Rejected[0].Reason != ReasonFileOpen {
		t.Fatalf("%+v %v", pl, err)
	}
}

func TestSimilarPictureAsAnOrdinaryItemIsRefused(t *testing.T) {
	pl := similarEnv(t).one(t, "a", true)
	if len(pl.Accepted) != 0 || pl.Rejected[0].Detail != SimilarNotRemovable {
		t.Fatalf("%+v", pl)
	}
}

func TestSimilarPlanTooLateAndOnceOnly(t *testing.T) {
	f := similarEnv(t)
	req := groups(group("a", "b"))
	req.Confirmed = map[string]bool{"b": true}
	pl, err := f.plan(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Take(pl.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Take(pl.ID); !errors.Is(err, ErrPlanUsed) {
		t.Errorf("second take: %v", err)
	}
	f.p.d.Now = func() time.Time { return t0.Add(SimilarScanTTL + time.Second) }
	if _, err := f.plan(req); !errors.Is(err, ErrScanExpired) {
		t.Errorf("old scan: %v", err)
	}
	// A new scan has new ids: the old request names nothing of it.
	f.p.d.Now = func() time.Time { return t0 }
	f.items = map[string]scanner.Item{}
	f.p.session = func(string) (source, bool) {
		return fakeSession{items: f.items, state: scanner.Finished, ended: t0}, true
	}
	if _, err := f.plan(req); !IsSimilarRefusal(err) {
		t.Errorf("after a new scan: %v", err)
	}
}

// Comparing and choosing take long: a plan of similar photos accepts an older
// scan. Every other plan of the same session keeps its limit, and so does the
// life of the plan.
func TestSimilarPlanAcceptsAnOlderScan(t *testing.T) {
	f := similarEnv(t)
	req := groups(group("a", "b"))
	req.Confirmed = map[string]bool{"b": true}
	at := func(d time.Duration) { f.p.d.Now = func() time.Time { return t0.Add(d) } }
	for _, age := range []time.Duration{16 * time.Minute, time.Hour + 59*time.Minute} {
		at(age)
		if pl, err := f.plan(req); err != nil || len(pl.Accepted) != 1 {
			t.Errorf("similar plan at %s: %+v %v", age, pl, err)
		}
	}
	at(2*time.Hour + time.Minute)
	if _, err := f.plan(req); !errors.Is(err, ErrScanExpired) {
		t.Errorf("similar plan at 2h1m: %v", err)
	}
	at(16 * time.Minute)
	if _, err := f.plan(Request{Items: []string{"plain"}}); !errors.Is(err, ErrScanExpired) {
		t.Errorf("ordinary item at 16m: %v", err)
	}
	pl, err := f.plan(req)
	if err != nil {
		t.Fatal(err)
	}
	at(32 * time.Minute)
	if _, err := f.p.Take(pl.ID); !errors.Is(err, ErrPlanExpired) {
		t.Errorf("run of an old plan: %v", err)
	}
}
