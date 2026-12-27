//go:build preentest

package helper

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/datafile"
	"github.com/iRavenIO/preen/core/records"
)

const listKind = "blocklist-malware"

// dataRig is a handler that takes data files, with root's home and root's data
// folder in a temporary folder. Version 5 of the list is installed.
type dataRig struct {
	*env
	key   ed25519.PrivateKey
	home  string
	slot  string
	old   []byte
	c     *Client
	mu    sync.Mutex
	lines []records.RootRecord
	kinds []string // what Reload was called for

	recordErr, reloadErr error
}

func newDataRig(t *testing.T, mods ...func(*DataConfig)) *dataRig {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(datafile.SetForTest(pub, ""))
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &dataRig{env: newEnv(t), key: key, home: filepath.Join(base, "home"), slot: filepath.Join(base, "slot")}
	for _, d := range []string{r.home, r.slot} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.old = r.list(key, listKind, 5, "old.example")
	if err := os.WriteFile(r.slotFile(listKind), r.old, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := DataConfig{Home: r.home, Version: fakeBuild, Log: func(string) {},
		Places: func(string) datafile.Places { return datafile.Places{Slot: r.slot} },
		Record: func(l records.RootRecord) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.recordErr != nil {
				return r.recordErr
			}
			r.lines = append(r.lines, l)
			return nil
		},
		Reload: func(_ context.Context, kind string) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.kinds = append(r.kinds, kind)
			return r.reloadErr
		}}
	for _, m := range mods {
		m(&cfg)
	}
	r.cfg.Log = func(string) {}
	r.start(func(c *Config) {
		if c.Data, err = NewDataInstall(cfg); err != nil {
			t.Fatal(err)
		}
	})
	r.c = r.dial(502)
	return r
}

func (r *dataRig) slotFile(kind string) string { return filepath.Join(r.slot, kind+".pdat") }
func (r *dataRig) incoming() string            { return filepath.Join(r.home, dataDirRel) }

// list is a signed list of one domain.
func (r *dataRig) list(key ed25519.PrivateKey, kind string, version int64, domain string) []byte {
	r.t.Helper()
	b, err := datafile.EncodeRaw(datafile.Header{Kind: kind, Version: version, Created: time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC), MinPreen: "0.3.0"},
		[]byte(`{"name":"M","source":"S","licence":"MIT","domains":["`+domain+`"]}`), key)
	if err != nil {
		r.t.Fatal(err)
	}
	return b
}

