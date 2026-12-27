package owed

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var now = time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)

func idle(string) (bool, error) { return false, nil }

func app(t *testing.T) string {
	p := filepath.Join(t.TempDir(), "A.app")
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTakeOpensOnceWhatIsOwed(t *testing.T) {
	r, p := Record{Dir: t.TempDir()}, app(t)
	if err := r.Add("A", p, "com.example.a", now); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(r.file()); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
	got, err := r.Take(now.Add(time.Hour), idle)
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	if again, _ := r.Take(now.Add(time.Hour), idle); len(again) != 0 {
		t.Fatalf("opened twice: %v", again)
	}
}

func TestTakeRefuses(t *testing.T) {
	link := filepath.Join(t.TempDir(), "L.app")
	if err := os.Symlink(app(t), link); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		path, id string
		after    time.Duration
		running  func(string) (bool, error)
	}{
		"older than a day": {app(t), "com.example.a", 25 * time.Hour, idle},
		"from the future":  {app(t), "com.example.a", -time.Hour, idle},
		"running":          {app(t), "com.example.a", 0, func(string) (bool, error) { return true, nil }},
		"cannot tell":      {app(t), "com.example.a", 0, func(string) (bool, error) { return false, errors.New("no") }},
		"gone":             {"/nowhere/A.app", "com.example.a", 0, idle},
		"a link":           {link, "com.example.a", 0, idle},
		"Preen":            {app(t), "dev.koushamad.preen", 0, idle},
		"no id":            {app(t), "", 0, idle},
	} {
		r := Record{Dir: t.TempDir()}
		if err := r.Add("A", c.path, c.id, now); err != nil {
			t.Fatal(err)
		}
		if got, err := r.Take(now.Add(c.after), c.running); err != nil || len(got) != 0 {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
}

func TestTakeLeavesWhatALivingProcessOwes(t *testing.T) {
	r := Record{Dir: t.TempDir()}
	data := fmt.Sprintf(`[{"bundle_path":%q,"bundle_id":"com.example.a","at":%q,"pid":%d}]`, app(t), now.Format(time.RFC3339), os.Getppid())
	if err := os.WriteFile(r.file(), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.Take(now, idle); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestDamagedRecordIsPutAside(t *testing.T) {
	r := Record{Dir: t.TempDir()}
	if err := os.WriteFile(r.file(), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Take(now, idle); err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := os.Stat(r.file() + ".damaged"); err != nil {
		t.Fatal(err)
	}
}

func TestAtMostFiftyAndDone(t *testing.T) {
	r, p := Record{Dir: t.TempDir()}, app(t)
	for i := range MaxEntries + 5 {
		if err := r.Add("A", p, fmt.Sprintf("com.example.%d", i), now); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Done(p, "com.example.54"); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.Take(now, idle); len(got) != MaxEntries-1 {
		t.Fatalf("%d", len(got))
	}
}
