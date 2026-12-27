package records

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func logPaths(t *testing.T, s *Store) ([]string, error) {
	t.Helper()
	var got []string
	err := s.ReadLog(func(r Record) error { got = append(got, r.Path); return nil })
	return got, err
}

func TestAppendAfterATornLineIsRead(t *testing.T) {
	s, dir := open(t)
	if err := s.Append(rec(Deleted, "/one")); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, logName), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"time":"2026-`)
	f.Close()
	for _, p := range []string{"/three", "/four"} {
		if err := s.Append(rec(Trashed, p)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := logPaths(t, s)
	var d *DamagedLog
	if !errors.As(err, &d) || !errors.Is(err, ErrDamaged) || d.Count != 1 || !slices.Equal(d.Lines, []int{2}) {
		t.Fatalf("err = %v", err)
	}
	if !slices.Equal(got, []string{"/one", "/three", "/four"}) {
		t.Fatalf("read %v", got)
	}
}

func TestAShortWriteIsCutOffAgain(t *testing.T) {
	s, dir := open(t)
	if err := s.Append(rec(Deleted, "/one")); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, logName))
	old := logWrite
	logWrite = func(f *os.File, b []byte) (int, error) {
		n, _ := f.Write(b[:len(b)/2])
		return n, errors.New("disk full")
	}
	defer func() { logWrite = old }()
	if err := s.Append(rec(Trashed, "/two")); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("err = %v", err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, logName))
	if string(after) != string(before) {
		t.Fatalf("the cut line stayed: %q", after)
	}
}

func TestManyDamagedLinesAreCounted(t *testing.T) {
	s, dir := open(t)
	os.WriteFile(filepath.Join(dir, logName), []byte(strings.Repeat("x\n", maxDamagedListed+5)), 0o600)
	var d *DamagedLog
	if _, err := logPaths(t, s); !errors.As(err, &d) || d.Count != maxDamagedListed+5 || len(d.Lines) != maxDamagedListed {
		t.Fatalf("err = %v", err)
	}
}

func TestMaintenanceAndUpdateLines(t *testing.T) {
	when := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	s, dir := open(t)
	for _, state := range []string{"asked", "done", "failed", "refused", "unknown", "partial"} {
		if err := s.AppendMaintenance(MaintenanceRecord{Time: when, Task: "dns", State: state}); err != nil {
			t.Fatal(err)
		}
	}
	for _, state := range []string{"asked", "installed", "unchanged", "unknown"} {
		if err := s.AppendUpdate(UpdateRecord{Time: when, Name: "App", From: "1", To: "2", State: state}); err != nil {
			t.Fatal(err)
		}
	}
	if s.AppendMaintenance(MaintenanceRecord{Task: "dns", State: "gone"}) == nil || s.AppendUpdate(UpdateRecord{Name: "App", State: "gone"}) == nil {
		t.Fatal("an unknown state was written")
	}
	data, _ := os.ReadFile(filepath.Join(dir, logName))
	want := `{"time":"2030-01-02T03:04:05Z","kind":"maintenance","task":"dns","state":"asked"}` + "\n"
	if !strings.HasPrefix(string(data), want) {
		t.Fatalf("first line: %s", data)
	}
	var m, u int
	if err := s.ReadEntries(func(e Entry) error {
		if e.Maintenance != nil {
			m++
		}
		if e.Update != nil {
			u++
		}
		return nil
	}); err != nil || m != 6 || u != 4 {
		t.Fatalf("err=%v m=%d u=%d", err, m, u)
	}
	for _, line := range []string{`{"kind":"maintenance","task":"","state":"done"}`, `{"kind":"update","name":"App","state":"gone"}`} {
		os.WriteFile(filepath.Join(dir, logName), []byte(line+"\n"), 0o600)
		if err := s.ReadEntries(func(Entry) error { return nil }); !errors.Is(err, ErrDamaged) {
			t.Fatalf("%s: %v", line, err)
		}
	}
}

func TestAnUncleanIgnorePathIsDamage(t *testing.T) {
	s, dir := open(t)
	os.WriteFile(filepath.Join(dir, ignoreName), []byte(`{"version":1,"modules":{"cleanup":["/a/b/"]}}`), 0o600)
	if _, err := s.Ignored("cleanup"); !errors.Is(err, ErrDamaged) {
		t.Fatalf("err = %v", err)
	}
}

// A second store on the same folder stands for a second process: it shares no
// lock in memory.
func TestTwoStoresLoseNoChange(t *testing.T) {
	a, dir := open(t)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	const n = 40
	done := make(chan error, 2)
	for i, s := range []*Store{a, b} {
		go func() {
			var err error
			for j := 0; j < n && err == nil; j++ {
				_, err = s.AddIgnore("cleanup", "/k/"+string(rune('a'+i))+"/"+string(rune('A'+j)))
			}
			done <- err
		}()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	got, err := a.Ignored("cleanup")
	if err != nil || len(got) != 2*n {
		t.Fatalf("err=%v kept %d of %d", err, len(got), 2*n)
	}
}

func TestAFailedMarkerDoesNotStay(t *testing.T) {
	s, _ := open(t)
	id := strings.Repeat("a", 32)
	old := markerSync
	markerSync = func(*os.File) error { return errors.New("no sync") }
	err := s.PutRestoreMarker(id)
	markerSync = old
	if err == nil {
		t.Fatal("no error")
	}
	if has, err := s.HasRestoreMarker(id); has || err != nil {
		t.Fatalf("has=%v err=%v", has, err)
	}
	if err := s.PutRestoreMarker(id); err != nil {
		t.Fatal(err)
	}
}