func sumOf(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func (r *dataRig) announce(c *Client, kind string, size int, sum string) msg {
	r.t.Helper()
	return r.call(c, fmt.Sprintf(`{"id":"b","op":"data_begin","kind":%q,"size":%d,"sha256":%q}`, kind, size, sum))
}

func (r *dataRig) begin(b []byte) string {
	r.t.Helper()
	m := r.announce(r.c, listKind, len(b), sumOf(b))
	wantType(r.t, m, "data_begun")
	return m["token"].(string)
}

func (r *dataRig) part(c *Client, token string, index int, b []byte) msg {
	r.t.Helper()
	return r.call(c, fmt.Sprintf(`{"op":"data_part","token":%q,"index":%d,"bytes":%q}`, token, index, base64.StdEncoding.EncodeToString(b)))
}

func (r *dataRig) end(token string) msg {
	r.t.Helper()
	return r.call(r.c, fmt.Sprintf(`{"op":"data_end","token":%q}`, token))
}

// send brings a whole file and ends it.
func (r *dataRig) send(b []byte) msg {
	r.t.Helper()
	token := r.begin(b)
	wantType(r.t, r.part(r.c, token, 0, b), "data_part")
	return r.end(token)
}

func (r *dataRig) temps() []string {
	es, err := os.ReadDir(r.incoming())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		r.t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// untouched says that everything is as it was: the installed file, no other
// file beside it, no temporary file and no reload.
func (r *dataRig) untouched() {
	r.t.Helper()
	b, err := os.ReadFile(r.slotFile(listKind))
	if err != nil || !bytes.Equal(b, r.old) {
		r.t.Errorf("the installed file changed: %v", err)
	}
	if es, _ := os.ReadDir(r.slot); len(es) != 1 {
		r.t.Errorf("the data folder holds %v", es)
	}
	if n := r.temps(); len(n) != 0 {
		r.t.Errorf("temporary files stay: %v", n)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.kinds) != 0 {
		r.t.Errorf("reloaded %v", r.kinds)
	}
}

func (r *dataRig) states() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, l := range r.lines {
		if l.Action != "data-install" || l.Label != listKind || l.Person != 502 {
			r.t.Errorf("line %+v", l)
		}
		out = append(out, strings.TrimSuffix(string(l.State)+" "+l.Reason, " "))
	}
	return strings.Join(out, ", ")
}

func TestDataInstallTakesANewerFile(t *testing.T) {
	r := newDataRig(t)
	b := r.list(r.key, listKind, 6, "new.example")
	token := r.begin(b)
	if n := r.temps(); len(n) != 1 || strings.Contains(n[0], token) {
		t.Fatalf("temporary files %v", n)
	}
	st, err := os.Lstat(filepath.Join(r.incoming(), r.temps()[0]))
	if err != nil || st.Mode() != 0o600 {
		t.Errorf("mode %v %v", st.Mode(), err)
	}
	if st, err := os.Lstat(r.incoming()); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("folder %v %v", st, err)
	}
	for i := 0; i*100 < len(b); i++ {
		if m := r.part(r.c, token, i, b[i*100:min(i*100+100, len(b))]); m["type"] != "data_part" || m["index"] != float64(i) {
			t.Fatalf("part %d: %v", i, m)
		}
	}
	m := r.end(token)
	if m["type"] != "data_installed" || m["kind"] != listKind || m["version"] != 6.0 || m["loaded"] != true || m["problem"] != nil {
		t.Fatalf("%v", m)
	}
	if got, _ := os.ReadFile(r.slotFile(listKind)); !bytes.Equal(got, b) {
		t.Error("the new file is not in place")
	}
	if len(r.temps()) != 0 || r.states() != "asked, done" || fmt.Sprint(r.kinds) != "["+listKind+"]" {
		t.Errorf("temps %v, record %q, reloaded %v", r.temps(), r.states(), r.kinds)
	}
	wantErr(t, r.end(token), CodeUnknownTransfer)
	if m := r.call(r.c, `{"op":"hello"}`); !strings.Contains(fmt.Sprint(m["capabilities"]), "data") {
		t.Errorf("capabilities %v", m["capabilities"])
	}
}

// Each of these ends the transfer: its token is unknown afterwards.
func TestDataInstallBrokenTransferChangesNothing(t *testing.T) {
	cases := map[string]struct {
		code string
		run  func(r *dataRig, token string, b []byte) msg
	}{
		"a part out of order": {CodeBadRequest, func(r *dataRig, tk string, b []byte) msg { return r.part(r.c, tk, 1, b) }},
		"a part twice": {CodeBadRequest, func(r *dataRig, tk string, b []byte) msg {
			wantType(r.t, r.part(r.c, tk, 0, b[:10]), "data_part")
			return r.part(r.c, tk, 0, b[:10])
		}},
		"a part left out": {CodeBadRequest, func(r *dataRig, tk string, b []byte) msg {
			wantType(r.t, r.part(r.c, tk, 0, b[:10]), "data_part")
			return r.part(r.c, tk, 2, b[20:])
		}},
		"the last part missing": {CodeBadRequest, func(r *dataRig, tk string, b []byte) msg {
			wantType(r.t, r.part(r.c, tk, 0, b[:10]), "data_part")
			return r.end(tk)
		}},
		"no part at all": {CodeBadRequest, func(r *dataRig, tk string, b []byte) msg { return r.end(tk) }},
		"one byte too many": {CodeTooLarge, func(r *dataRig, tk string, b []byte) msg {
			wantType(r.t, r.part(r.c, tk, 0, b), "data_part")
			return r.part(r.c, tk, 1, []byte{0})
		}},
		"a wrong sum": {CodeBadRequest, func(r *dataRig, tk string, b []byte) msg {
			bad := append([]byte{}, b...)
			bad[len(bad)/2] ^= 1
			wantType(r.t, r.part(r.c, tk, 0, bad), "data_part")
			return r.end(tk)
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := newDataRig(t)
			b := r.list(r.key, listKind, 6, "new.example")
			token := r.begin(b)
			wantErr(t, c.run(r, token, b), c.code)
			r.untouched()
			wantErr(t, r.part(r.c, token, 0, b), CodeUnknownTransfer)
			wantErr(t, r.end(token), CodeUnknownTransfer)
			if r.states() != "" {
				t.Errorf("record %q", r.states())
			}
			wantType(t, r.send(b), "data_installed")
		})
	}
}

