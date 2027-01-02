//go:build preentest

package helper

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iRavenIO/preen/core/records"
	"github.com/iRavenIO/preen/core/selfupdate"
)

// fakePreen stands for the installer of Preen. It touches no app.
type fakePreen struct {
	mu                   sync.Mutex
	calls                []string
	got                  []byte
	checkErr, installErr error
	started              bool
	hold                 chan struct{} // the install waits for it
}

func (f *fakePreen) note(s string) { f.mu.Lock(); f.calls = append(f.calls, s); f.mu.Unlock() }
func (f *fakePreen) did() string   { f.mu.Lock(); defer f.mu.Unlock(); return strings.Join(f.calls, " ") }

func (f *fakePreen) Check(_ context.Context, pkg string) (string, error) {
	f.note("check")
	f.got, _ = os.ReadFile(pkg)
	return "0.19.0", f.checkErr
}

func (f *fakePreen) Install(ctx context.Context, pkg, version string) error {
	if _, err := os.Stat(pkg); err != nil || ctx.Err() != nil {
		return errors.New("the package is gone")
	}
	f.note("install-" + version)
	if f.hold != nil {
		<-f.hold
	}
	return f.installErr
}
func (f *fakePreen) Started() bool                      { f.note("started"); return f.started }
func (f *fakePreen) Restore() error                     { f.note("restore"); return nil }
func (f *fakePreen) Clear(context.Context) error        { f.note("clear"); return nil }
func (f *fakePreen) Open(context.Context, uint32) error { f.note("open"); return nil }

func newPreenRig(t *testing.T, f *fakePreen, atScreen uint32) *dataRig {
	r := newDataRig(t, func(c *DataConfig) { c.Preen = f })
	r.h.cfg.Console = func() (uint32, bool) { return atScreen, atScreen != 0 }
	return r
}

func (r *dataRig) sendPreen() msg {
	r.t.Helper()
	b := []byte("the package")
	m := r.announce(r.c, PreenKind, len(b), sumOf(b))
	wantType(r.t, m, "data_begun")
	token := m["token"].(string)
	wantType(r.t, r.part(r.c, token, 0, b), "data_part")
	return r.end(token)
}

// settled waits until the install and what follows it have ended.
func (r *dataRig) settled(f *fakePreen, want string, last records.RootState, reason string) {
	r.t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		r.mu.Lock()
		n := len(r.lines)
		var l records.RootRecord
		if n > 0 {
			l = r.lines[n-1]
		}
		r.mu.Unlock()
		if f.did() == want && l.State == last && l.Reason == reason && l.Action == "self-update" && l.Person == 502 {
			break
		}
		if time.Now().After(end) {
			r.t.Fatalf("did %q, last line %+v", f.did(), l)
		}
	}
	if left, _ := os.ReadDir(r.incoming()); len(left) != 0 {
		r.t.Fatal("the package is still there", left)
	}
}

func TestPreenIsUpdated(t *testing.T) {
	f := &fakePreen{started: true, hold: make(chan struct{})}
	r := newPreenRig(t, f, 502)
	if caps := r.call(r.c, `{"op":"hello"}`)["capabilities"]; !strings.Contains(strings.Join(anyStrings(caps), " "), "self-update") {
		t.Fatal(caps)
	}
	m := r.sendPreen()
	wantType(t, m, "preen_updating")
	if m["version"] != "0.19.0" || string(f.got) != "the package" {
		t.Fatal(m, f.got)
	}
	// Nothing else starts and the helper does not leave while it installs, also when the app has gone.
	if e := r.h.beginExit(); e == nil || e.Code != CodeBusy {
		t.Fatal(e)
	}
	r.c.Close()
	close(f.hold)
	r.settled(f, "check install-0.19.0 started clear", records.RootDone, "")
}

func TestPreenThatDoesNotStartGoesBack(t *testing.T) {
	f := &fakePreen{}
	r := newPreenRig(t, f, 502)
	wantType(t, r.sendPreen(), "preen_updating")
	r.settled(f, "check install-0.19.0 started restore open", records.RootFailed, "not-started")
}

// With nobody at the screen the package opens no app, so none that runs says nothing.
func TestPreenStaysWhenNobodyIsThere(t *testing.T) {
	f := &fakePreen{}
	r := newPreenRig(t, f, 0)
	wantType(t, r.sendPreen(), "preen_updating")
	r.settled(f, "check install-0.19.0 started clear", records.RootDone, "")
}

func TestPreenInstallThatFails(t *testing.T) {
	f := &fakePreen{installErr: &selfupdate.Refusal{Reason: selfupdate.ReasonInstall}}
	r := newPreenRig(t, f, 502)
	wantType(t, r.sendPreen(), "preen_updating")
	r.settled(f, "check install-0.19.0 open", records.RootFailed, "install")
}

func TestPreenPackageIsRefused(t *testing.T) {
	f := &fakePreen{checkErr: &selfupdate.Refusal{Reason: selfupdate.ReasonSignature}}
	r := newPreenRig(t, f, 502)
	wantErr(t, r.sendPreen(), "signature")
	r.settled(f, "check clear", records.RootRefused, "signature")
	// The slot is free again.
	if e := r.h.beginExit(); e != nil {
		t.Fatal(e)
	}
}

// Without a line in the record nothing is installed.
func TestPreenNeedsTheRecord(t *testing.T) {
	f := &fakePreen{}
	r := newPreenRig(t, f, 502)
	r.recordErr = errors.New("full")
	wantErr(t, r.sendPreen(), CodeFailed)
	if f.did() != "check clear" {
		t.Fatal(f.did())
	}
}

func TestAHelperThatCannotUpdatePreen(t *testing.T) {
	r := newDataRig(t)
	wantErr(t, r.announce(r.c, PreenKind, 5, sumOf([]byte("x"))), CodeUnsupported)
	if caps := r.call(r.c, `{"op":"hello"}`)["capabilities"]; strings.Contains(strings.Join(anyStrings(caps), " "), "self-update") {
		t.Fatal(caps)
	}
}

func anyStrings(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}
