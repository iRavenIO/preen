package access

import (
	"strings"
	"testing"
)

func fake(fda string, loc func(string) string) Prober {
	return Prober{
		FDA:      func() string { return fda },
		Location: loc,
		Expand:   func(s string) (string, error) { return "/fake" + strings.TrimPrefix(s, "~"), nil },
	}
}

func TestCheckReportsEveryLocationInOrder(t *testing.T) {
	var asked []string
	st := fake(FDADenied, func(p string) string {
		asked = append(asked, p)
		if strings.HasSuffix(p, ".Trash") {
			return LocNotReadable
		}
		return LocNotPresent
	}).Check()
	if st.FullDiskAccess != FDADenied || len(st.Locations) != 3 {
		t.Fatalf("status = %+v", st)
	}
	ids := []string{"trash", "mail-downloads", "ios-backups"}
	states := []string{LocNotReadable, LocNotPresent, LocNotPresent}
	for i, l := range st.Locations {
		if l.Location.ID != ids[i] || l.State != states[i] {
			t.Errorf("location %d = %+v", i, l)
		}
	}
	if asked[0] != "/fake/.Trash" {
		t.Errorf("asked %v", asked)
	}
}

func TestCheckExpandFailureIsNotReadable(t *testing.T) {
	p := fake(FDAUnknown, func(string) string { t.Fatal("probed a path that did not expand"); return "" })
	p.Expand = func(string) (string, error) { return "", errExpand }
	for _, l := range p.Check().Locations {
		if l.State != LocNotReadable {
			t.Errorf("%s: %q", l.Location.ID, l.State)
		}
	}
}

var errExpand = &expandErr{}

type expandErr struct{}

func (*expandErr) Error() string { return "no home" }

func TestLocationKey(t *testing.T) {
	want := map[string]string{"trash": "trash", "mail-downloads": "mail_downloads", "ios-backups": "ios_backups"}
	for _, l := range Locations {
		if l.Key() != want[l.ID] {
			t.Errorf("%s: key %q", l.ID, l.Key())
		}
	}
}