// The bytes come whole, but the file is not one Preen may use.
func TestDataInstallRefusedFileChangesNothing(t *testing.T) {
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	for name, c := range map[string]struct {
		code string
		file func(r *dataRig) []byte
	}{
		"a bad signature":  {"bad-signature", func(r *dataRig) []byte { return r.list(other, listKind, 6, "new.example") }},
		"an older version": {"not-newer", func(r *dataRig) []byte { return r.list(r.key, listKind, 4, "new.example") }},
		"the same version": {"not-newer", func(r *dataRig) []byte { return r.list(r.key, listKind, 5, "new.example") }},
		"another kind":     {"wrong-kind", func(r *dataRig) []byte { return r.list(r.key, "blocklist-adult", 6, "new.example") }},
		"no data file":     {"bad-format", func(*dataRig) []byte { return bytes.Repeat([]byte("x"), 500) }},
	} {
		t.Run(name, func(t *testing.T) {
			r := newDataRig(t)
			wantErr(t, r.send(c.file(r)), c.code)
			r.untouched()
			if want := "asked, refused " + c.code; r.states() != want {
				t.Errorf("record %q, want %q", r.states(), want)
			}
		})
	}
}

func TestDataBeginWrongKindOrSize(t *testing.T) {
	r := newDataRig(t)
	sum := strings.Repeat("a", 64)
	for _, kind := range []string{"agent-rules", "agentrules", "blocklist-", "blocklist-none", "blocklist-geo", "../malware", "", "Malware"} {
		wantErr(t, r.announce(r.c, kind, 10, sum), CodeBadRequest)
	}
	for _, kind := range datafile.BlocklistKinds() {
		if _, ok := dataLimit(kind); !ok {
			t.Errorf("%s is not taken", kind)
		}
		wantErr(t, r.announce(r.c, kind, datafile.MaxBlocklistBody+dataFrame+1, sum), CodeTooLarge)
	}
	for _, kind := range []string{"geocity", "geoip", "geomap", "geoshapes", "malware"} {
		wantErr(t, r.announce(r.c, kind, 257<<20+1, sum), CodeTooLarge)
	}
	for _, size := range []int{0, -1} {
		wantErr(t, r.announce(r.c, listKind, size, sum), CodeBadRequest)
	}
	for _, s := range []string{"", "abc", strings.Repeat("A", 64)} {
		wantErr(t, r.announce(r.c, listKind, 10, s), CodeBadRequest)
	}
	r.untouched()
}

func TestDataPartOverItsBound(t *testing.T) {
	part := func(b []byte) *Error {
		_, e := Decode(j(`{"op":"data_part","token":"t","index":0,"bytes":%q}`, base64.StdEncoding.EncodeToString(b)))
		return e
	}
	if e := part(make([]byte, MaxDataPart)); e != nil {
		t.Errorf("a full part: %v", e)
	}
	for _, n := range []int{0, MaxDataPart + 1} {
		if e := part(make([]byte, n)); e == nil || e.Code != CodeBadRequest {
			t.Errorf("%d bytes: %v", n, e)
		}
	}
	for _, raw := range []string{
		`{"op":"data_part","token":"t","index":-1,"bytes":"QQ=="}`, `{"op":"data_part","token":"t","index":0,"bytes":"Q"}`,
		`{"op":"data_part","token":"","index":0,"bytes":"QQ=="}`, `{"op":"data_part","token":"t","bytes":"QQ=="}`,
		`{"op":"data_part","token":"t","index":0,"bytes":"QQ==","kind":"malware"}`, `{"op":"data_end"}`,
		`{"op":"data_begin","kind":"malware","size":1}`,
	} {
		if _, e := Decode([]byte(raw)); e == nil || e.Code != CodeBadRequest {
			t.Errorf("%s: %v", raw, e)
		}
	}
}

func TestDataSecondTransferIsBusy(t *testing.T) {
	r := newDataRig(t)
	b := r.list(r.key, listKind, 6, "new.example")
	token := r.begin(b)
	wantErr(t, r.announce(r.c, listKind, len(b), sumOf(b)), CodeBusy)
	wantErr(t, r.announce(r.dial(503), "malware", len(b), sumOf(b)), CodeBusy)
	if len(r.temps()) != 1 {
		t.Errorf("temporary files %v", r.temps())
	}
	wantType(t, r.call(r.c, `{"op":"data_abort","token":"`+token+`"}`), "ok")
	r.untouched()
	wantType(t, r.send(b), "data_installed")
}

