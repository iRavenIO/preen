package nethist

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSettingFile(t *testing.T) {
	dir := storeDir(t)
	s := openStore(t, dir, Options{})
	path := filepath.Join(dir, settingName)
	if got := s.Setting(); got != (Setting{On: true, Known: true}) {
		t.Fatalf("missing: %+v", got)
	}
	if err := s.WriteSetting(false); err != nil {
		t.Fatal(err)
	}
	st, err := os.Lstat(path)
	if err != nil || st.Mode() != 0o600 {
		t.Fatalf("file: %v %v", st, err)
	}
	b, _ := os.ReadFile(path)
	if string(b) != `{"version":1,"record":false}` {
		t.Fatalf("content %s", b)
	}
	if got := s.Setting(); got.On || !got.Known || !got.Chosen || got.Since == 0 {
		t.Fatalf("off: %+v", got)
	}
	// Clearing the history leaves the setting.
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if got := s.Setting(); got.On || !got.Chosen {
		t.Fatalf("after clear: %+v", got)
	}
	for name, body := range map[string]string{
		"not json": "{", "no record": `{"version":1}`, "version": `{"version":2,"record":true}`,
		"unknown field": `{"version":1,"record":true,"x":1}`, "two": `{"version":1,"record":true}{}`,
		"too large": `{"version":1,"record":true}` + strings.Repeat(" ", maxSettingFile),
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := s.Setting(); got.Known {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// A link is not followed, and a write replaces it without touching its target.
	target := filepath.Join(t.TempDir(), "target")
	const want = `{"version":1,"record":true}`
	os.WriteFile(target, []byte(want), 0o600)
	os.Remove(path)
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if got := s.Setting(); got.Known {
		t.Errorf("link: %+v", got)
	}
	if err := s.WriteSetting(false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != want {
		t.Errorf("the target of the link was written: %s", b)
	}
	if got := s.Setting(); got.On || !got.Known {
		t.Errorf("after the write over a link: %+v", got)
	}
	old := euid
	defer func() { euid = old }()
	euid = func() int { return old() + 1 }
	if got := s.Setting(); got.Known {
		t.Errorf("another owner: %+v", got)
	}
	if got := ReadSetting(dir); got.Known {
		t.Errorf("another owner of the folder: %+v", got)
	}
	if err := WriteSettingIn(dir, true); err == nil {
		t.Error("wrote into another owner's folder")
	}
}

func TestRecordOffAndOn(t *testing.T) {
	clk := newClock(1_800_000_000)
	c, s, dir := newRec(t, clk)
	const remote = "8.8.8.8:443"
	c.Tick([]Flow{flow(1, "a", remote, 1000)}, true)
	clk.Add(2 * time.Second)
	if err := c.SetRecord(false); err != nil {
		t.Fatal(err)
	}
	// The open request is stored once, with its bytes until then.
	page, err := s.History("a", "", 10)
	if err != nil || len(page.Requests) != 1 || page.Requests[0].BytesIn != 1000 || page.Requests[0].Ended == 0 {
		t.Fatalf("at off: %+v %v", page, err)
	}
	before := s.Totals()
	files := snapshot(t, dir)
	// Off: bytes grow, a new request comes, both end. Nothing is written.
	clk.Add(2 * countEvery)
	c.Tick([]Flow{flow(1, "a", remote, 9000), flow(2, "b", "1.1.1.1:443", 500)}, true)
	l := c.Live(0)
	if l.Record != RecordOff || l.RecordOffSince == 0 || l.BytesIn != before.BytesIn {
		t.Errorf("live while off: %+v", l)
	}
	open := 0
	for _, a := range l.Apps {
		open += a.Open
		if len(a.Recent) != 1 {
			t.Errorf("recent of %s: %+v", a.Key, a.Recent)
		}
	}
	if open != 2 {
		t.Errorf("open connections while off: %d", open)
	}
	blocked := flow(3, "c", "9.9.9.9:443", 1)
	blocked.Blocked, blocked.BlockedBy = true, "a rule"
	c.Tick([]Flow{blocked}, true)
	if len(c.Live(0).Blocked) != 1 {
		t.Error("the live view lost the blocked request")
	}
	clk.Add(2 * countEvery)
	c.Tick(nil, true)
	if !reflect.DeepEqual(s.Totals(), before) || !reflect.DeepEqual(snapshot(t, dir), files) {
		t.Errorf("written while off: %+v", s.Totals())
	}
	// A connection that lasts through: only the bytes after on count.
	c.Tick([]Flow{flow(1, "a", remote, 9000)}, true)
	if err := c.SetRecord(true); err != nil {
		t.Fatal(err)
	}
	clk.Add(2 * time.Second)
	c.Tick([]Flow{flow(1, "a", remote, 20000)}, true)
	clk.Add(2 * time.Second)
	c.Tick([]Flow{flow(1, "a", remote, 20500)}, true)
	c.Tick(nil, true)
	if got := s.Totals().BytesIn - before.BytesIn; got != 500 {
		t.Errorf("bytes after on = %d, want 500", got)
	}
}

// snapshot is every file of dir with its content, the setting left out.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range ents {
		if e.Name() != settingName {
			b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			out[e.Name()] = string(b)
		}
	}
	return out
}

func TestRecordOffStaysAfterRestartAndClear(t *testing.T) {
	clk := newClock(1_800_000_000)
	c, s, dir := newRec(t, clk)
	if err := c.SetRecord(false); err != nil {
		t.Fatal(err)
	}
	c.Tick([]Flow{flow(1, "a", "8.8.8.8:443", 10)}, true)
	if err := c.Clear(); err != nil {
		t.Fatal(err)
	}
	c.Close()
	s.Close()
	s2 := openStore(t, dir, Options{Now: clk.Now})
	c2 := NewRecorder(s2, RecorderOptions{Now: clk.Now})
	c2.Tick([]Flow{flow(1, "a", "8.8.8.8:443", 10)}, true)
	c2.Tick(nil, true)
	if got := s2.Totals(); got.Requests != 0 || c2.Live(0).Record != RecordOff {
		t.Errorf("off was forgotten: %+v", got)
	}
}

func TestRecordUnknown(t *testing.T) {
	clk := newClock(1_800_000_000)
	c, s, dir := newRec(t, clk)
	path := filepath.Join(dir, settingName)
	damage := func() { os.WriteFile(path, []byte("{"), 0o600) }
	one := func(c *Recorder) {
		c.Tick([]Flow{flow(1, "a", "8.8.8.8:443", 10)}, true)
		c.Tick(nil, true)
	}
	// Damaged while running: the last choice stays.
	damage()
	one(c)
	if l := c.Live(0); l.Record != RecordUnknown || s.Totals().Requests != 1 {
		t.Errorf("last choice on: %s %+v", l.Record, s.Totals())
	}
	// Damaged at the start, with no choice known: nothing is recorded.
	c2 := NewRecorder(s, RecorderOptions{Now: clk.Now})
	one(c2)
	if l := c2.Live(0); l.Record != RecordUnknown || s.Totals().Requests != 1 {
		t.Errorf("unknown: %s %+v", l.Record, s.Totals())
	}
	if err := c2.SetRecord(true); err != nil {
		t.Fatal(err)
	}
	one(c2)
	if s.Totals().Requests != 2 || c2.Live(0).Record != RecordOn {
		t.Errorf("after the person chose again: %+v", s.Totals())
	}
}