// Another connection cannot feed, end or drop a transfer, though it holds the
// right token and is of the same person.
func TestDataTokenOfAnotherConnection(t *testing.T) {
	r := newDataRig(t)
	b := r.list(r.key, listKind, 6, "new.example")
	token := r.begin(b)
	other := r.dial(502)
	wantErr(t, r.part(other, token, 0, b), CodeUnknownTransfer)
	wantErr(t, r.call(other, `{"op":"data_end","token":"`+token+`"}`), CodeUnknownTransfer)
	wantErr(t, r.call(other, `{"op":"data_abort","token":"`+token+`"}`), CodeUnknownTransfer)
	wantErr(t, r.part(r.c, strings.Repeat("0", 32), 0, b), CodeUnknownTransfer)
	other.Close()
	wantType(t, r.part(r.c, token, 0, b), "data_part")
	wantType(t, r.end(token), "data_installed")
}

func (r *dataRig) waitGone() {
	r.t.Helper()
	for i := 0; len(r.temps()) != 0; i++ {
		if i > 1000 {
			r.t.Fatal("the transfer did not end")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDataTransferEndsWithItsConnection(t *testing.T) {
	r := newDataRig(t)
	b := r.list(r.key, listKind, 6, "new.example")
	r.begin(b)
	r.c.Close()
	r.waitGone()
	r.untouched()
	r.c = r.dial(502)
	wantType(t, r.send(b), "data_installed")
}

func TestDataTransferTimesOut(t *testing.T) {
	if dataIdle != 60*time.Second {
		t.Errorf("a transfer lives %v without a part", dataIdle)
	}
	r := newDataRig(t, func(c *DataConfig) { c.Idle = 50 * time.Millisecond })
	b := r.list(r.key, listKind, 6, "new.example")
	token := r.begin(b)
	r.waitGone()
	wantErr(t, r.part(r.c, token, 0, b), CodeUnknownTransfer)
	r.untouched()
	wantType(t, r.announce(r.c, listKind, len(b), sumOf(b)), "data_begun")
}

func TestDataNotAllowed(t *testing.T) {
	r := newDataRig(t)
	b := r.list(r.key, listKind, 6, "new.example")
	c := r.dial(700) // no administrator
	wantErr(t, r.announce(c, listKind, len(b), sumOf(b)), CodeNotAdmin)
	r.untouched()
	// The gate is asked at every step, not only at the first.
	token := r.begin(b)
	wantType(t, r.part(r.c, token, 0, b), "data_part")
	r.admin = func(uint32) bool { return false }
	wantErr(t, r.end(token), CodeNotAdmin)
	r.c.Close()
	r.waitGone()
	r.untouched()
}

func TestDataOlderBuildOrNoReceiver(t *testing.T) {
	begin := `{"op":"data_begin","kind":"malware","size":1,"sha256":"` + strings.Repeat("a", 64) + `"}`
	e := newEnv(t)
	e.start()
	c := e.dial(502)
	wantErr(t, e.call(c, begin), CodeUnsupported)
	if m := e.call(c, `{"op":"hello"}`); strings.Contains(fmt.Sprint(m["capabilities"]), "data") {
		t.Errorf("capabilities %v", m["capabilities"])
	}
	old := newEnv(t)
	old.svc += ".old"
	old.cfg.Floor = FloorState{Floor: 200, Older: true}
	old.start()
	wantErr(t, old.call(old.dial(502), begin), CodeOlderThanBefore)
}

// A link where the folder of the temporary file belongs is not followed, also
// not by the cleaning at the start.
func TestDataFolderIsALink(t *testing.T) {
	r := newDataRig(t)
	b := r.list(r.key, listKind, 6, "new.example")
	target := filepath.Join(filepath.Dir(r.home), "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(target, "data-"+hex32+".part")
	if err := os.WriteFile(kept, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(r.incoming()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, r.incoming()); err != nil {
		t.Fatal(err)
	}
	wantErr(t, r.announce(r.c, listKind, len(b), sumOf(b)), CodeFailed)
	logged := 0
	if _, err := NewDataInstall(DataConfig{Home: r.home, Places: func(string) datafile.Places { return datafile.Places{} },
		Record: func(records.RootRecord) error { return nil }, Log: func(string) { logged++ }}); err != nil || logged != 1 {
		t.Errorf("start: %v, logged %d", err, logged)
	}
	if es, _ := os.ReadDir(target); len(es) != 1 {
		t.Errorf("the target of the link holds %v", es)
	}
}

func TestDataFolderOthersCanWrite(t *testing.T) {
	r := newDataRig(t)
	b := r.list(r.key, listKind, 6, "new.example")
	if err := os.MkdirAll(r.incoming(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(r.incoming(), 0o777); err != nil {
		t.Fatal(err)
	}
	wantErr(t, r.announce(r.c, listKind, len(b), sumOf(b)), CodeFailed)
	r.untouched()
}

// A link in the place of root's data folder is refused by the install.
func TestDataSlotIsALink(t *testing.T) {
	r := newDataRig(t)
	moved := r.slot + ".moved"
	if err := os.Rename(r.slot, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, r.slot); err != nil {
		t.Fatal(err)
	}
	wantErr(t, r.send(r.list(r.key, listKind, 6, "new.example")), CodeFailed)
	r.untouched()
	if r.states() != "asked, failed failed" {
		t.Errorf("record %q", r.states())
	}
}

func TestDataLeftoverIsRemovedAtTheStart(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, dataDirRel)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"data-" + hex32 + ".part", "other.txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := NewDataInstall(DataConfig{Home: home, Places: func(string) datafile.Places { return datafile.Places{} },
		Record: func(records.RootRecord) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 || es[0].Name() != "other.txt" {
		t.Errorf("left %v", es)
	}
}

func TestDataNoRecordNoInstall(t *testing.T) {
	r := newDataRig(t)
	r.recordErr = errors.New("disk full")
	wantErr(t, r.send(r.list(r.key, listKind, 6, "new.example")), CodeFailed)
	r.untouched()
}

func TestDataReloadFailureIsSaid(t *testing.T) {
	r := newDataRig(t)
	r.reloadErr = errors.New("pf said no at /some/place")
	m := r.send(r.list(r.key, listKind, 6, "new.example"))
	if m["type"] != "data_installed" || m["loaded"] != false || m["problem"] != dataReloadText {
		t.Fatalf("%v", m)
	}
	if r.states() != "asked, done" || !strings.Contains(r.lines[1].Detail, "not in use yet") {
		t.Errorf("record %+v", r.lines)
	}
}

// While a firewall change goes on data_end waits for nobody and loses nothing.
func TestDataEndWhileTheFirewallChanges(t *testing.T) {
	r := newDataRig(t)
	b := r.list(r.key, listKind, 6, "new.example")
	token := r.begin(b)
	wantType(t, r.part(r.c, token, 0, b), "data_part")
	x, err := r.h.Connect(Peer{UID: 502, Trusted: true})
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	job, _, e := r.h.beginFw(x, OpFwEnable, "x")
	if e != nil {
		t.Fatal(e)
	}
	wantErr(t, r.end(token), CodeBusy)
	r.h.end(job)
	wantType(t, r.end(token), "data_installed")
}

// A client that goes away during the install does not cut it in half, and
// nothing else gets in between.
func TestDataInstallGoesToItsEndWithoutTheClient(t *testing.T) {
	in, out := make(chan struct{}), make(chan struct{})
	r := newDataRig(t, func(c *DataConfig) {
		c.Reload = func(ctx context.Context, _ string) error { close(in); <-out; return ctx.Err() }
	})
	b := r.list(r.key, listKind, 6, "new.example")
	token := r.begin(b)
	wantType(t, r.part(r.c, token, 0, b), "data_part")
	r.c.Go([]byte(`{"op":"data_end","token":"` + token + `"}`))
	<-in
	wantErr(t, r.part(r.c, token, 1, []byte("x")), CodeBusy)
	other := r.dial(502)
	wantErr(t, r.announce(other, listKind, len(b), sumOf(b)), CodeBusy)
	// The client's Close waits for its requests, so it is not waited for here.
	conn, err := r.c.connect()
	if err != nil {
		t.Fatal(err)
	}
	go r.c.Close()
	<-conn.(*Conn).ctx.Done()
	close(out)
	r.waitGone()
	if got, _ := os.ReadFile(r.slotFile(listKind)); !bytes.Equal(got, b) {
		t.Error("the new file is not in place")
	}
	if r.states() != "asked, done" || strings.Contains(r.lines[1].Detail, "not in use") {
		t.Errorf("record %+v", r.lines)
	}
}
